# Bug-fix plan

Three bugs found in a review of pgms, pgmo, tuikit and gokit on 2026-12-27.
All three were reproduced. Bugs 1 and 2 are fixed (2026-12-27); 3 is open. Delete
this file once they are fixed.

| # | Bug | Repos | Severity |
|---|---|---|---|
| 1 | A continued `E'…'` literal is mis-lexed, and `query run`'s safety check can be bypassed with it | pgmo, pgms | High |
| 2 | `ParseConnectionString` errors quote parts of a password | pgmo | Medium |
| 3 | The Extensions list sorts versions as decimal numbers (1.13 before 1.5) | tuikit, pgms | Low |

## Bug 1: continued `E'…'` literals (fixed)

### What happens

Two literals separated by white space holding a newline (`--` comments
allowed) are one constant to the server, and the second segment is read in the
first one's mode. After `E'…'` a backslash therefore still escapes. Both our
lexers read the second segment as a plain literal, where it does not:

```sql
SELECT E'a'
'\' ' || pg_terminate_backend(1)::text || ' '
```

- The server calls the function (checked on pg18 with `pg_cancel_backend` and
  a PID that does not exist). pg15 and pg19 also keep the escapes.
- `pgms query classify` answers `read`. The same expression on one line,
  `E'a\' ' || …`, answers `admin`.
- A read run uses a read-only session. That stops writes, but not
  `pg_terminate_backend` and the like. A full `query run --allow read` of the
  text above was not run.
- The formatter refuses valid SQL (`select E'a'⏎'b\'c', 1`) as unterminated.
- `pgsql.Spans` takes a `$1` after such a segment for literal text, so
  `bindScriptArgs` would not bind it.

`FuzzLexersAgree` cannot see this: both lexers are wrong in the same way.

### Fix in pgmo (`pgsql/scan.go`)

1. `Spans` remembers that the last literal was a closed `E'…'`. White space and
   line comments keep that; a block comment or anything else clears it. A `'`
   that follows, with at least one CR or LF since the literal, is scanned with
   the backslash rule.
2. Report that segment as `SpanEscapeLiteral`, still a span of its own. It has
   no `E` prefix, so check everything that strips one, `Unescape` first, and
   document it on `SpanKind` and `Spans`.
3. Check the callers: `terminated` and `bindScriptArgs` (`script.go`),
   `sqlText`, `oneStatement`, `firstStatement`, `topLevelKeyword`, `pgmotest`.

This changes what `Spans` returns for such text. No signature changes.

### Fix in pgms (`internal/sqltext/lexer.go`)

1. Add a field to `State` for "after a closed `E'…'`", with "newline seen" as
   its second step. `Mode` stays `ModeNormal`, so tests for a fresh token hold.
   `Next` returns it after the literal, keeps it through `KindNewline`,
   `KindEnd` and line comments, and clears it on any other token.
   `State.NextLine` counts as the newline.
2. Fix the callers that throw the state away between tokens:
   - `sqlparse/span_cache.go`: `Span` passes `State{}` for every token. Carry
     the state; a statement start still has the zero one.
   - `format/sql.go`: `lexSQL` sets `st = sqltext.State{}` after each token.
   - `query/autocommit.go`, `sqltext/split.go`, `sqltext/statement.go`,
     `sqledit/body.go`: read each for the same assumption.
   - `completion_provider.go` lexes single names only: no change expected.
3. `cli/safety/names.go`: `decode` marks a backslash as unreadable only behind
   an `E` prefix. Mark it for a continuation segment too.
4. Update the comments on `State`, `Next` and `LineEnd`.

### Tests

- One table in both lexers: LF, CR, CRLF, a `--` comment between, a block
  comment between, no newline, three segments, `e'…'`, and a plain `'…'` first
  (which must not change).
- `sqltextSpans` in `lexers_agree_test.go` tells the kind from the prefix; teach
  it the continuation, and add these texts as `FuzzLexersAgree` seeds.
- `FuzzLexer`: flat and line-by-line lexing agree on the new state.
- `safety`: the text above classifies as its one-line form does.
- Formatter: the refused statement formats, and formatting it again changes
  nothing. `SpanCache` agrees with `StatementSpan` across a continuation.
- Live on pg15 and pg19: compare our split of the test table with the value the
  server returns.

## Bug 2: password fragments in connection string errors (fixed)

### What happens

