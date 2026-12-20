# Writing Snowflake Schemas in HCL

The rules of the HCL schema language that matter on Snowflake, and the places where HCL behaves
differently from SQL. The language: https://atlasgo.io/atlas-schema/hcl. Every Snowflake block and
attribute: https://atlasgo.io/hcl/snowflake. Which objects need a `mode` switch before Atlas plans
them: `references/objects.md`.

Every block below needs `atlas login`. If `atlas whoami` shows no login, ask the user to run
`atlas login`; a user without an account can start a free trial with it.

## Files

- Name Snowflake schema files `*.sf.hcl` and test files `*.test.hcl`, so editors apply the right
  schema (https://atlasgo.io/atlas-schema/hcl#file-naming-for-editor-support).
- A database-scoped env covers every schema in the database, so a file with several `schema` blocks
  needs database scope (`references/dev-database.md`).

## Names

- Block labels are exact names, written quoted in the SQL Atlas generates. `table "users"` creates
  `"users"`, and `table "USERS"` creates `USERS`. Snowflake folds unquoted names to uppercase, so SQL
  written by hand, view and task bodies, and `as` expressions reach a lowercase object only through
  double quotes: `SELECT "id" FROM "users"`.
- Inspection writes names as Snowflake stores them. A SQL schema with `CREATE TABLE t1 (c NUMBER)` reads
  back as `table "T1"` with `column "C"`.
- `schema "public"` is a different schema from `schema "PUBLIC"`. Every new database has `PUBLIC`.
- Every table kind shares one namespace in a schema: a `table` and a `dynamic_table` with the same
  name in one schema fail with `conflict table name "..." in schema "..."`.
- Two objects with the same name in different schemas take the schema as a first label, and references
  include it:

  ```hcl
  table "PUBLIC" "users" {
    schema = schema.PUBLIC
    column "id" {
      type = NUMBER
    }
  }
  table "SALES" "users" {
    schema = schema.SALES
    column "id" {
      type = NUMBER
    }
  }
  ```

  A view on one of them uses `depends_on = [table.PUBLIC.users]`.

## Schemas

```hcl
schema "BRONZE" {
  comment                 = "landing zone"
  retention_time          = 1
  max_data_extension_time = 14
  managed_access          = true
  transient               = false
  default_ddl_collation   = "en-ci"
}
```

- `transient` is fixed at creation (`references/objects.md`). `managed_access = true` is
  `WITH MANAGED ACCESS`.
- Iceberg defaults for the schema's tables: `external_volume`, `catalog`, `iceberg_version_default`,
  `replace_invalid_characters`, `storage_serialization_policy`, `iceberg_merge_on_read_behavior`,
  `iceberg_default_ddl_collation`, `enable_data_compaction`. `enable_data_compaction` and
  `iceberg_default_ddl_collation` apply to Snowflake-managed Iceberg tables only, and the collation
  applies to string columns created later, not to existing ones.
- `log_level` (such as `WARN`), `trace_level` (such as `ON_EVENT`), `object_visibility = PRIVILEGED`,
  and `classification_profile` (the fully qualified name `database.schema.profile`, as a string) set
  the Snowflake parameters of the same name. A repeatable `contact` block takes a `purpose`
  (`ACCESS_APPROVAL`, `SECURITY_COMPLIANCE`, `STEWARD`, or `SUPPORT`) and the contact's fully qualified
  `name` (`database.schema.contact`), planned as `WITH CONTACT`.
- In the declarative workflow, `atlas schema apply` unsets `log_level`, `trace_level`,
  `enable_data_compaction`, `iceberg_default_ddl_collation`, `object_visibility`,
  `classification_profile`, and `contact` purposes that a schema sets outside Atlas and the desired
  state does not declare, such as `ALTER SCHEMA "LOG_TEST" UNSET LOG_LEVEL` or `UNSET CONTACT SUPPORT`.
  Declare them to keep them. Values the schema inherits from the database or account are not changes,
  but declaring one plans a single `ALTER SCHEMA ... SET` on the first run, which sets it on the
  schema; later diffs are clean.
- Changing schema attributes needs database scope (`references/dev-database.md`).

## Columns

- A column without `null` is `NOT NULL`, the opposite of SQL. Write `null = true` for a nullable column.
- `default` takes a literal or an expression in `sql()`:

  ```hcl
  column "status" {
    type    = VARCHAR(20)
    default = "pending"
  }
  column "active" {
    type    = BOOLEAN
    default = true
  }
  column "created_at" {
    type    = TIMESTAMP_LTZ
    default = sql("CURRENT_TIMESTAMP()")
  }
  ```

  Setting or changing a default on an existing column needs the column recreated, except replacing
  one sequence default with another; see Column Changes in `references/objects.md`.
- An `identity` block is `AUTOINCREMENT`. `order` takes `ORDER` or `NOORDER` (the default):

  ```hcl
  column "id" {
    type = NUMBER
    identity {
      start     = 1
      increment = 1
    }
  }
  ```

- `as` makes a virtual column: `as = "\"id\" + 1"`. Write the expression the way Snowflake reports it,
  with quoted identifiers, so inspection reads it back unchanged.
- `collate = "en-ci"` sets a column's collation on regular and hybrid tables.
- `comment`, and `tag` and `policy` blocks, go on columns too (Tags and Policies below).

## Column Types

Types are written bare, with parameters inline: `NUMBER(10, 2)`, `VARCHAR(255)`, `TIMESTAMP_NTZ(6)`.

| Types | HCL |
|-------|-----|
| Numbers | `NUMBER`, `NUMERIC`, `DECIMAL`, `DEC` (precision and scale), `INT`, `INTEGER`, `BIGINT`, `SMALLINT`, `TINYINT`, `BYTEINT`, `FLOAT`, `FLOAT4`, `FLOAT8`, `REAL`, `DOUBLE`, `DECFLOAT` |
| Strings and binary | `VARCHAR`, `STRING`, `TEXT`, `CHAR`, `CHARACTER`, `BINARY`, `VARBINARY` (size) |
| Date and time | `DATE`, `TIME`, `TIMESTAMP`, `DATETIME`, `TIMESTAMP_NTZ`, `TIMESTAMP_LTZ`, `TIMESTAMP_TZ` (precision) |
| Other | `BOOLEAN`, `VARIANT`, `GEOMETRY`, `GEOGRAPHY`, `FILE`, `UUID` |
| Anything else | `sql("ARRAY(NUMBER)")`, `sql("OBJECT(a NUMBER, b VARCHAR)")`, `sql("MAP(VARCHAR, NUMBER)")`, `sql("VECTOR(INT, 8)")`, `sql("INTERVAL YEAR(4) TO MONTH")` |

Inspection prints the stored form: `NUMBER` reads back as `NUMBER(38)`, `TEXT` and `STRING` as
`VARCHAR(16777216)`, `BINARY` as `BINARY(8388608)`, and timestamps with precision `9`. In Iceberg tables
the defaults are `VARCHAR(134217728)` and precision `6`, and `NUMBER` needs an explicit precision, or
the schema fails with `iceberg table requires NUMBER to specify precision, e.g. NUMBER(38, 0)`. Both
spellings name the same type.

## Tables

```hcl
table "EVENTS" {
  schema                  = schema.BRONZE
  comment                 = "raw events"
  retention_time          = 1
  max_data_extension_time = 14
  change_tracking         = true
  cluster_by              = ["TO_DATE(\"OCCURRED_AT\")", "\"EVENT_TYPE\""]
  column "EVENT_ID" {
    type = NUMBER(38)
  }
  column "EVENT_TYPE" {
    type = VARCHAR(64)
  }
  column "OCCURRED_AT" {
    type = TIMESTAMP_NTZ(9)
  }
  primary_key {
    columns = [column.EVENT_ID]
  }
}
```

- `transient = true` is `CREATE TRANSIENT TABLE`, fixed at creation.
- `retention_time` is `DATA_RETENTION_TIME_IN_DAYS`. Atlas writes it on every `CREATE`, with the
  value the dev database reports when the schema does not set it. When the target's account or
  database default differs from the dev database's, declare `retention_time` on schemas and tables,
  or Atlas plans to set the dev database's value on the target.
- `cluster_by` takes expressions as strings, with quoted identifiers. Changing it is
  `ALTER TABLE ... CLUSTER BY (...)`; removing it is `DROP CLUSTERING KEY`.
- `change_tracking` and `enable_schema_evolution` turn the settings on. Leaving `change_tracking` out is
  no change: an incremental dynamic table turns it on for the tables it reads.
- `error_logging`, `row_timestamp`, `default_ddl_collation`, and `data_metric_schedule` set the
  Snowflake table parameters of the same name. `search_optimization = true` is
  `ALTER TABLE ... ADD SEARCH OPTIMIZATION`.
- Leaving out `error_logging` or `row_timestamp` keeps the current value. Setting one to `false`
  deletes the error table or the row commit times.
- Atlas reads `search_optimization`, `data_metric_schedule`, `default_ddl_collation`, the data metric
  functions set on a table, and, with `policies = true`, its storage lifecycle policy.
  `atlas schema apply` removes the ones the desired state does not declare, including ones set outside
  Atlas: run `atlas schema inspect` and declare the ones to keep.
- Constraints: `primary_key`, `unique`, and `foreign_key` blocks, with `columns`, `ref_columns`, and
  `comment`. A `table` takes no `index` or `check` blocks, and no `on_delete` or `on_update`. Secondary
  indexes exist only on a `hybrid_table` (Other Table Kinds).

## Other Table Kinds

```hcl
dynamic_table "DAILY_EVENTS" {
  schema       = schema.SILVER
  target_lag   = "1 hour"   # or DOWNSTREAM
  refresh_mode = INCREMENTAL # AUTO, FULL, ADAPTIVE, CUSTOM_INCREMENTAL
  initialize   = ON_CREATE  # ON_SCHEDULE; create-time only
  warehouse    = "TRANSFORM_WH"
  as           = "SELECT TO_DATE(\"OCCURRED_AT\") AS \"DAY\", COUNT(*) AS \"N\" FROM \"BRONZE\".\"EVENTS\" GROUP BY 1"
  depends_on   = [table.EVENTS]
  column "DAY" {}
  column "N" {}
}
```

- A `dynamic_table` takes its column types from the query; `column` blocks name the columns, and take
  `comment`, `null`, `tag`, and `policy`. Always set `warehouse` (Rule 8 in `SKILL.md`).
- `refresh_using` replaces `as` with the DML statement run on each refresh, such as
  `INSERT INTO SELF ...`. A `dynamic_table` sets one of the two. `frozen_where`, the condition that
  defines the table's frozen region, goes only with `as`. A table with either one is changed with
  `CREATE OR ALTER` (`references/objects.md`).
- A `dynamic_table` also takes `scheduler` (`ENABLE` or `DISABLE`), `initialization_warehouse`,
  `require_user`, `execute_as_user`, `use_secondary_roles`, `log_level`, `iceberg`, `external_volume`,
  `catalog`, `iceberg_version`, and `target_file_size`. A table with `scheduler = DISABLE` takes no
  `target_lag`, which is required otherwise. `iceberg = true` requires `external_volume` and `catalog`.
- `row_timestamp`, `default_ddl_collation`, `data_metric_schedule`, `search_optimization`,
  `data_metric_function` blocks, and `policy "storage_lifecycle"` work on a `dynamic_table` as on a
  `table` (Tables). Setting `row_timestamp` to `false` deletes the row commit times.
- When the desired state leaves out a setting the dynamic table has: `row_timestamp` and
  `iceberg_version` keep their current values; `scheduler` goes back to `ENABLE`, which needs
  `target_lag`; leaving out `require_user`, `transient`, `iceberg`, or `target_file_size` drops and
  creates the table. `atlas schema apply` removes `frozen_where`, `initialization_warehouse`,
  `execute_as_user`, `use_secondary_roles`, `default_ddl_collation`, `log_level`,
  `search_optimization`, `data_metric_schedule`, data metric functions (when the env reads functions),
  and storage lifecycle policies (with `policies = true`), including ones set outside Atlas. Run
  `atlas schema inspect` and declare the ones to keep.
- A `hybrid_table` takes the same columns and constraints as a `table`, and needs a `primary_key`.
  Named `index` blocks declare its secondary indexes: `columns` is the key, and the optional `include`
  lists the columns the index stores for the queries it covers:

  ```hcl
  index "idx_customer" {
    columns = [column.customer_id]
    include = [column.status]
  }
  ```

  Snowflake builds an index added to an existing hybrid table after the statement returns, and Atlas
  waits for each build. When a build fails, such as a unique key added on duplicate rows,
  `atlas schema apply` fails, and the next `atlas schema apply` may report no changes while the failed
  index stays in Snowflake: fix the failed index before applying again. `atlas schema apply` removes
  the indexes the desired state does not declare, including ones created outside Atlas: run
  `atlas schema inspect` and declare the ones to keep.
- An `external_table` needs a `location` block (`stage`, optional `path`), and takes `file_format` as a
  reference or a map, `pattern`, `partition_by`, `partition_type`, `auto_refresh`, `refresh_on_create`,
  `data_metric_schedule`, and `data_metric_function` blocks. Its columns are virtual, each with `as`:

  ```hcl
  external_table "EXT_CLAIM_FILES" {
    schema       = schema.PUBLIC
    partition_by = ["INGEST_DATE"]
    file_format = {
      FIELD_DELIMITER = "|"
      SKIP_HEADER     = 1
    }
    location {
      stage = stage.CLAIM_STAGE
      path  = "837/"
    }
    column "INGEST_DATE" {
      null = true
      type = DATE
      as   = "TO_DATE(SPLIT_PART(METADATA$FILENAME, '/', 3), 'YYYY-MM-DD')"
    }
  }
  ```

  Snowflake adds a `VALUE` column to every external table, holding each record of the file.
  Inspection leaves it out; do not declare it.

  `partition_type = USER_SPECIFIED` is for partitions added with
  `ALTER EXTERNAL TABLE ... ADD PARTITION` instead of computed from the partition columns, which then
  read their values from `METADATA$EXTERNAL_TABLE_PARTITION`. It requires `partition_by`, and cannot be
  combined with `pattern`, `auto_refresh = true`, or `refresh_on_create = true`. Atlas does not add the
  partitions, and recreating the table loses them (`references/objects.md`).
  The `data_metric_schedule` attribute and `data_metric_function` blocks work as on a `table` (Tables).
  The `columns` of a `data_metric_function` block can also name `VALUE`, `METADATA$FILENAME`, and
  `METADATA$FILE_ROW_NUMBER`, which Snowflake adds to every external table. On a table with
  `partition_type`, they can also name `METADATA$EXTERNAL_TABLE_PARTITION`.

  `atlas schema apply` removes the `data_metric_schedule` and the data metric functions the desired
  state does not declare, including ones set outside Atlas. When the desired state leaves out the
  `partition_type = USER_SPECIFIED` of an existing table, it fails instead, and without a dev
  database, drops the table first. Run `atlas schema inspect` and declare them before the first apply.

- An `iceberg_table` needs `external_volume` and `catalog` (`"SNOWFLAKE_MANAGED"` and `"SNOWFLAKE"` for
  Snowflake-managed tables), and takes `base_location`, `catalog_namespace`, `partition_by` or
  `cluster_by` (not both), `target_file_size`, `path_layout`, `iceberg_version`,
  `iceberg_merge_on_read_behavior`, `enable_schema_evolution`, `search_optimization`, and more.
  Changing `catalog_namespace` recreates the table (`references/objects.md`). Leaving out
  `catalog_namespace` or `iceberg_version` keeps the current value. `atlas schema apply` removes
  `iceberg_merge_on_read_behavior`, `enable_schema_evolution`, and search optimization the desired
  state does not declare, including ones set outside Atlas: run `atlas schema inspect` and declare the
  ones to keep. Change tracking is always on:
  `change_tracking = false` fails with
  `iceberg table "...": change tracking is always enabled and cannot be turned off`.

- An `interactive_table` needs `cluster_by`, and is created from its `as` query. Without `target_lag`
  it is a static snapshot of the query result; with it, Snowflake refreshes it within that lag. Declare
  the same columns the query returns: column `type` and `null` are informational only, and the columns
  are always nullable. `column` blocks take `comment` and a masking `policy`; tags and the other
  policies go on the table:

  ```hcl
  interactive_table "DAILY_REVENUE_BY_REGION" {
    schema     = schema.PUBLIC
    cluster_by = ["REGION", "ORDER_DATE"]
    target_lag = "5 minutes" # omit with warehouse for a static table
    warehouse  = "DEMO_WH"
    as         = "SELECT REGION, ORDER_DATE, SUM(AMOUNT) AS REVENUE FROM ORDERS GROUP BY REGION, ORDER_DATE"
    depends_on = [table.ORDERS]
    column "REGION" {}
    column "ORDER_DATE" {}
    column "REVENUE" {}
  }
  ```

- A static interactive table takes no `warehouse`:
  `attribute target_lag is required when warehouse is set`. With `target_lag`, always set `warehouse`
  (Rule 8 in `SKILL.md`). `initialization_warehouse` needs `warehouse`:
  `attribute warehouse is required when initialization_warehouse is set`.

## Views

```hcl
view "ACTIVE_USERS" {
  schema     = schema.PUBLIC
  secure     = true
  comment    = "users seen this month"
  as         = "SELECT \"ID\" FROM \"PUBLIC\".\"USERS\" WHERE \"ACTIVE\""
  depends_on = [table.USERS]
}
```

`column` blocks are optional on a view; inspection writes them.

## Stages, Pipes, Tasks, and Other Schema Objects

```hcl
file_format "CSV_FORMAT" {
  schema = schema.BRONZE
  type   = CSV            # AVRO, JSON, ORC, PARQUET, XML
  options = {
    SKIP_HEADER = 1
  }
}

stage "LANDING" {
  schema              = schema.BRONZE
  url                 = "s3://bucket/landing/"
  storage_integration = "S3_INT"
  file_format         = file_format.CSV_FORMAT
  directory_enabled   = true
}

sequence "ORDER_SEQ" {
  schema    = schema.PUBLIC
  start     = 1
  increment = 1
  order     = true
}

pipe "LOAD_EVENTS" {
  schema      = schema.BRONZE
  as          = "COPY INTO \"BRONZE\".\"EVENTS\" FROM @\"BRONZE\".\"LANDING\""
  auto_ingest = true
}

task "ROLLUP" {
  schema    = schema.SILVER
  warehouse = "TRANSFORM_WH"
  schedule  = "60 MINUTE"
  as        = "INSERT INTO \"SILVER\".\"ROLLUP\" SELECT 1"
}

alert "ERROR_ALERT" {
  schema                           = schema.PUBLIC
  schedule                         = "1 MINUTE"
  warehouse                        = "TRANSFORM_WH"
  condition                        = "SELECT 1 FROM ERRORS"
  action                           = "INSERT INTO ALERT_LOG (MSG) VALUES ('failed')"
  suspend_alert_after_num_failures = 5
}

network_rule "OUTBOUND" {
  schema     = schema.PUBLIC
  type       = HOST_PORT # IPV4, ...
  mode       = EGRESS    # INGRESS, ...
  value_list = ["example.com:443"]
}
```

- A stage takes `credentials` (a map, with `url`) or `storage_integration`, never both.
- Options that hold Snowflake's defaults are left out of inspection and plans.
- A task takes `after = [task.ROOT]` or `finalize = task.ROOT` instead of `schedule`, `condition` for
  `WHEN`, and session parameters such as `user_task_timeout_ms`, `query_tag`, `timezone`, and
  `log_level`.
- Alerts need `alerts = true` and network rules `network_rules = true` in `mode "snowflake"`. An
  alert's `condition` and `action` are SQL, with Snowflake's case rules. A network rule's `type` and
  `mode` are fixed at creation: changing either recreates the rule.

## Functions and Procedures

`as` holds the body itself, never wrapped in `$$`. Overloads are separate blocks with the same label:

```hcl
function "ADD" {
  schema = schema.PUBLIC
  lang   = SQL
  arg "X" {
    type = NUMBER
  }
  arg "Y" {
    type    = NUMBER
    default = 10
  }
  return = NUMBER
  as     = "X + Y"
}

function "PY_DOUBLE" {
  schema          = schema.PUBLIC
  lang            = PYTHON
  runtime_version = "3.11"
  handler         = "double"
  arg "X" {
    type = NUMBER
  }
  return = NUMBER
  as     = <<-PY
    def double(x):
        return x * 2
  PY
}
```

- Table functions use a `return_table` block with `column` blocks instead of `return`.
- Functions take `secure`, `immutable`, `null_call` (`CALLED`, `RETURNS_NULL`), `execute_as`, `packages`,
  `imports` blocks (`stage`, `file`), `external_access_integrations`, and `secrets` blocks.
- Procedures take the same, plus `execute_as = RESTRICTED_CALLER`, `arg` `mode` (`IN`, `OUT`), and a
  `return` block with `type` and `null`.

Each `arg` of a `data_metric_function` is a table argument whose `column` blocks declare its columns.
It takes the required `schema` and `as` attributes and `arg` blocks, the optional `return`,
`secure`, `comment`, and `depends_on` attributes, and `tag` blocks. `return` can also be a block
with `type` and `null`:

```hcl
data_metric_function "INVALID_EMAIL_COUNT" {
  schema = schema.PUBLIC
  arg "ARG_T" {
    column "ARG_EMAIL" {
      type = VARCHAR
    }
  }
  as = "SELECT COUNT_IF(NOT REGEXP_LIKE(ARG_EMAIL, '^[^@]+@[^@]+$')) FROM ARG_T"
}
```

A `data_metric_function` block inside a `table` sets a function on the table. It takes `ref` (a
`data_metric_function` reference or a string), the `columns` the function reads, and repeatable, named
`expectation` blocks whose `expression` checks the result, read by `VALUE`. Each block sets one function
on one list of columns. System functions (`SNOWFLAKE.CORE`) are not managed:

```hcl
table "USERS" {
  schema = schema.PUBLIC
  column "EMAIL" {
    type = VARCHAR
  }
  data_metric_function {
    ref     = data_metric_function.INVALID_EMAIL_COUNT
    columns = ["EMAIL"]
    expectation "NO_INVALID" {
      expression = "VALUE = 0"
    }
  }
}
```

## Tags and Policies

```hcl
tag "DATA_DOMAIN" {
  schema         = schema.PUBLIC
  allowed_values = ["customer", "finance"]
}

masking_policy "MASK_EMAIL" {
  schema = schema.PUBLIC
  arg "VAL" {
    type = VARCHAR
  }
  return = VARCHAR
  as     = "CASE WHEN CURRENT_ROLE() IN ('ANALYST') THEN VAL ELSE '***' END"
}

row_access_policy "BY_REGION" {
  schema = schema.PUBLIC
  arg "REGION" {
    type = VARCHAR
  }
  as = "REGION IN ('US', 'EU')"
}

storage_lifecycle_policy "ARCHIVE_OLD_EVENTS" {
  schema = schema.PUBLIC
  arg "EVENT_DATE" {
    type = DATE
  }
  as               = "EVENT_DATE < CURRENT_DATE() - 365"
  archive_tier     = COOL
  archive_for_days = 90
  comment          = "Archive events older than a year for 90 days"
}

table "CUSTOMERS" {
  schema = schema.PUBLIC
  column "EMAIL" {
    type = VARCHAR(255)
    policy "masking" {
      ref = masking_policy.MASK_EMAIL
    }
  }
  column "REGION" {
    type = VARCHAR(2)
  }
  policy "row_access" {
    ref     = row_access_policy.BY_REGION
    columns = ["REGION"]
  }
  tag {
    ref   = tag.DATA_DOMAIN
    value = "customer"
  }
}
```

- Tags and policies are planned only with `tags = true` and `policies = true` in `mode "snowflake"`.
- A `tag` assignment block goes on schemas, tables of every kind, columns, views, tasks, alerts,
  stages, pipes, functions, data metric functions, procedures, policies, warehouses, and external
  access integrations. `ref` is `tag.X`, `tag.SCHEMA.X` when the name repeats across schemas, or a
  string such as `"GOVERNANCE.PII"` for a tag outside the env's scope.
- A top-level `tag` takes `masking_policies`, the masking policies set on the tag with
  `ALTER TAG ... SET MASKING POLICY`. Snowflake masks every column that carries the tag with the policy
  for the column's data type, so those columns need no `policy "masking"` block of their own:

  ```hcl
  tag "PII" {
    schema           = schema.PUBLIC
    masking_policies = [masking_policy.MASK_EMAIL]
  }
  ```

  Reference `masking_policy` blocks the env manages: Atlas reads back only the policies in its scope.
- A `policy` block's label is the kind. On a table: `row_access` (with `columns`), `aggregation` (with
  optional `entity_key`), and `join`. A `table` block also takes `storage_lifecycle` (with `columns`).
  On a column: `masking` (with optional `using`) and `projection`.
  A `row_access` attachment without `columns` fails with
  `missing required attribute columns in block policy`.
