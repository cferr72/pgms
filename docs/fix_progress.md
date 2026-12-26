# Bug hunt: progress

Started 2026-12-26 on `feat/find` (pgms and pgmo). Each fix is its own commit;
newest last. Decisions taken and questions left to the author are at the end.

## Baseline

`gofmt`, `go vet` (also `-tags livedb`), `staticcheck`, `deadcode -test` and
`go test -race ./...` were clean in both repositories before the first fix, and
neither `open-threads.md` recorded a bug.

## Fixed

| # | Repo | Bug | Fix |
|---|---|---|---|
| 1 | pgms | Copy Table failed ("setval: value 0 is out of bounds") when a new table's identity column held only values its sequence cannot reach | only values within the sequence's bounds advance it |
| 2 | pgms | Copy Table lost identity options: START where MINVALUE is below it, a bigint's MAXVALUE equal to smallint's or integer's limit, CACHE | `identityOptions` compares with the column type's own defaults |
| 3 | pgms | Copy Table made a DEFERRABLE primary key a plain one, and dropped INCLUDE / WITHOUT OVERLAPS silently | deferral kept; the other two are reported |
| 4 | pgms | Import File to New Table made a `.jsonl`'s `bit` column `bit(1)` and `"char"` `character(1)`, so the load failed | mapped to `bit varying` and `"char"` |
| 5 | pgms | Copy Table failed on a column whose NOT NULL was added NOT VALID (18) and still has NULLs | the new column allows NULLs, and the result says so |
| 6 | pgms | Export Data and `data export <object>` wrote dates, intervals and floats by the database's settings: a file from a `DMY` database loaded into an `MDY` one swapped day and month silently | the export session pins ISO, `postgres` and exact floats |
| 7 | pgms | Import Data did not warn, as the CLI does, that a one-column CSV cannot tell NULL from `""` | shared warning |
| 8 | pgmo | `TestLiveAutovacuumScoresAndLocks` failed on a busy cluster (a shared catalog scored higher) | it lists the user's tables alone |
| 9 | pgms | The editor read `LOCK TABLE t IN SHARE UPDATE EXCLUSIVE MODE` as two statements: `EXCLUSIVE` was underlined as an unknown table; so was `COLLATION FOR (…)` in a FROM | neither begins a statement or names a table |
| 10 | pgms | Copy As IN (...) List of a `regclass`, `regtype`, `regrole`… column failed when run: the names were read as oids | each value is cast to the column's type |
| 11 | pgms | Suggest Indexes tried indexes on `ctid` and the other system columns, which none can have, and reported them as candidates it could not try | they are left out |

## Decisions taken

- pgmo's `CLAUDE.md` says never to commit; the author's request for this hunt
  asks for a commit per fix, so pgmo is committed to as well. Nothing is pushed.
- The suggestions document was already deleted in the working tree when this
  started; that deletion is left uncommitted.

## Checked and found right

A scratch pg18 cluster (socket only, under `/tmp` on ubusql1) loaded with
PostgreSQL's own regression suite was the corpus:

- **Scripter**: 1143 objects scripted, replayed and compared by `pg_dump`: one
  difference, below (another is `pg_dump`'s own too).
- **Formatter and statement splitter**: 51,508 statements, parse trees unchanged
  by formatting (`pglast`, PostgreSQL 18's parser); each split is one statement.
- **Safety classifier**: 22,140 statements classed read, none refused by
  `BEGIN READ ONLY` but `lo_open` with the write flag, which writes nothing.
- **EXPLAIN**: 27,236 plans, JSON rendered as text equals the server's text.
- **Table names the editor finds**: 51,508 statements against the parse tree;
  the three wrong ones are fix 9.
- **Copy Table** and **data export / import**: every table of the suite, rows
  compared (fixes 5 and 6 came of it; an inheritance child's column order is
  a known gap of pgmo's).
- **Object commands**: 9,715 runs of `describe`, `definition`, `dependencies`,
  `script`, `profile` and `stats`: only deliberate refusals. Every `ALTER` and
  `DROP and CREATE` script run on a copy left `pg_dump`'s output as it was, or was
  refused by the server for what depends on the object.
- **Suggest Indexes**: 3,406 statements; no hypothetical index left behind. Its
  verbose EXPLAIN fails on three statements the plain one takes, which is the
  server's own bug (`SELECT array[]::oidvector`).
- **Copy As INSERT**: the 318 tables of the suite with rows, all equal.
- **PostgreSQL 19's suite** on a second scratch cluster: 1157 objects scripted and
  replayed (the same known gap alone), 23,446 statements classed read, 28,228 plans
  as text with IO and WAL; what differs varies between two runs of the server's.
- **Object commands, export and import on that suite**: 9,827 runs with only the
  deliberate refusals; each table's rows equal but for the cases above.
- **The TUI, driven in tmux**: Find Object, Import Data, Copy Table To, Health
  Report with Go to Object, Suggest Indexes.
- **Fuzzing**: the 12 fuzz targets of pgms, pgmo and gokit, 150 s each, clean.

## Needs the author's decision

- **An invalid partitioned index comes back valid from a script** (pgmo
  `~/go/pgmo/OPEN-THREADS.md` § Scripter fidelity, seen on the regression suite's
  `idxpart2_a_idx`). `pg_dump` keeps it `ON ONLY` and attaches what exists.
  Matching it means writing every index under an incomplete one apart from its
  table, against the "made with the parent's" design; completing the index may
  also be what a user wants. Left as it is.
