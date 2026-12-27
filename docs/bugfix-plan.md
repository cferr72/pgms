# Bug-fix plan

Three bugs found in a review of pgms, pgmo, tuikit and gokit on 2026-12-27.
All three were reproduced; bugs 1 and 2 (W1 to W3 and their live checks) are
fixed, 3 is not. Delete this file once it is.

| # | Bug | Repo | Severity |
|---|---|---|---|
| 1 | `(SELECT … INTO t)` is classified `read`, so it passes `--allow write` and a profile's `max_allow` | pgms | High |
| 2 | A failed import can name the wrong line of the file | pgms | Medium |
| 3 | Import Data can guess `double precision` for numbers it then rounds | pgms | Medium |

All three fixes are in pgms. No pgmo, tuikit or gokit change is needed, and no
API breaks.

## Bug 1: a parenthesised SELECT INTO is classified as a read

### What happens

`leaderRule` (`internal/cli/safety/classify.go`) looks for `INTO` only when the
statement starts with `SELECT`, `VALUES`, `TABLE` or `WITH`. One starting with
`(` is set to `read` and returned without that check. The server creates the
table all the same (checked on pg15, pg18 and pg19).

| Statement | `query classify` | Correct |
|---|---|---|
| `SELECT 1 AS a INTO t` | ddl | ddl |
| `(SELECT 1 AS a INTO t)`, also in double parentheses | read | ddl |
| `(SELECT 1 AS a INTO t) UNION ALL SELECT 2` | read | ddl |
| `(WITH q AS (…) SELECT * INTO t FROM q)` | read | ddl |
| `EXPLAIN ANALYZE (SELECT … INTO t)` | read | ddl |
| `PREPARE x AS (SELECT … INTO t); EXECUTE x` | read | ddl for the EXECUTE |

- `query run --allow write` ran the second form on pg18 and made the table; it
  refuses the first form as ddl. A profile's ceiling is the same check.
- A default (`read`) run is still protected: its session is read-only and the
  server refuses the statement.
- The query window is right already: `query.Writes` treats `(` as `SELECT`.

### Fix

1. In `leaderRule`'s `(` branch, call `selectInto(st, toks)` after setting the
   class. `selectIntoAt` already matches an `INTO` to the `SELECT` at its own
   depth, so nested parentheses need nothing more. EXPLAIN ANALYZE, PREPARE and
   EXECUTE classify through the same function and follow.
2. Same file, a smaller fault found beside it: `notInTransaction` misses
   `ALTER TABLE … DETACH PARTITION … CONCURRENTLY`. With `--transaction` it is
   sent and the server refuses it, instead of being BLOCKED before connecting.
   Flag it only for an action that starts with `DETACH` and ends with
   `CONCURRENTLY` (`tableActions`), so a column of that name does not count.

### Tests

- `classify_test.go`: every row of the table above, with leader, object and
  reason; `(SELECT 1)`, `(TABLE x)` and `(INSERT …)` forms keep their class.
- `(SELECT … INTO t)` marks `t` as created for a later write in the script, as
  the plain form does.
- DETACH: with and without `CONCURRENTLY`, and with `FINALIZE`.
- `Check`: the form is refused under `Allow: write` and under `Ceiling: write`.
- Built binary on pg18: `query run --allow write` answers BLOCKED, exit 7.

## Bug 2: a failed import names the wrong line

### What happens

`copyContext` (`internal/dataload/plan.go`) reads the row out of the server's
CONTEXT with `^COPY .*, line (\d+)…`. The `.*` is greedy, so it runs on to the
last `, line N` of the text, which includes the row's own data:

```text
COPY t, line 3: "-3	Main St, line 1	2024-01-01"
COPY t, line 3, column d: "Main St, line 1"
```

Both are read as row 1. Reproduced with `data import` on pg15 and pg18: the bad
row was on line 4 of the file, and the answer said line 2 and dropped the
column's name. Address data does this in ordinary use. The TUI's Import Data
uses the same `Fault`.

A failed CHECK, NOT NULL or trigger quotes the whole row, so there any column
can cause it, not just the one at fault.

### Fix

1. Take the first `, line N` that follows the table's name: `.*?` instead of
   `.*`, and what follows the number must be `, column `, `:` or the end of the
   line.
2. A table may itself be named `a, line 7`. The server writes the name
   unquoted, so only the caller can tell: give `Fault` the table's name, match
   it literally after `COPY `, and drop the pattern for it. Its callers
   (`dataload.Load`, `importLoadError`) both know the table.
