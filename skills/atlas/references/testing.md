# Testing Reference (`atlas schema test`, `atlas migrate test`, `atlas schema plan test`, `atlas script test`)

The Atlas testing framework runs test cases written in HCL against a dev database. The agent writes
the schema logic (functions, views, triggers, constraints, policies), data migrations, or scripts,
writes the tests next to them, and Atlas executes both and reports failures to fix. Testing requires
`atlas login`; a user without an account can start a free trial with it.

| Command | Test block | Starts from | Use for |
|---------|-----------|-------------|---------|
| `atlas schema test --env <name>` | `test "schema"` | The desired schema, created on the dev database | Functions, views, triggers, constraints, RLS, queries |
| `atlas migrate test --env <name>` | `test "migrate"` | An empty database, migrated to a chosen version | Data migrations and the migration files themselves |
| `atlas schema plan test --env <name>` | `test "plan"` | A given schema snapshot, then a plan file applied | Declarative plans before approval |
| `atlas script test --env <name>` | `test "script"` | An empty database, or the schema its `schema` block loads | Data Scripts in isolation (see `references/scripts.md`) |

All four accept `--run <regexp>` to select cases by name, `--var name=value` for input variables, and
optional paths to test files as trailing arguments.

## Configuration

Declare the test files on the env (or globally) so `--env` finds them:

```hcl
env "dev" {
  src = "file://schema.hcl"
  dev = "docker://postgres/17/dev?search_path=public"
  migration {
    dir = "file://migrations"
  }
  test {
    schema {
      src  = ["schema.test.hcl", "plan.test.hcl"]   # plan tests are declared here too
      vars = { seed_file = "seed.sql" }
    }
    migrate {
      src = ["migrate.test.hcl"]
    }
    script {
      src = ["scripts.test.hcl"]
    }
  }
}
```

Test files use the `.test.hcl` extension. `test "plan"` files are listed under `test.schema.src`,
or passed as an argument: `atlas schema plan test --env dev plan.test.hcl`. Each `test` block has two labels: the kind and the case name.
A case is a list of commands run in order; the first failing command aborts the case. The dev database
is reset between cases regardless of the result.

## Commands Available in Every Test Kind

| Command | Purpose |
|---------|---------|
| `exec { sql, format, output \| match }` | Runs SQL that must succeed. With `output` (exact, after trimming) or `match` (regexp) the result is compared, serialized as `csv` (default) or `table` |
| `catch { sql, error }` | Runs SQL that must fail; `error` matches the message |
| `assert { sql, error_message }` | SQL must return one row with one true value |
| `log { message }` | Prints a message to the test output |
| `external { program, working_dir, output \| match }` | Runs a program (a Go test, a seeding script) and checks its stdout |
| `script "exec" \| "query" \| "loop" { file, run, vars, output \| match \| error, as }` | Runs Data Scripts inside the case |
| `cleanup { sql }` | Runs after the case, whatever the result, in reverse order of definition |

Case-level arguments: `skip = <bool>` (can be an expression), `parallel = true` (schema tests only;
use for stateless cases), and `for_each` for table-driven cases.

## Schema Tests

Atlas creates the desired schema on the dev database, runs the case, and cleans up. On PostgreSQL a
template database can be cloned instead of rebuilt to keep setup fast for large schemas.

```hcl
# schema.test.hcl
test "schema" "postal_code_domain" {
  parallel = true
  exec {
    sql = "SELECT '12345'::us_postal_code"
  }
  catch {
    sql   = "SELECT 'hello'::us_postal_code"
    error = "violates check constraint"
  }
}

test "schema" "order_total_trigger" {
  exec {
    sql = <<-SQL
      INSERT INTO orders (id, customer_id) VALUES (1, 10);
      INSERT INTO order_items (order_id, price, qty) VALUES (1, 5, 2), (1, 3, 1);
    SQL
  }
  assert {
    sql           = "SELECT total = 13 FROM orders WHERE id = 1"
    error_message = "trigger did not recompute orders.total"
  }
}

test "schema" "upper" {
  for_each = [
    { input = "hello", expected = "HELLO" },
    { input = "world", expected = "WORLD" },
  ]
  exec {
    sql    = "SELECT upper('${each.value.input}')"
    output = each.value.expected
  }
}
```

Input variables: declare `variable "name" { type = string }` in the test file, reference it as
`var.name`, and set it from `test { schema { vars = { ... } } }` in `atlas.hcl` or `--var`.

