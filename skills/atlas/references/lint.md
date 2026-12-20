# Linting Reference (`atlas migrate lint`, `atlas schema lint`)

Atlas lints changes before they run. `migrate lint` analyzes migration files for destructive changes,
backward-incompatible changes, data-dependent changes, table locks, naming violations, and custom
rules, and it exits non-zero on errors so CI blocks the change. `schema lint` runs the same policy
rules against the whole desired schema.

| Command | Analyzes | Reports |
|---------|----------|---------|
| `atlas migrate lint --env <name>` | The new migration files: those not yet pushed to the registry, or with `--latest N` / `--git-base` the files those flags select | Only findings introduced by those files |
| `atlas schema lint --env <name>` | The entire desired schema | Every finding in the schema |

Use `migrate lint` in the versioned workflow and in CI. Use `schema lint` to audit an existing schema
against policy. Run `atlas login` before linting; a user without an account can start a free trial
with it.

## Running `migrate lint`

```bash
atlas migrate lint --env <name>                     # registry project: files not yet pushed to the registry
atlas migrate lint --env <name> --base atlas://<repo>  # the same, naming the repo (several repos match)
atlas migrate lint --env <name> --latest 1          # the newest N migration files (local development)
atlas migrate lint --env <name> --git-base master   # no registry: files added since the git base branch
atlas migrate lint --env <name> -w                  # any of the above: open the report in the browser
atlas migrate lint --env <name> --format '{{ json . }}'   # any of the above: machine-readable report
```

Changeset detection picks which files to analyze. Read `atlas.hcl` first and use the case that
matches the project:

1. Registry comparison (most projects): the directory is pushed to the Atlas Registry. Atlas finds the
   registry repo whose files match the local directory and compares with its latest pushed state; no
   flag or git configuration needed. When more than one repo matches, for example a copy of the project
   or an empty repo, it asks which one, and a CI run fails on the question. Pass `--base atlas://<repo>`
   to name the repo.
2. `--latest N`: the last N files by version. For local development, just pass `--latest 1`; no
   configuration needed.
3. `--git-base <branch>` (plus `--git-dir <path>` when the directory is not the repo root): files added
   on the current branch compared with the base branch. Only for projects that do not push to the
   registry.

The equivalent `atlas.hcl` settings:

```hcl
# Registry project: nothing to configure for lint (to name the repo, pass --base atlas://<repo>).
env "ci" {
  migration {
    dir = "file://migrations"
    repo {
      name = "app"
    }
  }
}

# No registry: compare with the git base branch.
env "ci" {
  lint {
    git {
      base = "master"
      dir  = "<path>"   # optional working directory for git
    }
  }
}
```

`migrate lint` needs a dev database (`dev` in the env or `--dev-url`) to replay the files. The dev
URL scope must match the project (see `SKILL.md`, Dev Database).

## Built-in Analyzers

Each analyzer owns a family of check codes. The report prints the code and a link to its doc.

| Analyzer | Codes | Detects | Default |
|----------|-------|---------|---------|
| Destructive changes | `DS101`-`DS103` | Dropping schemas, tables, non-virtual columns | Error |
| Constraint drops | `CD101`-`CD103` | Dropping foreign-key, check, or primary-key constraints | Warning |
| Data-dependent changes | `MF101`-`MF104` | Changes that may fail on existing data: unique index on a populated column, NOT NULL column without a default | Warning |
| Backward-incompatible changes | `BC101`-`BC104` | Renaming or dropping tables and columns that running code still uses | Warning |
| Non-linear changes | (no code) | Files added out of order, or edited after they were pushed | Warning |
| Table locks and rebuilds (MySQL) | `MY101`-`MY148` | ALTERs that lock or copy the table | Warning |
| Concurrent index policy (PostgreSQL) | `PG101`-`PG109` | Index changes without `CONCURRENTLY`, missing `atlas:txmode none`, constraint creation that takes `ACCESS EXCLUSIVE` | Warning |
| Blocking changes (PostgreSQL) | `PG301`-`PG320` | Type changes that rewrite the table, volatile defaults, constraints that scan the whole table, replication and autovacuum settings | Warning |
| Transaction safety | `TX101`, `TX201` | Statements that cannot run in one transaction (`TX101`), and `BEGIN`/`COMMIT` in a file that Atlas already wraps in a transaction (`TX201`) | Warning |
| Naming conventions | `NM101`-`NM106` | Names that violate the configured pattern | Warning |
| Ownership policy | `OW101`, `OW102` | Changes to objects the author's team does not own | Warning |
| SQL injection | `SA101` | Unsafe string concatenation in functions and procedures | Warning |
| Vulnerable extensions | per CVE | Installed extensions with a published CVE | Warning |
| Statement rules | per rule | Custom regex rules over raw statements | As configured |

