# ClickHouse Security and Secrets as Code

Users, roles, grants, row policies, settings profiles, passwords, and the secret settings that engines,
dictionaries, and named collections carry. The guides:
https://atlasgo.io/guides/clickhouse/security-declarative and
https://atlasgo.io/guides/clickhouse/security-versioned. Everything here needs `atlas login`, as the
ClickHouse driver does. If `atlas whoami` shows no login, ask the user to run `atlas login`; a user
without an account can start a free trial with it.

## Turn It On

Users, roles, and grants are left out of inspection and planning by default. Row policies, settings
profiles, and named collections have flags of their own in the `mode "clickhouse"` block:

```hcl
env "local" {
  url = getenv("DATABASE_URL")          // Server scope: no database in the path
  dev = "docker://clickhouse/24.10"
  schema {
    src = "file://schema.ch.hcl"
    mode "clickhouse" {
      roles             = true   // Users and roles
      permissions       = true   // GRANT and REVOKE
      policies          = true   // Row policies
      settings_profiles = true   // Settings profiles
      named_collections = true   // Named collections
    }
  }
}
```

- These are server-level objects: the URL and the dev URL use server scope (`references/dev-database.md`).
- Grants are read only on the databases Atlas inspects. A grant on an object outside them is not loaded.
- To manage grants alone, without the databases, tables, or roles they name, set `schemas = false` and
  `permissions = true`, and address each target with `ref()`. Atlas never creates or drops such a
  target; it diffs only its grants:

  ```hcl
  permission {
    to         = "analyst"
    for        = ref("table.analytics.events")
    privileges = [SELECT]
  }
  ```

## Which Users and Roles Atlas Manages

With `roles = true`, the desired state is authoritative over every user and role inspection returns. An
account the schema does not declare is planned for a drop. Inspection skips:

- The user Atlas connects as, and the roles granted to it.
- Users and roles in the read-only `users_xml` and `ldap` storages, defined in the server
  configuration.
- On self-hosted servers, users whose name starts with `root` or `default`. On ClickHouse Cloud, users
  whose name contains `default`, `internal`, `sql-console`, `clickhouse`, or `prometheus`, and roles
  whose name contains `sql_console`, `default_role`, or `clickpipes`.

