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

## Decisions taken

- pgmo's `CLAUDE.md` says never to commit; the author's request for this hunt
  asks for a commit per fix, so pgmo is committed to as well. Nothing is pushed.
- `docs/suggestions.md` was already deleted in the working tree; it is left
  uncommitted.

## Needs the author's decision

None yet.