The full catalog, with an example and a fix for every code, is at https://atlasgo.io/lint/analyzers.

## Configuring Lint Policy

The `lint` block in `atlas.hcl` sets policy globally or per environment. An env-level block inherits
and overrides the global one.

```hcl
lint {
  # Declarative workflow: when "schema apply" needs manual approval.
  # ERROR: only when the lint report has errors. WARNING: on warnings too. ALWAYS (default).
  review = ERROR

  destructive {
    error = false            # report drops as warnings instead of failing
    force = true             # developers cannot override with nolint
    allow_table  { match = "drop_.+" }   # deprecation workflow: tables renamed drop_* may be dropped
    allow_column { match = "drop_.+" }
  }

  data_depend  { error = true }
  incompatible {
    error = true
    drop_column { message = "deprecate ${self.table.name}.${self.name} in the application first" }
  }
  non_linear   {
    error   = true
    on_edit = WARN           # relax non-linear errors when editing the latest file
  }

  naming {
    match   = "^[a-z_]+$"
    message = "must be snake_case"
    index {
      match   = "^[a-z_]+_idx$"
      message = "indexes end with _idx"
    }
  }

  # Per-check overrides.
  check "PG301" { error = true }
  check "DS102" { skip = true }

  # Custom rules written in HCL (see below).
  rule "hcl" "policy" {
    src = ["schema.rule.hcl"]
  }

  # Custom report format.
  format = <<EOS
{{- range $f := .Files }}{{ json $f }}{{ end }}
EOS
}
```

`review = ERROR` also gates `atlas schema apply`: the apply auto-approves when the plan lints clean
and asks for approval when the linter reports an error.

## Silencing a Finding

Annotate the statement with `-- atlas:nolint` to exclude it from analysis. Prefer fixing the change.
Never add `nolint` without telling the user why the finding is a false positive.

```sql
-- All analyzers, this statement:
-- atlas:nolint
ALTER TABLE t1 DROP COLUMN c1;

-- One analyzer, by name:
-- atlas:nolint destructive
ALTER TABLE t2 DROP COLUMN c2;

-- One check, by code:
-- atlas:nolint DS103
ALTER TABLE t3 DROP COLUMN c3;
```

Never put a comment after the directive on the same line: Atlas reads the rest of the line as analyzer
names and codes, so `-- atlas:nolint -- reason` no longer skips all analyzers. A directive at the top
of the file, followed by an empty line, applies to the whole file. `destructive { force = true }`
disables `nolint` for destructive checks.

## Custom Rules

Custom rules are HCL files with the `.rule.hcl` extension. Three blocks: `predicate` defines a reusable
condition, `rule "schema"` applies to the desired schema (reported by both `schema lint` and
`migrate lint`), and `rule "migrate"` applies to the change itself (`migrate lint` only). Reference:
https://atlasgo.io/hcl/rule.

```hcl
# schema.rule.hcl

# A predicate: true when a column is NOT NULL or has a default.
predicate "column" "not_null_or_have_default" {
  or {
    default { ne = null }
    null    { eq = false }
  }
}

# Schema rule: applies to every column in the schema.
rule "schema" "disallow-null-columns" {
  description = "require columns to be not null or have a default value"
  table {
    column {
      assert {
        predicate = predicate.column.not_null_or_have_default
        message   = "column ${self.name} must be not null or have a default value"
      }
    }
  }
}

# Migration rule: applies only to tables added by the analyzed migrations.
rule "migrate" "disallow-add-table-with-null-columns" {
  description = "disallow adding tables with null columns"
  add {
    table {
      column {
        assert {
          predicate = predicate.column.not_null_or_have_default
          message   = "column ${self.name} must be not null or have a default value"
        }
      }
    }
  }
}
```