- `projection_policy`, `aggregation_policy`, and `join_policy` blocks take `as` with the constraint,
  such as `as = "AGGREGATION_CONSTRAINT(MIN_GROUP_SIZE => 11)"`.
- A `storage_lifecycle_policy` body (`as`) returns `BOOLEAN`. Set `archive_tier` (`COOL` or `COLD`) and
  `archive_for_days` together to archive the rows it selects, or leave both out to expire them instead.
  Declaring only one fails when Atlas reads the HCL.

## Account-Level Blocks

These need database scope, their `mode "snowflake"` switch, and an `include` pattern per object:

```hcl
warehouse "TRANSFORM_WH" {
  size         = XSMALL
  auto_suspend = 60
  auto_resume  = true
  comment      = "dbt runs"
}

resource_monitor "MONTHLY_CAP" {
  credit_quota = 1000
  frequency    = MONTHLY
  trigger {
    threshold = 90
    action    = NOTIFY
  }
  trigger {
    threshold = 100
    action    = SUSPEND
  }
}
```

An `interactive_warehouse` serves interactive tables. It uses the `warehouses` switch, and its
`include` pattern takes `[type=interactive_warehouse]`:

```hcl
interactive_warehouse "SALES_IWH" {
  size                         = XSMALL
  auto_suspend                 = 86400
  initially_suspended          = true
  fallback_warehouse           = warehouse.TRANSFORM_WH
  statement_timeout_in_seconds = 5
  tables                       = [interactive_table.CUSTOMER_LOOKUP]
}
```