`ParseConnectionString` documents that its error never quotes a password. Three
messages in `pgmo/connection_string.go` quote text that can be part of one when
the password is not quoted or percent-encoded:

| Input shape | Message quotes |
|---|---|
| `password=<word1> <word2> dbname=x` | `missing "=" after "<word2>"` |
| `postgres://user:<a>/<b>@host/db` | `port "<a>" is not a number…` |
| `postgres://host/db?password=<a>&<b>` | `query parameter "<b>" has no "="` |

pgms shows the message under the Connect dialog's Connection String tab. These
are the likely typing mistakes, so the leak happens in ordinary use.

### Fix

1. Say where instead of what: "keyword 3 has no `=`", "the port of host 1 is
   not a number from 1 to 65535", "query parameter 2 has no `=`". Add the
   likely cause: quote a password with spaces, percent-encode one in a URI.
2. Check the file's other `%q` messages by the same rule: a value may be quoted
   only when it cannot have been split out of a password.
3. Remaining limit: text after a stray `&` or space that holds its own `=`
   parses as a keyword, so a message naming that keyword can still show it.
   Decided: only keywords a field controls are named, with their values.

### Tests

- The three shapes, and each other refusal, in `TestParseConnectionStringRefusals`,
  asserting that no fragment of the password appears.
- The existing check looks for the whole password; make it look for each
  fragment.
- In tmux: type each shape into the Connection String tab and read the hint.

## Bug 3: extension versions sort as numbers

### What happens

Object Explorer Details sorts through tuikit's `NewTextCellKey`, which reads
`1.13` as the number 1.13. In the Extensions list, `pageinspect 1.13` and
`pg_stat_statements 1.12` (pg18's versions) come before `amcheck 1.5`. A
three-part version is text and sorts after all of them. Foreign Servers has a
Version column with the same fault.

The key function sees one cell and cannot tell a version from a decimal, so the
column has to say.

**Not a bug in pgms today:** the same function reads `1 mon` as 1 and `5 days`
as 432000 seconds. The results grid is unaffected (`query_panel_sort.go` has
its own interval order), and no Details column was found that shows intervals.
It is a trap for a later one; see the last step below.

### Fix

1. tuikit, additive: an optional per-column comparison on `controls.GridData`,
   nil meaning today's order. `DataGrid`'s native sort uses it; blanks stay last
   and `SortedGridSource` keeps its signature. gossms sets nothing, so nothing
   changes there. **Announce it to the author before applying it**, and record
   it in `docs/upstream.md` § tuikit changes.
2. pgms: a version comparison (runs of digits by value, the rest as text), set
   for the Version columns of `NodeExtensions` and `NodeForeignServers` in
   `detail_browser_sort.go`.
3. Left-align those columns: they right-align now only because they read as
   numbers.

Without the tuikit change, pgms could use `OnSortRequest`, but would then have
to reproduce the native sort's remembered order for every Details list. Not
recommended.

### Tests

- tuikit: a grid with a comparison sorts by it both ways, blanks last; one
  without sorts as before.
- pgms: `1.0, 1.5, 1.10, 1.13, 3.4.2`, and suffixed forms such as `1.0-1`.
- In tmux on pg18: sort Extensions by Version, Refresh, and see the order kept.

## Recommended implementation order

1. (Done) **Bug 2, pgmo.** Smallest change, one file, no dependants to adapt.
2. (Done) **Bug 1, pgmo `Spans`** and its callers, with the shared test table.
3. (Done) **Bug 1, pgms lexer**, then `safety`, then the callers that reset the state.
   Do it straight after step 2: `FuzzLexersAgree` fails between the two.
4. (Done) **Bug 1, live check** on pg15 and pg19, and the built `pgms query classify`.
5. **Bug 3, announce** the tuikit addition and wait for the author's answer.
6. **Bug 3, tuikit**, then build and test gossms against it without editing it.
7. **Bug 3, pgms**, and the tmux check.
8. **Close out:** full suites, `go vet`, `staticcheck` and `deadcode` in each
   changed repo; `scripts/wintest.sh`; the continuation rule in
   `docs/db-rules.md` (done); the interval trap in `docs/open-threads.md` if it is not
   fixed along with step 6; delete this file.

## What the review covered

- `go vet` and `staticcheck` are clean in all four repos. All 16 fuzz targets
  passed 15 seconds each on scratch copies. The regular test suites and
  `deadcode` were not run.
- Several files were read only in part, so this is not a full audit.
- gokit: no bug found.