A user that inspection skips is never managed: do not declare it, or every plan tries to create it.
Declare every other account, and review the first plan for drops. To keep drops out of every plan, set
`drop_user = true` and `drop_role = true` in the env's `diff { skip { ... } }` policy
(https://atlasgo.io/versioned/diff).

## Users and Roles

```hcl
variable "api_password" {
  type = string
}

role "app_readonly" {}

role "app_writer" {
  member_of = [role.app_readonly]
}

user "api" {
  password  = var.api_password
  auth_type = "sha256_password"
  member_of = [role.app_writer]
  settings_profile {
    setting "max_memory_usage" {
      value = 10000000000
    }
  }
}
```

- `member_of` grants roles. A `membership` block, with `role = role.app_writer` and `admin = true`,
  grants one `WITH ADMIN OPTION` (https://atlasgo.io/hcl/clickhouse#user).
- `storage` picks the access storage: `local_directory`, `replicated`, `memory`, `users_xml`, or `ldap`.
  The last two are read-only and fail with `storage "users_xml" is read-only and cannot be managed`.
  Without `storage`, the entity lives in the server's default storage, and declaring that default
  explicitly plans no change.
- Changing `storage` moves the entity with `MOVE USER` or `MOVE ROLE`. Moving into `memory` fails with
  `moving user "<name>" to storage "memory" loses it on the next restart of the server`. In cluster mode,
  a move into or out of `replicated` fails with
  `moving user "<name>" from storage "local_directory" to "replicated" should be handled manually`.
- A user or role in the `replicated` storage is created without `ON CLUSTER`, since the storage is
  shared by every node.
- An inline `settings_profile` block sets the user's or role's own settings; a `setting` takes `value`,
  `min`, `max`, and `writability` (`WRITABLE`, `CONST`, or `CHANGEABLE_IN_READONLY`), and the block takes
  `inherit` to name profiles.
- Role and user blocks take no `comment`.

## Passwords

A password is write-only: the server never reads it back.

- `schema apply` writes a password only with `sensitive = ALLOW` in the env's `schema.mode`. Without
  the mode, a new user is created without its declared password, as `CREATE USER <name>`, or
  `NOT IDENTIFIED` when it sets `auth_type`, and anyone can log in as it with no password. A password
  change is invisible to the plan. Turn on the mode for every env that creates users, or set their
  passwords in a hand-written migration (below).
- With the mode, the plan masks the password, as in
  `ALTER USER (sensitive) IDENTIFIED WITH sha256_password BY (sensitive)`. The server cannot return
  it, so every later plan sets it again: a plan for an env with users is never empty.
- A migration file never holds a password, whatever the mode. `migrate diff` creates the user without
  one, or `NOT IDENTIFIED` when the user sets `auth_type`, and a password change is never planned, with
  or without `sensitive = ALLOW`. Give the generated `CREATE USER` its password in the same file, as
  `IDENTIFIED BY '{{ .reader_password }}'` read from a template directory and marked
  `-- atlas:sensitive`, so the user never exists without one and the value is never logged. Rotate a
  password later with a hand-written `ALTER USER` file built the same way
  (https://atlasgo.io/guides/clickhouse/secrets#versioned-workflow).
- With `sensitive = ALLOW`, the plan analysis of `schema apply` reports
  `changing password for user "<name>" should be handled manually` whenever it sets a password. It does
  not stop the apply.
- Removing a password fails with `removing the password of user "<name>" should be handled manually`.

## Permissions

The `permission` block grants on a database (`schema`), a table, a view, a materialized view, a
dictionary, a function, a named collection, or a single column. `to` takes a role or user reference or a
name. `privileges` takes ClickHouse privileges, such as `SELECT`, `INSERT`, `ALTER`, `CREATE`, `DROP`,
`dictGet`, or `ALL` (https://atlasgo.io/hcl/clickhouse#permission):

```hcl
permission {
  for_each   = [table.orders, table.products, table.users]
  for        = each.value
  to         = role.app_readonly
  privileges = [SELECT]
}

permission {
  to         = role.app_writer
  for        = schema.demo
  privileges = [INSERT, SELECT]
  grantable  = true
}
```

In cluster mode, `GRANT` and `REVOKE` carry `ON CLUSTER`, like every other statement.

## Row Policies

Row policies need `policies = true` and server scope:

```hcl
policy "tenant_filter" {
  on     = table.users
  using  = "tenant_id = 1"
  to     = [role.analyst, user.api]
}

policy "db_wide" {
  on     = "app.*"
  using  = "1"
  to_all = true
}
```

- `on` takes a table reference, or a `"database.table"` string that can hold `*`.
- Set one of `to`, `to_all`, or `to_all_except`. `restrictive = true` makes it `AS RESTRICTIVE`.
- Atlas writes every policy `FOR SELECT`, and changes one in place with `ALTER ROW POLICY`.

## Settings Profiles

Settings profiles need `settings_profiles = true`:

```hcl
settings_profile "analyst_limits" {
  setting "max_memory_usage" {
    value       = 10000000000
    writability = CONST
  }
  inherit = ["default"]
  to      = [role.analyst]
}
```

The profile is created before the users and roles that inherit it, and changed in place. Do not name a
profile `default` or `readonly`: the official image defines both in `users.xml`, and creating one fails
with ``Cannot insert settings profile `readonly` to users_xml because this storage is readonly``.

## Secrets

Atlas treats as sensitive information the values ClickHouse returns as `[HIDDEN]`, or leaves out, when it
returns a definition. ClickHouse leaves a user password out and returns only its type
(`IDENTIFIED WITH sha256_password`). Besides user passwords (Passwords, above), these are:

- The credential arguments of table and database engines: `MySQL`, `PostgreSQL`, `MongoDB`, `Redis`,
  `Remote`, `URL`, `S3` and the other object storage and data lake engines, `AzureBlobStorage`,
  `ODBC`, and `JDBC`.
- Table functions and functions in view queries, such as `remote()`, `mysql()`, `s3()`, and
  `encrypt()`.
- Dictionary sources: `PASSWORD`, `HEADERS`, `CONNECTION_STRING`, and a URL that holds a login.
- Secret settings, such as `kafka_sasl_password`, `rabbitmq_password`, `nats_password`,
  `aws_secret_access_key`, `catalog_credential`, `auth_header`, and a `nats_url` or `rabbitmq_address`
  that holds a login.
- Named collection values (https://atlasgo.io/guides/clickhouse/named-collections).

This behavior requires Atlas v1.3.9 or later: earlier versions write the credential itself into
generated migration files. Pass every secret through an input variable, never a literal
(https://atlasgo.io/guides/clickhouse/secrets). A secret that lands inside a SQL string literal, such as
an engine argument, needs its backslashes and single quotes escaped:
`'${replace(replace(var.mysql_password, "\\", "\\\\"), "'", "''")}'`. The `password` of a `user` block
takes the value as it is. Secret table settings depend on the server version:
ClickHouse 24.10 rejects `kafka_sasl_password` with
`Unknown setting 'kafka_sasl_password': for storage Kafka`, and 26.9 accepts it.

Whatever the mode, Atlas prints secrets masked:

- A planned statement shows each secret as `(sensitive)`, such as `kafka_sasl_password = (sensitive)`,
  `ENGINE = MySQL((sensitive), (sensitive), (sensitive), (sensitive), (sensitive))`, or
  `ALTER USER (sensitive) IDENTIFIED BY (sensitive)`.
- `schema inspect` prints `[HIDDEN]` in SQL. In HCL, it prints `[HIDDEN]` inside engines, view queries,
  and dictionary sources, and `"<sensitive>"` for settings.

`schema apply` without `sensitive = ALLOW` (the default):

- Engine arguments, settings, view queries, and dictionary sources are written with their real values
  when the object is created.
- Secrets are masked on both sides before comparing, so a change to a secret alone is not planned.
- Kafka, RabbitMQ, NATS, S3Queue, and FileLog tables are recreated for any change, a comment included.
- User passwords are never written (Passwords, above), and named collections get their keys with empty
  values.

`schema apply` with `sensitive = ALLOW`:

```hcl
env "local" {
  schema {
    src = "file://schema.ch.hcl"
    mode {
      sensitive = ALLOW
    }
  }
}
```

- It writes passwords and named collection values, and compares every secret as the server returns
  it. A value the server returns as `[HIDDEN]` never matches the desired one, so the dictionary, table,
  view, or named collection that holds it is planned as changed on every run, and a table whose engine
  cannot be altered is recreated. Keep the mode in a separate env, and run that env only to create users
  or to rotate a secret.
- For named collections, enable `show_named_collections_secrets` for the user Atlas connects as, so
  Atlas reads the real values. A named collection key whose desired value the server masked cannot be
  created: `named collection "<name>": value of item "<key>" cannot be read from the source`.

Migration files (`migrate diff`), whatever the mode:

- A secret is written as `'[HIDDEN]'`, and its statement is marked `-- atlas:sensitive`. Before the file
  is applied, replace each `'[HIDDEN]'` with a template directory variable, such as
  `'{{ .mysql_password }}'`, run `atlas migrate hash`, and load the directory with
  `data "template_dir"`. ClickHouse accepts `'[HIDDEN]'` as a literal, so a file applied as written
  creates an object whose credential is the text `[HIDDEN]`. Check that no `'[HIDDEN]'` is left before
  applying, or move the credential into a named collection, whose values migration files leave empty.
- The `template_dir` variables land inside SQL string literals: escape backslashes and single quotes
  in each value, as in
  `mysql_password = replace(replace(getenv("MYSQL_PASSWORD"), "\\", "\\\\"), "'", "''")`. Unescaped,
  a single quote breaks the statement and a backslash changes the credential ClickHouse stores.
- `data "template_dir"` fails while the directory holds no `.sql` file. Generate migrations from an env
  whose `migration.dir` is a plain `file://` URL, and apply them from another env that loads the
  directory with `template_dir`.
- After editing a generated file, run `atlas migrate hash` before `atlas migrate new`, which refuses a
  directory whose checksum does not match.
- Passwords are left out: set them in the same file (Passwords, above).
- `migrate apply` prints statements marked `-- atlas:sensitive` masked.

Deployments that write secrets (https://atlasgo.io/guides/clickhouse/secrets#deploying-secrets-securely):

- Never run an apply that writes secrets yourself. Give the user the command to run by hand, as an
  operator with elevated privileges on the database: Atlas masks the secrets it recognizes, but cannot
  guarantee that every secret is masked in every case. It follows ClickHouse's masking rules, and an
  engine, function, or setting that a new ClickHouse version adds is masked only from a later Atlas
  release. When the user automates these deployments, tell them to test their exact case first, and to
  check its output and logs for secrets.
- Prefer `schema apply` for changes that carry secrets. It writes them in place, from the schema's
  variables, and leaves no migration file behind. Use migration files only when the project needs
  versioned migrations, and keep them free of real values.

- The dev database must show secrets to Atlas, or a SQL schema or a migration directory replayed on it
  reads back `[HIDDEN]` in place of each secret. Pass the server setting through the `docker` block,
  and the session setting on the dev URL; the `default` user of the container holds the
  `displaySecretsInShowAndSelect` privilege. Named collections need `show_named_collections_secrets`.
  User passwords are not covered: ClickHouse returns only their hash, and Atlas restores each password
  from the HCL schema after it reads the dev database back.
  The settings work the same from ClickHouse 23.10 on. Never turn them on for the target: Atlas does
  not need them there, and the user it connects as would read every secret on the server
  (https://atlasgo.io/guides/clickhouse/secrets#configuring-the-dev-database):

  ```hcl
  docker "clickhouse" "dev" {
    image   = "clickhouse/clickhouse-server:24.10"
    command = ["--", "--display_secrets_in_show_and_select=1"]
  }

  env "local" {
    url = getenv("DATABASE_URL")
    dev = "${docker.clickhouse.dev.url}?format_display_secrets_in_show_and_select=1"
  }
  ```
- Atlas applies the desired state, secrets included, to the dev database, and the dev database shows
  them to anyone who connects. Secure it like the target: use the official
  `clickhouse/clickhouse-server` image, as the `docker` block above does, run it on the machine that
  runs Atlas, and never share it.
- Run the deployment from a trusted job, such as one only the default branch starts. Never give the
  secrets to a job that runs pull request code.
- In an env that deploys from the Atlas Registry, set `skip_report = true` in its `migration` block,
  so these deployments are not reported to Atlas Cloud.

Terraform (https://atlasgo.io/integrations/terraform/declarative):

- A schema that holds secrets works only when the `atlas_schema` resource takes the HCL directly. The
  `data "atlas_schema"` source normalizes the schema through Atlas and returns HCL with each secret
  masked as `[HIDDEN]`, and the resource then writes that text to the target as the credential, with no
  error. Pass the schema to the resource's `hcl` as written, and its secrets through `variables`:

  ```hcl
  resource "atlas_schema" "app" {
    # $${var.pw} is read by Atlas from the variables below, not by Terraform.
    hcl = <<-HCL
      variable "pw" {
        type = string
      }

      schema "app" {}

      view "v" {
        schema = schema.app
        column "dummy" {
          null = false
          type = UInt8
        }
        as = "SELECT dummy FROM remoteSecure('host:9440', 'system', 'one', 'ro', '$${var.pw}')"
      }
    HCL
    url       = "clickhouse://user:pass@target-host:9000/app"
    # The value lands in a SQL string literal: escape backslashes and single quotes.
    variables = jsonencode({ pw = replace(replace(var.pw, "\\", "\\\\"), "'", "''") })
    config = <<-HCL
      env "tf" {
        migration {
          skip_report = true
        }
        schema {
          mode {
            sensitive = ${var.rotate_secrets ? "ALLOW" : "DENY"}
          }
        }
      }
    HCL
  }
  ```

- The provider's `dev_url` needs the dev database settings above:
  `?format_display_secrets_in_show_and_select=1`, on a server started with
  `display_secrets_in_show_and_select`.
- Turn on `sensitive = ALLOW` only for the apply that changes a secret, as above: the target reads the
  secret back as `[HIDDEN]`, so `ALLOW` rewrites the object on every apply.
- A schema written in SQL, or read from `atlas://`, reaches the resource only through the data source,
  so it cannot carry secrets this way.
- Terraform keeps `variables` in its state as plain text: store the state in an encrypted backend.