- `tables` takes `interactive_table` references, or qualified names (`"PUBLIC.LOOKUP"`) for tables
  Atlas does not manage. Changes are planned as `ALTER WAREHOUSE ... ADD TABLES` and `DROP TABLES`.
- `auto_suspend` is at least 86400, or left out to never suspend, and `statement_timeout_in_seconds`
  is at most 5. Other values fail before planning, such as
  `interactive warehouse "SALES_IWH": auto_suspend must be at least 86400, got 60`.
- `initially_suspended = true` creates it suspended, so it bills nothing until resumed. Snowflake does
  not report it back, so inspection leaves it out.
- A warehouse cannot change between standard and interactive:
  `modify warehouse "<name>": cannot change warehouse type to interactive after creation`. Declare a
  new warehouse under another name.

`external_volume` takes `storage_location "<PROVIDER>" "<name>"` blocks (`S3`, `S3GOV`, `GCS`, `AZURE`,
`S3COMPAT`). `external_access_integration` takes `allowed_network_rules` (at least one, or the plan
fails with `ALLOWED_NETWORK_RULES must name at least one network rule`), and either
`allowed_authentication_secrets` or `allow_all_authentication_secrets = true`.

## Roles, Users, and Grants

Covered in `references/security.md`.

## Seed Data

Snowflake has no `data` block. Seed rows with `INSERT` or `MERGE` statements in a migration file. A
file of DML statements only runs in one transaction and rolls back on failure
(`references/migrations.md`, Transactions and Partial Failures).

## Secrets and Input Variables

A secret's value comes in through an input variable, never as a literal in the file
(https://atlasgo.io/atlas-schema/input-variables):

```hcl
variable "api_key" {
  type = string
}

secret "API_KEY" {
  schema        = schema.PUBLIC
  type          = GENERIC_STRING
  secret_string = var.api_key
}
```

Secrets need `secrets = true` in `mode "snowflake"` and `atlas schema apply` (`references/objects.md`).
`atlas.hcl` passes the value through `data "hcl_schema"` with `vars`. A variable without a default
that gets no value fails with `missing value for required variable "api_key"`.