What to test in a schema: functions and procedures (inputs, edge cases, error paths with `catch`),
views (row counts and joins against seeded data), triggers (side effects after INSERT/UPDATE/DELETE),
check constraints and domains (`catch` on invalid values), row-level security (queries under a role),
and the application's own queries (`exec` with `output`).

## Migration Tests

Every case starts from the zero state of the migration directory. The pattern for testing a data
migration: migrate to the version before it, seed data, migrate to the tested version, assert.

```hcl
# migrate.test.hcl
test "migrate" "20260613061102_split_name" {
  migrate {
    to = "20260613061046"          # the version before the one under test
  }
  exec {
    sql = "INSERT INTO users (name) VALUES ('Ada Lovelace')"
  }
  migrate {
    to = "20260613061102"          # the version under test
  }
  exec {
    sql    = "SELECT first_name, last_name FROM users"
    output = "Ada,Lovelace"
  }
}
```

Migration tests cannot run in parallel. Use `skip` or `--run` to test only the latest migration during
development: `atlas migrate test --env dev --run 20260613061102`.

Write a migration test whenever a migration moves or transforms data (backfills, splits, merges,
type conversions), and whenever `migrate lint` reports a data-dependent change (`MF*`).

## Plan Tests

A declarative plan file records `From` and `To` fingerprints of the schema transition. A plan test
brings the dev database to the `From` state with a `schema` block, seeds data, applies the plan, and
asserts. The `schema` block state must match the plan's `From`, or the case fails.

```hcl
# plan.test.hcl
test "plan" "20260613061102" {
  schema {
    url = "file://snapshots/schema.v1.sql"   # or atlas://<repo>?tag=v1, or a data source
  }
  exec {
    sql = "INSERT INTO users (name) VALUES ('Ada Lovelace'), ('Grace Hopper')"
  }
  apply {
    url = "file://plans/20260613061102.plan.hcl"
  }
  exec {
    sql    = "SELECT first_name, last_name FROM users ORDER BY id"
    format = table
    output = <<-TAB
      first_name | last_name
      ------------+-----------
       Ada        | Lovelace
       Grace      | Hopper
    TAB
  }
}
```

Run with `atlas schema plan test --env <name>` before approving the plan (`references/cloud.md`,
plan approvals).

## Script Tests

`test "script"` starts from an empty database. Load the schema with a `schema` block first, seed with
`exec`, run the script with the `script` command, and assert on what it prints or leaves behind. Details and the `as` block for privilege
testing are in `references/scripts.md`.

## Test Data and Profiling (Preview)

