# Databricks Dev Database and Connections

The dev database is a temporary database Atlas uses to load the desired state, replay migrations, and
compute plans (https://atlasgo.io/concepts/dev-database). Databricks does not run in Docker, so the dev
database is a catalog you provide, on the same workspace as the target.

## Install and Log In

The Databricks driver ships only in the extended Atlas binary
(https://atlasgo.io/guides/databricks/automatic-migrations):

```bash
curl -sSf https://atlasgo.sh | ATLAS_FLAVOR="databricks" sh
```

The Docker image is `arigaio/atlas:latest-extended`. The standard binary fails on a `databricks://` URL
with:

```
The databricks driver is available only as custom build.
```

The driver also needs a login. Logged out, every command that opens a Databricks URL fails with
`login is required to use the 'databricks' driver`. Run `atlas whoami`; if it shows no login, ask the
user to run `atlas login` (`atlas login --token` in CI). A user without an account can start a free
trial with `atlas login`. Because the whole driver is gated, inspection never skips objects silently.

## Connection URLs

```
databricks://<token>@<host>:443<warehouse-path>?catalog=<catalog>&schema=<schema>
```

| Part | Value |
|------|-------|
| `<token>` | A Databricks personal access token or a service principal's token |
| `<host>` | The workspace host, such as `dbc-xxxxxxxx-xxxx.cloud.databricks.com` |
| `<warehouse-path>` | The SQL warehouse's HTTP path, such as `/sql/1.0/warehouses/<id>` |
| `catalog` | The Unity Catalog catalog. Without it, the session uses the workspace's default catalog |
| `schema` | Optional. Sets schema scope (below) |

The host and HTTP path are on the warehouse's Connection details tab. Keep the token out of the
command line: build the URL in `atlas.hcl` from environment variables, and run commands with `--env`:

```hcl
locals {
  dbx = "databricks://${getenv("DATABRICKS_TOKEN")}@${getenv("DATABRICKS_HOST")}:443${getenv("DATABRICKS_WAREHOUSE")}"
}

env "prod" {
  url = "${local.dbx}?catalog=prod"
  dev = "${local.dbx}?catalog=atlas_dev"
  migration {
    dir     = "file://migrations"
    tx_mode = "none"
  }
  schema {
    src = "file://schema.dbx.hcl"
    mode {
      permissions = true
    }
  }
}
```

`tx_mode = "none"` is required on Databricks (Rule 4 in `SKILL.md`), and `permissions = true` plans
the `permission` blocks (`references/security.md`).

- The token goes in the user part of the URL, and the warehouse path follows the port directly:
  `@<host>:443/sql/1.0/warehouses/<id>`.
- Store the token as a CI secret in a scope that only the default branch can read, such as a protected
  environment, and pass it with `getenv`. Never write it into `atlas.hcl` or a command line. Jobs that
  run on pull requests get a token that can use only the dev catalog
  (`references/testing.md`, CI).
- A token is tied to a principal. Atlas sees and changes only what that principal can read and alter,
  and objects it cannot see are missing from inspection. Use a principal that can read every object
  Atlas manages.
- Atlas reads every object through `information_schema` and the `system.information_schema` routine
  views, which Databricks provides for Unity Catalog catalogs. Point the URL at a Unity Catalog
  catalog.

## Scope

The `schema` parameter decides what Atlas covers (https://atlasgo.io/concepts/url#scope):

| URL | Scope | Atlas covers | DDL it writes |
|-----|-------|--------------|---------------|
| `databricks://...?catalog=main&schema=sales` | Schema | That schema only | Unqualified (`` `orders` ``) |
| `databricks://...?catalog=main` | Catalog | Every schema in the catalog | Qualified by schema (`` `sales`.`orders` ``) |

- The dev URL has the same scope as the target. Mixing them leads to wrong plans.
- No statement Atlas writes names a catalog, and inspection keeps only the schema of a qualified name.
  The same migration directory therefore applies to `dev`, `staging`, and `prod` catalogs; the URL
  picks the catalog.
- At catalog scope the desired state covers every schema in the catalog. A schema it does not declare
  is planned for `DROP SCHEMA ... CASCADE`, which drops everything in it. Declare `schema "default" {}`
  and every other schema the catalog keeps, list the managed ones with `schemas = [...]` on the env, or
  use schema scope. `information_schema` is never inspected.
- `exclude` and `include` patterns follow the scope. At schema scope, `"tmp_*"` matches tables. At
  catalog scope a pattern starts with the schema: `"default.tmp_*"`.
- An HCL schema with several `schema` blocks needs catalog scope on both URLs.

## The Dev Catalog

Create a catalog dedicated to Atlas, on the same workspace and warehouse as the target:

```sql
CREATE CATALOG IF NOT EXISTS atlas_dev;
```

A new catalog comes with a `default` schema. Atlas uses it as follows:

- Catalog scope, `dev = "${local.dbx}?catalog=atlas_dev"`: every schema in the catalog must be empty,
  and the `default` schema must exist. Atlas creates the schemas the desired state declares, and drops
  them again when it is done.
- Schema scope, `dev = "${local.dbx}?catalog=atlas_dev&schema=default"`: the named schema must hold no
  table, view, function, or procedure. Any empty schema works, even one in another catalog.
- The account in the dev URL must be able to create and drop schemas, tables, views, materialized
  views, and functions in that catalog.
- Atlas cleans up after itself, so several environments can share the dev catalog as long as they
  never run at the same time. Atlas takes no lock on Databricks, so nothing stops two runs from
  colliding there (`references/migrations.md`, Locks).
- Never point `dev` at a catalog that holds data. Atlas fails with `connected database is not clean`,
  or, if the catalog is empty, uses it as a sandbox and drops what it created.
- Each plan creates the desired objects on the dev catalog through the warehouse, so a plan takes
  seconds, not milliseconds. A materialized view in the desired state is created there on every plan.
  To plan without the warehouse, use the verification engine (The Verification Engine, below).

### What normalization keeps

Atlas loads the desired state on the dev catalog and inspects it back, so the plan compares objects as
Databricks stores them. Databricks adds things of its own there, and Atlas removes them again:

- Table properties the desired state does not list, such as the `delta.*` defaults.
- A `location`: the dev catalog shares the metastore with the target, and Unity Catalog requires the
  path of an external table to be unique across the metastore. An external Delta table is created at a
  managed path, from the desired state or a migration file alike, `ALTER TABLE ... SET LOCATION` is
  skipped, and inspection puts the declared location back. A table the dev catalog cannot create at a
  managed path, such as a `USING PARQUET` table or one without a column list, runs as written.
- The column list Databricks reports for a view that declares none, the schema's collation when the
  definition names none, and the determinism and SQL data access it derives for a routine that
  declares neither.

A SQL schema source (`file://schema.sql`) works the same way: it keeps only the table properties it
declares, in the `TBLPROPERTIES` of `CREATE TABLE` or in `ALTER TABLE ... SET TBLPROPERTIES`.

### The `dev` block and `baseline`

Databricks has no `docker` block. A `dev "databricks"` block takes the dev catalog's URL and a
`baseline`, SQL that Atlas runs on the dev catalog before every computation and undoes on exit
(https://atlasgo.io/concepts/dev-database#baseline-schema):

```hcl
dev "databricks" "dev" {
  url      = var.dev_url
  baseline = file("baseline.sql")
}

env "prod" {
  url = var.url
  dev = dev.databricks.dev.url
}
```

- Use the baseline for objects the schema reads but does not manage, such as the tables of another
  schema that a view selects from, or fixture rows for tests. Outside the baseline, the dev catalog
  must stay empty.
- With a baseline, the values Databricks assigns on its own (`delta.*` defaults, the `__unitystorage`
  path, the catalog's default collation) stay out of the plan.
- An object in another catalog that the SQL names must already exist there.

## The Verification Engine

The Atlas Verification Engine takes the place of the dev catalog in memory, inside the Atlas process,
with no workspace, warehouse, or token
(https://atlasgo.io/guides/databricks/in-memory-verification-engine). It needs the extended binary and
`atlas login`, like the Databricks driver. Plans and lint run in it, and produce the same plan as a live
dev catalog:

```shell
# When working on a single schema.
--dev-url "databricks+memory://?catalog=dev&schema=default"

# When working on multiple schemas.
--dev-url "databricks+memory://?catalog=dev"
```

```hcl
env "local" {
  src = "file://schema.hcl"
  dev = "databricks+memory://?catalog=dev"
  migration {
    dir = "file://migrations"
  }
}
```

- `catalog` names the catalog, `main` when left out, and `schema` optionally names the schema, as in a
  `databricks://` URL. The dev URL takes the target's scope. The URL names no host.
- Each command starts it empty, and nothing is left to clean up. To keep state between commands, add
  `dir=<path>` to a `databricks+memory` target URL, such as
  `--url "databricks+memory://?catalog=app&dir=.atlas/memory"`, and add the directory to `.gitignore`.
- `schema apply`, even with `--dry-run`, and `schema plan` still connect to the catalog in `--url`,
  unless it is a `databricks+memory` URL too.
- A statement it does not support fails with `atlas in-memory: unsupported statement: <statement>`, and
  changes nothing. `CREATE VOLUME`, `CREATE CONNECTION`, `CREATE EXTERNAL LOCATION`, and tables of other
  catalogs fail this way. A table or schema with a `LOCATION` is accepted, and its path is not checked.
- It does not replicate Databricks, so a migration that passes in memory can still fail on Databricks.
  Verify every migration on Databricks before production: set a live dev catalog as the dev URL of the
  default branch's job that pushes the migration directory, make the deploy jobs wait for it, and apply
  to a staging catalog before production. Pull request jobs keep the verification engine and need no
  Databricks token (https://atlasgo.io/guides/databricks/in-memory-verification-engine#best-practices).

### In front of a live dev catalog

Add `memory=true` to the `databricks://` URL of a live dev catalog. Statements on the objects of the
managed schemas stay in memory. Statements that read tables of other catalogs, including foreign
catalogs, and grants and revokes run on Databricks. The live dev catalog keeps the requirements of the
dev catalog above. On a target URL, `memory=true` has no effect.

`CREATE VOLUME`, `CREATE CONNECTION`, and `CREATE EXTERNAL LOCATION` run on Databricks only with
`fallback_unsupported_statements=true`: `fallback_match=<pattern>` does not select them. Once such a
statement has run, the rest of the command runs on the live dev catalog. Both fallback parameters
require `memory=true`. A table or schema with a `LOCATION` stays in memory even with a fallback, so test
its path on staging.

In `atlas.hcl`, a `memory` block in a `dev` block adds `memory=true` and the fallback parameters to its
URL, which must be a live `databricks://` URL:

```hcl
dev "databricks" "dev" {
  url = getenv("DATABRICKS_DEV_URL")
  memory {
    fallback {
      unsupported_statements = true
    }
  }
}

env "dev" {
  src = "file://schema.hcl"
  dev = dev.databricks.dev.url
  migration {
    dir = "file://migrations"
  }
}
```

A `baseline` in the same `dev` block runs in the verification engine at the start of each command.

## Errors

| Error | Cause | Fix |
|-------|-------|-----|
| `The databricks driver is available only as custom build.` | The standard binary | Install the extended binary with `ATLAS_FLAVOR="databricks"` |
| `login is required to use the 'databricks' driver` | No login | `atlas login`, or `atlas login --token` in CI |
| `connected database is not clean: found table "..." in schema "..."` | The dev catalog holds a table, often one left by an interrupted run, or `dev` points at a real catalog | Drop the leftover objects, or recreate the dedicated dev catalog |
| `connected database is not clean: found view "..." in schema "..."`, or `found function`, `found procedure` | The same, for a view or a routine | The same |
| `connected database is not clean: found table "..." in connected schema` | A schema-scoped dev URL names a schema that is not empty | Point `schema` at an empty schema |
| `connected database is not clean: default schema "default" not found` | The catalog-scoped dev catalog has no `default` schema | `CREATE SCHEMA atlas_dev.default;` |
| `connected database is not clean: found schema "..."` | `migrate apply` on a target that has schemas but no revisions table | Baseline the target (`references/migrations.md`, Existing Databases) |
| `databricks: schema "..." was not found` | A schema-scoped URL names a schema that does not exist | Create the schema, or fix the parameter |
| `atlas in-memory: unsupported statement: <statement>` | The verification engine does not support the statement | Run in front of a live dev catalog with a fallback, or use a live dev catalog |
| `unsupported statement, which the fallback of the dev database does not run on the live database` | With `memory=true`, no fallback parameter selects the statement | Add `fallback_unsupported_statements=true` |
| `the fallback parameters require memory=true` | A fallback parameter on a `databricks+memory` URL, or on a URL without `memory=true` | Add `memory=true` to the URL of a live dev catalog |
| `fallback_match: pattern "<pattern>" selects type "<type>", which the in-memory dev database does not tell apart` | A pattern selects a type other than `schema` | Select the objects by name, such as `app.orders_*` |
| `unexpected host "<host>", expect databricks+memory://?catalog=<name>` | A `databricks+memory` URL names a host | Remove the host |
| `memory block: url names an in-memory dev-database already, which runs in front of no live database` | The `url` of a `dev` block with a `memory` block is a `databricks+memory` URL | Remove the `memory` block, or set `url` to a live dev catalog |
| `sql/sqlclient: unknown driver "databricks+memory"` | The standard binary | Install the extended binary, or set `flavor: databricks` on `ariga/setup-atlas` |