- `predicate "<type>" "<name>"`: `type` is an object kind of the driver (`table`, `column`, `index`,
  `foreign_key`, `function`, `trigger`, `policy`, `role`, `user`, `permission`, ...). Reference it as
  `predicate.<type>.<name>`. Predicates can take arguments through `variable` blocks.
- `rule "schema" "<name>"` and `rule "migrate" "<name>"`: `description` is required and appears in the
  report. Nested blocks traverse the schema (`table { column { ... } }`) or the change
  (`add { table { ... } }`, `modify`, `drop`). Inside, `match` filters and `assert` checks.
- `self` is the current object; `${self.name}`, `${self.table.name}`, `${self.schema.name}` interpolate.
- Attribute blocks such as `name`, `null`, and `default` take operators (`eq`, `ne`, `match`, ...).
  A table's `primary_key` and `schema` are objects and take only `condition` or `predicate`
  (https://atlasgo.io/hcl/rule#predicate.table).
- `assert` takes a `predicate`, `vars` for the predicate's variables, and a `message`. A check over child
  objects, such as `any { column { ... } }`, goes in a predicate, never directly in `assert`.
- `match` and `assert` can take a `condition` instead of a `predicate`, an HCL expression such as
  `self.comment != null`. A predicate's body and its `and`, `or`, and `not` blocks take one too.
  `call(predicate.<type>.<name>, self)` evaluates a predicate inside a `condition`, and a third
  argument sets its variables:
  `call(predicate.user.holds, self, { grantees = fact.schema.payment_writers })`.
- The child block of `any`, `all`, and `count` takes a `condition` or a `predicate`, and nothing else:
  a block next to them, such as `ref_table { ... }` in `any { foreign_key { ... } }`, is not
  evaluated. Write the check in the condition with `self` fields and `call()`, or name a predicate.
- A block whose object is missing, such as `primary_key` on a table without one, runs its condition
  with `self` set to `null`.
- `self.on_delete` and `self.on_update` hold the actions of a foreign key, and an action that is not
  set reads `NO ACTION`. One condition follows the cascades of a delete:
  `condition = self.on_delete == "CASCADE" && call(predicate.table.deleted_with_users, self.ref_table)`.
- A predicate can call itself, directly or through other predicates, to follow foreign keys
  (`ref_table`), role memberships (`member_of`, `membership`), grants (`permission`), or dependencies
  (`depends_on`, `dependent`) to any depth. A call that comes back to a running call of the same
  predicate, object, and variables is a loop, and is false, so recursion finishes on schemas with
  cycles. Don't track visited objects in a variable: a variable that changes on every call never
  repeats a call.
- A `fact "schema" "<name>"` block collects a value from every object it matches, once per run. Its
  `type` is a list, a set, or a map of lists or sets, and `key` groups a map. Rules, predicates, and
  other facts read it as `fact.schema.<name>`. Rules read it on the schema before the change as
  `before.schema.<name>`: `migrate lint` and `schema plan` set that schema, and `schema lint` has
  none. A fact cannot read `before`, and `rule "migrate"` blocks cannot read facts.
- `atlas schema lint --format '{{ json .Facts }}'` prints what each fact collected, keyed by the name
  of the `rule "hcl"` block that loads its file, then by type and name. Use it to check a fact before
  a rule reads it.
- `${path}` in a `message` prints the chain of objects that explains the violation, such as
  `foreign key "tasks_project" -> table "projects"`. The JSON output carries it as `Path`.
- `role` and `user` take a `permission` block, the permissions granted to them. A `permission`
  predicate takes `schema`, `table`, `view`, `column`, `function`, and `procedure` blocks for the
  object it is granted on, and each is false on a grant on another kind. In a condition, a grant on a
  column of a view reads the view as `self.column.view`, not `self.column.table`.

Two common policies, a primary key on every table and a required column:

```hcl
predicate "table" "has_primary_key" {
  primary_key {
    condition = self != null
  }
}

predicate "table" "has_column" {
  variable "name" {
    type = string
  }
  any {
    column {
      condition = self.name == var.name
    }
  }
}

rule "schema" "table-has-primary-key" {
  description = "every table must have a primary key"
  table {
    assert {
      predicate = predicate.table.has_primary_key
      message   = "table ${self.name} must have a primary key"
    }
  }
}

rule "schema" "id-column-required" {
  description = "table must have an 'id' column"
  table {
    assert {
      predicate = predicate.table.has_column
      vars      = { name = "id" }
      message   = "table ${self.name} is missing an 'id' column"
    }
  }
}
```

A recursive rule: every table that reaches `tenants` through foreign keys, however many away, has a
`tenant_id` column, and the message names the foreign keys that put it there:

```hcl
predicate "table" "under_tenants" {
  or {
    name {
      eq = "tenants"
    }
    any {
      foreign_key {
        predicate = predicate.foreign_key.to_tenants
      }
    }
  }
}

predicate "foreign_key" "to_tenants" {
  ref_table {
    predicate = predicate.table.under_tenants
  }
}

predicate "table" "has_tenant_id" {
  any {
    column {
      condition = self.name == "tenant_id"
    }
  }
}

rule "schema" "tenant-id" {
  description = "Tables under tenants carry tenant_id"
  table {
    match {
      condition = self.name != "tenants" && call(predicate.table.under_tenants, self)
    }
    assert {
      predicate = predicate.table.has_tenant_id
      message   = "table \"${self.name}\" reaches tenants through ${path}, but has no tenant_id column"
    }
  }
}
```

Wire the file in with `lint { rule "hcl" "<name>" { src = ["schema.rule.hcl"] } }`, globally or per
env, then run `migrate lint` or `schema lint`. Examples for columns, foreign keys, functions, audit
tables, RLS, security invoker views, roles, and permissions: https://atlasgo.io/lint/rules. Recursion,
facts, and the schema before the change: https://atlasgo.io/lint/rules#recursive-predicates.

### Rule Patterns

Turn a stated convention into a rule with the pattern that matches it, and adapt the closest example
at https://atlasgo.io/lint/rules#examples:

| Convention | Pattern |
|------------|---------|
| Objects agree across the schema, such as one type per column name | A `map(set(string))` fact with `key` and `value`, and an `assert` on each object that reads `fact.schema.<name>[key]` |
| A property of the whole schema, such as no duplicate indexes or only listed superusers | A fact, and one `schema { assert { condition = ... } }` over it with `alltrue`, `setsubtract`, or a `for` expression |
| A new convention that existing objects break | A ratchet: `match` only the objects that are not in `before.schema.<name>`, so legacy objects pass and new violations fail |
| A change must not grant more, such as new privileges on a sensitive table | `setsubtract(fact.schema.<name>, before.schema.<name>)` in a `schema` assertion |
| Reachability: tables under a root table, views on a deprecated table, users that reach a role | A recursive predicate over `ref_table`, `depends_on`, or `member_of`, with `${path}` in the message |
| Who can read or write an object, through memberships and grants | A recursive `role` and `user` predicate over `permission`, with a kind block such as `table`, and over `member_of` |
| One recursive predicate with several targets, such as separation of duties | A predicate `variable`, set with `vars` or with the third argument of `call()` |

The ratchet, for a schema where some tables already have no primary key:

```hcl
fact "schema" "tables_without_pk" {
  description = "The tables that have no primary key"
  type        = set(string)
  table {
    match {
      condition = self.primary_key == null
    }
    value = self.name
  }
}

rule "schema" "pk-ratchet" {
  description = "Tables without a primary key do not grow in number"
  table {
    match {
      condition = !contains(before.schema.tables_without_pk, self.name)
    }
    assert {
      condition = self.primary_key != null
      message   = "table \"${self.name}\" has no primary key, and it had one or did not exist before"
    }
  }
}
```

- To test that an object has any child of a kind, use a condition that every child meets:
  `any { foreign_key { condition = self.ref_table != null } }`, or
  `any { policy { condition = self.name != "" } }`.
- A missing object is `null` (`self.primary_key == null`), and a boolean field reads directly
  (`match { condition = self.superuser }`).
- Conditions and messages take HCL functions such as `length`, `contains`, `setsubtract`, `alltrue`,
  `join`, and `try`, and `for` expressions.
- Check a new rule before reporting it done: run `atlas schema lint --env <name>`, and confirm it
  reports exactly the objects that break the rule. A rule that reads `before` reports nothing in
  `schema lint`: check it with `atlas migrate lint` on a migration that introduces a violation.
- When a ratchet lets existing objects stay as they are, name them to the user.

## Agent Workflow: Lint Failed

1. Read the code and message. `--format '{{ json . }}'` gives structured output (with `--latest 1`
   locally; no extra flag in CI when the directory is in the registry).
2. Decide whether the finding is real:
   - Destructive (`DS*`): confirm with the user. Prefer a deprecation step (rename to `drop_*`, drop
     later) or a backup.
   - Data-dependent (`MF*`): add a default, backfill first, or split into two migrations.
   - Backward-incompatible (`BC*`): coordinate the rename with application code, or add and migrate
     instead of renaming.
   - Concurrent index (`PG101`-`PG109`): use `CREATE INDEX CONCURRENTLY` and add
     `-- atlas:txmode none` at the top of the file.
   - Naming (`NM*`) and custom rules: rename to match the policy.
   - A custom rule message with a chain (`through foreign key "x" -> table "y"`) names the edges that
     put the object in the rule's scope. Fix the object, or the edge if it is the mistake.
3. Fix the migration file (unapplied only), then `atlas migrate hash --env <name>` and re-lint.
4. If the change is applied already, write a new corrective migration instead.
5. Use `-- atlas:nolint <code>` only with the user's approval, and say so in the summary.

## Error Handling

| Error | Action |
|-------|--------|
| `checksum mismatch` | The directory was edited by hand. Run `atlas migrate hash --env <name>` |
| Lint exits 1 with no findings printed | Run with `-w` or `--format '{{ json . }}'` to see the full report |
| `--git-base` finds no files | The branch has no new files, or `dir` is wrong. Use `--latest 1` locally |
| Custom rule fails to parse | Check the `.rule.hcl` extension, the `predicate.<type>.<name>` reference, and that `description` is set |
| `either condition or predicate must be set in primary_key block` | `primary_key` takes `condition = self != null`, not `ne = null` (Custom Rules) |
| `missing required attribute predicate` in an `assert` block | Move the `any` or `all` check into a predicate and reference it from `assert` (Custom Rules) |
| `predicate <type>.<name> depends on itself through not, count or call` | The recursion passes through `not`, `count`, or `call()`. Write the recursive predicate without them, and negate or count its result where it is used (Custom Rules) |
| `more than 10000 nested predicate calls` | A variable changes on every recursive call, such as a counter or a list of visited objects. Remove it: the loop check ends the walk (Custom Rules) |
| `undefined self attribute "<name>"` | The object of that block has no such field. On a grant on a column of a view, read `self.column.view`, not `self.column.table` (Custom Rules) |
| A check in the child of `any`, `all`, or `count` never fails, and the editor shows `Blocks of type "<name>" are not expected here` | Only `condition` and `predicate` are evaluated there. Move the check into the condition, or into a predicate (Custom Rules) |
| `expected a policy predicate, but got table`, or another pair of kinds | `call()` got an object of another kind than the predicate. Pass an object of the predicate's kind, such as `self.ref_table` for a table predicate |
| A rule that compares `on_delete` or `on_update` with `""` matches nothing | An action that is not set reads `NO ACTION`. Compare with `NO ACTION` (Custom Rules) |
| A rule that reads `before` reports nothing | `atlas schema lint` has no schema before the change. Check the rule with `atlas migrate lint` on a migration that introduces a violation (Rule Patterns) |
| `command requires 'atlas login'` | Run `atlas login` |

## Documentation

- [Migration linting](https://atlasgo.io/versioned/lint)
- [Analyzers and check codes](https://atlasgo.io/lint/analyzers)
- [Custom linting rules](https://atlasgo.io/lint/rules)
- [Rule language reference](https://atlasgo.io/hcl/rule)
- [Lint block in atlas.hcl](https://atlasgo.io/atlas-schema/projects#configure-migration-linting)
- [Destructive change policy](https://atlasgo.io/guides/destructive-change-policy)
- [Review policy for schema apply](https://atlasgo.io/declarative/apply#review-policy)