Datasets and profiling are in preview, open to a subset of Teams and Enterprise customers. If Atlas
rejects a `dataset` block, an `expect "profile"` block, a `workload` block, `profile = true`, or the
`--profile` flag, tell the user it is a preview feature and that the Atlas support team gives access
(https://atlasgo.io/support). Until then, seed the case with `exec`.

A top-level `dataset "<kind>" "<name>"` block registers rows, and the `dataset` command loads them
into a `test "schema"` or `test "migrate"` case. In a migration test it follows a `migrate` command,
and the migrations after it run over the loaded rows.

| Kind | Rows | Use |
|------|------|-----|
| `synthetic` | Generated from the schema: `table` blocks set `rows`, `column` blocks set values | The default: no production data and no credentials |
| `rds_snapshot` | An Amazon RDS snapshot export, read from `src`: an `s3://`, `gs://`, or `azblob://` URL, or a directory | Only when the user asks for production data and names the export |
| `csv` | A directory of CSV files, one per table, read from `src` | Rows the user keeps as files |

```hcl
# migrate.test.hcl
dataset "synthetic" "invoices" {
  table "billing.tenants" {
    rows = 50
    column "slug" {
      value = format("tenant-%d", row.index)
    }
  }
  table "billing.invoices" {
    rows = 200000
    column "state" {
      value = random::int(1, 100) <= 5 ? "open" : "paid"
    }
  }
}

test "migrate" "20261020090000" {
  migrate {
    to = "20261013090000"          # the version before the one under test
  }
  dataset {
    use = dataset.synthetic.invoices
  }
  migrate {
    to = "20261020090000"          # the version under test, over the generated rows
  }
}
```

- Synthetic rows get distinct keys, and foreign keys that reference generated rows, so generate the
  referenced tables too. Set a `column` block for the values a check constraint or a query plan
  depends on. Its `value` reads `row.index`, `row.<column>`, and the `random::` functions.
- Snapshot and CSV datasets also take `include`, `exclude`, `sampler`, and `masks`. A top-level
  `sampler` block (`head`, `tail`, `random`, `filter`, or `composite`) loads a slice of each table
  with the rows it references. Use `head` or `tail` on large tables.
- `masks` applies top-level `mask` blocks, the ones Data Scripts use (`references/scripts.md`). Mask
  every sensitive column of a snapshot. `HASH` needs a `salt` here: pass it as an input variable
  read from the environment, never as a literal.
- Atlas reads an export with the user's cloud credentials, such as `AWS_PROFILE`. Never write
  credentials in a test file.
- Every case that uses a dataset loads it again, and a case that sets `parallel` cannot load one.

Add `--profile` to `atlas migrate test` or `atlas schema test` to measure what each statement does to
the database while the tests run:

```bash
atlas migrate test --dev-url "docker://postgres/18/dev" --profile .
```

The report shows the locks a statement takes and for how long, the tables it rewrites, and the disk,
log, and temporary space it needs. Lines that start with `!` are findings: statements that would
block or slow down production, each followed by why it matters and a safer way to write the
statement. Profiling is supported on PostgreSQL, MySQL, MariaDB, and SQL Server.

Where profiling is available, profile any code that runs on the database before reporting it done: a
migration generated with Atlas, a hand-written query, or a function, trigger, or procedure. Load
production-like rows first, since an empty table shows no cost. Fix the statements the report flags,
re-run, and tell the user which findings remain.

`--profile` also reports the commands that only build the state: the first `migrate` of a migration
test, which replays the earlier versions, and the `exec` commands that seed rows. Set
`profile = false` on them. They still run, and the report covers only the code under test.
`profile = true` reports a command on every run, without `--profile`. Both work on `exec`,
`catch`, `script`, and `migrate` commands of `test "schema"` and `test "migrate"` cases.

An `expect "profile"` block turns the profile into a check. Add it to an `exec`, `catch`, or `script`
command of a schema or migration test, or to a `migrate` command of a migration test. Atlas measures
the command even without `--profile`, and fails the test at the command's line when a bound does not
hold. Define a set once at the top level, apply it with `use`, and add `metric` blocks per command:

```hcl
expect "profile" "online" {
  metric "db.table.rewrites" {
    eq = 0
  }
  metric "db.lock.time" {
    le = "5s"
  }
}

test "migrate" "retype" {
  migrate {
    to = "1"
  }
  dataset {
    use = dataset.synthetic.orders
  }
  migrate {
    to = "5"
  }
  migrate {
    to = "6"
    expect "profile" {
      use = [expect.profile.online]
      metric "db.table.copy" {
        table = "orders"
        le    = "1GB"
      }
    }
  }
}
```

- Metrics: `db.rows`, `db.table.rewrites`, `db.table.copy`, `db.lock.time`, `db.lock.rows` (how
  long the rows a transaction wrote or locked stay locked, PostgreSQL only), `db.cpu.time`,
  `db.memory.usage`, `db.io`, `db.log.written`, and `db.statement.time`. A `metric` block bounds one
  with `eq`, `ne`, `lt`, `le`, `gt`, or `ge`. Labels such as `table` narrow the values it checks.
- Durations and sizes need a unit, such as `"5s"` or `"1GB"`. A bare `0` needs none.
- Set `total` on a synthetic `table` block to the rows the table holds in production. The lock time
  and table copies are then reported and compared at that row count.
- A bound Atlas cannot verify fails the test. To bound CPU, memory, and I/O, run the dev database in
  Docker, with a `docker://` dev URL or `atlas tool docker --profile`. On MySQL, an upper bound on
  `db.io` always fails as not verified.
- Expectations are supported on PostgreSQL, MySQL 8.0.28 and later with `performance_schema` on,
  and SQL Server, and not in `test "plan"` or `test "script"` cases. On the other databases that
  run workloads, bound only the workload metrics listed below.
- A command with `profile = false` is not measured, so it cannot have an `expect "profile"` block.

When the user states a limit, such as no table rewrites or a maximum lock time, write it as an
`expect "profile"` block. Without stated limits, propose two to start: `db.table.rewrites` at `0`, and
a `db.lock.time` bound on the largest tables. Each failure names the metric, the table, the measured
value, and the file and line of the statement that broke the bound. Fix that statement. Loosen a
bound only if the user agrees, and suggest a code owners entry for the file that holds the bounds, so
that loosening one takes a person's review.

Run the same bounds over two datasets. Name each case after its dataset, such as `orders_synthetic`
and `orders_snapshot`, where the snapshot case repeats the steps with an `rds_snapshot` dataset. Run
the synthetic cases on every change; they need no production access:

```bash
atlas migrate test --dev-url "docker://postgres/18/dev" --run synthetic .
```

CI runs the snapshot cases before deploy (`--run snapshot`). Only that job holds the credentials that
read the export, in an environment only the default branch can use: a test file can run programs, and
a pull request can change it.

- Leave headroom in time bounds. A loaded copy has no live traffic, and a lock can take longer behind
  real queries.
- CPU, memory, and I/O measure the machine that runs the test. Use them to compare one change with
  another, not as production numbers.
- Load the full table, not a sample, to test a new constraint: a sample can miss the row that breaks
  it.

A `workload` block runs the traffic of the application while a migration runs, and the
`expect "profile"` bounds on that traffic fail the test when the migration breaks or blocks it. Write
one for a migration that locks, rewrites, or backfills a table the application uses. Model it on the
queries the application runs on that table: read them from the code, or ask the user. Define it at
the top level, and run it from the `migrate` command of the version under test:

```hcl
workload "app" {
  connections = 2
  rate        = "100/s"
  query "lookup" {
    sql  = "SELECT status FROM orders WHERE id = $1"
    args = [random::int(1, 1000)]
  }
}

test "migrate" "locked" {
  migrate {
    to = "4"
  }
  migrate {
    to = "5"                       # the version under test
    workload {
      use      = workload.app
      warmup   = "500ms"           # traffic before the command, the baseline of "3x"
      cooldown = "500ms"           # traffic after the command
    }
    expect "profile" {
      metric "db.workload.errors" {
        eq = 0
      }
      metric "db.workload.blocked" {
        le = "100ms"
      }
      metric "db.workload.latency" {
        quantile = MAX
        le       = "3x"
      }
    }
  }
}
```

- A workload runs `query` and `exec` statements on their own, or together in a `transaction` block,
  each picked by its `weight`. `args` draws values for each run with the `random::` functions.
- An `as` block with a `role` runs the statements as that role. The role must already exist, with
  privileges on the tables the statements use: create it and grant them in an `exec` command before
  the `migrate` command, and drop it in a `cleanup` command, since a role belongs to the server. On
  MySQL, `as` takes the `user` and `password` of an existing login; pass the password as an input
  variable, never as a literal.
- Metrics: `db.workload.errors`, `db.workload.latency` (labels `transaction`, and `quantile`: `P50`,
  `P95`, `P99`, or `MAX`), `db.workload.stall` (the longest time no run ended without an error), and
  `db.workload.blocked` (the longest wait of a run behind the migration). Bound `db.lock.rows` on the
  same command for how long the migration keeps the rows it writes locked.
- Without stated limits, propose `db.workload.errors` at `0`, and ask the user how long the
  application can wait behind a migration to set the `db.workload.blocked` bound.
- A latency or stall bound can be a multiple of its value before the command, such as `le = "3x"`,
  which needs a `warmup`.
- The report names the lock or the rows the runs waited on, and the migration statement that held
  them. Fix that statement and re-run. Loosen a bound only if the user agrees.
- Over a sample, the stall, the waits, and `db.lock.rows` are reported at the size of the full table,
  as a range: the `total` of a synthetic `table` block, or the source table of a snapshot or CSV
  dataset sampled with `tail`, `random`, or `filter`. A bound inside the range fails as not
  verified, and so does a bound on these waits over a `head` sample.
- Atlas refuses to load a workload statement that begins or ends a transaction, or that changes the
  role under `as`. It also refuses a `transaction` block with a statement that commits implicitly or
  cannot run in a transaction block: move that statement out of the block. On MySQL, it refuses
  `CALL` and `EXECUTE`: run the statements themselves instead.
- A command runs one workload, and cannot bound some of the other metrics, such as `db.rows`,
  `db.io`, and `db.log.written`. Bound those in another case of the same version, without the
  workload.
- Workloads run on PostgreSQL, MySQL, TiDB, CockroachDB, YugabyteDB, and Aurora DSQL, and not on SQL
  Server or MariaDB. On TiDB, CockroachDB, YugabyteDB, Aurora DSQL, and MySQL before 8.0.28 or with
  `performance_schema` off, bound only `db.workload.errors`, `db.workload.latency`, and
  `db.workload.stall` (not verified over a sampled table): `db.workload.blocked` is not verified,
  and a bound on any other metric fails the case.
- A workload prints its report under the case even without `expect "profile"` blocks.

## Agent Workflow

1. Read `atlas.hcl` for the env's `test` block and the `dev` URL. Add the block if missing.
2. Write the logic (function, view, trigger, migration, or script) and a test file next to it.
3. Run the matching command with `--run` scoped to the new case:
   `atlas schema test --env dev --run order_total_trigger`.
4. Read the failure. The output shows the case, the command index, and the actual vs expected
   output or the SQL error.
5. Fix the logic (not the assertion) unless the assertion was wrong. Re-run.
6. For a change that reads or writes a large table, seed the case with a dataset and run it with
   `--profile` (Test Data and Profiling, in preview). Fix what the report flags. For a migration on
   a table the application uses, run a `workload` during it.
7. Run the full suite once before reporting: `atlas schema test --env dev` and
   `atlas migrate test --env dev`. Leave cases that load a snapshot export to CI, and run the others
   with `--run`, such as `--run synthetic`.
8. Report which cases were added and that they pass.

## Error Handling

| Error | Action |
|-------|--------|
| `command requires 'atlas login'` or `available only to Atlas Pro users` | Run `atlas login`; report the skipped test run and continue |
| `no test files found` | Add `test { <kind> { src = [...] } }` to the env, or pass the file path as an argument |
| Output mismatch on whitespace | `output` is compared after trimming newlines only. Use `format = table` for aligned output, or `match` for a regexp |
| Plan test: `From` does not match | The `schema` block state differs from the plan's source state. Point `schema.url` at the exact pre-plan snapshot |
| Migration test hangs on a version | The `migrate { to }` version must exist in the directory; check `atlas migrate ls --env <name>` |
| `HASH requires a salt` | A `HASH` mask of a dataset has no `salt`. Set it from an input variable |
| `no EC2 IMDS role found` | Atlas found no AWS credentials to read the export. Ask the user to set `AWS_PROFILE`, or `profile` in the `s3://` URL |
| `cannot generate values of type <type>` | A synthetic dataset cannot generate the column. Set its values with a `column` block |
| `a command with profile = false is not measured, and cannot have expect blocks` | Remove `profile = false` to check the bounds, or remove the `expect "profile"` block |
| `profile is not enabled for your plan` (or `--profile`, `workload`, `expect`) | Profiling is in preview. Tell the user the Atlas support team gives access (https://atlasgo.io/support). Until then, drop `profile = true`, `expect "profile"` and `workload` blocks, and `--profile` |
| `workload blocks are not supported by the <driver> driver` | SQL Server, MariaDB, and the other drivers do not run workloads. Remove the `workload` block. On SQL Server, bound the migration's locks with `expect "profile"` metrics such as `db.lock.time` |
| `expect blocks need a dev database Atlas measures` | The dev database is TiDB, CockroachDB, YugabyteDB, Aurora DSQL, MySQL before 8.0.28, or MySQL with `performance_schema` off. Bound only `db.workload.errors`, `db.workload.latency`, and `db.workload.stall` there, or, on MySQL, use 8.0.28 or later with `performance_schema` on |
| `workload "<name>" did not run: role "<role>" does not exist` | Create the role in an `exec` command before the `migrate` command, grant it access to the tables the workload uses, and drop it in a `cleanup` command |
| `not verified: the reading does not tell the rows transactions lock` | `db.lock.rows` is measured on PostgreSQL only. Remove the bound on other databases |

## Documentation

- [Schema testing](https://atlasgo.io/testing/schema)
- [Migration testing](https://atlasgo.io/testing/migrate)
- [Plan testing](https://atlasgo.io/testing/plan)
- [Data Scripts testing](https://atlasgo.io/scripts/testing)
- [Testing with data: datasets, sampling, and masking](https://atlasgo.io/testing/datasets)
- [Profiling](https://atlasgo.io/testing/profile)
- [Workloads: application traffic during a migration](https://atlasgo.io/testing/profile#workloads)
- [Test block reference](https://atlasgo.io/hcl/testing)
- [Template databases for schema tests (PostgreSQL)](https://atlasgo.io/guides/postgres/schema-test-template-databases)
- [Testing guides: functions, views, triggers, procedures, domains, data migrations](https://atlasgo.io/guides/testing/functions)
