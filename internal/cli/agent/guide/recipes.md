### Check a connection

```bash
pgms profile list
pgms profile test dev -o json
```

`profile test` connects as every command will and reports the server
version, the role it logged in as and where the password came from
(`profile`, `env:<VAR>`, `stdin`, the password file, the service file).

### Read data

```bash
pgms data top -p dev sales.orders --rows 20 --columns id,ordered_at,total --order-by "ordered_at DESC"
pgms data count -p dev sales.orders --where "ordered_at >= '2026-01-01'"
pgms data profile -p dev sales.customers --top-values 5
pgms query run -p dev --file - -o json <<'SQL'
SELECT o.id, o.ordered_at, c.email
FROM sales.orders o JOIN sales.customers c ON c.id = o.customer_id
ORDER BY o.ordered_at DESC
LIMIT 20;
SQL
```

Select the columns and rows you need: the output is capped, and a `LIMIT`
costs the server less than `--max-rows`. `--where` and `--order-by` must
leave one read SELECT (exit 7 otherwise); `data profile` gives null counts,
distinct counts, min/max and lengths per column; joins need `query run`. A function the classifier does not
know as a built-in read makes the script `write`: run `query classify` to
see which, and ask before raising `--allow`.

### Change data safely

```bash
pgms query classify --file fix.sql
pgms query run -p dev --file fix.sql --allow write --dry-run
pgms query run -p dev --file fix.sql --allow write --transaction rollback -o json
pgms query run -p dev --file fix.sql --allow write --max-rows-affected 10
```

`--transaction rollback` runs the whole script in one transaction block and
rolls it back: `rowsAffected` says what the change would touch. PostgreSQL
DDL is transactional, so `--allow ddl --transaction rollback` tries a
migration without keeping it. A script with its own `BEGIN`/`COMMIT`, or a
statement PostgreSQL refuses in a transaction block (`VACUUM`,
`CREATE INDEX CONCURRENTLY`, `CREATE DATABASE`), is refused under
`--transaction` (exit 7). `nextval` is not undone by a rollback.

`--max-rows-affected 10` commits only when at most 10 rows changed, else rolls
back (exit 7). It refuses a script whose changes the server's counts do not
all show: a `DO` or `CALL`, a write in a `WITH`, a table with a trigger, a
rule, a cascading foreign key or a default or `CHECK` calling a function that
may write. `--transaction commit` has no such limit:
check the tables under `--transaction rollback` first.

### Pass values as parameters

```bash
pgms query run -p dev --file by-id.sql --param 1=42:int4 --param 2=2026-01-01:date -o json
```

`--param n=value:type` binds `$n` of a one-statement script: never paste a
value into the SQL. Every `$n` the statement uses needs its `--param`.
Write dates `YYYY-MM-DD`; bind `money` as `numeric` and cast.

### Tune a slow query

```bash
pgms query parse -p dev --file slow.sql
pgms plan estimated -p dev --file slow.sql
pgms plan estimated -p dev --file by-id.sql --param 1=42:int4 --plan-format text
pgms plan actual -p dev --file slow.sql -o json
```

