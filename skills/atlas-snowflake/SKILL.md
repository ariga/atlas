---
name: atlas-snowflake
description: "Snowflake specifics for Atlas: the extended build and login, URL scope (database vs schema), the dev database on the same account, the in-memory verification engine (snowflake+memory), identifier case, account and database roles, users and grants, table kinds (transient, dynamic, hybrid, external, Iceberg, interactive), stages, pipes, tasks, alerts, tags and policies (tag-based masking included), secrets, standard and interactive warehouses and other account-level objects, changes Snowflake makes only by recreating and the allow_recreate policy, no transactional DDL and no apply lock, TX101 and DS lint findings, schema and migration tests, and custom lint rules. Use with the atlas skill whenever Atlas manages a Snowflake database."
---

# Atlas for Snowflake

What is specific to Snowflake when Atlas manages the schema. The `atlas` skill covers the workflows
and commands; this skill covers the rules, edge cases, and answers that differ on Snowflake. Snowflake
is a managed service: there is no Docker dev database, and roles, users, warehouses, and integrations
live on the account, outside any database.

## Files

This skill is `SKILL.md` plus seven reference files under `references/`, each served at
`https://atlasgo.io/skills/atlas-snowflake/references/<name>`. Read a reference when the task needs it:

| File | Read it for |
|------|-------------|
| `references/dev-database.md` | Installing the extended build, URLs and their scope, the dev database on the same account, the in-memory verification engine and its fallback, account-level objects during planning, authentication, connection errors |
| `references/security.md` | Account roles, database roles, users, `permission` blocks, `ref()` grants in composite schemas, excluding other teams' grants, what Atlas does not manage |
| `references/objects.md` | Which objects need a `mode` switch, table kinds, changes Snowflake makes only by recreating, column changes and renames, views, functions, tasks, pipes, stages, policies, tags, secrets, objects Atlas does not model |
| `references/hcl.md` | Writing the schema in HCL: identifier case, the `NOT NULL` default, types, defaults and identity, constraints, clustering and retention, each object block, tags and policy attachments, seed data, input variables |
| `references/migrations.md` | Lint codes on Snowflake, partial failures and recovery, no apply lock, the drift check before deploys, the revisions table, recreations and dropped grants, `migrate down`, CI timing |
| `references/testing.md` | Testing every change: schema tests for functions, procedures, views, and dynamic tables, migration tests with seeded rows, CI |
| `references/custom-rules.md` | Writing a custom lint rule in the HCL rule language: what Snowflake objects expose, `statement` rules for what they do not, examples |

## Requires

The `atlas` skill, installed next to this one (`../atlas/SKILL.md`). If it is missing, download
https://atlasgo.io/skills/atlas/SKILL.md to `../atlas/SKILL.md` and each reference file listed in its
Files section to `../atlas/references/<name>`.

## Rules

1. Check the login first with `atlas whoami`. If it shows no login, ask the user to run `atlas login`:
   logged out, every command that opens a `snowflake://` URL fails with
   `login is required to use the 'snowflake' driver`. A user without an account can start a free trial
   with `atlas login`. The driver ships only in the extended build; the default binary fails with
   `sql/sqlclient: unknown driver "snowflake"` (`references/dev-database.md`).
2. Pick the URL scope from what the schema holds:
   - Schema scope, `snowflake://user:pass@account/DB/SCHEMA?warehouse=WH`: Atlas manages that schema
     and writes unqualified statements (`"users"`). Database scope,
     `snowflake://user:pass@account/DB?warehouse=WH`: Atlas covers every schema in the database and
     qualifies each statement (`"PUBLIC"."users"`).
   - Roles, database roles, users, grants, warehouses, resource monitors, external volumes, and
     external access integrations are read only at database scope. A schema-scoped URL leaves them out
     of inspection and plans without an error.
   - At database scope, a schema the desired state does not declare is planned for a drop, `PUBLIC`
     included: declare `schema "PUBLIC" {}`, or list the managed ones with `schemas`.
   - The dev URL takes the target's scope.
