# Bug fix plan (2026-12-27)

Three bugs from a review of pgms, pgmo, tuikit and gokit. All three are
fixed, so this file can be deleted.

| # | Repo | Bug | Effect | Evidence |
|---|---|---|---|---|
| B1 | pgms | Exported `money` follows the database's `lc_monetary` | A file loads back as another amount, silently | Code and PostgreSQL's rules; not run live (below) |
| B2 | pgmo | A float bound for a `money` column is sent as `1e+06` | `CopyFrom` fails on whole amounts from a million up | Reproduced; pg15 and pg19 refuse the text |
| B3 | pgms | An error's caret counts characters, not columns | The caret points left of the error after wide characters | Reproduced against psql on pg18 |

No bug that held up was found in tuikit or gokit (§ What was reviewed).

## B1: money in exported files depends on the locale

**Fixed 2026-12-27**, as planned, with step 3 as recommended (the author). Beyond
the plan: the check covers `.jsonl` too, and refuses three decimals (`1.234` can
be 1234) and an empty string (the server reads it as 0). `SET LOCAL` is pgmo's
new `Setting.SetLocal`. Still not run: `TestLiveLoadMoney` between real `it_IT`
and `en_IE` databases, which needs the locales on a lab host.

**Where:** `internal/dataload/file.go:55` (`ExportSettings`), used by
`internal/tui/export_data.go:181` and `internal/cli/cmd/data_export.go:91`. The
loads are `internal/dataload/load.go` (`Load`) and
`internal/cli/cmd/data_import.go` (`load`).

`ExportSettings` promises "values another session reads alike, whatever the
database's or the role's own settings", but sets only `DateStyle`,
`IntervalStyle` and `extra_float_digits`. `money` is still written by
`lc_monetary`: 12.50 is `12,50 €` in an `it_IT` database, which an `en_IE` one
reads as 1250. Copy Table had the same bug and was fixed (34283ef: both sides
use `lc_monetary = 'C'`); files were not.

**Not run live:** the lab hosts have only the `C`, `C.utf8` and `POSIX` locales,
and `TestLiveCopyTableMoney` skips there for that reason. The misreading is the
one `decisions.md` records for Copy Table.

**Fix**

1. Add `SET lc_monetary = 'C'` to `ExportSettings`. This covers the TUI's Export
   Data and the CLI's `data export <object>`. The CLI's SQL form keeps following
   the session, as decided.
2. Load `money` under `lc_monetary = 'C'` too. Step 1 alone would break a
   round trip within one `it_IT` database. Use `SET LOCAL` inside the load's
   transaction, so a pooled connection is not left changed. The CLI's load
   without `--truncate-first` has no transaction today and needs one.
3. Refuse a `.csv` or `.tsv` `money` cell that is not in C's form (`-$1,234.56`;
   the sign, `$` and commas optional, commas only between groups of three) with
   a `*FileError` naming the line and column. Without this, `12,50` in a file
   from another program would load as 1250. Find the columns by
   `CopyColumn.BaseTypeOID` 790, as `JSONColumns` does, so a domain over `money`
   counts.
4. Put `SET lc_monetary = 'C';` before the `\copy` that `copyCommand`
   (`internal/tui/import_data_dialog.go`) scripts when a `money` column is loaded.

**Decision for the author:** step 3 stops an Italian file loading into an Italian
database, which works today. Recommended anyway: it fails with a line number
instead of guessing. The alternative is C for `.jsonl` only (which only pgMS
writes), leaving `.csv` and `.tsv` ambiguous.

Files exported before the fix from a non-C locale will be refused or, where the
text is valid in both forms (`1,234`), read as C.

**Tests**

- `dataload_test.go`: extend the settings check (line 434) to `ExportSettings`;
  a table of accepted and refused `money` cells, a domain over `money` included.
- `live_dataload_test.go`: export and load between `it_IT` and `en_IE`
  databases, and within one, for `.csv` and `.jsonl`; skip without the locales,
  as the Copy Table test does. To run it, the author would have to generate both
  locales on a lab host.
- CLI: `data import` with and without `--truncate-first`; the connection's
  `lc_monetary` is unchanged afterwards.

**Docs:** `cli.md` (`data export`, `data import`) and `decisions.md` § the export
settings entry.