`query parse` and `plan estimated` run nothing and need no `--allow`.
`plan estimated`'s `operators` set ranks the nodes by own cost; `plan
actual` executes each statement under `EXPLAIN ANALYZE` and rolls it back,
adding actual rows, loops and times; `misestimate` flags a row estimate off
by more than 10×. A write under `plan actual` still needs `--allow write`.

### Diagnose a slow server

```bash
pgms monitor waits --interval 10 -p dev
pgms monitor top-queries --top 10 -p dev
pgms monitor blocking -p dev
pgms monitor sessions --active -p dev
```

PostgreSQL keeps no wait totals: `--interval 10` samples the sessions once
a second for 10 seconds and gives the average sessions on each wait. The
`categories` set says where they are: CPU or IO → `top-queries` (`--by
total-time`, `--by blocks-read`), Lock → `monitor blocking`, LWLock or
IPC → contention inside the server. `top-queries` needs pg_stat_statements
in the connection's database (exit 11, naming what is missing); a top
statement's `query` goes to `plan estimated` with its `$n` given as
`--param`. In `monitor blocking` the head (depth 0) is the cause, often a
session idle in transaction: its `xact_ms` says for how long, its `query`
the statement it ran last. Ending it (`monitor kill`, `--allow admin`,
`--confirm` the pid; `--cancel` for its statement only) is the user's
decision: ask first. Without pg_read_all_stats other roles' sessions
show no state, wait or query (warned).

### Export a large result

```bash
pgms query run -p dev --file report.sql --out-file report.csv
pgms query run -p dev --file report.sql -o jsonl --max-rows 0 > rows.jsonl
```

```bash
pgms data export -p dev sales.customers --where "created_at >= '2026-01-01'" --out-file customers.csv
```

`--out-file` streams every row, unclipped, to the file and prints only the
summary; the file appears only when the run succeeded. `data export`
requires it and runs reads only; `.jsonl` keeps types and tells NULL from
an empty string in every case.

```bash
pgms data import -p dev sales.customers --in-file customers.csv --allow write --dry-run
pgms data import -p dev sales.customers --in-file customers.csv --allow write
```

`data import` loads an exported `.csv`, `.tsv` or `.jsonl` with `COPY`, all
or nothing. `--truncate-first` replaces the rows (`--allow ddl`, `--confirm
<table>`); only do it when asked to.

### Find what uses disk

```bash
pgms db list -p dev
pgms db space -p dev --all
pgms db table-sizes -p dev appdb --top 10
```

The first lists every database with its size; `db space` splits each into
tables, indexes, TOAST and the rest; `db table-sizes` ranks the largest
tables, `rows` being the planner's estimate, not a count. Sizes are in MB;
`--unit kb` gives integers. A database the role cannot connect to is a
warning under `--all`, and exit 9 (no CONNECT) or 8 (closed) when named.

### Create, change or drop a database

```bash
pgms db create -p dev scratch --allow admin --dry-run
pgms db set -p dev scratch --option OWNER=app --parameter work_mem=64MB --allow admin
pgms db drop -p dev scratch --confirm scratch --allow admin
```

Only with the user's approval, `--dry-run` first. `db drop` cannot be
undone; `--close-connections` also ends other sessions' work.

### Check what a role may do

```bash
pgms security roles list --type login -p dev
pgms security permissions report_reader -p dev -d sales
pgms security permissions report_reader -p dev -d sales --effective
pgms security role-members readers -p dev
```

A role is the cluster's: there are no separate logins and users. `security
permissions` lists the grants recorded to the role in the connection's
database (`-d`; `--scope server` for databases, tablespaces and
parameters, `--scope all` for every database naming it); what it holds
through a role is not among them — `memberOf` names its roles, ask about
each. `--effective` asks the server what it may do on the database and its
schemas, memberships and ownership resolved. Names match exactly. To change
them, with the user's approval, `--allow admin` and `--dry-run` first:
`security role add-member` and `remove-member` for a membership, `security
grant SELECT --on sales.orders --to report_reader` and `revoke` for a
privilege — a table also needs USAGE on its schema (`--on SCHEMA::sales`).
`--on 'ALL TABLES IN SCHEMA::sales'` covers those that exist, `--on 'DEFAULT
TABLES IN SCHEMA::sales' --for-role owner` those that role creates later.
Read the warnings: a REVOKE succeeds even when PUBLIC or another grantor's
grant leaves the role its privilege.

### Check and change scheduled jobs

```bash
pgms job list --failed-since 2026-12-20 -p dev
pgms job history nightly-vacuum --failed --top 5 -p dev
pgms job set nightly-vacuum --no-active -p dev --allow admin --dry-run
```

The jobs are pg_cron's (exit 11 without it); a role sees only its own, a
superuser every one. `history`'s `message` is the server's error. Times are
UTC. `job create`, `set`, `stop` and `delete` need the user's approval:
`--dry-run` first. No command runs a job now.