3. For local work, coding agents, pull requests, and tests, plan in the Atlas Verification Engine: a
   `snowflake+memory:///DEV/PUBLIC` or `snowflake+memory:///DEV` dev URL, with the target's scope, runs
   in memory with no database or credentials. A statement it does not support fails with
   `atlas in-memory: unsupported statement`. It does not replicate Snowflake, so verify each migration
   on a live dev database or a staging database before production (`references/dev-database.md`, The
   Verification Engine).
   A live dev database is a separate, empty database you create on the same account, dedicated to
   Atlas. At database scope it may hold only an empty `PUBLIC` schema. Never point `dev` at a real
   environment's database. Account-level objects have no per-database copy, so planning them runs
   against the shared account (`references/dev-database.md`).
4. Mind identifier case. HCL labels are exact, quoted names: `table "users"` creates `"users"`, not
   `USERS`. Unquoted names in SQL files, in `as` bodies, and in the URL's schema fold to uppercase.
   `include` and `exclude` patterns are case-sensitive. Pick one convention, usually uppercase, and keep
   it in HCL, SQL, and patterns.
5. With `roles = true` or an account-level mode on (`warehouses`, `resource_monitors`,
   `external_volumes`, `external_access_integrations`), Atlas plans to drop every such object on the
   account that the desired state does not declare. Scope each env with `include` patterns, such as
   `"an_*[type=role]"` and `"ETL_WH[type=warehouse]"`. Atlas skips Snowflake's system roles and the
   role it connects as.
6. Snowflake commits every DDL statement on its own, so a file that fails halfway stays half applied,
   and `--tx-mode` cannot prevent it. Atlas also takes no lock on Snowflake: two `migrate apply` runs
   against one database are not serialized, so serialize deployments in CI. Keep files small and test
   them first (`references/migrations.md`).
7. Changes Snowflake cannot make in place need care (`references/objects.md`):
   - Column type changes across types, shrinking a `VARCHAR`, changing a `NUMBER` scale or a
     timestamp kind, setting or changing a default (except replacing one sequence default with another),
     and generated expressions need the column dropped and re-added, which loses its data. In a
     terminal, Atlas asks first. When the `CI` variable is set or stdout is not a TTY, the diff fails.
     The `modify_column { allow_recreate = true }` diff policy plans the drop and add without asking:
     for data you keep, write the migration by hand.
   - Atlas plans a drop and a create for changes to a dynamic table's query or columns (most are
     `CREATE OR ALTER` when it sets `refresh_using` or `frozen_where`), an interactive table's
     `cluster_by`, columns, or dynamic query, adding or removing its `target_lag`, an external table,
     non-alterable Iceberg settings, function and procedure bodies, pipe definitions, a sequence's
     `start` (or `order` turned on), and stage credentials. A renamed table, or a renamed column in
     CI, is a drop and an add. Review every `DROP` before applying.
8. Set `warehouse` on every `dynamic_table`, and on every `interactive_table` with `target_lag`.
   Without it, Atlas writes the warehouse of the connection that plans the change, which for
   `migrate diff` is the dev URL's.
9. Manage roles and grants in a declarative env of their own, never in a migration directory:
   replaying the directory on the dev database runs `CREATE ROLE` on the shared account and fails with
   `Object '...' already exists`. Atlas never creates or drops users; a `user` block manages role
   grants only (`references/security.md`).
10. Secrets are written only by `atlas schema apply`, with the value from an input variable.
    `migrate diff` refuses them with
    `the SECRET_STRING of secret "..." is written only by an in-place apply` (`references/objects.md`).
11. Test every change before reporting it done, as a habit. Run `atlas schema validate`, add a
    `test "schema"` case for each function, procedure, view, or dynamic table you add or change, and a
    `test "migrate"` case with seeded rows for each migration that moves or converts data. Run them
    with `atlas schema test` and `atlas migrate test` (`references/testing.md`).