## B2: a float for a money column is sent in exponent form

**Fixed 2026-12-27** in pgmo, as planned. `TestLiveCopyMoneyFloats` loads a
`money` column and a domain over it on pg15 and pg19.

**Where:** `~/go/pgmo/copy_value.go`, `CopyColumn.floatText`.

Only integer and `numeric` columns get plain decimals; every other type gets
`FormatFloat(f, 'g', -1, bits)`, which uses an exponent from 1e+06 up when the
digits are few, and below 1e-04.

```
CopyColumn{BaseTypeOID: 790}.Text(1000000.0)  →  "1e+06"
SELECT '1e+06'::money;    ERROR: invalid input syntax for type money: "1e+06"
SELECT '1000000'::money;  $1,000,000.00
```

One such value fails the whole load. pgms is not affected, since it hands
`CopyFrom` strings; other callers of the library are.

**Fix**

1. Add a `money` case (OID 790; pgtype has no constant, so name one) that writes
   `FormatFloat(f, 'f', -1, bits)`.
2. Refuse NaN and ±Infinity there with a `*CopyValueError`: `money` has neither.
3. Say in `Text`'s comment that `money` text is read by the session's
   `lc_monetary`, so a caller sending floats should set it to `C`: with a decimal
   comma, `12.5` is misread whatever its form.

No API change, so nothing breaks. Leave other types at `'g'`: `real` and `double
precision` take it, and the comment documents it for text columns.

**Tests:** a table over 1000000, 2500000 (`float32`), 0.00001, -1234.5, NaN and
±Infinity; a live `CopyFrom` of 1000000.0 into a `money` column on pg15 and pg19.

## B3: the error caret is misplaced after wide characters

**Fixed 2026-12-27**, as planned.

**Where:** `internal/query/messages.go:63` (`writeCaret`).

It indents by `len(label)+col`, where `col` counts runes. A CJK character or an
emoji takes two columns and a combining mark none. For
`select '日本語', nosuch`:

```
psql   LINE 1: select '日本語', nosuch      caret under the n (25 spaces)
pgms   LINE 1: select '日本語', nosuch      caret 3 columns left (22 spaces)
```

It affects the Messages pane, CLI errors, and errors inside a function's query.
`Message.Line` and `Message.Col` are right and must stay rune positions: go to
line uses them.

**Fix:** indent by the display width of the text before the caret:
`len(label) + displaywidth.String(prefix)`, `prefix` being the first `col` runes
of `text`. Use `github.com/clipperhouse/displaywidth`, already a direct
dependency and what `cli/output` uses, since `internal/query` must not import
tcell through tuikit's `core`.

**Tests** in `messages_test.go`: wide characters, a combining mark, an emoji, a
tab before the error, an error at the end of the text, and the internal-query
path; `Col` unchanged in each.

## Recommended implementation order

The three are independent. The order is by harm to data, then size.

1. **B1** (pgms): the only one that can store a wrong amount. Settle the `.csv`
   decision first, then export and load in the same change, never one alone.
2. **B2** (pgmo): small, in the library alone. Build and test in `~/go/pgmo`.
3. **B3** (pgms): one function, display only.
4. Run each repo's checks once at the end: `gofmt`, `go vet`, `staticcheck`,
   `deadcode -test`, `go test`; then drive an export, an import and a failing
   query with wide characters in tmux (`verification.md`).

## What was reviewed

Read, not exhaustively tested:

- **gokit:** `export`, `format`, `textenc`, `textutil`, `fileutil`'s atomic
  writes and lock.
- **pgmo:** COPY, connection strings, the server log parser, the SQL lexer,
  pg_cron.
- **pgms:** `dataload`, `query`, `sqltext`, `activity`, `indexadvice`,
  `maintenance`, `serverlog`, the CLI's safety classifier (`classify.go`).
- **tuikit:** the data grid's state and column widths, the editor's search, part
  of `charts`.

Not reviewed: most of `internal/tui`, pgmo's scripter, `config`, `explain`,
`health`, `format`, `dump`, and the rest of tuikit.

Looked at and left out: Find's "Match whole word" matches `foo` inside
`foo$bar`, though `$` continues a PostgreSQL word. `SetWordRune`'s comment says
the search keeps `core.IsWordRune`, so it is a choice, not a bug.
