# Plan: pgmo and pgms

The one plan for both PostgreSQL projects:

- **pgmo** (`~/go/pgmo`, `github.com/radix29/pgmo`): the management-object
  library, PostgreSQL's counterpart of **gosmo**.
- **pgms** (`~/go/pgms`, `github.com/radix29/pgms`): the terminal management
  tool, PostgreSQL's counterpart of **goSSMS**. Display name **pgMS**.

Both look, feel and behave like their SQL Server siblings, adapted to
PostgreSQL's object model, catalogs and features. Structure, UX, keybindings,
conventions and test approach carry over; nothing SQL Server-specific does.

`pgmo/docs/PLAN.md` points here. This file is the only plan; update it in place.

**How to use it.** Phases → steps → substeps, each a checkbox. Every phase
names its owner (**[pgmo]**, **[pgms]** or **[both]**), what it depends on, and
an exit criterion. Tick a box when its work is merged *and verified* (pgms
`docs/verification.md`). Reorder or split freely; keep the IDs stable so
commits and `docs/open-threads.md` can cite them (`P4.3`).

---

## Contents

1. [Settled decisions](#settled-decisions)
2. [Upstream baseline](#upstream-baseline)
3. [Phase status](#phase-status)
4. [tuikit changes](#tuikit-changes)
5. [gossms switch to gokit (deferred)](#gossms-switch-to-gokit-deferred)
6. [Lab gaps](#lab-gaps)
7. [Upstream sync log](#upstream-sync-log)

---

## Settled decisions

Decided with the author on 2026-11-20. Changing one is a plan change: record it
here and in pgms `docs/decisions.md`.

| # | Decision | Choice | Why |
|---|---|---|---|
| D1 | Driver | **pgx v5, native** (`pgxpool` + `pgconn`), not `database/sql` | COPY, notices interleaved with results, per-statement cancel, `LISTEN/NOTIFY`, OIDs and typed decoding. pgmo exposes its own narrow connection interface instead of `*sql.DB`, which is also what `pgmotest` fakes. |
| D2 | Minimum server | **PostgreSQL 15** | The oldest lab cluster: every version gate is live-testable. PG 14 reaches EOL on 2026-11-12. |
| D3 | Module layout | Separate modules, **active `replace => ../pgmo` and `replace => ../tuikit`** in pgms `go.mod` during development, commented out to tag | gossms's workflow and skill, unchanged. No `go.work` (both repos ignore it). |
| D4 | v1 scope beyond the core | **EXPLAIN plan viewer**, **backup/restore through `pg_dump`/`pg_restore`**, **read-only replication view and pg_cron jobs** | The command-line mode is post-v1 (P16). |
| D5 | Naming | Binary `pgms`; display name `pgMS`; config `~/.config/pgms/config.json` (`%APPDATA%\pgms`); `application_name` `pgMS`, `pgMS - Query`, `pgMS - Activity Monitor`; library package `pgmo`, its stdlib-only text layer `pgmo/pgsql`, its test kit `pgmotest` | Mirrors goSSMS / gosmo / `tsql` / `gosmotest`. |
| D6 | Sibling reuse | **tuikit** (UI), **gotuipic** (picture viewer for `bytea` cells), **homebrew-tap + apt repo** for distribution | No Discord docs for now. |
| D7 | libpq files | pgms honours **`~/.pgpass` and `~/.pg_service.conf`** (service name in the Connect dialog; password falls back to `.pgpass` when none is saved) **plus** its own AES-256-GCM store, as goSSMS | Matches the lab setup (`docs/testing.md`) and every PostgreSQL user's habits. |
| D8 | Docs set | Mirror gossms (root + `docs/`), and gosmo for pgmo | `docs/testing.md` is kept as the lab connectivity doc; goSSMS's "how to verify" content goes to `docs/verification.md`. |
| D9 | Licences | pgmo **MIT** (as gosmo), pgms **GPL-3.0-or-later** (as gossms) | Already the `LICENSE` files in each repo. |
| D10 | Lab clusters (Q1) | **Reconfigure all four**: preload `pg_stat_statements` and `pg_cron`, install `postgresql-NN-cron`, `wal_level = logical`, `cron.database_name = 'radu'`, `cron.use_background_workers = on` | Every phase live-testable. Done 2026-11-20. |
| D11 | Shared non-TUI helpers (Q2) | **New module `github.com/radix29/gokit`** (`~/go/gokit`), created at P7 by extracting `fileutil`, `textenc`, `textutil`, `export` and `format`'s JSON/XML formatters from gossms at that commit | pgms imports it; gossms switches over later in its own change (deferred 2026-12-02, § gossms switch to gokit). gokit names neither app. |
| D12 | `pg_dump` runner (Q3) | pgms `internal/dump` | pgmo stays a pure SQL library. |
| D13 | Object Explorer (Q4) | One server node; each database expands on its own lazily opened pool (capped, LRU) | SSMS parity. |
| D14 | Quoting in generated text (Q5) | Quote only when needed (`quote_ident` rule) | What `pg_dump` and PostgreSQL users write. |
| D15 | Keybindings (Q6) | Identical to goSSMS; PostgreSQL-only actions on free keys only | goSSMS's F1 help is the reference. |
| D16 | Logo (Q7) | Text placeholder until v0.1.0 | Icon needed only for packaging (P15.2.4). |

---

## Upstream baseline

pgmo and pgms are modelled on these commits. Module paths and locations were
read from the siblings' `go.mod` files: gossms requires
`github.com/radix29/gosmo` and `github.com/radix29/tuikit` with active
`replace … => ../gosmo` and `replace … => ../tuikit`; there is no `go.work`
anywhere under `~/go`. **"gotuikit" is `github.com/radix29/tuikit` at
`~/go/tuikit`** — there is no repo named `gotuikit`.

| Repo | Module | Path | Baseline commit | Commit date | Nearest tag |
|---|---|---|---|---|---|
| gosmo | `github.com/radix29/gosmo` | `~/go/gosmo` | `23435669672e118c75f485d207077fa87e1337c0` | 2026-11-19 10:21:58 +01:00 | `v0.3.0-10-g2343566` (v0.4.0 unreleased) |
| gossms | `github.com/radix29/gossms` | `~/go/gossms` | `1613e24866d77ea1f5eb13f20a355417f29fad70` | 2026-12-08 19:15:46 +01:00 | `v1.0.1-13-g1613e24` |
| tuikit | `github.com/radix29/tuikit` | `~/go/tuikit` | `54225788557f4bb439c0f8a5e72f4888e605d0f7` | 2026-11-20 21:59:37 +01:00 | `v0.0.3-35-g5422578` |
| gotuipic | `github.com/radix29/gotuipic` | `~/go/gotuipic` | `3408a60c547d48cf439943f4b78b048d2830ffe2` | 2026-11-10 20:32:04 +01:00 | (gossms requires v0.0.2) |

Toolchain at baseline: Go 1.27 (siblings' `go` directive 1.27.4; local
`go1.27.3`), tcell v3.6.0, displaywidth v0.11.0.

### Checking upstream for changes to port

Run periodically, and before each pgmo/pgms release:

```bash
cd ~/go
git -C gosmo  fetch -q && git -C gosmo  log --oneline --no-merges 23435669672e..origin/main
git -C gossms fetch -q && git -C gossms log --oneline --no-merges 1613e24866d7..origin/main
git -C tuikit fetch -q && git -C tuikit log --oneline --no-merges 54225788557f..origin/main
git -C gotuipic fetch -q && git -C gotuipic log --oneline --no-merges 3408a60c547d..origin/main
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
   baseline row (here **and** in both `CLAUDE.md` files) to the reviewed commit.

---

## Phase status

P0–P15 are done (git history: `git log --grep 'P8.5'`; per-feature leftovers
and known gaps: `docs/open-threads.md`; what each feature does: `README.md`;
rationale: `docs/decisions.md`). Only the items below remain.

### Open work

- [ ] P4.13.5 [pgmo] Writes for the remaining families (e.g. FDW — pgmo `OPEN-THREADS.md`).
- [ ] P16.1 [both] Command line (`pgms <group> <command>`) on goSSMS's contract (`docs/cli.md`): profiles, safety classifier over `internal/sqltext`, output formats, exit codes, audit log, agent guide/schema. **Partly landed (2026-12-16, W15):** the framework, `version`, `help`, `agent guide/schema`, `profile list/show/test`, `query classify/run/parse` (`--param` included), `plan estimated/actual`, `server info`, `server log`, `server config list/get`, `db list/info/space/table-sizes`, `object list/search/describe/definition` (2026-12-17; pgmo `SearchColumns`, `TypeOIDs`), `object dependencies/indexes/stats` (2026-12-17; pgmo `ColumnStatistics`, `ExtendedStatistics`, `pg_stat_scan_tables` probed), `script object/db` (2026-12-17; the TUI's Script As table, `internal/scripting`), `data top/sample/profile/count/export` (2026-12-17; the profile's aggregates probed on the server), `monitor sessions/blocking/waits/top-queries` (2026-12-17; pgmo `Session.SampledAt`, `activity.CountWaits`), `security roles list/role-members/permissions` (2026-12-17; pgmo `EffectivePrivileges`), the write gate (`--allow`, `--dry-run`, `--confirm`) with `monitor kill`, `security role add-member/remove-member` and `security grant/revoke` (2026-12-22), the PostgreSQL classifier and `agent context` (with the guide's environment section and `missing_permissions`) (`internal/cli/safety`, function calls by volatility from `scripts/gen-safety-funcs.sh`). Open: `docs/open-threads.md` W15.
- [ ] P16.2 [both] Managed PostgreSQL: Entra (Azure Flexible Server) and AWS IAM tokens as passwords; non-superuser layouts. **Partly landed:** Entra Browser and Device Code sign-in (`internal/db/entra*.go`, `device_code_dialog.go`, README § Microsoft Entra sign-in); acceptance pending (`docs/open-threads.md` § Minimal Entra MFA). Open: AWS IAM, Cloud SQL, managed-service detection, non-superuser layouts, Entra persistence (profiles/history).
- [ ] P16.3 [both] Deferred families: GSSAPI auth, `LISTEN/NOTIFY` viewer, deadlock reports from the log, `pgaudit`, writes for logical replication.

**Exit (v1):** pgms v0.1.0 installable through Homebrew, APT and the release page, built on tagged pgmo and tuikit. Packaging is done; tagging uses the `dev-with-local-pgmo` skill and the upstream check above.

**Dropped by design** (no PostgreSQL counterpart; reasons in `docs/decisions.md`): named instances, trace flags, mirroring, Database Mail, certificates/keys, Always Encrypted/TDE, detach/attach, snapshots, compatibility level, recovery model, synonyms, XML schema collections, plan guides, Service Broker, Extended Events, Agent alerts/operators, Fabric/Azure MI layouts.

---

## tuikit changes

tuikit (`github.com/radix29/tuikit`, `~/go/tuikit`) is shared. Until
2026-12-05 nothing here was applied without the author's approval; since
then a change is **announced to the author before it is made** (what, why,
breaking or not, impact on gossms), then logged here. The finding that frames the list: tuikit is already language- and
database-neutral (no T-SQL in it; the editor takes a host language through
`SetHighlighter`/`LineStateAt`/`SetIndentRule`/`SetWordStart`/
`SetCompletionTrigger`/`SetLineComment`), so pgms needs **no breaking change**.
What pgms adds is a *second consumer*, which changes the "one consumer = leave
it" verdicts gossms's reuse rounds reached.

gosmo does not import tuikit, so **no proposal affects gosmo**.

| ID | Change | Why | Breaking? | Impact on gossms | Impact on gosmo |
|---|---|---|---|---|---|
| T3 | `core.SortKey`: typed sort keys for formatted cells (round-13 item 3) | pgms grids sort sizes, durations and LSNs shown as formatted text | Non-breaking (additive) | Optional adoption in its Details/Activity grids | None |
| T8 | `controls.DataGrid`: a `SetSelectedRow`/`SetSelectedCell` made before the grid has room for a data row (before its first `SetBounds`) is scrolled into view by the first `SetBounds` that has room (`revealPending`); an explicit `SetScroll` drops it (2026-12-05, applied, uncommitted) | pgms's Server Settings opened on a parameter far down a ~350-row grid showed the top rows, the selection off-screen (P8.5d) | Non-breaking (no API change) | A grid selecting before layout now opens scrolled to the selection rather than at the top; `go build`/`go test ./...` green against it | None |
| T9 | `editor.(*Editor).SelectionStartCol(row) (col int, ok bool)`: the rune column where `SelectedText`'s part of row begins (stream: start column on the first row, 0 after; block: the left edge on each row's own runes) (2026-12-10, announced and approved, applied, uncommitted) | An executed selection's server error position must land on the editor's column: Ctrl+Enter on a line's second statement, a block selection (P9.6) | Non-breaking (additive) | None; gossms builds and `internal/tui` tests pass against it | None |
| T10 | `controls.DataGrid`: Ctrl+Space opens the cell menu with its first selectable item highlighted (`ContextMenu.SetHover` after `Show`), so Enter acts at once and Down moves to the second; a right-click still opens with nothing highlighted (2026-12-15, announced and approved, applied, uncommitted) | From the keyboard the first Down only reached the first item, so Down + Enter ran Copy where Show Value was meant | Behaviour change, no API change | One Down fewer to reach an item from Ctrl+Space; gossms `TestXEventViewerGroupedBatchWaitsForAnOpenOverlay` sends two Downs for Show Value and fails until it sends one | None |
| T11 | `controls.DataGrid`: Shift+F10 and the Menu key open the cell menu as Ctrl+Space does (`isContextMenuKey`), at the selected cell, on its first item; plain F10 stays the host's (2026-12-15, announced and approved, applied, uncommitted) | `TreeView` takes all three; a grid took only Ctrl+Space, though F1 lists all three as context-menu keys | Non-breaking (keys that did nothing now open the menu) | Shift+F10 and the Menu key open a grid's cell menu where they did nothing; its tests pass apart from T10's | None |
| T12 | `controls.DataGrid`: a grid under three rows, which `Draw` leaves blank, answers no header/gutter/row press: `HandleMouse` claims it inertly (`drawn()`, shared with `Draw`); the wheel still scrolls, bounded (2026-12-18, applied, uncommitted) | gossms `todo/tuikit-extraction-plan.md` prerequisite 1 / gossms open-threads § tuikit DataGrid: invisible header mouse target at H=2 — a height-2 grid fired `OnHeaderClick`/sorted and opened the gutter menu on a header it had not drawn | Behaviour change, no API change | None expected; gossms `go vet`/`go test ./...` green against it | None |
| T13 | `controls.MenuBar`: a held press retired by a keyboard-opened menu (`cancelMouse`) still forwards its Button1 motion to the hosted `Toolbar` for hover once that menu has closed — never fresh, so nothing fires; an open menu still covers it (2026-12-18, applied, uncommitted) | gossms `todo/tuikit-extraction-plan.md` prerequisite 2 / gossms open-threads § Event ownership — the captured menu-row path swallowed held motion after F10 + Escape, leaving toolbar hover dark until release | Behaviour change, no API change | gossms toolbar hover follows a still-held pointer after F10/Escape; gossms `go build ./...`/`go test ./internal/tui` green against it. pgms hosts its Toolbar through `SetToolbar` since W35, so follows gossms | None |
| T14 | `containers.GridDetailView.ReserveField`: the toolbar's cells leave `Field` its width while the row is at least twice as wide, so cells go behind More before the field goes (2026-12-22, announced, applied, uncommitted) | The Server Log viewer's filter keeps its room (`docs/decisions.md` § Server Log viewer); the composition always gave the field up first | Non-breaking (additive, off by default) | None: its viewers leave it unset; its `internal/tui` suite passes against it | None |

**Status:** T3, T8, T9, T10, T11, T12, T13, T14 are applied in tuikit and uncommitted (commit and tag before the pgms release). Landed or decided earlier (T1, T2, T4, T5, T6, T7): `git log` and `docs/decisions.md`.

Not tuikit: stdlib-only helpers (`fileutil`, `textenc`, `textutil`, `export`, JSON/XML `format`) live in `gokit` (D11).

---

## gossms switch to gokit (deferred)

P7.2.3. A proposal for a **gossms** change: nothing here is applied from pgms
(gossms is read-only to pgms sessions), and nothing was changed in gossms. It
is done in a gossms session, with the author's approval.

**Starting point.** gokit was extracted from gossms `765e0891e2a3`, which is
still gossms `HEAD` (2026-12-02): no commit since touches the five packages,
so gossms's copies and gokit differ only by the changes in gokit
`README.md` § Origin. gokit has no commits or tags yet; both go `1.27.4`.

**What gossms changes.** Five packages, ~8.4k lines with tests, 42 importing
files. gossms adds `require github.com/radix29/gokit` (a tag, or an active
`replace => ../gokit` while developing, as it does for gosmo/tuikit).

| ID | gossms package | Change | Call sites to adapt |
|---|---|---|---|
| G1 | `internal/fileutil` | Delete; import `gokit/fileutil` | 16 files, import path only. Lock-contention error text changes from "locked by another gossms instance" to "another process" (user-visible, wording only); `lock_test.go`'s assertion moves with the package |
| G2 | `internal/textenc` | Delete; import `gokit/textenc` | 8 files, import path only |
| G3 | `internal/textutil` | Delete; import `gokit/textutil` | 12 files, import path only |
| G4 | `internal/export` | Delete; import `gokit/export`. gossms keeps its SQL Server type mapping as a local `kindOf(type) export.Kind` (`int`/`bigint`/`smallint`/`tinyint`/`real`/`float` → `KindNumber`, `decimal`/`numeric`/`money`/`smallmoney` → `KindDecimal`, `bit` → `KindBool`, `json` → `KindJSON`, else `KindString`) and passes `[]Kind` | `query_panel_export.go` (`SetColumnTypes` → `SetColumnKinds`, `WriteTable` takes kinds), `cli/output/records.go`, `cli/output/cells.go` (`export.KindOf` → the local mapping), `cli/output/jsonl.go`, `cli/cmd/data_import_file.go` |
| G5 | `internal/format` | Keep the package for the SQL formatter (`sql*.go`) and the `Language`/`Style` registry, `LanguageForExt`, `Format`/`Verify`; delete `json.go`, `xml.go` and their verify half; the registry's JSON/XML entries call `gokit/format.JSON`/`XML`/`VerifyJSON`/`VerifyXML`. `Options`, `SyntaxError`, `ErrGuard`, `Position`, `IndentLines` become aliases of (or uses of) gokit's | `internal/tui/format_document.go:271`: gokit's `SyntaxError.Lang` is a display string, so `se.Lang == format.LangSQL` becomes a string compare (or gossms wraps the error in its own type). Otherwise none outside `internal/format` if `Options`/`SyntaxError` are re-exported as aliases; the other importing `internal/tui` files keep `format.LangSQL`/`Styles`/`StyleByID` |

**Behaviour.** None intended. `KindBool` additionally accepting
`true`/`false`/`t`/`f` cannot fire for SQL Server `bit` (always `1`/`0`).
`KindDecimal` reproduces the old decimal/money special case exactly (numeric
in CSV/TSV, string in JSON). The only visible difference is G1's lock
message.

**Breaking?** For gossms's users, no (G1's wording aside). For gokit, none:
gossms uses gokit as is. **Impact on gosmo**: none (gosmo imports none of the
five). **Impact on tuikit**: none.

**Order.** gokit's first commit and a tag (`v0.1.0`) come first; then one
gossms commit per row (G1–G3 are mechanical, G4–G5 need the adaptation and
gossms's own test suite plus a tmux check of export and Format Document).
Until gossms switches, a fix to any of these packages must be made in both
places: gokit is the authority for pgms, gossms's copy for gossms.

**Status:** proposed 2026-12-02; **deferred** by the author the same day. gossms
keeps its own copies for now and switches later, in a gossms session; this
section is the plan for then. pgms uses gokit meanwhile.

---

## Lab gaps

`docs/testing.md` is the source of truth for hosts and access. State since D10
(2026-11-20), verified on all four clusters:

- `shared_preload_libraries = 'pg_stat_statements,pg_cron'`, `wal_level = logical`,
  `cron.database_name = 'radu'`, `cron.use_background_workers = on`; both
  extensions created in `radu` (`pg_stat_statements` 1.10 on 15/16, 1.11 on 17,
  1.12 on 18 — a P6.3 version gate; `pg_cron` 1.6).
- pg_cron jobs fail with "connection failed" (the worker has no SCRAM
  password): tests that schedule jobs must unschedule them and delete their
  `cron.job_run_details` rows.
- No publication, subscription, slot or standby exists; P14 tests create and
  drop their own (a `pgoutput` slot works on each cluster).
- `ssl = on` everywhere; `verify-full` needs a CA the client trusts (open).
- `logging_collector` was enabled with `log_destination = 'stderr,csvlog,jsonlog'`
  on 2026-11-29 but **a restart is still pending**: the `radu` sudo rule for
  `pg_ctlcluster` is refused by sudo-rs 0.2.13, so a restart needs the password.
- Not available (deferred families only): `pgaudit`, `pg_hint_plan`, `pg_partman`.
- Available and enough for v1: `amcheck`, `pgstattuple`, `pg_buffercache`,
  `pg_visibility`, `pg_walinspect`, `postgres_fdw`, `dblink`, `file_fdw`, the rest of contrib.

---

## Upstream sync log

One row per review of the sibling repos (procedure:
[Checking upstream](#checking-upstream-for-changes-to-port)).

| Date | Repo | Reviewed range | Ported | n/a | Notes |
|---|---|---|---|---|---|
| 2026-11-20 | gosmo, gossms, tuikit, gotuipic | baseline recorded | — | — | Initial baseline (P0) |
| 2026-12-08 | gossms | `1005995`, `242ab2b`, `23136a1`, `9c4c5a4` only (partial; baseline not moved) | `1005995` (Options in titled sections, dropdowns, one label column), `23136a1` (numeric `InputKind` on Options and number rows) | `242ab2b`/`23136a1` sites with no pgms counterpart (index bounding box, Resource Governor, search property list); `9c4c5a4` tree style (pgms draws no mc tree branches) | Number rows: sequence values `InputInteger`, routine cost/rows `InputDecimal`, tablespace options digits/decimal |
| 2026-12-08 | gossms | rest of `ffa8e8b..1613e24` (162 commits); baseline moved to `1613e24` | `a094375` (wrap with `%w`: `new_in_schema.go`, `filter_dialog.go`) | Fabric DW, Azure/MI/Store, CLR, Resource Governor, securables matrix, T-SQL cellparse, statistics `AUTO_DROP`; `cc66edf` (Azure/Fabric folder gating); `0234bba` (pgms always knows `server_version_num`, no unread case); `95aea14` (SQL Server `=` pads trailing spaces; pgms filters server-side); releases, articles, review plans, Windows-fixture test fixes | **Already:** `85ec1b6` (TreeModel, PressLatch, OverlayGuard, `dialogs.Lazy`), `1d2063c` (OE half), `48df861`, `a940e52`, `0974549`/`c79f77d`/`669b7a1` (hide OE), `865fadd`, `07a19f4`, `41a3f2c`, `ddbe9b5`, `deaca97` (PG-native Details columns), `a71a4d2` (`OnDiskPath`), `ec8a327` (Options/config half); fileutil/textenc/textutil/export fixes up to `765e089` are in gokit. **Pending ports** (pgms-built areas) and **later phases** (P9–P16 build from the new baseline): `docs/open-threads.md` § Upstream drift. `9c4c5a4` moves from n/a to pending with `30e0c2b` |
| 2026-12-08 | gossms | `d049b49`, `959fac1` (pending from the row above) | `d049b49` (definition-only object view: function, procedure, trigger, event trigger; pgmo `EventTrigger.Definition` added, PostgreSQL rendering none), `959fac1` (CR/CRLF error lines kept as comments) | `NodeServerTrigger`/`NodeDatabaseTrigger` families (event triggers are their counterpart), external/CLR functions | Composite pane (`7a4eea0`) not ported: only its definition-only half, in the same file names. Unhighlighted until P9.2; driven on pg18 and pg15 |
| 2026-12-10 | tuikit, gokit | tuikit `d840db7..6976ae3`, gokit `6d3d7d9..e9592e6` (`replace` is active: fixes are live) | tuikit `6e8c7d4`, `6624a47`, `cdfbb3c` as gossms `dbcbd7c`/`856b76f`/`8547c18` used them (one workspace frame, joined explorer/panels bar, frame edges on the Details grid, selector and definition, ┤ divider); `d079924`+`569d102` as gossms `d5a405d` (OE content padding 1, roots 0); `d5a405d`'s config half (a prefix-only stored password is unreadable, not empty) | `4ee8c3d` charts, `e65ba07`, `6976ae3` (propsheet, no pgms call); gokit `secret`/`OpenLog` already used, `Stream` heartbeat and XML `xml:space` have no pgms caller yet | Footer then ported (same day): tuikit `d064ae7`, `f0b67e0`, `dda4252`, `200fce8` as gossms `a048389`, `ae7c604`, `10f5be3`, `12a99d6`, `b8b09e4` used them (`status_menu.go`, Alt+1..9/Alt+0, `SetHideInactiveSelection`), with `8032d32`'s Details Enter (`OnRowEnter`); NewQuery/Monitor/query/report actions wait for P9/P11. **Pending** (open-threads § Upstream drift): `a048389`'s Tab entry and too-small gating, grid item foreground; connected branches, grid edge separators, MC Retro parent row stay pending with their gossms rows. gossms baseline not moved |
| 2026-12-15 | tuikit, gokit | tuikit `6976ae3..0dd6d4d` (v0.2.2 and after), gokit `e9592e6..5b9cb18` (`replace` is active: fixes are live) | tuikit `c4401ef` as gossms `77e00e6` (the space bar's total with a unit, `formatSizeShort`; tooltip columns aligned; title `SPACE BY KIND`); `96330cc` as gossms `538d479` (results sort through `OnSortRequest`/`SetSortedView`/`ApplySort`/`SetPendingSort`, `clearResultData`); `f2b60ef`'s `DataGrid.SetView` as gossms `e87fac0` (Details' native sort, `rowObject`, `RowKey` Refresh cursor; `detailReload`/`perm`/`resort` gone) and its `HeaderBar` (`dashboard.MonitorHeader`, `drawPanelTitle`; `panelRefreshStyle` gone for `theme.RaisedStyle`); `89b448a` as gossms `f47631a` (`LayeredPanel` phases on the Query, Plan, Plan Compare, Top Queries, Details and Activity Monitor panels, `App.draw` overlays after the join, panel popups own keys over Explorer focus) | `0d428f8` (editor/grid/PanelManager fixes, no host change), `48c4068` (TreeView), `7a2b118`/`679ee9b`/`2d2afb5`/`57d46dd` (docs, release); gokit `5b9cb18` (textenc UTF-16/32 decoding, no host change) | **Already:** `ccdc461` (`SelectionStartCol`, T9). Activity Monitor `TabGroup` then ported (same day): `f2b60ef`/`0dd6d4d` as gossms `e87fac0`'s monitor half used them (`tabBar` builds one `NewTabGroupWithPages`; `amCanvasPage` for History/Sample; the process tabs `TabContent` pages, focusable, `ClipboardHost` — Ctrl+C copies their cells; `amDragZone`, `stepTab`, `drawTabBar`, `drawToolbar`, `collectionText`, `toolsEnd`, `drawPanelTitle`, `panelRefreshRect` gone). Cell tooltips then ported (same day): Processes' query column, as gossms's Sessions `sql_text` (`e30c2c2`); every column on Blocking, Locks and Progress, as its Block tab (`SetCellTooltips`, `CanShowCellTooltip`). Wait hints then ported (same day) as gossms `2e81d08`'s `blockWaitTooltip`, for PostgreSQL's Lock wait events (names checked: `pg_wait_events` on pg17/pg18, the pg15/pg16 server binaries; a `transactionid` and a `relation` wait reproduced on pg18): `activity_monitor_waits.go`, `hintGridRows` on the `wait_event` of Processes, Blocking and Progress and on an awaited lock's `locktype` on Locks (pg_locks' `locktype` is the Lock wait event, checked on pg18). Other wait types then too: the type's meaning (`waitTypes`) and, on 17+, the server's description of the event from pgmo's new `Server.WaitEvents` (`pg_wait_events`, read once per server; refused on 15/16 with nothing sent; live sweep green on pg15–pg18). `GridTabs` Details then ported (same day) as gossms `e87fac0`'s principal pane, for a PostgreSQL role (`detail_browser_principal.go`, `detail_browser_roles.go`): General, Members, Member of, Privileges, Ownership — the last two across every database the role appears in (pg_shdepend `o`/`a` edges checked on pg15/pg18; the pages driven on pg18). Its Privileges page then shows the grants themselves: pgmo's new `Database.RolePrivileges` / `Server.RolePrivileges` (`aclexplode` over every ACL catalog; SQL checked on pg15/pg18, live sweep green on pg15–pg18). `f47631a`'s hidden-row activation then ported (same day) without its parent-row branch, pgMS having no MC `/..` row yet: a Details grid or composite selector showing no data row claims no key (`gridShowsNoRows`; driven at a 9-row terminal on pg18). MC themes in Details then ported (same day) as gossms `8032d32` and `a894673` left them at the baseline: Details' `/..` row (`OnParentClick` → the footer Up's `detailParent`; inert at a server root, which keeps the tree's focus), fixed-folder prefixes and item colours (`detailRowSource`), the composite summary in the item colour, the click-pair resets, and `f47631a`'s `focusParentKeepingCursor` (driven under MC Retro on pg18 in a sandboxed config). `a048389`'s Tab entry and too-small gating, pending from the 2026-12-10 review, then ported (same day): Tab/Shift+Tab enter Details at its first/last visible part and leave at the opposite boundary (`focusTabEntry`, `objectDetailPane.tabStops`, a role's `TabGroup.FocusEntry`), plain Backtab joins Tab's routing; below 20x5 the resize hint alone, input held to Escape and Ctrl+Q, a held press swallowed to its release. Nothing from this review is pending. Driven on pg18 (Details and results sort, Refresh, Show Value over the splitter, chart total; the monitor's tabs, Pause, scrolling, Processes' switches, Ctrl+C, a popup holding Tab). gossms baseline not moved |
| 2026-12-16 | gossms | `7a4eea0`, `7146fe8`, `30c4947`, `15bcb18` (pending from the 2026-12-08 rows; work list W5) | Composite Table/View/Materialized View Details (selector, metrics or definition, embedded folder grid, Tab exit, unchanged-refresh state, embedded drill, ReloadFolders miss) already in the tree; completed with `batchInvalidations` around maintenance and delete completions | Fabric table health, SQL Server column count/space, `hideSingleFolder` (a pgms view always has three folders), trigger filter key (table part folders are not filterable), `Push-ForkMain.ps1` | Word Wrap on the definition waits for P9's Edit > Word Wrap. Driven on pg18: table and view composites, Tab cycle, embedded Delete, VACUUM and REINDEX of the shown table |
| 2026-12-16 | gossms | P9's pending list (work list W6): `fa9d965`, `d6a56a3`, `10d1d9f`, `2874a6f`, `51cd9db`, `660bbca`, `aa2c8c7`, `fbab00c`, `1d2063c`, `56a219c`, `808eb11`, `42bdeb2`, `abe5a4c`, `c6ab6cf`, `e2e6913` | `fa9d965`'s `qualifiesTyped` (a bare name typed in full stays Soft when its off-path candidate inserts it schema-qualified); `d6a56a3` (Enter commits a started keyword at an alias position, Soft only with nothing typed; F1 help line; `docs/decisions.md` § Completion); `660bbca` (`syncActiveDatabase` in `App.handleEvent`: the bold active database follows a tab switch or a database change — it had stayed until some other rebuild); README lines for `2874a6f`/`51cd9db` and `808eb11`/`42bdeb2` | `fa9d965`'s every-object qualification (pgms qualifies only a shadowed or off-path relation, its label already the inserted text); `10d1d9f` and `c6ab6cf`'s `completionPost` (T-SQL provider shape; pgms's provider is already phased: `positionAt`, `candidates`, `softenExactMatches`); `56a219c`'s numeric-lexer and format `joins` halves (pgms's lexer follows scan.l) | **Already** (built with P9 from the baseline): `2874a6f`/`51cd9db`/`aa2c8c7` Use Database and `Emphasis`, `fbab00c` (`StyleTreeSelected` in the plan tree, the current-selected pair in tuikit), `1d2063c`'s current-line highlight (its tree half is W7), `56a219c`'s verbatim, CR-aware `SplitStatements`, `808eb11`/`42bdeb2` (`OpenAtStartup`, `MimeType=`), `abe5a4c`/`c6ab6cf`/`e2e6913` (tone keys and tools, gotuipic v0.0.4). `56a219c`'s `readSQL` waits for P16. Driven on pg18: the bold database across two tabs on Ctrl+1/Ctrl+2 (A/B: the pre-change binary marked none after the switch), `FROM pg_class wh⏎` → `WHERE `. gossms baseline not moved |
| 2026-12-16 | gossms | P11/P12's pending list (work list W7): `7be40cb`, `38df344`, `8a7c238`, `bcdf7f4`, `ff18f68`, `7db3af8`, `4cbf700`, `1d2063c`, `f4e617b`, `c1cf5cd`, `ecb46e4` | `ff18f68`'s short host: with no saved profile a monitor caption (`connectionHeader`: Activity Monitor, Replication, Details) cuts an Azure Database for PostgreSQL or Fabric HorizonDB host to its first label, the port kept (`db.ServerConn.ShortAddress`; the suffixes shared with `entraHost`) | `ff18f68`'s edition labels (SQL Server/Azure SQL/MI; pgms shows the PostgreSQL release), Fabric DW header, `7db3af8`'s Fabric half | **Already** (built with P11/P12 from the baseline): `7be40cb` (`charts.Pin`), `38df344` (`HandleScrollbars(ev, fresh)`), `8a7c238` (process tabs always `SetSourcePreservingView`), `bcdf7f4` (one Refresh, `Trigger`, first-load spinner, `sampleAt`), `7db3af8`/`4cbf700` (title-styled `HeaderBar` with ⟳), `1d2063c`'s tree half (`selectParent`), `f4e617b` (`PlanView.drag` router), `c1cf5cd` (scroll clamp), `ecb46e4` (`rectsOverlap`, clipped tiles), `fbab00c`. Driven on pg18: Details and Activity Monitor captions `ubusql1:5418 (PostgreSQL 18.7)` unchanged; no Azure host in the lab, so the short form is unit-tested only. gossms baseline not moved |
| 2026-12-16 | gossms | `b7422a4` only (with Object Explorer's Select Top 1000 Rows) | `b7422a4` (`executeGenerated`: `openQueryWithTextAndExecute` runs the generated text only while the editor still holds it whole — an edit or a selection made while connecting is not run; the tab-normalized snapshot) | — | Ported with Select Top 1000 Rows (`selectTopMenuItem`: tables, views, materialized views, foreign tables; `SELECT *` … `LIMIT 1000`), gossms's `openQueryWithTextAndExecute` at the baseline. Upstream's synctest/fake-driver test not ported (pgms has no fake driver): `TestExecuteGeneratedSkipsAnEdit` on a disconnected panel, mutation-checked. Driven on pg18: `dbo."Doctors"` ran, 295 rows. gossms baseline not moved |
| 2026-12-16 | gossms | `internal/cli` at `7fbc13e` for the ported packages (work list W15): `87315fa`, `ff930a5`, `9ae5163`, `7304468` after the baseline | `87315fa` (markdown and text tables' Unicode handling) and `ff930a5` (gokit's JSON/cells) in `internal/cli/output`; `56a219c`'s `readSQL` (line ends kept) in `query_input.go` | `9ae5163` (`--param`) and `7304468` (object names under the server collation) touch commands not ported yet | The rest of `internal/cli` waits for W15's remainder; gossms baseline not moved |
| 2026-12-20 | gossms, tuikit, gokit | gossms `1613e24..df12c03`, tuikit `a43c07a..0883464` (origin `986533e`), gokit `5b9cb18` (no change); plan `docs/catchup-2026-12-20.md` (W20–W40) | W20: `replace` directives restored (lost in `5906320`). W21: gossms `24b9517` (`loop.EventLoop`; pgms keeps a quit-after-drain filter for `SaveOnSignal`). W22: gossms `f915ccf`/`a2a8c80`'s shortcut half (`MenuItem.Global`, `MenuBar.DispatchShortcut`, `reportDisabledShortcut`; F1, F9, Ctrl+N/O/W/S, Ctrl+Shift+Left/Right, Alt+G, Alt+Shift+F). W23: gossms `2b5ebf9`/`d98ba2a` (`core.FocusEntrant` on Details, Replication, Top Queries, Plan Compare; `TestTabFromExplorerEntersPanelByDirection`), `6047c02`'s S1/S3 (`QueryPanel.enterCtrlCycle`/`stepCtrlCycle`; `PanelManager.Focused()` the only root focus bit, `appFocus` gone), `9c54d5d`'s `focusExplorer` order | gossms Find/Word Wrap/Alt+P keys (pgms has no such items) | **Already:** `44eae19` (undersize hint). Rest triaged per W step in the catch-up plan. Driven on pg18: async connect, 400-line bracketed paste, under 20x5 with a dirty tab, Ctrl+Q prompt; greyed Ctrl+S/Alt+F/Ctrl+Shift+Right statuses, F1, Ctrl+N, Alt+G, Ctrl+W, F9. W23 n/a: `6047c02`'s PlanView focus split (W27) and AG tests, `9c54d5d`'s `SetActive` gates (removed upstream in `46da152`); Activity Monitor and Topology have one stop. W23 driven on pg18: Replication dashboard Tab/Shift+Tab entry and exit at both ends, the Query Ctrl+Tab/Ctrl+Shift+Tab cycle with results, Ctrl+Shift+Left/Right with Explorer and with the panels focused. W24: gossms `f3a2af3` (`layout.TitleFrame` on Query, Plan, Picture and Details panels; Details' ⟳ a persistent `controls.HeaderBar` owning its click, `newRefreshHeader`/`setRefreshHeader`/`panelHeader`, `setEmbedded`; Picture's toolbar/view through `containers.ReportRegions`; Details' chart strip through `containers.DrawChartSectionBody`/`SplitChartPanels`; PlanView's tree keys through `core.TreeNav`; `panel_frame_test.go`). W24 n/a: live plan, XEvent viewer, Fabric controls row, credit row, Query Store, stacked wait legend (no pgms counterpart); `IsContextMenuKey`, `DismissOverlay` and `DrawProgressBarStyled` (no hand-rolled Shift+F10, synthesized Escape or █/░ bar in pgms); Plan Compare, Replication dashboard and Topology titles wait for W33 (sectional reports: title in the `ReportRegions` tree). W24 driven on pg18: Details ⟳ click refreshes, the query connection bar dims with the results focused, the detached plan and a bytea PNG picture panel (Zoom + on the toolbar). W25: gossms `113b234` (DG02: `copySelection` through `core.ClipboardCopyText`, Edit > Copy through `core.ClipboardCanCopy`; PlanView's open summary viewer copies its cell until something in it is selected; `clipboard_native_test.go`), `845b3c9` (parent-only Details keys handed to DataGrid: `focusParentKeepingCursor` gone, `refusesHiddenRowKey` refuses only with no /.. row), `431b8cf` (`ToolRow.ShowMenu` in the Server Log, Plan Compare, Top Queries and the query session's DB picker; keyed cells `pause`/`retry` in Activity Monitor, `rotate` in Server Log; `p` through `RunID("pause")`, +/- gated by `rateEnabled`; `toolbar_menus_test.go`). W25 n/a: `2884af5` (pgms has no `hostedTabs`). W25 already: `bab00df`'s Details half (in `bbd50e4`; now tested, `TestDetailBrowserSeparatorsFollowLivePalette`). W25 driven on pg18: Ctrl+C and Edit > Copy on a results cell (`abc`, then an empty cell copied as empty), Activity Monitor `p`/`-`/`+`, the Server Log Format and More menus. W26: gossms `a7538d2` (query results in one persistent `controls.TabGroup`: `bindResultTabs`, pages borrowing the shared grid/text, Messages and PlanView as children, `ActiveIndex` the only selection, footer status under non-grid pages, `FocusedClipboardTarget` through the group, `PlanView.Focused`; `query_panel_tabgroup_test.go`), `2ef900f` (structural: releases reach the active page only). W26 n/a: `3b6d7a5`'s `results_pane.go` helpers (removed again by `a7538d2`), `2ef900f`'s hover test (pgms's PlanView has no detail tooltip). W26 driven on pg18: two result sets + error opening on Messages, Ctrl+PgUp/PgDn from the editor, strip clicks switching without focus, content click + Ctrl+C, a header-click sort, Results To Text with the footer status, an estimated plan page (JSON tab key `3`, footer "Estimated execution plan"), a plan-time error showing Messages alone. W27: gossms `8579388` (commands toolbar, Properties/Find/Next Warning/Open Source Plan in New Panel; the plan menu joins the node's copy items to Save/Compare, `saveExecutionPlanSource` saves the menu's plan; Open Source selects the source's node), `eaa05f4` (one Node Properties `propsheet.Form`: derived figures, then an "EXPLAIN properties" section of every key EXPLAIN reported; no alias merge), `c2a9eca` (interaction through native controls), `7c815d9` (pages in one `controls.TabGroup`: Plan, Tree, JSON, Text, Summary; `operator_page.go` the shared Plan/Tree child), `26ade29`, `5215fe2`, `1041911` (held input and reveal fixes), `cda64db` (`TreePrefixLayout.Prefixes`), `6047c02`'s PlanView focus split, `beb969d` (Properties `[x]`), `d6f4b53`, `f47c1fd`, `68e22bb`, `b88939a`, `990d29b`, `e28bd7a`, `f872359` (pre-refactor fixes, in the TabGroup code), `7fbc13e` (explorer split 0.25); the package taken from gossms `df12c03` with explain's model, its planview/host tests ported from there too (`TestSummaryViewerReleaseClearsDragLatch` fixed, `TestSummaryCancellationDiscardsHeldInputAndAllowsFreshSelection` in); pgms-only tests in `planview/explain_test.go`. W27 n/a: `3297868` (showplan XML attribute labels), the `internal/showplan` halves, live query statistics, missing-index banner, the Summary's live snapshot/Refresh and their tests, the columnstore display name. W27 pgms adaptations: "node" for gossms's "operator" in labels (Node Properties, Find Nodes, Copy Node Details); retired keys 1–4, `[`/`]`, `/`, n/N, w, p, o, c/r/t/e (gossms dropped its letter aliases); Summary columns follow the plan (actual rows, own time, row estimate sorted by factor only when analyzed); `nodeShare` memoizes TimeShare's total (a frame was quadratic); `explain.Statement.Nodes` nil-safe; plandemo's `q` quits only when the view declines it. W27 driven on pg18: estimated and actual plans in a query window (Plan/Tree/JSON/Text/Summary, Enter into Node Properties and row navigation, Escape, collapse, Summary Enter → Plan, Find via the toolbar, right-click menu and Copy Node Details, Open Source Plan in New Panel at the selected node); plandemo over the pg18 buffers fixture. gossms baseline not moved |
| 2026-12-22 | gossms | W28 of `docs/catchup-2026-12-20.md`: `e83a909`, `e2da08a`, `1d4422d`, `01d26c2`, `4459f06`, `53b8431`, `73bde4f`, `1cd6e33`, `fcb5655`, `a286985`, `3fc45ef` | Connect and Options in `a005338` (`propsheet.Form` pages in a `controls.TabGroup`, typed `BindDropDown` choices; Options a `propsheet.FormDialog` opening on OK). `3fc45ef`/`53b8431`: Connection Profile a `FormDialog` over two `FieldRow`s with a typed Allowed Operations and a `Hint` refusal cleared by any edit; Filter Settings a `FormDialog` with one `FieldsRow` per property, `styled_lines_row.go`, `DefaultButton` OK, `FocusRow` to a refused value, the hint on its status line. `4cbf700`'s `refreshConnectionTitles`/`Retitle` (the 2026-12-16 row had it as already in: naming or deleting a saved connection left the Object Explorer root and Details caption stale) | Search Log's half of `1cd6e33`/`fcb5655` (W34), `1cd6e33`'s Details and PlanView halves (W31, W27); date and True/False criteria; function `RETURNING` captions; `TestFilterDialogRefusesReplacedFolder` (`688a309`, W31) | Tests ported from gossms `29b6c6b`'s `profile_dialog_test.go`, `filter_dialog_test.go`, `clipboard_menu_test.go`, `dialog_drag_test.go`; mutation-checked. Driven on pg18: a refused, then accepted profile name with the list picked by key, the root and caption relabelled at once; a filter refused, applied, reseeded, cleared; Filter at 60 columns; Options opening on OK. No catalog SQL changed, so pg15 not driven. gossms baseline not moved |
| 2026-12-22 | gossms | W29 of `docs/catchup-2026-12-20.md`: `daa66e5`, `ff03fe5`, `0076146` | `daa66e5`: Back Up, Restore and (pgms's own) Back Up Globals on `propsheet.FormDialog` with `Columns`/`FieldRow` rows, the status in `FooterRows`, stable-ID `ButtonGroup`s, `progressActions`/`progressButtonGroup`/`syncProgressButtons`. `ff03fe5`: Database, Format, Contents and Compression as typed `BindDropDown` values | `0076146` (no radio group in these dialogs); Restore's source, recovery and Files view; the "Status: " prefix (pgms's status text never had it); Backup History (already tuikit's `ListDialog`) | Tests ported from gossms `29b6c6b`'s `dialog_common_test.go`, `dialog_drag_test.go`, `backup_dialog_test.go`, `restore_dialog_test.go` into `dialog_common_test.go` and `backup_forms_test.go`; mutation-checked. Driven on pg18 and pg15 at 80×24: a directory backup with jobs, Analyze and back, Validate by mouse, a restore into a new database in one transaction, a roles-only globals script; Globals at 50×18 scrolls. No tuikit change |
| 2026-12-22 | gossms | W30 of `docs/catchup-2026-12-20.md`: `e1cd025`, `8ed17f1`, `f36ff6e`, `988e0c2` | `e1cd025`: `asyncStatusButton` over `propsheet.StatusAction` (pgms keeps its progress report and `displayError`). `8ed17f1`/`f36ff6e`: Privileges and Server Settings on `propsheet.FilterGrid`; Table/View Columns, Constraints, pg_cron History and Publication Tables readouts on `StaticBlock.BindGrid`. `988e0c2`: its two tests, over tuikit `da97907` (already in) | `9fc431e` (statistics sampling), the securables and server-permission matrices, Agent, login and user pages | Tests ported from gossms `df12c03`'s `prop_dialog_action_test.go` and `prop_dialog_script_test.go`; pgms's own in `prop_selection_test.go`; mutation-checked. pgms keeps the State column under the cursor from one grantee to the next (gossms returns to the first). Driven on pg18 and pg15: Server Settings filter, edit, F5 discard keeping filter and selection; Publication Tables, Columns and Constraints readouts; Privileges with a filter matching nobody, then Revert and Script Changes (pg18), Apply (pg15); Reindex blocked, finished and refused (pg15). pg_cron History by its fake only: the lab has no job. No tuikit change. gossms baseline not moved |
| 2026-12-22 | gossms | W31 of `docs/catchup-2026-12-20.md`: `e486ee4`, `8953d7e`, `092b3de`, `2f6a416`, `4c740f3`, `7f04fad`, `8a3071a`, `0b0fbee`, `7fa6e0a`, `5b38094`, `cc9674c`, `688a309`, `e1059aa`, `e6c9e0c`, `c59fbb7`, `b3b4501`, `a69c0f1`, `db1ee42`, `a2567d8`, `97294eb` | Composite Details on `Form`/`TabGroup`/`FocusGroup` with a tab per folder; a role's General a Form; folder listings cached across panes; pending drills, Move to Schema's list, row Deletes and filters dropped once superseded; a drag armed from the row pressed; releases under a menu or popup kept from the layers below; transient size failures shown, not cached | `a69c0f1` (Fabric external functions' Parameters; function completion already in); `688a309`'s `stateLoad` (no label is re-read in place); `8a3071a`'s config, format and executor halves (W37) and embedded filters (part folders take none). **Not ported** (`docs/open-threads.md` § P8.4c): `db1ee42` (settled: Details re-runs the loaders), `a2567d8`/`97294eb`, the composite Schema | Tests are pgms's own, on gossms's scenarios; mutation-checked. Driven on pg18 and pg15: the table and view composites by key and mouse (tabs, splitter, drill), an index dropped from the embedded grid with the metrics re-read, 80×14 and 80×10 and back, Move to Schema interrupted and completed, a role's General and Privileges. No tuikit or pgmo change. gossms baseline not moved |
| 2026-12-22 | gossms | W32 of `docs/catchup-2026-12-20.md`: `ae1060d`, `f14e0a4`, `2d5d12a`, `7a06dca`, `d969391`, `20534d0`; checked for the same bugs: `8318fd4`, `a92737e`, `07ace52`, `8a9690e`, `91a6135`, `3ae4024`, `cb98687` | History and Sample on `containers.ChartSections`; the dashboard pages `charts.ChartCanvas`es hosted directly by the `TabGroup` (gossms wraps them for Fabric's controls row); Activity Monitor's rates a `ChoiceSelector`. `8a9690e` in Replication Dashboard (Enter) and Topology (Space); `91a6135` and `3ae4024` in Topology, whose narrow tree also never got its release and whose grid's hover previews were never drawn | `2d5d12a`'s TempDB (`PassiveTable`); Fabric's choices; `8318fd4`, `a92737e`, `07ace52` (Replication Dashboard shows a grid only with a data row, and `91a6135`/`3ae4024` were already in it); `cb98687` (a failed read keeps the previous reading and says so; Topology lists each failed family); `20534d0`'s Replication Monitor and Query Store (W33) | Renders compared cell by cell with the previous code at six sizes, identical; tests from gossms `df12c03`'s `activity_monitor_cache_test.go`, `activity_monitor_test.go` and `dashboard_test.go`, pgms's own in `topology_input_test.go`; mutation-checked. Driven on pg18 (rate, Pause, pin across samples, scrollbar drag, Sample, 95×26, Topology's drags) and pg15 (both dashboards). Only visible change: the canvas scrollbar tracks are shaded beside the frame. No tuikit or pgmo change. gossms baseline not moved |
| 2026-12-22 | gossms | W33 of `docs/catchup-2026-12-20.md`: `20534d0` and `2f6a416`'s Query Store halves, and the `containers.ReportRegions` hosting of Plan Compare, Query Store and the AG dashboard as they stand at `df12c03` | Plan Compare, Top Queries and Replication Dashboard on `ReportRegions`; Top Queries' five selectors `ChoiceSelector`s, retired on blur and close; its chart a `charts.Panel` following the live palette. Replication Dashboard keeps `rdSplit` (three sections, shares) behind `ReportNode.Measure`. Topology (pgms only) on `containers.Panes` | Replication Monitor's half of `20534d0` (no twin); `b411c64` (Query Store's title row, after `df12c03`) | Tests ported from gossms `origin/main`'s `panel_overlay_routing_test.go` and `plan_compare_panel_test.go`; mutation-checked. Renders diffed against the previous build at six sizes: only the chart titles' style, an empty chart's heading, Topology's title focus and a two-row dashboard changed. Fixed with it: Ctrl+C on a grid cell of these panels did nothing. Driven on pg18 (all four, a throwaway subscription and slots) and pg15 (Top Queries, Replication Dashboard) |
| 2026-12-22 | gossms | W34 of `docs/catchup-2026-12-20.md`: `4152edc`, `46da152`'s log viewer half; `431b8cf`, `65a75b1`, `fcb5655`, `1cd6e33` checked | Select Files... a staged `ChecklistSelector`; the Server Log viewer a `GridDetailView` with an `InfoPane`, Close abandoning a queued read | `431b8cf`: already (W25). The search-form halves: no Search dialog here. `46da152`'s XEvent half: no twin | Tests ported from gossms `df12c03`'s `viewer_panel_test.go`, `log_viewer_merge_test.go` and `log_viewer_test.go`; mutation-checked. Rendered cell for cell and style for style as before at six sizes. pgms-only: a follow step is held during a gesture or popup, which its rows would end (before, it closed an open cell menu). tuikit T14. Driven against the previous build on pg18 and pg15 |
| 2026-12-22 | gossms | W35 of `docs/catchup-2026-12-20.md`: `bdcb655`, `a2a8c80`'s menu-row half | `bdcb655`: the footer on `ToolRow.LayoutCompact`. `a2a8c80`: `MenuBar.SetToolbar`, `HandleMouseWithFresh` on the menu bar and context menu, `OverlayGuard.DropWithHeld`, F10 the bar's own, hints drawn only with no overlay open | — | **Already:** `a2a8c80`'s shortcut half (W22) and focus half (W23). tuikit `229249a`, `f9657aa`, `518b418` now all apply (T13's note that pgms is unaffected no longer holds). Tests ported from gossms's `app_mouse_latch_test.go`, `overlay_hover_test.go`, `status_menu_actions_test.go`; two pgms-only; mutation-checked. Footer rendered as before at widths 1–220 in four contexts. Driven against the previous build, and on pg18. No tuikit change |