3. Take only the COPY line that belongs to the load. A trigger's own context
   comes before it, so use the last line of CONTEXT that starts with
   `COPY <table>, line `, and check that a value holding a line break followed
   by such text cannot be taken for it.
4. The column's name is cut at a `:`. Read it up to `: "` or `: null input`
   instead, so a column named `a:b` is reported whole.

### Tests

- A table over `Fault` with made-up `Where` texts: the two above, a value with a
  line break, a table and a column with `, line 7` and `:` in their names, a
  trigger's context above the COPY line, and no COPY line at all.
- Live on pg15 and pg19: a type error and a CHECK violation on a row holding
  `Main St, line 1`; both name the file's line, the first also the column.

## Bug 3: a guessed column type rounds the file's numbers

### What happens

For a new table, Import Data gives each column "the narrowest type every value
read fits", each value "unchanged" (`internal/dataload/sample.go`). `numeric`
is tested with a pattern that allows no exponent, `double precision` with any
number that parses. One value in exponent form, or a `NaN`, therefore moves the
whole column to `double precision`, whatever digits the others have:

| Values in the column | Guess | Stored |
|---|---|---|
| `9007199254740993`, `1e3` | double precision | `9.007199254740992e+15` |
| `12345678901234567890`, `1e5` | double precision | `1.2345678901234567e+19` |
| `0.12345678901234567890`, `1e-7` | double precision | `0.12345678901234568` |
| `1e-400` | double precision | not checked live; past the type's range |

The load succeeds and nothing warns of it. `numeric` keeps the first three, and
takes exponents and `NaN` too (checked on pg15 and pg19). The dialog shows the
guess and lets the user change it, but does not say that it loses digits.

### Fix

1. `isFloat` accepts a number only when it survives: parse it, write it back in
   its shortest form, and compare sign, significant digits and exponent with
   the text (leading and trailing zeros aside). `1.5`, `1e300` and
   `0.30000000000000004` pass; the values above do not.
2. Add a second `numeric` entry to `guessed`, after `double precision`, that
   takes exponents, `NaN` and `±Infinity`. Bound the exponent by numeric's
   limits (131072 digits before the point, 16383 after); beyond them, text.
   Columns that are safe as `double precision` keep that guess.
3. The guess covers only the rows sampled. A later row with more digits in a
   `double precision` column is still rounded. Record that in
   `docs/open-threads.md` § Import, export and copy of data rather than reading
   the whole file.

### Tests

- `TestReadSampleGuessesTypes`: the four rows above give `numeric`; the present
  `{"1.5", "1e300", "NaN"}` still gives `double precision`; `1e200000` is text.
  The map is keyed by type, so it has to become a list first.
- Live on pg15 and pg19: load the first three into a table of the guessed type
  and read the same values back.
- In tmux: import such a file as a new table and read the type on the Columns
  page.

## Recommended implementation order

1. **W1, bug 1:** the `(` branch and its tests. One line of code, and the only
   bug that lets a refused statement run.
2. **W2, bug 1:** the `DETACH … CONCURRENTLY` flag, in the same file and test
   table.
3. **W3, bug 2:** the `Fault` tests first, then the pattern and the table's name
   through both callers.
4. **W4, bug 3:** `isFloat`, then the second `numeric` entry.
5. **W5, live checks:** bugs 2 and 3 on pg15 and pg19, bug 1 with the built
   binary on pg18, and Import Data in tmux.
6. **W6, close out:** `gofmt`, `go vet`, `staticcheck`, `deadcode` and the full
   suite once; the sampling limit in `docs/open-threads.md`; delete this file.

W1–W2, W3 and W4 do not depend on each other. If only one is done, do W1.

## What the review covered

- **Read:** the CLI's safety classifier, statement splitting, autocommit,
  data load, index advice, activity rates, health checks, EXPLAIN warnings and
  result sorting in pgms; the log parser, COPY values, script capture, EXPLAIN
  parser, pg_cron, sequences, deadlock reports and part of the connection
  string code in pgmo; string helpers, grid columns and sorting, undo, and part
  of search and the line actions in tuikit; the export, encoding, lock and text
  helpers in gokit.
- **No bug found** in what was read of pgmo, tuikit and gokit. Most of pgmo's
  scripter and tuikit's widgets, dialogs and mouse code were not read, so this
  is not a full audit.
- **Not run:** the test suites, `go vet`, `staticcheck`, `deadcode` and the fuzz
  targets.
- The live checks used temporary tables, rolled-back transactions and a
  throwaway schema on pg15 and pg18, since dropped.
