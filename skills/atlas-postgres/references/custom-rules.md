# Custom Lint Rules on PostgreSQL

Lint runs Atlas's built-in analyzers (`references/migrations.md`). When no analyzer covers a check, or
the user states a convention, write a custom rule in Atlas's HCL rule language. A rule can check any
attribute of any object Atlas inspects, and `atlas schema lint` and `atlas migrate lint` enforce it on
every change (https://atlasgo.io/lint/rules). Lint needs `atlas login`. If `atlas whoami` shows no
login, ask the user to run `atlas login`; a user without an account can start a free trial with it.

## The Rule Language

Rules live in `.rule.hcl` files. The language reference is https://atlasgo.io/hcl/rule.

- `predicate "<kind>" "<name>"` is a reusable condition on one kind of object, referenced as
  `predicate.<kind>.<name>`. Each block inside it names an attribute and compares it with `eq`, `ne`,
  `lt`, `le`, `gt`, `ge`, `eq_fold`, `contains`, `contains_fold`, `in`, or `match` (a regular
  expression).
- `not`, `or`, and `and` combine conditions. `all`, `any`, `exists`, and `count` quantify over child
  objects, such as the columns of a table.
- `condition` takes an HCL expression over `self`, the current object, for checks the operators cannot
  express: `primary_key { condition = self != null }`.
- `variable` blocks parameterize a predicate, and the caller passes values with `vars = { ... }`, or
  as the third argument of `call(predicate.<kind>.<name>, self, { ... })` inside a `condition`.
- `rule "schema" "<name>"` checks the whole desired schema. `rule "migrate" "<name>"` checks only what
  the analyzed migrations change, wrapped in `add`, `drop`, `modify`, or `rename` blocks. Both need a
  `description`, which appears in the report.
- Inside a rule, nested blocks walk the objects, such as `table { column { ... } }`. `match` filters
  them, and `assert` applies a predicate and reports its `message` when the predicate is false.
  `${self.name}` and `${self.table.name}` interpolate into messages.
- A predicate can call itself to follow foreign keys, role memberships, grants, or dependencies to any
  depth, and a loop is false. `fact` blocks collect values once per run, rules read them on the schema
  before the change as `before.schema.<name>`, and `${path}` in a message prints the chain behind a
  violation. The `atlas` skill's `references/lint.md` covers them, with their errors.

## What a Rule Can Check

The attributes PostgreSQL objects expose to predicates, and the child objects a predicate or rule can
walk into (https://atlasgo.io/hcl/rule#predicate):

| Object | Attributes | Child objects |
|--------|------------|---------------|
| `schema` | `name`, `comment` | `table`, `view`, `function`, `procedure`, `permission`, `policy` |
| `table` | `name`, `comment`, `schema`, `primary_key`, `row_security_enabled`, `row_security_enforced` | `column`, `index`, `foreign_key`, `check`, `trigger`, `permission`, `policy`, `depends_on`, `dependent` |
| `column` | `name`, `type`, `null`, `default`, `comment`, `primary_key` | `permission` |
| `view` | `name`, `query`, `comment`, `security_barrier`, `security_invoker` | `column`, `index`, `trigger`, `permission`, `depends_on`, `dependent` |
| `index` | `name`, `comment`, `unique`, `type`, `where`, `nulls_distinct` | `part` |
| `foreign_key` | `name`, `comment`, `table`, `ref_table`, `on_update`, `on_delete`, `deferrable`, `initially_deferred` | `column`, `ref_column` |
| `check` | `name`, `expr`, `comment` | |
| `trigger` | `name`, `for`, `event`, `body`, `table`, `view`, `comment`, `deferrable`, `initially_deferred` | `depends_on`, `dependent` |
| `function` | `name`, `schema`, `lang`, `return`, `body`, `comment`, `security`, `volatility`, `strict`, `leakproof`, `parallel` | `arg`, `depends_on`, `dependent` |
| `procedure` | `name`, `schema`, `lang`, `body`, `comment`, `security` | `arg`, `depends_on`, `dependent` |
| `arg` | `name`, `type`, `default`, `mode` | |
| `policy` | `name`, `comment`, `for`, `using`, `check`, `restrictive` | |
| `role`, `user` | `name`, `login`, `superuser`, `create_db`, `create_role`, `inherit`, `replication`, `bypass_rls`, `conn_limit` | `member_of`, `membership`, `permission` |
| `membership` | `inherit`, `set`, `admin`, `role` | |
| `permission` | `grantee`, `privilege`, `grantable`, `schema`, `table`, `view`, `column`, `function`, `procedure` | |

## Examples

From the docs (https://atlasgo.io/lint/rules#examples). Adapt the closest one before writing a rule
from scratch.

Row-level security enabled and enforced on every table:

```hcl
predicate "table" "has_row_security_enabled" {
  row_security_enabled {
    eq  = true
  }
  row_security_enforced {
    eq  = true
  }
}

rule "schema" "ensure-row-security-enabled" {
  description = "All tables must have row security enabled and enforced"
  table {
    assert {
      predicate = predicate.table.has_row_security_enabled
    }
  }
}
```

An index on the columns of every foreign key, which PostgreSQL does not create on its own. The table
predicate takes a variable, and `condition` compares the index parts with an HCL expression:

```hcl
predicate "foreign_key" "columns_are_indexed" {
  table {
    predicate = predicate.table.has_columns_index
    vars = {
      columns = [for c in self.columns: c]
    }
  }
}

predicate "table" "has_columns_index" {
  variable "columns" {
    type = list(string)
  }
  any {
    index {
      condition = alltrue([for p in self.parts : p.expr == null]) && [for p in self.parts : p.column] == var.columns
    }
  }
}

rule "schema" "require-index-fk-columns" {
  description = "Require index on columns used by foreign keys"
  table {
    foreign_key {
      assert {
        predicate = predicate.foreign_key.columns_are_indexed
        message   = "Missing index for columns used by foreign-key ${self.name}"
      }
    }
  }
}
```

Views with invoker security:

```hcl
predicate "view" "security_invoker_enabled" {
  security_invoker {
    eq = true
  }
}

rule "schema" "view-security-invoker" {
  description = "All views must have invoker security"
  view {
    assert {
      predicate = predicate.view.security_invoker_enabled
      message = "view \"${self.name}\" must have invoker security"
    }
  }
}
```

No role with `SUPERUSER`:

```hcl
predicate "role" "not_superuser" {
  superuser {
    eq = false
  }
}

rule "schema" "no-superuser" {
  description = "Roles must not have SUPERUSER privilege"
  role {
    assert {
      predicate = predicate.role.not_superuser
      message   = "role ${self.name} must not have SUPERUSER"
    }
  }
}
```

No grantable table permissions:

```hcl
predicate "permission" "not_grantable" {
  grantable {
    eq = false
  }
}

rule "schema" "no-grantable-perms" {
  description = "Table permissions must not be grantable"
  table {
    permission {
      assert {
        predicate = predicate.permission.not_grantable
        message   = "permission ${self.privilege} on ${self.table.name} must not be grantable"
      }
    }
  }
}
```

A migration rule, reported only for tables the analyzed migrations add:

```hcl
predicate "table" "has_primary_key" {
  primary_key {
    condition = self != null
  }
}

predicate "column" "not_null" {
  null {
    eq = false
  }
}

rule "migrate" "added-table-has-primary-key-and-not-null-columns" {
  description = "Added tables must have a primary key and all columns must be not null"
  add {
    table {
      assert {
        predicate = predicate.table.has_primary_key
        message   = "Added table ${self.name} must have a primary key"
      }
      column {
        assert {
          predicate = predicate.column.not_null
          message   = "Column ${self.name} in added table ${self.table.name} must not be null"
        }
      }
    }
  }
}
```

The docs have more: deferrable triggers and foreign keys, users with a connection limit, admin roles
without `SUPERUSER`, audit and history tables, and comments on PII columns.

## Access and Row-Level Security Rules

Rules over roles, memberships, grants, and row-level security answer access questions on every change.
`member_of` follows every membership, whatever its options:

- Privileges such as `SELECT` pass down a membership that inherits (its `inherit` option).
- Role attributes such as `SUPERUSER` and `BYPASSRLS` pass down no membership: a member has to
  `SET ROLE`, and since PostgreSQL 16, only along grants made `WITH SET`.

So a rule over `member_of` reports every user who might reach the target. For the exact answer, walk
`membership` and check its `inherit` or `set` option at every step. Each rule below is from the docs
(https://atlasgo.io/lint/rules#examples), with the message it printed.

No user reaches a superuser role through its memberships, however many away:

```hcl
predicate "role" "reaches_superuser" {
  or {
    superuser {
      eq = true
    }
    any {
      member_of {
        predicate = predicate.role.reaches_superuser
      }
    }
  }
}

predicate "user" "no_superuser_reach" {
  not {
    any {
      member_of {
        predicate = predicate.role.reaches_superuser
      }
    }
  }
}

rule "schema" "no-superuser-reach" {
  description = "Users do not reach a superuser role"
  user {
    assert {
      predicate = predicate.user.no_superuser_reach
      message   = "user \"${self.name}\" reaches a superuser role through ${path}"
    }
  }
}
```

```text
user "app" reaches a superuser role through role "analysts" -> role "admins"
```

Only the listed roles and users are superusers. A fact collects them, and a variable lists the allowed
ones:

```hcl
variable "superusers" {
  type    = set(string)
  default = ["postgres"]
}

fact "schema" "superusers" {
  description = "The roles and users with SUPERUSER"
  type        = set(string)
  role {
    match {
      condition = self.superuser
    }
    value = self.name
  }
  user {
    match {
      condition = self.superuser
    }
    value = self.name
  }
}

rule "schema" "known-superusers" {
  description = "Only the listed roles and users are superusers"
  schema {
    assert {
      condition = length(setsubtract(fact.schema.superusers, var.superusers)) == 0
      message   = "unexpected superusers: ${join(", ", setsubtract(fact.schema.superusers, var.superusers))}"
    }
  }
}
```

```text
unexpected superusers: admins, ops
```

Only `support` reads PII. `role` and `user` take a `permission` block, the permissions granted to
them, so one recursive predicate follows memberships and grants to the tables with an `email` column:

```hcl
predicate "table" "pii" {
  any {
    column {
      condition = self.name == "email"
    }
  }
}

predicate "permission" "reads_pii" {
  privilege {
    in = ["SELECT", "ALL"]
  }
  table {
    predicate = predicate.table.pii
  }
}

predicate "role" "reads_pii" {
  or {
    any {
      permission {
        predicate = predicate.permission.reads_pii
      }
    }
    any {
      member_of {
        predicate = predicate.role.reads_pii
      }
    }
  }
}

predicate "user" "reads_pii" {
  or {
    any {
      permission {
        predicate = predicate.permission.reads_pii
      }
    }
    any {
      member_of {
        predicate = predicate.role.reads_pii
      }
    }
  }
}

rule "schema" "pii-readers" {
  description = "Only support reads PII"
  user {
    match {
      condition = self.name != "support"
    }
    assert {
      condition = !call(predicate.user.reads_pii, self)
      message   = "user \"${self.name}\" can read PII through ${path}"
    }
  }
}
```

```text
user "reporting" can read PII through role "analysts" -> role "pii_reader" -> privilege SELECT to "pii_reader" -> table "users" -> column "email"
user "app" can read PII through privilege SELECT to "app" -> table "users" -> column "email"
```

Grants, as rules see them:

- A `permission` predicate takes one block per kind of object a permission is granted on: `schema`,
  `table`, `view`, `column`, `function`, `procedure`. A kind block is false on a grant on another kind,
  so no null guard is needed.
- In a condition, `self` of a permission holds `privilege`, `grantee`, `grantable`, and the granted
  object in the field of its kind. A grant on a column of a view reads the view as `self.column.view`;
  `self.column.table` is set only for a column of a table.
- A role that is a member of a user reaches the grants of that user.
- Grants to `PUBLIC` belong to no role or user, and grants on sequences are not reached.
- A `rule "migrate"` block reaches the permissions of the columns a migration adds or modifies:
  `modify { table { add { column { permission { assert { ... } } } } } }`
  (https://atlasgo.io/lint/rules#added-and-modified-email-columns-must-not-be-granted-postgresql).

No user reaches a role that bypasses row-level security:

```hcl
predicate "role" "bypasses_rls" {
  or {
    bypass_rls {
      eq = true
    }
    any {
      member_of {
        predicate = predicate.role.bypasses_rls
      }
    }
  }
}

predicate "user" "no_rls_bypass" {
  not {
    any {
      member_of {
        predicate = predicate.role.bypasses_rls
      }
    }
  }
}

rule "schema" "no-rls-bypass" {
  description = "Users do not reach a role that bypasses row-level security"
  user {
    assert {
      predicate = predicate.user.no_rls_bypass
      message   = "user \"${self.name}\" reaches a role that bypasses row-level security through ${path}"
    }
  }
}
```

```text
user "reporting" reaches a role that bypasses row-level security through role "analysts" -> role "etl"
```

No change grants new privileges on `payments`. The rule compares the grants with the grants before the
change, so `atlas schema lint` reports nothing: check it with `atlas migrate lint`.

```hcl
fact "schema" "payment_grants" {
  description = "The privileges granted on payments, and to whom"
  type        = set(string)
  table {
    match {
      condition = self.name == "payments"
    }
    permission {
      value = "${self.privilege} to ${self.grantee}"
    }
  }
}

rule "schema" "payment-grants" {
  description = "A change does not grant new privileges on payments"
  schema {
    assert {
      condition = length(setsubtract(fact.schema.payment_grants, before.schema.payment_grants)) == 0
      message   = "new privileges on payments: ${join(", ", setsubtract(fact.schema.payment_grants, before.schema.payment_grants))}"
    }
  }
}
```

```text
new privileges on payments: INSERT to app, SELECT to analysts
```

Tables under `tenants`, however many foreign keys away, enable and force row-level security. Without
`FORCE`, the table owner skips the policies:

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

predicate "table" "row_security" {
  row_security_enabled {
    eq = true
  }
  row_security_enforced {
    eq = true
  }
}

rule "schema" "tenant-rls" {
  description = "Tables under tenants have row-level security, enabled and forced"
  table {
    match {
      condition = self.name != "tenants" && call(predicate.table.under_tenants, self)
    }
    assert {
      predicate = predicate.table.row_security
      message   = "table \"${self.name}\" reaches tenants through ${path}, but its row-level security is not enabled and forced"
    }
  }
}
```

```text
table "tasks" reaches tenants through foreign key "tasks_project" -> table "projects" -> foreign key "projects_tenant" -> table "tenants", but its row-level security is not enabled and forced
```

Tables with policies enable row-level security. PostgreSQL ignores the policies of a table that does
not:

```hcl
predicate "table" "has_policy" {
  any {
    policy {
      condition = self.name != ""
    }
  }
}

predicate "table" "rls_enabled" {
  row_security_enabled {
    eq = true
  }
}

rule "schema" "policies-need-rls" {
  description = "Tables with policies have row-level security enabled"
  table {
    match {
      predicate = predicate.table.has_policy
    }
    assert {
      predicate = predicate.table.rls_enabled
      message   = "table \"${self.name}\" has policies, but row-level security is not enabled, so PostgreSQL ignores them"
    }
  }
}
```

```text
table "orders" has policies, but row-level security is not enabled, so PostgreSQL ignores them
```

Separation of duties, where no user holds two sets of grants through any of its memberships, calls one
recursive predicate with each set as a variable:
https://atlasgo.io/lint/rules#no-user-can-both-write-payments-and-approve-refunds-postgresql.

## Wire and Run

Add the rule files to `atlas.hcl`, globally or inside an env (https://atlasgo.io/lint/rules):

```hcl
lint {
  rule "hcl" "custom-rules" {
    src = ["schema.rule.hcl"]
  }
}
```

- The `rule "hcl"` block also takes `vars`, which set the rule file's `variable` blocks.
- `atlas schema lint --env <name>` reports every violation in the schema. `atlas migrate lint` reports
  only the violations that the new migrations introduce.
- Check a new rule before relying on it: run `atlas schema lint --env <name>`, and confirm it reports
  the objects that break it and nothing else. A rule that reads `before` reports nothing there: check
  it with `atlas migrate lint` on a migration that introduces a violation.
