# IntelliSense and syntax coloring plan

Status: proposed 2026-12-23; S1 to S4 done. It answers gossms's
`docs/intellisense-plan.md` (uncommitted there on 2026-12-23; its W1 is in the
working tree) for PostgreSQL. What completion does today is in
[decisions.md](decisions.md) § Highlighting and § Completion.

The gaps were reproduced against the provider (its test fixture, cursor at
`|`), not in the built binary. The SQL facts were run on pg15 and pg18.

## gossms's steps here

| gossms | Here |
|---|---|
| W1 variables, parameters, `@@` globals | Adapted, larger: PL/pgSQL names are bare words inside a body that completion does not enter (S5, S6). No `@@` counterpart; `SHOW`/`SET` parameters are S8 |
| W2 JOIN conditions from foreign keys | Applies (S2) |
| W3 `EXEC` parameters | Applies as `CALL` and named arguments (S3) |
| W4a `*` expansion, W4b INSERT column list | Applies (S4) |
| W5 scalar UDFs in routine bodies | n/a as written: functions are already offered in every expression. The need here is the body itself (S5) and type positions (S7) |
| W6 bracket matching | Applies (S9); the tuikit hook is shared |
| W7 unknown-object marking | Not planned (below) |

## Steps, in order

- **S1. Wrong answers. Done 2026-12-23.** `sqlparse/position.go` holds what a
  query's names mean at one offset; `decisions.md` § Completion has the rule.
- **S2. JOIN conditions from foreign keys. Done 2026-12-23.** After `JOIN
  items i ON`, `i.order_id = o.id` comes first (`completion_joins.go`, pgmo
  `Catalog.ForeignKeys`); `decisions.md` § Completion has the rules.
- **S3. `CALL` and named arguments. Done 2026-12-23.** `CALL` offers
  procedures, a call's argument its parameters as `name => `
  (`completion_arguments.go`, `sqlparse/call.go`, pgmo
  `CatalogRoutine.Arguments`); `decisions.md` § Completion has the rules.
- **S4. Column-list expansion. Done 2026-12-23.** Ctrl+Space right after
  `SELECT *` or `o.*` writes the columns out, and `INSERT INTO t (` offers "all
  columns" first (`completion_expand.go`, `sqlparse/star.go`, pgmo
  `CatalogColumn.Identity` and `.Generated`); `decisions.md` § Completion has
  the rules.
- **S5. Completion inside routine bodies.** The largest gap: in a query tab
  nothing is offered between the `$$` of a `CREATE FUNCTION`, `CREATE
  PROCEDURE` or `DO`, though the body has been coloured as code since
  2026-12-23. The New Function/Procedure body editor does complete.
  - Reuse `sqledit/body.go`'s recognition; move it where `sqlparse` can use it
    rather than writing a second one. `sqltext.Next`, the executor and
    Ctrl+Enter keep the body as one token.
  - Complete `sql` and `plpgsql` bodies only; other languages offer nothing.
  - In PL/pgSQL a statement also starts after `BEGIN`, `THEN`, `ELSE` and
    `LOOP`; offer its own statement words there (`IF`, `RAISE`, `PERFORM`,
    `RETURN QUERY`).
- **S6. PL/pgSQL names** (needs S5). The routine's parameters, the `DECLARE`d
  names above the cursor, `FOR` loop variables, `FOUND`, `SQLSTATE` and
  `SQLERRM` (exception handlers only), and in a trigger function `NEW`, `OLD`
  and `TG_*`.
  - Block scope: an inner `DECLARE` ends with its `END`.
  - `rec.` completes for `t%ROWTYPE`; a plain `record` offers nothing. `NEW.`
    has no known table, so it offers nothing.
  - In the New Function/Procedure dialog the parameters come from its own
    arguments field, not the text.
- **S7. DDL positions.** Known in `open-threads.md`; the snapshot already
  holds what most of them need.
  - `CREATE INDEX ON |`, `GRANT SELECT ON |`, `REFRESH MATERIALIZED VIEW |`,
    `DROP VIEW |`, `DROP FUNCTION |` and `COPY |` offer stray keywords or
    functions: offer the objects of that kind. `DROP TABLE |` offers views
    and functions too.
  - Columns: `ALTER TABLE t ALTER|DROP|RENAME COLUMN |`, `CREATE INDEX … ON
    t (|`.
  - Types, today only after `::`: `CAST(x AS |`, `ADD COLUMN x |`, `CREATE
    TABLE t (a |`, `DROP TYPE |`, a routine's arguments and `RETURNS |`.
  - `DROP FUNCTION` needs argument types when overloaded: use S3's.
- **S8. Configuration parameters.** `SET |`, `SHOW |`, `RESET |` and `ALTER
  SYSTEM|DATABASE|ROLE … SET |` offer nothing. Offer `pg_settings` names (372
  on pg15, 416 on pg18), and after `=`/`TO` an enum's or boolean's values.
  Read per server, on first use.
- **S9. Bracket matching.** Highlight the partner of the `()`, `[]`,
  `CASE`/`END` or dollar-quote delimiter at the caret, and `BEGIN`/`IF`/`LOOP`
  with its `END` in a PL/pgSQL body. A bare `BEGIN` in a script is a
  transaction and has no partner. Strings and comments are skipped.
  - tuikit: a general match hook and a palette style, one design for gossms
    and pgms. Announce it first, and check every theme.

## Smaller, as they come up

- `old.`/`new.` after `RETURNING` offer nothing. pg18 only: pg15 refuses them.
- A body whose `LANGUAGE` follows it is coloured, and in S5 completed, as
  PL/pgSQL. Both need one look ahead to the statement's end.
- The query tab's own temporary tables: they need its session, not the pool.

## Not planned

- **Unknown-object marking** (gossms W7): a stale snapshot, a script that
  creates what it then reads, temporary tables and a changed `search_path`
  would all be marked wrongly, and the server's error already gives a position.
- **Snippets and signature popups**, for gossms's reasons; S3 covers the need.
- **Values inside string literals** (enum labels in `status = '|`): completion
  offers nothing in a literal, and typing prose there would open popups.

## For every step

- Reproduce the gap in the built binary first. Ambiguous context offers
  nothing; names stay exact.
- Where gossms has done the step, port its mechanism and names; only the
  PostgreSQL part is new. S2, S3, S4 and S9 are the shared ones.
- Run new catalog SQL on pg15 and pg18. pgmo and tuikit additions come before
  the pgms code that uses them.
- Add provider tests and fuzz seeds, then drive the binary in tmux
  ([verification.md](verification.md)); S2, S3, S4 and S8 on a lab cluster too.
- S5 and S6 must not make a keystroke lex the whole script: measure against
  `sqlparse.SpanCache`'s figures in `open-threads.md`.
- Update F1 help for visible changes and close the matching `open-threads.md`
  entry. Each step ships alone.
