# Top 10 fixable issues: pgms, pgmo, tuikit

Written 2026-12-23 on pgms `8eecf85`, pgmo `02787a4`, tuikit `6314638`. W71–W74
are done: PRs 39, 43, 40 and 41, checked on `db6bdae` (§ Done). The rest is
plan only. Sources: `open-threads.md`, pgmo's
`OPEN-THREADS.md`, gossms's open threads on tuikit, and the open GitHub issues
and pull requests. Left out: anything that needs a lab change, a secret, a
release or a new feature.

**Evidence** — *reproduced*: a throwaway test showed it on the current code;
*read*: seen in the source, not run; *recorded*: a repo's own test or notes
hold it.

## The list, worst first

| Step | Repo | Issue | Evidence |
|---|---|---|---|
| W71 | pgms | Typing `ALTER ROLE ` in a connected query window crashes pgMS | **done** |
| W72 | pgms | `data import` loads a truncated `.jsonl` as if it were whole | **done** |
| W73 | pgms | Tabs in COPY rows become spaces after `\gset` | **done** |
| W74 | pgms | `.jsonl` import mishandles a domain over `json`/`jsonb` | **done** |
| W75 | pgmo | Generated scripts silently lose column and table properties | **done** |
| W76 | pgmo, pgms | A plan with a NOTIFY or other utility entry is refused whole | reproduced |
| W77 | pgms | Menus are gated on the old owner and grants after Apply | read |
| W78 | pgmo, pgms | A partition's own MAINTAIN grant is ignored (17+) | read |
| W79 | tuikit | A row-cursor `DataGrid` loses its column scroll on refresh | reproduced |
| W80 | pgms | Topology's `S` leaves the server list in the graph's bounds | read |

## Steps

### Done: W71–W74
Each was run against a build of `8eecf85`: the old one fails, the new one does
not. W72 and W74 ran live on pg15 and pg18, W71 and W73 in the built TUI.

| Step | Merged | Checked |
|---|---|---|
| W71 | PR 39, `5293fd0` | `ALTER ROLE `, `SEARCH … SET ` and `CYCLE … USING ` typed; 4,744 statement prefixes read without a panic |
| W72 | PR 43, `87714f7` | cut by rows, width and bytes, and a failed query: exit 2, the table's old row kept under `--truncate-first`; no `_summary` warns; a whole file loads |
| W73 | PR 40, `eed6bdb` | COPY rows after `\gset`, `\echo /*`, `\echo don't`, `\g` and `\;` keep their tabs through open and save |
| W74 | PR 41, `c959ad6` | object, string, number, `true` and NULL through domains over `json`, `jsonb` and a domain |

Left over:
- **W72:** a `.csv` or `.tsv` that `--max-rows` cut still loads as if whole (200
  of 1,000 rows, exit 0). The file carries no mark, so `docs/cli.md` §
  `data import` must say so; it does not yet.
- **W74:** a JSON `null` in a `json`/`jsonb` column loads as SQL NULL from a
  `.jsonl`: the export writes both as `null`. Not new, and not only domains.
  Say so in `docs/cli.md`, or have the export tell them apart.

### Done: W75 [pgmo] Scripter fidelity
All five gaps are closed (uncommitted, on pgmo `ab1ed08`): identity sequence
options, a partition's own default, replica identity, `SET STORAGE` /
`SET COMPRESSION` / column options, NOT NULL constraint names. The same code
also covers an inheritance child's own default and NOT NULL, a partition's own
NOT NULL, 18's `NO INHERIT` and `NOT VALID`, and the column settings of
materialized views and foreign tables. `TestLiveScriptFidelity` passes on
pg15–pg18 with two entries left in `fidelityGaps`: operator classes and typed
tables, new object families. What stays lost is in pgmo's `OPEN-THREADS.md`
§ Scripter fidelity.

