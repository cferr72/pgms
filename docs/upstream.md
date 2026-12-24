# Upstream

What pgmo and pgms take from their sibling repos: the commits they are modelled
on, how to check for changes to port, and changes made to tuikit.

## Upstream baseline

pgmo and pgms are modelled on these commits. Module paths and locations were
read from the siblings' `go.mod` files: gossms requires
`github.com/radix29/gosmo` and `github.com/radix29/tuikit` with active
`replace … => ../gosmo` and `replace … => ../tuikit`; there is no `go.work`
anywhere under `~/go`. **"gotuikit" is `github.com/radix29/tuikit` at
`~/go/tuikit`** — there is no repo named `gotuikit`.

| Repo | Module | Path | Baseline commit | Commit date | Nearest tag |
|---|---|---|---|---|---|
| gosmo | `github.com/radix29/gosmo` | `~/go/gosmo` | `e4651f15c2ece14563321360ea992513748a4e7d` | 2026-12-23 21:59:44 +01:00 | `v0.6.2-42-ge4651f1` |
| gossms | `github.com/radix29/gossms` | `~/go/gossms` | `bb5e423e1a1c54476193e212fe79ff9a864a2c09` | 2026-12-23 21:59:48 +01:00 | `v1.0.3-116-gbb5e423` |
| tuikit | `github.com/radix29/tuikit` | `~/go/tuikit` | `7118a284b53452562a8db4318863bd79fb69c122` | 2026-12-23 21:37:47 +01:00 | `v0.3.0-47-g7118a28` |
| gotuipic | `github.com/radix29/gotuipic` | `~/go/gotuipic` | `f552036a8246efc21015e3b1ff123491650bcf1a` | 2026-11-26 15:38:17 +01:00 | `v0.0.4-1-gf552036` (pgms and gossms require v0.0.4) |

Toolchain at baseline: Go 1.27 (siblings' `go` directive 1.27.4; local
`go1.27.3`), tcell v3.6.0, displaywidth v0.11.0.

### Checking upstream for changes to port

Run periodically, and before each pgmo/pgms release:

```bash
cd ~/go
git -C gosmo  fetch -q && git -C gosmo  log --oneline --no-merges e4651f15c2ec..origin/main
git -C gossms fetch -q && git -C gossms log --oneline --no-merges bb5e423e1a1c..origin/main
git -C tuikit fetch -q && git -C tuikit log --oneline --no-merges 7118a284b534..origin/main
git -C gotuipic fetch -q && git -C gotuipic log --oneline --no-merges f552036a8246..origin/main
# detail for one commit, excluding tests and SQL Server-only files:
git -C gosmo show --stat <sha>
```

1. For each commit, decide: **port** (a fix or feature whose idea applies to
   PostgreSQL — a UI bug, a convention, a test technique), **n/a** (SQL
   Server-only), or **already** (pgmo/pgms has it).
2. Port with a commit message citing the upstream sha (`port gossms ffa8e8b: …`).
3. tuikit and gotuipic are *dependencies*, not references: a new tag there is a
   `go.mod` bump (P15), not a port — but read their commits for behaviour
   changes pgms must follow.
4. Record the review in [Upstream sync log](#upstream-sync-log), then move the
   baseline row (here **and** in `~/go/pgmo/CLAUDE.md`) to the reviewed commit.

## tuikit changes

tuikit (`github.com/radix29/tuikit`, `~/go/tuikit`) is shared, and gosmo does
not import it. A change is **announced to the author before it is made** (what,
why, breaking or not, impact on gossms), then logged here until a tag holds it.

| ID | Change | Why | Breaking? | Impact on gossms |
|---|---|---|---|---|

Changes through T21 are on tuikit `main`; the tag they wait for is W48
(`open-threads.md` § Open work).

Stdlib-only helpers belong in `gokit` (`decisions.md` D11), not tuikit.

## Upstream sync log

One row per review of the sibling repos since the baseline above (procedure:
[Checking upstream](#checking-upstream-for-changes-to-port)). Rows are dropped
once the baseline moves past them. A partial review says which commits it took.

| Date | Repo | Reviewed range | Ported | n/a | Notes |
|---|---|---|---|---|---|
