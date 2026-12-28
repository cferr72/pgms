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
| gosmo | `github.com/radix29/gosmo` | `~/go/gosmo` | `0428b8c20cdd267d0eb7ec72636ccc6c5dfcfad3` | 2026-12-26 12:34:52 +01:00 | `v0.6.2-71-g0428b8c` |
| gossms | `github.com/radix29/gossms` | `~/go/gossms` | `730c96dcbbaf4de65113db6c8cc30ed3f6cc7a61` | 2026-12-27 21:01:20 +01:00 | `v1.0.3-244-g730c96d` |
| tuikit | `github.com/radix29/tuikit` | `~/go/tuikit` | `b5f05886569af4e2513ee933c81189079bc46019` | 2026-12-26 12:34:59 +01:00 | `v0.3.0-87-gb5f0588` |
| gotuipic | `github.com/radix29/gotuipic` | `~/go/gotuipic` | `f552036a8246efc21015e3b1ff123491650bcf1a` | 2026-11-26 15:38:17 +01:00 | `v0.0.4-1-gf552036` (pgms and gossms require v0.0.4) |

Toolchain at baseline: Go 1.27 (siblings' `go` directive 1.27.4; local
`go1.27.3`), tcell v3.6.0, displaywidth v0.11.0.

### Checking upstream for changes to port

Run periodically, and before each pgmo/pgms release:

```bash
cd ~/go
git -C gosmo  fetch -q && git -C gosmo  log --oneline --no-merges 0428b8c20cdd..origin/main
git -C gossms fetch -q && git -C gossms log --oneline --no-merges 730c96dcbbaf..origin/main
git -C tuikit fetch -q && git -C tuikit log --oneline --no-merges b5f05886569a..origin/main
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
| T22 | `propsheet.ListEditor` refuses a name typed but never added; new `propsheet.NotAdded(noun, button)` is that validator, for a page's own Add field (`4c45ca0`) | OK dropped the name and reported success, in pgms and gossms alike; pgms's own wrapper is gone (W104) | No: additive, but a form with such a name now fails `Validate` | Fixes the same loss there (its plan's C20, done) |
| T23 | `controls.GridData.Compare`, an optional ascending comparison per column for the native sort; nil is today's order, blanks stay last | A cell alone cannot tell the version `1.13` from the decimal, so Details sorted it before `1.5` | No: additive | None: gossms does not set it |
| T24 | `controls.HeaderBar.Badge`, a short alert-coloured mark at the right edge that keeps its width (`e3c2935`, made for gossms) | The open-transaction mark | No: additive | gossms's own `TRAN n` |

Changes through T24 are on tuikit `main`; the tag they wait for is W48
(`open-threads.md` § Open work).

Stdlib-only helpers belong in `gokit` (`decisions.md` D11), not tuikit.

## Upstream sync log

The review that set the baseline above, one row per repo, and any partial
review since (procedure:
[Checking upstream](#checking-upstream-for-changes-to-port)). Rows are dropped
when the next full review is logged. A partial review says which commits it took.

| Date | Repo | Reviewed range | Ported | n/a | Notes |
|---|---|---|---|---|---|
| 2026-12-28 | gossms | partial: `d6ec21d5` (#264) only | #264 (the Connect dialog's [NEW] row; Profile... names a new connection without overwriting a saved profile) | — | Adapted: Host/Service for Server; Connect stays ungated, so Enter or a double-click on an empty [NEW] focuses Host (`OnActivate`), and the Connect button dials it without New's name (`connectOptions`); Entra connections are not saved, so New's name is not applied to them. pgms's own: deleting the last saved row beside [NEW] is New afresh; a name New gives a connection already saved under it keeps the saved ceiling; Profile... on [NEW] checks the form's key as Connect does; a [NEW] label too wide leads with "+ "; a name saved with a new connection moves off another instance's entry (`addOrUpdate`, as `SetProfile`), a reconnect's carried-over name does not. Also taken: `3afd2cfd`'s Remember on a query window's Connect (as the live connection had it, the SSH secret's too) |
| 2026-12-27 | gossms | `02f1901..730c96d` (2) | `12a7e7b` (Commit and Rollback Transaction, the open-transaction mark, "Transaction left open") | `12a7e7b`'s count, `TRAN ?` and `NOEXEC` check: `TxStatus` comes with every reply and blocks do not nest. `cad3341`'s per-platform argument lists, positional binding and `sys`/`dbo` lookup | Already in pgms: `cad3341`'s system routine names and arguments (the catalog snapshot includes `pg_catalog`). pgms's own: Commit is withheld in a failed transaction, and "left open" is not said with Autocommit off. Next to review: `67f8949` (#258, the active query target in the status bar) |
| 2026-12-27 | gossms | `9f3f133..02f1901` (11) | `9507de1` (Theme on the Connect dialog; not its Classic default, `decisions.md` § Default theme), `b6b09dc` (the key tests `gokit/secret` already has) | `3092959` (readability only), `1af578b`, `7859b48` (docs) | Already in pgms, where gossms took them from: `08958ab`, `4615bcd`, `de7d9be`, `08ee8e4`, `9636bb4`'s idea (PostgreSQL has no module signatures) and `9734966`'s warnings and Compare Showplan folder. `9734966`'s lost-link hang is go-mssqldb's message stream; pgx returns the read error |
| 2026-12-27 | gosmo | `76f425c..0428b8c` (3) | — | `6e7fbb5` (signatures, startup procedures) | Already in pgmo: `c36ada7` (`WithNotices`), `b2a9dbd` (the row-scan, sweep and script-change guards) |
| 2026-12-27 | tuikit | `a02af6e..b5f0588` (3) | — | `533a67e`, `6db2962` (go.sum, a test screen's `EventQ`) | `4c45ca0` is T22, in use since W104 |
| 2026-12-27 | gotuipic | `f552036`, nothing new | — | — | |