### W76 [pgmo, pgms] Utility entries in EXPLAIN JSON
- **Cause:** a rule adding a NOTIFY makes the server write the bare string
  `"Notify"` (confirmed on pg15 and pg18); `ParseExplainJSON`
  (`explain_plan.go`) refuses it, and the real plan is lost with it.
- **Fix:** pgmo returns a `QueryPlan` with a nil `Plan` and the utility's name.
  pgms's `explain.newStatement` guards the nil. Check every other `.Plan` reader
  (comparison, Top Queries, the command line).
- **Test:** `[{plan},"Notify"]` and `["CREATE TABLE AS"]`; drive both.

### W77 [pgms] Stale owner and grants in the tree
- **Cause:** the Schema, Sequence, Table, View, Materialized View, Function,
  Procedure and Tablespace sheets open with `show`, so nothing reloads the node
  whose `nodeData.Owner` and `Grants` gate its menus.
- **Fix:** open them with `showReloading`, matching the object's folder. Reload
  only when the owner or grants changed, so a comment edit does not collapse an
  expanded folder. Cover Group by Schema and partitions.
- **Test:** change an owner, then assert the node's owner and its menu's gate.

### W78 [pgmo, pgms] MAINTAIN on a partition
- **Cause:** `ChildTable` has an owner but no ACL, so `loadPartitionsChildren`
  leaves `Grants` empty and a holder of MAINTAIN sees the items greyed.
- **Fix:** add `Privileges` to `ChildTable`, in both the children and
  descendants queries and `scanChildTable`; set `n.data.Grants`.
- **Test:** pgmo's fake, golden and live tests; a gate test in pgms.
- W77 reads the same fields: do W78 after it.

### W79 [tuikit] Column scroll lost on refresh
- **Cause:** `setSourcePreserving` restores the scroll, then `SetSelectedCell`
  calls `ensureVisibleCol`. Without a cell cursor `selCol` is 0, so the grid
  jumps back to the first column (reproduced: 4 became 0).
- **Fix:** in `setSourcePreserving`, restore the row without `ensureVisibleCol`
  when `cellCursor` is off.
- **Impact:** non-breaking; gossms gains the same fix. Announce it before
  applying, record it in `PLAN.md` § tuikit changes, create no branch.
- **Test:** `datagrid_preserveview_test.go`, with and without a cell cursor;
  build and test gossms against it.

### W80 [pgms] Topology server list bounds
- **Cause:** the `S` key (`topology_input.go`) sets `modeSelect` without
  `SetBounds`, so the grid stays at `y+4` instead of `y+2`.
- **Fix:** call `d.SetBounds` with the current bounds after setting it, as `M`,
  `[` and `]` do.
- **Test:** the grid's bounds after `S` equal those of a new panel.

## Recommended order

1. W80 — one line.
2. The W72 and W74 notes in `docs/cli.md`.
3. W76
4. W79 — announce first.
5. W77, then W78

## Closing each step

- `go test ./...`, `go vet`, `staticcheck` in each repo touched, then
  `docs/verification.md`: drive the built binary.
- Delete the item from the open-threads file that records it. The author commits.

## Notes to correct on the way

- pgmo `OPEN-THREADS.md` lists `TestDatabasePoolsUnderConcurrency` as flaky in
  three places. It passed 400 plain and 100 `-race` runs in a row, and the fake
  now hands out a handle per open: delete all three.
- `open-threads.md` § P8.7c says a Shift+F10 menu has no item selected; Object
  Explorer now selects the first (`ObjectExplorer.HandleKey`). Check the other
  menus, then delete it.

## Next in line

- `pg_signal_autovacuum_worker` (18) is not probed: its holder is refused.
- "Cluster on This Index" is offered on methods that cannot cluster.
- Server Log's Follow grows without bound.
- tuikit's `theme/contrast_test.go` does not cover `StyleDialogHighlight`,
  `StyleDialogWarning`, `StyleInputSelected`, `StylePanelTitle`,
  `StyleSplitter` and `StyleToolCellSelected`.