12. When no built-in analyzer covers a check, write a custom lint rule in the HCL rule language, and do
    the same for a convention the user states. Snowflake-only attributes, such as `transient` or tags,
    are not exposed to rules; check those with `statement` rules on the generated SQL
    (`references/custom-rules.md`).

## Quick Answers

| Question | Answer |
|----------|--------|
| `login is required to use the 'snowflake' driver` | Run `atlas login` (Rule 1) |
| `sql/sqlclient: unknown driver "snowflake"`, or `The snowflake driver is available only as custom build.` | Install the extended build: `curl -sSf https://atlasgo.sh \| ATLAS_FLAVOR="snowflake" sh`, or `flavor: snowflake` on `ariga/setup-atlas` in GitHub Actions (`references/dev-database.md`, Install and Log In) |
| Which dev URL to use | For local work, agents, pull requests, and tests, the verification engine with the target's scope: `snowflake+memory:///DEV/PUBLIC` or `snowflake+memory:///DEV` (`references/dev-database.md`, The Verification Engine). To verify on Snowflake, a second, empty database on the account, with the target's scope: `.../DEV_DB/PUBLIC` or `.../DEV_DB` (`references/dev-database.md`, The Dev Database) |
| `atlas in-memory: unsupported statement: <statement>` | The verification engine does not support the statement: add `memory=true` and a fallback to a live dev URL, or use a live dev database (`references/dev-database.md`, The Verification Engine) |
| `unsupported statement, which the fallback of the dev database does not run on the live database` | With `memory=true`, statements Snowflake must check, such as functions, tasks, and dynamic tables, need a fallback: add `fallback_unsupported_statements=true`, or `fallback_match` for their objects (`references/dev-database.md`, In front of a live dev database) |
| `the fallback parameters require memory=true`, or `memory block: url names an in-memory dev-database already` | The fallback runs only in front of a live `snowflake://` dev URL, not on a `snowflake+memory` URL (`references/dev-database.md`, Errors) |
| `connected database is not clean: found schema "..."` | The database-scoped dev database holds a schema other than `PUBLIC`, often left by an interrupted run: drop it (`references/dev-database.md`) |
| `090106 (22000): Cannot perform CREATE TABLE. This session does not have a current schema.` | A migration file uses unqualified names with a database-scoped URL: qualify them (`PUBLIC.COMMENTS`), or use a schema-scoped URL (`references/dev-database.md`) |
| `snowflake: schema "..." was not found` | The schema in the URL does not exist, or its case differs: unquoted names fold to uppercase (`references/dev-database.md`) |
| Roles, grants, or warehouses missing from inspection or plans | The URL is schema-scoped, or the `mode` switch is off (`references/objects.md`, What Atlas Reads, and the Switches) |
| A tag's `masking_policies` are missing from `schema inspect` | Turn on both `policies` and `tags` in `mode "snowflake"`, and reference masking policies the env manages (`references/objects.md`, Tags and Policies) |
| `atlas schema apply` removes search optimization from a table, dynamic table, or Iceberg table, or a data metric function or storage lifecycle policy from a table or dynamic table | The desired state does not declare it, such as one set outside Atlas: run `atlas schema inspect` and declare it (`references/hcl.md`, Tables and Other Table Kinds) |
| `atlas schema apply` removes a secondary index from a hybrid table, or the data metric schedule or a data metric function from an external table | The desired state does not declare it, such as one set outside Atlas: run `atlas schema inspect` and declare it (`references/hcl.md`, Other Table Kinds) |
| `atlas schema apply` fails on an existing external table with `partition_type = USER_SPECIFIED` | The desired state leaves `partition_type = USER_SPECIFIED` out: declare it. Without a dev database, the failed apply dropped the table first: apply again, then add the partitions again with `ALTER EXTERNAL TABLE ... ADD PARTITION` (`references/hcl.md`, Other Table Kinds) |
| `atlas schema apply` reports no changes after an index build on a hybrid table failed | The failed index stays in Snowflake: fix it before applying again (`references/hcl.md`, Other Table Kinds) |
| A plan drops roles, warehouses, or integrations nobody declared | Scope the env with `include` patterns (`references/security.md`, Turn It On) |
| A plan drops `PUBLIC` or `atlas_schema_revisions` | Database scope covers every schema: declare `PUBLIC`, and list the managed schemas with `schemas` (`references/migrations.md`, Revisions Table) |
| `modify schema "..." is not allowed when migration plan is scoped to one schema` | A schema attribute (comment, retention, tags) changed under a schema-scoped plan: use database scope (`references/dev-database.md`) |
| `... requires recreation. Set 'allow_recreate' in the 'modify_column' block of the diff policy to plan it` | The change needs the column dropped and added, losing its data: set `allow_recreate = true` in `modify_column` of `diff "snowflake"`, or migrate the data by hand (`references/objects.md`, Column Changes) |
| A renamed column or table shows up as a drop and an add | Atlas asks about column renames in a terminal only, and never detects table renames: write `RENAME` by hand (`references/objects.md`, Column Changes) |
| `cannot change permanent table to transient after creation`, or `cannot change permanent schema to transient after creation` | Snowflake fixes the kind at creation: create a new object and move the data (`references/objects.md`, Table Kinds) |
| `adding identity to existing column "..." is not supported` | Snowflake cannot add an identity to an existing column: write the change by hand, such as a new table filled from the old one (`references/objects.md`, Column Changes) |
| `cannot alter TYPE of file format "..." after creation` | Create a new file format under another name and point the stages at it (`references/objects.md`) |
| `iceberg table requires NUMBER to specify precision, e.g. NUMBER(38, 0)` | Iceberg columns need an explicit precision: write `NUMBER(38, 0)`, not `NUMBER` (`references/hcl.md`, Column Types) |
| A dynamic or interactive table's migration names the dev warehouse | Set `warehouse` on the `dynamic_table`, or on the `interactive_table` with `target_lag` (`references/hcl.md`, Other Table Kinds) |
| `target_lag is required unless scheduler is DISABLE` | Set `target_lag` on the `dynamic_table`, or set `scheduler = DISABLE` (`references/hcl.md`, Other Table Kinds) |
| `dynamic table "...": iceberg = true requires external_volume`, or `... requires catalog` | Set both `external_volume` and `catalog` on a `dynamic_table` with `iceberg = true` (`references/hcl.md`, Other Table Kinds) |
| `002003 ... does not exist` when a migration creates a dynamic table | The `dynamic_table` lacks `depends_on` for a table its `as` or `refresh_using` reads: add it (`references/objects.md`, Views) |
| Changing an interactive table's `as` query plans nothing | Snowflake does not keep the query of a static interactive table (one without `target_lag`): Atlas detects a change only when it adds, drops, or renames a column (`references/objects.md`, Changes Snowflake Makes Only by Recreating) |
| `cannot change table type to interactive after creation`, or `... from interactive after creation` | Snowflake fixes the kind at creation: create a new table and move the data (`references/objects.md`, Table Kinds) |
| `attribute target_lag is required when warehouse is set` | A static interactive table takes no `warehouse`: remove it, or add `target_lag` (`references/hcl.md`, Other Table Kinds) |
| `attribute warehouse is required when initialization_warehouse is set` | A static interactive table (no `target_lag`) takes no `initialization_warehouse`: remove it. With `target_lag`, set `warehouse` (`references/hcl.md`, Other Table Kinds) |
| `interactive warehouse "...": auto_suspend must be at least 86400`, or `statement_timeout_in_seconds must be at most 5` | Snowflake's limits for an interactive warehouse: raise `auto_suspend` or leave it out, and lower the timeout (`references/hcl.md`, Account-Level Blocks) |
| `cannot change warehouse type to interactive after creation`, or `... from interactive after creation` | Declare a new warehouse under another name (`references/hcl.md`, Account-Level Blocks) |
| `Object '...' already exists` when replaying the migration directory | Account-level `CREATE` statements in migration files: move them to a declarative env (`references/security.md`, Keep Roles out of Migration Directories) |
| `permission.privileges does not support ALL, list the privileges to grant instead` | List each privilege (`references/security.md`) |
| `Specification of grant option is not supported in a managed access schema` | Drop `grantable` for objects in a `managed_access` schema (`references/security.md`, Permissions) |
| `query policies: ... syntax error ... unexpected 'JOIN'` | The account's edition lacks join or row access policies: turn `policies` off (`references/objects.md`) |
| `create resource monitor "...": ... already exists` on every plan | A same-account dev database collides with the live monitor: point the env's `dev` at a database on a separate Snowflake account (`references/dev-database.md`, Account-Level Objects During Planning) |
| `permission.for reference to undeclared ... must be qualified as ref(...)` | Write `ref("<kind>.<schema>.<name>")`, inside a `composite_schema` (`references/security.md`) |
| `the SECRET_STRING of secret "..." is written only by an in-place apply` | Manage secrets with `atlas schema apply`, not migration files (`references/objects.md`, Secrets) |
| `secret "..." requires its ..., which inspection cannot read back` | The `secret` block has no value: pass it from an input variable (`references/objects.md`, Secrets) |
| `recreating secret "..." to change ... would drop it and lose its ...`, or `... may drop a refresh token that cannot be read back` | Apply the change with `atlas schema apply`, and declare the OAuth refresh token (`references/objects.md`, Secrets) |
| Lint reports `TX101` | The file has several statements Snowflake cannot run in one transaction: split it, or start it with `-- atlas:txmode none` (`references/migrations.md`) |
| Two deployments ran at the same time | Atlas takes no lock on Snowflake: serialize them in CI (`references/migrations.md`, No Apply Lock) |
| Does the pre-apply drift check work on Snowflake? | Yes: add `check "migrate_apply" { drift { on_error = FAIL } }` to the deploy env, with the directory from the registry (`references/migrations.md`, Drift Check Before Deploys) |
| Grants on a view vanished after a deploy | A view change is `CREATE OR REPLACE VIEW`, which drops grants Atlas does not manage (`references/migrations.md`, Reviewing Plans) |
| Tasks created by Atlas never run | Atlas does not resume tasks: run `ALTER TASK ... RESUME` after deploying (`references/objects.md`, Not Modeled) |
| `no OIDC token was specified` | The URL has no `token=`: with workload identity federation, the Atlas step must not set the URL in its own `env`, which replaces the URL the token step wrote (`references/dev-database.md`) |
| `394729` `Either the subject or issuer claims were not recognized` | The user's `SUBJECT` does not match the token's: copy the subject from the error into `ALTER USER ... SET WORKLOAD_IDENTITY` (`references/dev-database.md`) |
| `390422` `Incoming request with IP/Token ... is not allowed to access Snowflake` | A network policy blocks the CI runner's address. The account admin decides: runners with fixed addresses added to the policy, or a network policy on the Atlas service users (https://atlasgo.io/guides/snowflake/ci-cd#troubleshooting) |
| `sql/sqlclient: the "snowflake" driver does not support role switching` | A test `script` command uses `as { role = ... }`: use an `as` block with `user` and `password` (`references/testing.md`) |

## Documentation

- Snowflake HCL reference: https://atlasgo.io/hcl/snowflake
- Snowflake guides: https://atlasgo.io/guides/snowflake/automatic-migrations,
  https://atlasgo.io/guides/snowflake/security-declarative
- Snowflake CI/CD, on GitHub Actions and other platforms: https://atlasgo.io/guides/snowflake/ci-cd
- Verification engine for Snowflake: https://atlasgo.io/guides/snowflake/in-memory-verification-engine
- Snowflake with dbt: https://atlasgo.io/guides/dbt/snowflake
- URLs and scope: https://atlasgo.io/concepts/url
- Dev database: https://atlasgo.io/concepts/dev-database
- Lint checks: https://atlasgo.io/lint/analyzers
- Guides for each database: https://atlasgo.io/databases
