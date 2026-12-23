# Open threads

Work knowingly left undone, deferred scope and what to watch. Close an item by
deleting it. The plan (what will be done, in order) is `PLAN.md`; this file
is for what is *not* being done, or is blocked.

## Minimal Entra MFA: acceptance pending

The Browser/Device Code implementation has controlled offline regressions, but live
service acceptance and required environment-dependent verification remain open;
offline tests are not live MFA.

Native Browser application-path checks passed on Azure PostgreSQL and MSIT Fabric,
including SQL, query/monitoring children and disconnect cleanup. The user reported
manually checking the final executable on 2026-12-12. Remaining verification:

- **Terminal acceptance (T026/T027):** finish the built-executable keyboard, reverse
  focus, Escape and resize checks through a reliable tmux terminal. The Windows/WinPTY
  bridge provided partial smoke evidence, not a complete terminal pass.
- **Device Code acceptance (T028):** obtain separate successful sign-in and read-only
  SQL results for Azure and Fabric. Azure reached the local sign-in deadline; Fabric
  had a user-reported managed-device policy rejection (`530033`) and was cancelled.
  Confirm an organization-approved configuration before further policy-blocked checks;
  do not bypass Conditional Access or count Browser success as Device Code acceptance.

The SDK-default development client removes the owned-app requirement for local
testing, but does not bypass tenant policy, consent or database role provisioning.
Production should use a registered app. Blank Tenant ID uses `organizations`, not
goSSMS's SQL Server-specific server-tenant discovery; guest/resource tenants may need
an explicit override. No CLI dependency or disk cache was needed.
This does not complete the broader P16.2 authentication roadmap.

## Work list: doable with the current lab (2026-12-16)

Items that need nothing the lab lacks (four superuser clusters pg15–pg18, tmux,
`scripts/wintest.sh`). Each is verified in the built binary (`verification.md`);
delete an item here when done. Order is a suggestion.

- **W15 P16 command line, the rest** (P16.1). Landed 2026-12-16: the
  framework (`cli.Main`, spec, args, output, audit, help, `agent
  guide/schema`), `version`, `profile list/show/test`, `query
  classify/run/parse` (`--allow`, `--dry-run`, `--transaction`, `--timeout`,
  `--param`), `plan estimated/actual`, the PostgreSQL classifier, `agent
  context` with the guide's environment section and `missing_permissions`,
  `server info`, `server log`, `server config list/get`, `db
  list/info/space/table-sizes` and (2026-12-17) the `object` and `script`
  groups whole, `data top/sample/profile/count/export`, `monitor
  sessions/blocking/waits/top-queries` and `security roles
  list/role-members/permissions`; (2026-12-22) the write gate
  (`internal/cli/cmd/write.go`), `monitor kill`, `security role
  add-member/remove-member` and `security grant/revoke`; (2026-12-23)
  `server config set/reset`, `data import`, `db set/create/drop` and `maint
  vacuum/update-stats/index-rebuild/backup/backup-history/restore`.
  Still to port
  from gossms's `internal/cli`: `agent context`'s `--target-database`, with
  the first command that needs a privilege in a database it names;
  the rest of `maint` (`checkdb` over amcheck; `index-fragmentation` over
  pgstattuple; globals in `maint backup`, `pg_dumpall`, the TUI's only) and the cron jobs group, the writes over that gate; `security grant/revoke` on parameters (pgmo reads no
  parameter's ACL by name), large objects and `ALL … IN SCHEMA`, and default
  privileges.
  Each command that needs a privilege beyond CONNECT adds its row to
  `permissionNeeds` (`internal/cli/cmd/agent.go`). gossms's
  `--continue-on-error` and `--statistics` are dropped (pgms stops at the
  first error, `docs/decisions.md` § Query execution; no STATISTICS IO),
  and `plan cached` (PostgreSQL keeps no plan readable by handle;
  pg_stat_statements has no plans), `server memory` and `server volumes`
  (SQL Server DMVs; PostgreSQL shows neither through SQL), `db files` and
  `db log-usage` (no per-database files or log), `monitor querystore` (no
  Query Store), `monitor deadlocks` (only in the server log) and `security
  logins list/users list` (one kind of principal: `security roles list`).
- **W17 Smaller known gaps**: Windows-safe Validate command line quoting
  (§ P13.4); Backup/Restore extra switches (§ P13.3/P13.4); Max fetch rows inside a
  transaction (§ P9.5); user type names in `ColumnTypes` (§ P9.5); a psql meta-command
  line (`\d`) with no `;` swallows the next statement into its refusal
  (`sqltext.SplitStatements` has no psql end-of-line rule for it; found
  2026-12-16 under `query parse`, the executor the same).

Not on this list (needs more than the lab has, or the author): a physical standby
(P14.3), `verify-full`, non-superuser live runs, `track_io_timing`, `pgbench`,
packaging keys and the v0.1.0 tag (P15.2), macOS/Store installs, the Entra MFA
acceptance above.

## Version support: the policy

The floor is **PostgreSQL 15** (`PLAN.md` D2), the oldest lab cluster. Every
gate is held in pgmo's `version_gate.go` and swept on pg15 (`PLAN.md` P1.4,
P3.8). The gates themselves are recorded in pgmo's `OPEN-THREADS.md`.

## Environment: what the lab can and cannot do

The clusters are described in `testing.md`. Since the D10 reconfiguration
(2026-11-20; `PLAN.md` § Lab gaps has the exact state) all four preload
`pg_stat_statements` and `pg_cron` (both created in `radu`; pg_cron runs jobs
as background workers) and run `wal_level = logical`. Still missing:

- A physical standby: physical replication views (P14.1) are read only on
  primaries with nothing attached.
- `sslmode=verify-full`: TLS is on, but no CA for the server certificate is
  known to the client side.

`testing.md` does not mention the D10 settings either. Left for the author,
since that file is preserved as is.

`testing.md`'s note that `sslmode=disable` "assumes the lab clusters have no
TLS configured" is out of date: every cluster has `ssl = on` and negotiates
TLSv1.3. Left for the author to update (that file is preserved as is).

## Upstream drift

Code copied from gossms (`PLAN.md` P7.2.4) drifts from its source. The
upstream check (`CLAUDE.md` § Upstream baseline) is how it is caught.

As of 2026-12-22 the baselines are gossms `19cf0d0`, gosmo `e8305ff`, tuikit
`f900877` and gotuipic `f552036`. What was left unported from the reviewed
ranges is under its feature's section below (§ P8.4c).

## A changed owner or grant is not in the tree until a Refresh

An object's node keeps the owner and grants its listing read
(`nodeData.Owner`, `Grants`), which the menus are gated on. Properties
writes both without reloading the folder, so a menu item may be offered or
withheld by the old ones; the server still decides. Read in the source
(W52), not driven.

## P7.2.4 leftovers: what the copied code waits for

Copied from gossms `765e0891e2a3` ahead of its callers:

- `emergency_save.go` saves any panel implementing `recoverablePanel`
  (`Dirty`, `Text`); the query panel does since P9.4.
- Not ported, no PostgreSQL counterpart: gossms's `tracked.go` (Query Store
  tracked queries), the auth-method table, Extended Events settings, the
  `SQLFormatStyle` setting (pgms has one SQL style), and the legacy
  password and `encrypt` formats (`docs/decisions.md` § Saved connections).

## P7.4 frame: what each later phase adds to it

The frame (`PLAN.md` P7.4) carries gossms's mechanisms but only the menu
items, keys and help lines whose action exists. Each of these lands with its
action, in gossms's position, its key added to `helpLines` in the same change
(`TestHelpListsEveryMenuShortcut`):

- **P8 Object Explorer** (the tree, Refresh/F5 and the icon style landed
  with P8.1, Group by Schema's View item, Alt+G and title button with
  P8.3, the Filter pair with P8.4a, the node drag with P8.4b, the Object
  Explorer Details panel and Ctrl+0 with P8.4c1): the context menus' further
  items.
- **P9 Query panel** (Ctrl+N, F5, the Query menu's Execute/Execute at
  Cursor/Cancel/Reconnect/Refresh IntelliSense, the toolbar's query
  buttons, the Ctrl+Tab middle stop, the open-transaction prompts, the
  clipboard arms, the drop's insert and Options' indent landed with P9.4;
  Results To Text/Grid/File with P9.5; Ctrl+O/S, File > Open/Save/Save
  As/Export Results, the save prompts and Alt+Shift+F with P9.7):
  Edit's editor items, Find/Replace (Ctrl+F, F3), Alt+Z; the
  plan items and toggles (P12); the status bar's "N servers connected"
  suffix ("N tasks running" landed with P10.3).
- **Later**: nothing in Help — Check for Updates landed with P15.2.5. Tools > Activity Monitor and
  the toolbar's 📈 landed with P11.2. Tools > Background Tasks and the `loop.Tasks` registry landed with
  P10.3, Generate Scripts being the first long-running task.

Options already offers settings nothing reads yet (cell and text lengths,
max fetch rows, IntelliSense, export formulas): they are saved, and read by
P9's results and editor as in gossms.

## P7.5 Connect dialog: what it does not offer

- No field for `sslcert`/`sslkey` (client certificates), `target_session_attrs`,
  `connect_timeout` or a different port per host: `config.Connection` has none,
  so a connection string naming one is refused on the Connection String tab
  rather than dropped. A service entry may still set them; pgx applies them.
- Object Explorer roots have no children until P8's tree; File > Disconnect
  acts on the selected root.
- The Delete confirmation and History labels name a connection by
  `connectionLabel`; the dedup key stays `GeneratedName`.

## P7.6 capability probe: what is not read yet

`internal/db` probes and caches (`PLAN.md` P7.6); the gate (P8.6) reads the
cluster scope (`Capabilities`). The server-node Refresh re-probe and the
selection's priming of `DatabasePrivileges` landed with P8.1.

- **`DatabasePrivileges` gates two actions**: Rename on a schema
  (`gate.DatabaseCreate`, P8.7a) and New Schema / New Extension (P8.7b),
  reading `known` before withholding.
- A database created outside pgMS is unknown — offered — until a Refresh of
  the server, a databases folder or a database: `DatabasePrivileges` does not
  re-probe for a name it did not see.

## P8.1 Object Explorer: what the tree leaves out

- **pg_cron** landed with P14.5 as the server's pg_cron folder, and
  Publications, Subscriptions and Replication with P14.3. A role that may
  not read `cron.database_name` (neither a superuser nor a member of
  `pg_read_all_settings`) sees the folder only when connected to pg_cron's
  database: from any other, nothing tells where the extension is
  (`Server.Cron` reads the connected one). Its job menus are not gated —
  pg_cron's EXECUTE grants and row-level security are the server's to
  refuse — and a job has no Script as or Delete-key path (gossms's Agent
  jobs have neither). Not driven as a non-superuser in the TUI (pgmo's
  live tests cover that role).
- **Relation parts** (P8.2): a table's Constraints leave out its NOT NULL
  constraints (from 18 a named row per such column; the column's label says
  "not null") — Table Properties' Constraints page (P8.5) is where they show.
  A column has no primary-key glyph (gossms's `IsPrimaryKey` override): the
  Columns folder reads columns only. Inheritance children (INHERITS, not
  partitions) stay in Tables; the Partitions folder is a partitioned
  table's alone. Functions, sequences, types and the rest are still leaves.
- **Foreign servers and user mappings** have no Properties sheet, no New
  item and no folder filter (pgmo writes no CREATE/ALTER of either; the
  listings take no `ObjectFilter`). A server's foreign tables stay in Foreign
  Tables, not under the server (pgmo has no `ForeignServer.ForeignTables`).
- **A user mapping's Delete is gated on its server's owner**: DROP USER
  MAPPING is also the mapped role's own, given USAGE on the server, which
  the gate does not read — that role sees Delete greyed and runs the
  statement in a query window.
- **Settings** is a flat list of names (a pending restart marked) in the
  tree; Details lists values, units, sources and contexts (P8.4c1); they are
  edited in Server Settings (P8.5d), Properties... on the folder or a setting.
- **Context menus** are Refresh everywhere, Disconnect on the server, the
  Filter pair on a filterable folder (P8.4a) and Properties... on schemas,
  sequences (P8.5a), databases, roles, tablespaces and extensions (P8.5b),
  tables, views, materialized views, indexes, functions and procedures
  (P8.5c), the Settings folder and each setting (P8.5d), Rename / Move to
  Schema / Delete (P8.7a), a folder's New <object>... (P8.7b): New Query (P9)
  and Script As (P10) join in gossms's positions.
- **The database the selection is in is not bold** (gossms `da2c5ca`,
  `ObjectExplorer.selectedDB` and `TreeNode.Bold`): only the active query
  tab's database is marked. Found in W44; no step names it.

## P8.3 Group by Schema: what waits for later phases

- **Writes** (P8.7a): `listingParent` is what a write's folder reload goes
  through (a group has no loader); the rename/Move-to-Schema follow
  (`ObjectExplorer.Follow`, `landFollow` opening the group the object lands
  in) is ported.

## P8.4 folder filter: what it does not offer

- **A relation's folders** (Columns, Indexes, Triggers…) take no filter:
  pgmo's part reads (`Table.Columns` and the rest) have no `ObjectFilter`,
  and pgMS filters no rows itself (`docs/db-rules.md`). gossms filters a
  table's Triggers client-side. A pgmo feature first, if wanted.
- **No System or Extension Member row**: `ObjectFilter.System` and
  `ExtensionMember` exist, but the System folders already split the first;
  a True/False row (gossms's Is Memory Optimized kind) would carry the
  second. Not in gossms, so not ported.
- **No Creation Date**: PostgreSQL records none.
- **Session only**, as gossms: nothing is saved to the config.

## P8.4b node drag: what it leaves out

- **Only the active query panel's editor takes a drop** (P9.4); anywhere
  else says where to drop. tmux sends no mouse events, so the drop is
  unit-tested only.
- **A routine drops its name alone** (`app."Total"`), not its signature:
  what follows in a query is the caller's to write, as in gossms. A
  `DROP FUNCTION` needs the arguments when the name is overloaded.

## P8.4c Details pane: what it leaves out

- **Sizes in folder lists and a database's record only**: the Databases,
  Schemas, Tables, Materialized Views and Indexes folders' columns (P8.4c2,
  W10). A table's, materialized view's, schema's or index's own record has
  none (pgmo has `Table.Size`, `MaterializedView.Size`; the schema and index
  reads are whole-folder only). A schema's Size sums its tables,
  materialized views, sequences and TOAST tables with their indexes;
  `pg_toast`'s repeats the TOAST tables its owners' schemas count.
- **A partitioned table's size is its own, 0 B**: its rows are in its
  partitions, which the Tables folder does not list (pgmo
  `OPEN-THREADS.md` § databases: summing the tree is a pgmo feature first).
- **A database's record reads its size on every fetch**: `SpaceByKind`
  stats every file of the database, as `pg_database_size` does; its size and
  strip land after the rest (W43). The Databases
  folder fans one `Database.Size` per row (8 at a time), not one read for
  all.
- **ROWS counts estimates** (`n_live_tup`/`n_dead_tup`), up to a second
  late, TOAST chunks left out; a database never analyzed may show none.
- **Delete** from the pane is the grid menu's, over the selected rows
  (P8.7a); there is no Delete key, as gossms.
- **No Query Store** row or pane: PostgreSQL has none; `pg_stat_statements`
  is P11.
- **Multi-line values are flattened** to one line (a comment, a view's
  definition): the full text is Properties' (P8.5) and Script As's (P10).
  A function's, procedure's, trigger's and event trigger's definition is
  the object view's (`detail_browser_object_pane.go`, gossms `d049b49`); a
  view's is the composite View Details'.
- **The object view's definition does not wrap** until P9's Edit > Word
  Wrap (gossms's `toggleWordWrap` sets it on the editor too); it is
  highlighted since P9.2, as are the Properties Definition pages and the
  New View/Routine query editors.
- **A body whose LANGUAGE follows it is coloured as PL/pgSQL**
  (`docs/decisions.md` § Highlighting): the line states only look back, so a
  typed `AS $$ … $$ LANGUAGE plpython3u` reads as SQL. A single-quoted body
  (`AS 'SELECT 1'`) stays a string.
- **No "Used by"** (gossms `a2567d8`, `97294eb`: a folder under each table,
  view, function and procedure listing its dependents, each with its
  definition). pgmo has the read (`Database.Dependents`), but it takes an OID
  the tree's nodes do not carry and answers type and identity, not a node to
  open: it needs its own node types, icons, loader and drill target. A
  function's and procedure's Details therefore stay the definition alone.
- **The tree and Details each read a listing** (gossms `db1ee42` shares one
  Tables read between them, about 800 lines of leases; `cacbb1b`, `8665e13`
  the Databases listing). Not ported:
  `decisions.md` § Object Explorer Details re-runs the tree's loaders has the
  pane as fresh as its own fetch. The cost is a second Tables query when a
  folder is expanded and selected.
- **No composite Schema Details** (gossms `e486ee4`, `8953d7e` have one): a
  schema is a leaf here and keeps its record.
- **A relation's part folders re-read the whole part list** for a record
  (pgmo's part reads take no `ObjectFilter`, § P8.4 folder filter): one
  table's columns, cheap, but not narrowed.

## P8.5a Properties framework: what it leaves out

- **No "blocked by session N" on the spinner**: gossms's `watchBlocking`
  finds its own blocked requests by client process id; PostgreSQL has none
  in `pg_stat_activity`, and pgMS cannot yet tell its own backends from
  another pgMS's (a pgmo read of the pool's backend PIDs would). A write
  waiting on a lock spins until Cancel.
- **Not ported until a sheet needs it**: the renaming General page
  (`propPage.renames`, `commitRename`, the header following a rename — no
  sheet renames, P8.5b's included: Rename is the tree's, P8.7), planned
  dialogs, page actions, apply notes. `showReloading` came with P8.5b.
- **Properties is on the tree's context menu only**: not on a Details row's
  menu, not on a key (gossms has neither key).
- **REVOKE takes away only the connected role's grants** (a superuser's:
  the owner's); a grant another grantor made stays and shows again after
  Apply. The Grantor column names who made each; revoking "as" another
  grantor needs `SET ROLE`, which pgMS does not offer.
- **The grantee list is every role**, PUBLIC first: on a cluster of
  thousands of roles the filter is the way in.
- **Rename and Move to Schema stay the tree's** (P8.7), as gossms's Schema
  and Sequence Properties.

## P8.5b Database, Role, Tablespace, Extension Properties: what they leave out

- **No sheet renames** (P8.7's tree Rename): a database's rename also needs
  no session in it, which pgMS's own pool holds.
- **A database's default tablespace is shown, not changed**: `ALTER
  DATABASE … SET TABLESPACE` needs no session in the database, and pgMS
  holds one (its pool, the Details charts). P8.7's database actions
  (offline-style "close pgMS's sessions first") are where it belongs.
- **Database Parameters lists the database-wide defaults only**: the
  role-in-database ones (`ALTER ROLE … IN DATABASE`) are on each role's
  Parameters page; pgmo's `Database` does not read them.
- **Membership grants and revokes as the connected role** (`GRANTED BY`
  not offered): a membership another grantor also gave stays after a
  revoke, and the row shows it again — as Privileges' REVOKE (§ P8.5a). From
  16 a superuser's grant is recorded as the bootstrap superuser's, and so is
  its revoke.
- **Membership pages list every role**, held first: no filter row yet (the
  Privileges page's filter is the pattern if a cluster's roles make it
  long). Members leaves out predefined roles not already members; neither
  offers `pg_database_owner`.
- **A role's password state is not shown**: `rolpassword` is superuser-only
  (`pg_authid`), so the page cannot say whether one is set; Remove the
  password clears it either way.
- **Extension owner is static**: PostgreSQL has no `ALTER EXTENSION …
  OWNER`. The Version picker lists `pg_extension_update_paths` targets
  (pgmo `Extension.UpdateTargets`), downgrades included where scripts give
  one.
- **Tablespace Options knows the four parameters of 15–18**; one a later
  release adds is shown read-only until added to `tablespaceOptions`.

## P8.5c Table, Index, View, Function Properties: what they leave out

- **Columns and Constraints are read-only**: adding, altering, dropping or
  commenting a column or a constraint, and VALIDATE CONSTRAINT, are the
  tree's (P8.7) or New Table's. pgmo has every write (`AlterColumn`,
  `AddConstraint`, `ValidateConstraint`, `SetColumnComment`…).
- **No column privileges editor**: a column's own grants are shown in the
  Columns detail (`GRANT SELECT (col)`), not edited; the Privileges page is
  the table's.
- **No persistence change** (`ALTER TABLE … SET LOGGED/UNLOGGED`): it
  rewrites the table; not in pgmo yet.
- **A definition is not edited**: a view's query, a function's or
  procedure's body are shown read-only; CREATE OR REPLACE is Script As's
  (P10). A routine's arguments, a function's return type and an index's key
  cannot be altered by PostgreSQL at all.
- **No per-index size on General or Storage**: pgmo has no per-index size
  read (§ P8.4c); a B-tree's Fragmentation page shows pgstatindex's, read
  only with pgstattuple installed.
- **Fragmentation measures B-trees only** (W12): pgstatindex refuses other
  methods and partitioned indexes, which get a note. pgstattuple's
  `pgstathashindex` and `pgstatginindex` are not in pgmo yet. The read is
  exact (every page), not gossms's SAMPLED; a page load is cut at 30 s
  like any other. No Script button for the actions: the tree's Maintenance
  cascade has one.
- **A foreign table has no sheet**, nor its indexes (it has none), its
  triggers, rules, policies, statistics, aggregates, types, domains: their
  sheets are not in P8.5's list.
- **The Storage page's tablespace list is read when the page loads**; a
  tablespace created meanwhile appears after F5. pg_global is never offered.

## P8.5d Server Settings: what it leaves out

- **Apply always reloads** (pg_reload_conf) after its ALTER SYSTEM writes, as
  gossms's apply always ran RECONFIGURE: there is no "write the file only".
  It then waits up to 2 s for the reload to take effect (pgmo
  `ReloadConfigurationAndWait`) so the re-read page is current.
- **No pending-reload marker**: a line written by hand to a file and not yet
  reloaded is not flagged (pgmo `OPEN-THREADS.md`, the derived
  pending-reload). Configuration Files shows the line.
- **New value is free text** for every type: no picker for a bool or an
  enum. A bool's word and a plain number's range are checked before sending;
  an enum is left to the server, which takes values pg_settings does not list
  (`synchronous_commit = true`).
- **No ALTER SYSTEM RESET ALL** (pgmo `AlterSystemResetAll`): it also removes
  what packaging or an operator wrote (`shared_preload_libraries`); offered,
  it wants a confirmation.
- **The SET and ALTER SYSTEM privileges on a parameter** (`GRANT SET ON
  PARAMETER`, pg_parameter_acl) are not shown or edited; ALTER SYSTEM allowed
  shows only `has_parameter_privilege`.
- **A parameter pending a restart starts New value at the files' value**
  only when the role may read pg_file_settings; otherwise at the running
  value, and writing that back is no change.
- **The server node has no Properties** (gossms's Server Properties:
  General, Memory, Connections…). Its facts are Details'; its parameters
  this sheet's.

## P8.6 permission gate: what it leaves out

- **Menus**: Rename / Move to Schema / Delete are gated since P8.7a
  (`gatedObjectItem`), New since P8.7b (`newObjectEntries`).
- **Member Of locks a row whose role the connected role may not grant**
  (`lockUngrantable`; the page is read-only when it may grant none).
- **A role created since the probe is unknown, so offered**, as is an object
  it owns; a server-node Refresh re-probes. Grants made since likewise reach
  the gate only after a Refresh.
- **The banner says "this role"**: it is `current_user`, which a `role=`
  custom property (SET ROLE at login) makes differ from the user the tree's
  root names.
- **ALTER SYSTEM by a non-superuser**: a role granted ALTER SYSTEM on a
  parameter may write it, but Apply's `pg_reload_conf()` needs EXECUTE on it
  (revoked from PUBLIC), so the reload fails after the write landed; the
  gate does not ask about the reload.
- **Parameters pages are gated as a whole**: a database owner or a role's
  own defaults cover user-context parameters; a superuser-context one
  (`log_statement`) is refused by the server, not withheld.
- **Owner changes are gated on ownership only**: the server also wants
  membership (from 16, SET) in the new owner, and CREATEDB for a database;
  it refuses the change if those are missing.

## P8.7a Delete, Rename, Move to Schema: what they leave out

- **Force on Delete Database** (WITH (FORCE), never ticked when it opens)
  signals the other sessions; it does not get past a prepared transaction, an
  active logical slot or a subscription in the database, and a role that may
  not signal them is refused by the server.
- **What is withheld whatever the role holds** (`objectWithheld`): system
  objects and predefined roles, an extension's members (even their rename,
  which the server allows: the extension's scripts would name what is gone),
  template databases (clear Is Template first), the database the connection
  is on, the connected role.
- **No Move to Schema for an extension** (Extension Properties' SET SCHEMA,
  relocatable ones only) nor for a relation's parts, which follow their
  relation; a statistics object moves on its own. **No rename for an
  extension**: PostgreSQL has none.
- **A view's or materialized view's column renames but is not dropped**
  (ALTER TABLE … DROP COLUMN refuses one); Constraints exist on tables and
  foreign tables only.
- **Move to Schema lists every user schema** of the database but the
  object's own; CREATE on the target is the server's to refuse (the gate asks
  only ownership).
- **No DROP INDEX CONCURRENTLY**, no REASSIGN OWNED / DROP OWNED helper before
  a role's drop (pgmo has `Database.ReassignOwned`/`DropOwned`).
- **One object at a time from the tree** (a single selection), a batch from
  the Details pane; Rename and Move are the tree's alone, as gossms.
- **Session state keyed by a database's name** (saved folder filters) is not
  moved by its rename: the renamed database's folders start unfiltered.

## P8.7b New dialogs: what they leave out

- **New Sequence is not gated in the menu**: CREATE is per schema and the
  menu holds no schema's ACL; the dialog refuses a schema the role may not
  create in (`schemaCreateRefusal`). Its picker lists every non-system
  schema, those included.
- **No owner on New Sequence** (gossms has none either): Sequence
  Properties changes it. **No Parameters page** on New Role or New Database
  (ALTER … SET after the CREATE): their Properties have it.
- **The Owner picker lists every role but the predefined ones**: the server
  refuses one the connected role is not a member of (16: with SET); the
  picker does not narrow to those.
- **Member Of offers every role but `pg_database_owner`**; a row the role
  may not grant is locked, and refused at OK (`RoleGrantor`) if the facts
  were probed again since. New Role's
  memberships take the server's default options (16: INHERIT from the new
  role's Inherit, SET true); Role Properties' Member Of sets them per grant.
- **The selection does not follow the created object** to its new node; the
  folder reloads (gossms does the same). A role created here is unknown to the
  gate's role probe — offered — until a server-node Refresh.
- **New Tablespace was driven only to the server's refusal** (a missing
  directory): creating one needs an empty directory the server's account
  owns on the lab hosts, which pgMS's sessions cannot make. Its statement is
  covered by the Script Changes test.
- **New Extension lists only what the database has not installed**, from
  the server's control files; no extension the server lacks can be named.
- **Script Changes shows a password as the placeholder** in its query
  window.

## P8.7c New dialogs on schemas and relations: what they leave out

- **An item list's grid row shows the detail rows' edits only once another
  row is selected**; OK and Script read the edited values (the form's
  commit), so only the grid lags.
- **`TO someone, PUBLIC` is stored as PUBLIC alone** by the server (it
  warns); New Policy sends what was typed and does not warn first.
- **Only New Index and New Policy were driven on pg15**; the others on
  pg18. pgmo's `TestLiveObjectWrites` runs every CREATE on pg15 and pg18.
- **A context menu opened by Shift+F10 has no item selected**: Enter does
  nothing until ↓ (tuikit's menu, as goSSMS).

## P9.3 completion: what it leaves out

- **Where it runs**: the query panel (P9.4) and the New View/Materialized
  View query and New Function/Procedure body editors, all through
  `App.installCompletion`. The object view and Properties Definition pages
  are read-only and get none.
- **Per-keystroke cost** is the cursor's statement plus a copy of the
  script: `sqlparse.SpanCache` (W14, gossms's `PrefixCache` without "GO")
  resumes from the last `;` before both the cursor and the edit; 0.13 ms on a
  5000-statement script against 2.4 ms lexing from the top. Still O(script):
  flattening the lines (`FlattenLinesInto`) on each call. A keystroke that
  bumps the version twice (typing over a selection) costs one cold scan.
- **In a New dialog's editor Tab leaves the editor** with the popup open, Enter
  commits: tuikit's `propsheet.EditorRow` takes Tab before the editor sees it.
- **Ctrl+R reloads in the query panel only** (P9.4); a dialog opened after
  a change reloads on its own.
- **Not resolved**: `U&"…"` names (escapes undecoded);
  a parenthesised join's alias; columns added by a recursive CTE's
  `SEARCH`/`CYCLE`; temporary
  tables (another session's schema; the query panel's own temp schema
  could be read with its session).
- **In a routine's body**: a `BEGIN ATOMIC` one is read as part of its CREATE;
  a single-quoted one, and a dollar quote inside a body (`EXECUTE $q$ … $q$`),
  offer nothing. A `sql` body's parameters are not offered. In PL/pgSQL a name
  qualified by its block's label or the function's name (`f.p_id`), a `record`'s
  fields even when its query is known, and those of a standalone composite type
  are not either. A `RAISE … USING`'s
  options, `GET DIAGNOSTICS`' items, condition names but `OTHERS`, and
  `t%ROWTYPE` are not offered. A PL/pgSQL statement is found by lexing the body
  from its start: 0.22 ms per keystroke 500 statements in, 2.2 ms 5000 in; 30
  declarations in scope add 0.04 ms.
- **Not offered**: option words inside `WITH (…)`; sequences as FROM items.
- **In DDL** (`sqlparse/ddl.go`), what the snapshot has no names of: indexes,
  sequences, roles, databases, extensions, languages, access methods,
  constraints, triggers, policies, a composite type's attributes. Nor the
  columns ahead of their table (`GRANT SELECT (|) ON t`, a trigger's `UPDATE OF
  |`), a `CREATE STATISTICS`' columns, a range type's `SUBTYPE`, or a routine
  argument's first word, which may be its name or its type. `COPY` offers no
  materialized view, though 18 copies one out.
- **Of configuration parameters** (`completion_settings.go`): a routine's own
  `SET` clause, `GRANT SET ON PARAMETER`, a string parameter's values (the
  schemas of a `search_path`), `SET TRANSACTION`'s modes, and the parameters an
  extension defines once its library is loaded in the tab's session but not in
  the pool's. A read that failed is not retried until Ctrl+R or a reconnect.
- **`*` is not written out** (`completion_expand.go`) over a `NATURAL` join, a
  parenthesised join with an alias, `ROWS FROM`, a function returning
  `anyelement` (`unnest` too), or a derived column named by an expression the
  parser does not know the name of. A MERGE's `INSERT (` offers no "all
  columns".
- **A comma after a join's condition** (`FROM a JOIN b ON …, |`) still offers
  columns, not relations: `sqlparse.CurrentClause` stays in the ON. The item
  itself is read once typed.

## Paired tokens at the caret: what they leave out

- **Parentheses around a `;`**: a rule's `DO ALSO (SELECT 1; SELECT 2)` marks
  nothing (`sqledit/pairs.go`): brackets end at a `;`.
- **`THEN`, `ELSE`, `EXCEPTION` and the word after `END`** (`END IF`) are not
  marked; the caret must touch the `END` or its opener.
- **A body whose `LANGUAGE sql` follows it** pairs as PL/pgSQL, as it is
  coloured.
- **Cost**: 1 µs in a 20,000-statement script, but a body is read from its
  start: 22 ms at the end of one of 20,000 lines, once per caret position on a
  pairing token.

## P9.4 query panel: what it leaves out

- **Two backends per tab**: the tab's connection pool (IntelliSense,
  at most its idle connection) and its session. goSSMS's tab holds a pool
  and a session too; a tab sharing Object Explorer's pool would lose its
  `application_name` and die with Object Explorer's disconnect.
- **Every row is kept** in memory up to Max fetch rows (Options, 0 for
  none; P9.5).
- **A statement that failed after describing its columns** (a cancelled
  `SELECT pg_sleep(…)`, a row-time error) leaves its set as a tab, with
  the rows read before the failure, as goSSMS keeps a partial grid.
- **The database is the connection's**: the title bar's picker (P9.8)
  opens a new connection; New Query on another database's node opens a tab
  there.
- **The connection bar names the server as connected through**: a service
  connection reads "service pg18", not the host it resolved to.

## P9.5 results: what they leave out

- **Max fetch rows inside a transaction block fails it**: the cut is a
  cancel request (57014), and PostgreSQL fails the block on any error.
  Messages says so and the bar shows the failed state; a portal row limit
  (`Execute` with a max-rows count) would avoid it but needs the
  protocol below pgconn's `ExecParams`. A set that ended before the cancel
  landed keeps the transaction.
- **A user type's name is unknown**: `ColumnTypes` is pgx's name for the
  built-ins, "" for an enum, a composite or an extension's type (they are
  text-kind, left-aligned). Nothing shows the names yet; a header tooltip
  or Output Column Metadata would need `format_type` over the tab's pool.
- **bytea_output 'escape'** cells are not sniffed for pictures (only `\x…`
  hex is).
- **Results To Text** shows tabs and control characters as the editor
  does, not as psql escapes them; a header with a line break is laid out
  like a cell.

## P9.7 Format Document, files, export: what they leave out

- **A BEGIN ATOMIC body is not laid out**: CREATE FUNCTION has no clause
  rules, so its body keeps the source's lines, as any routine header
  does. A dollar-quoted body is never formatted (one token).
- **A psql script is refused whole** at its first meta-command or COPY
  data's `\.` line; a selection of its SQL statements still formats. A
  selection of COPY rows alone has no backslash to see, and is laid out as
  SQL.
- **CTE SEARCH/CYCLE clauses, MERGE's RETURNING (17+), TABLESAMPLE's
  REPEATABLE, OVERRIDING in odd places** are laid out inline and their
  unreserved words keep their case.
- **The grid sort is code-point order**, not the column's collation; a
  money column sorts as text (its `lc_monetary` form); a non-ISO
  DateStyle's timestamptz falls back to text.
- **Recovered files are not offered at start**: they wait in
  `config.RecoveredDir` for File > Open, as goSSMS has it.
- **File > Open has no .plan file** (gossms's .sqlplan): the EXPLAIN
  viewer is P12.

## P9.8 session settings: what they leave out

- **An empty search_path cannot be typed**: the prompt refuses an empty
  value; `SET search_path = ''` in the editor does it, and the toolbar
  shows it after the run. No Reset to the role's default either (`RESET`
  in the editor).
- **A script's own SET is not pinned**: Reconnect and a database change
  set again only what was chosen on the toolbar.
- **The settings read after a run is one more round trip**, inside an open
  transaction too; a `statement_timeout` short enough to cancel
  `current_setting` there would fail the transaction.
- **Other settings** (`work_mem`, `role`, `timezone`, `application_name`)
  have no cell: SET in the editor.
- **Autocommit off is not saved** with the window or in Options: each tab
  starts with it on, as psql starts.

## P10.1 scripting: what it leaves out

- **Families without a tree node** (cast, operator, collation, text search
  objects, language) are scripted by pgmo but
  not in the table until Object Explorer lists them.
- **No ALTER for a foreign table, sequence, type or domain**: PostgreSQL's
  ALTERs there change one property each; the Properties sheets' Script
  Changes is that script.
- **Maintenance scripts are the plain forms**; options (FULL, FREEZE,
  CONCURRENTLY, VERBOSE) are typed in the editor, or chosen in the
  Maintenance cascade (P10.4). A foreign table offers no ANALYZE yet.
- **A foreign table's DML templates are checked as text only** in the live
  test: running them needs a wrapper with a handler.
- **Script To File proposes `schema.name.sql`** for a routine, as gossms
  does: two overloads propose one name, the second save asking to
  overwrite.

## P10.3 Generate Scripts: what it leaves out

- **Custom Properties do not reach pg_dump**: they are runtime parameters,
  which libpq refuses as connection keywords, and pg_dump sets the session
  it needs. A `role` set there is not assumed.
- **pg_dump scripts every kind**: a subset on Objects is refused with it
  rather than mapped onto `--schema`/`--table`, which select by name, not
  kind.
- **A partial script is not closed under its dependencies**: a table
  ticked without the types or sequences it uses names them as if present.
  The header says so; closing the set would be a pgmo feature.
- **No object-by-object picker** (SSMS's "Select specific database
  objects"): the Objects page picks kinds, which pgmo's `Kinds` filter
  takes as is.

## P10.4 Maintenance: what it leaves out

- **Not in the Details pane**: the cascade is Object Explorer's; a Details
  row's menu has Delete and friends only.
- **No schema scope** (REINDEX SCHEMA), no database-wide CLUSTER, no
  ANALYZE of a foreign table, no VERBOSE, PARALLEL, SKIP_LOCKED,
  INDEX_CLEANUP or TABLESPACE: a script (Script on the confirmation, then
  edit).
- **A partition's MAINTAIN grant is not read**: a partition listed under
  its parent carries its own owner but no ACL, so on 17+ a non-owner holding
  MAINTAIN on the partition alone sees its items greyed.
- **Cluster on This Index is offered on every index**: the server refuses
  one whose access method cannot cluster (hash, GIN, BRIN), with its own
  message; the node does not carry the method.
- **Modal**: a long VACUUM FULL holds the window until it finishes or is
  cancelled; a Background Task form (P10.3's) would free it.

## P11.1 activity collection: what it leaves out

- **The monitor's own transactions are not subtracted** (about three a
  second at the 2-second rate): pg_stat_database cannot tell them apart.
- **No per-relation I/O on 15**: `pg_statio_*` is per database; the
  cluster's I/O there is `pg_stat_database`'s and `pg_stat_bgwriter`'s
  blocks, with no extends, evictions or writebacks.
- **Latency timing coverage is unverified**: session settings may differ, so
  the observed ratios can underestimate latency; unavailable intervals are gaps.
- **`pgbench` is not installed** on the development machine
  (`pg_wrapper: pgbench was not found in /usr/lib/postgresql/18/bin`),
  though `testing.md` lists it; P11's 30-minute exit run needs it, or
  `cmd/amdemo/loadtest.sql` (P11.2), a psql load of short statements.

## P11.2 dashboards: what they leave out

- **Latency history outliers compress small values**: the adaptive scale
  includes all retained values, so a large outlier can make smaller values
  difficult to see until it leaves history. Scale contraction after removing
  an outlier was not independently verified visually during B08 acceptance.
- **Latency Sample bars retain a 0–50 ms reference scale**: values beyond
  the scale are clipped as bars, though their numeric readouts remain visible.
- **No per-relation I/O view on 15** (`pg_statio_*`): it is per database,
  so a cluster-wide view needs a pool per database; the plan's "`pg_statio_*`
  on 15" is the cluster's blocks from `pg_stat_database` and
  `pg_stat_bgwriter` (P11.1) instead. Nor a per-process I/O panel from
  `SampleDetail.IOByProcess` on 16+, collected but not drawn.
- **A long statement's work shows when it ends**: a backend reports its
  counters to the cumulative statistics when it goes idle, so one CALL or
  statement running for minutes adds nothing to TPS, tuples or WAL until it
  finishes, then all at once. The waits (a gauge) show it working
  meanwhile. Found driving the first load script (one looping CALL); not
  said on screen.
- **Sample's database names are clipped** to the bar label width
  ("pgms_test_am12…"); the full name is not offered.
- **No tooltip on Sample**: its bars carry their values, so a click there
  pins nothing (gossms's pins its memory composition bar, which pgms has no
  counterpart of).

## P11.3 Processes and Blocking: what they leave out

- **No `pg_signal_autovacuum_worker` (18)**: an autovacuum worker has no
  role, so the gate offers its signals to a superuser alone; a holder of
  that predefined role may signal it on 18 but is withheld. pgmo does not
  probe the role.
- **The non-superuser gate is unit-tested, not driven**: the lab logins are
  superusers and a second login needs a password; the rule itself was
  probed with `SET ROLE` on pg15 and pg18.
- **No sorting or filtering** of the grids (gossms's have none either), no
  auto-refresh, and no "open the query in an editor".
- **The confirmation centres its lines** (tuikit's ConfirmDialog), as
  gossms's Kill Process prompt does.

## P11.4 Locks and Progress: what they leave out

- **No blocking view of locks**: the Locks grid lists, it does not pair a
  waiter with the lock it waits behind (Blocking has the tree by process).
  An `object` lock's `classid` is a number, not the catalog's name.
- **Naming opens a pool per database** with unnamed relations, kept until
  pgmo evicts it; those idle connections show on Processes with Idle
  Sessions on, as the monitor's own application name.

## Found in W33 (2026-12-22)

- **S in Topology keeps the graph's bounds for the list of servers** until the
  next resize: two blank rows above it, and fewer rows than fit (seen in W62).

## P11.5 Top Queries: what it leaves out

- **A window reaches back only as far as the panel has been open**: the
  readings (one a minute, thinned to a quarter hour after an hour and four
  hours after a day, kept 30 days) live in the panel and go with it; a window
  longer than that says what it covers. No readings between sessions, none of
  other roles' statements (the server withholds their ids), and a window's
  rows carry only the differenceable counters (no min/max/stddev, I/O times,
  JIT). A cluster of thousands of statements keeps hundreds of readings of
  them in memory.
- **Show Plan plans as pgMS's login** with the database's default
  `search_path`, not the original session's: an unqualified name the
  original resolved elsewhere fails or plans another relation.
- **pgMS's own reads are counted** among the statements (the setup read,
  Top, EXPLAIN): the extension cannot be told to skip a session.
- **No footer actions** for the panel, and no keyboard path to the toolbar
  but F5 (as gossms's Query Store panel).
- **An open panel is not re-pointed** by opening Top Queries again on the
  same database from the server (all) or the node (one): it is raised with
  its own Database choice.

## P11.6 Server Log viewer: what it leaves out

- **The non-superuser paths are unit-tested, not driven** (pg_monitor's
  listing, the current files alone, Rotate withheld): the lab logins are
  superusers (§ P11.3).
- **A file is parsed with today's `log_line_prefix`**: an older stderr
  file written under another prefix parses as unformatted lines. csvlog
  and jsonlog are unaffected.
- **Follow keeps every entry**: a server logging heavily for hours grows
  the grid without bound until Refresh.
- **No severity selector**: the Filter matches text ("ERROR"), not a
  severity and above.
- **No Object Explorer nodes for log files**, and no footer action.

## P12.1 EXPLAIN plan model: what it leaves out

- **A CTE read by several CTE Scans** is charged in full to the first;
  the others keep the share of its work they pulled.
- **An InitPlan used by several nodes** is charged to the first in
  preorder, which may not be where it ran first.
- **A row estimate under a Limit** (or any parent that stops reading)
  reads as an overestimate: the node was not run to the end.
- **A Gather that never ran** gives its input one process.
- **psql's aligned output** ("QUERY PLAN" header, "+" continuations) is not
  a plan document: saving needs `-At` or `\o` of unaligned output.

## P12.2 EXPLAIN plan viewer: what it leaves out

- **The Text tab guesses two things** the JSON does not hold: a trigger's
  relation is named only when the triggers are on several tables (the
  server also names it for one fired on a table the statement did not
  modify), and "Inner Unique" is written only on a VERBOSE plan.
- **A large Seq Scan on an estimated plan** is judged by the rows the
  planner expects it to return: a filter that removes most of a large
  table hides it.
- **A Hash whose batches grew** ("Batches: 4 (originally 1)") is checked
  against explain.c and a unit test, not a live plan: the live cases did
  not make one.
- **The statement bar's text** is auto_explain's Query Text; EXPLAIN's own
  plan of several statements (a rule's rewrite) shows none.
- **A rule that adds a NOTIFY loses the whole plan** (found in W42): EXPLAIN
  (FORMAT JSON) writes a utility statement as a bare string (`"Notify"`,
  pg15 and pg18), which pgmo's `ParseExplainJSON` refuses ("entry 1 is not
  an object"). It should become a statement without a plan tree, which
  planview already shows; `explain.newStatement` needs a nil-`Plan` guard.
  The same string answers `CREATE TABLE IF NOT EXISTS … AS` of a table that
  exists (`"CREATE TABLE AS"`, W60): a query window whose only plan it is
  reports "the document holds no plan".

## P12.3 Query window plans: what they leave out

- **An actual plan has no rows**: EXPLAIN ANALYZE returns the plan
  instead (`docs/decisions.md` § Query window plans). auto_explain with
  `log_level = notice` would give both, for a superuser only; not done.
- **Writes are told by keyword**: a SELECT calling a function that writes
  runs without the prompt (rolled back all the same), and a WITH whose
  column or alias is named `insert`, unquoted, asks needlessly.
- **What a rollback cannot undo is not undone**: sequences advanced by
  nextval, work through dblink, a notice sent.
- **No generic plan**: a statement holding `$1` fails as Execute's would;
  Top Queries' Show Plan is the way to GENERIC_PLAN.
- **Driven on pg18 only**; the session code is live-tested on pg15–pg18
  (`TestLiveExplainEstimated`, `TestLiveActualPlan`).


## P12.4 Plan comparison: what it leaves out

- **Pairing is greedy by sibling order**: an Append whose partitions were
  pruned differently pairs what matches and leaves the rest one-sided; a
  subtree that moved under another parent shows twice, once a side.
- **Node times are not compared**, only shown in each plan; a comparison
  of two analyzed runs says nothing about which node got slower.
- **No graph side by side**: the comparison is gossms's two grids; Enter
  opens a side in its own plan panel.
- **A `.json` that is a plan cannot be opened as text** from File > Open;
  its JSON tab holds the document, and Copy takes it.

## P13.2 client tool credentials: what they leave out

- **A service file entry holding a password beats the one typed** for
  every client tool: libpq reads the service before the password file pgMS
  writes, where pgmo puts the typed field first. Passwords in a service
  file are rare and discouraged; not worked around (resolving the service
  in pgMS and passing its keywords instead would be).
- **A password file outlives a killed pgMS**: it is removed when the tool
  exits, but a pgMS killed (SIGKILL, a crash, power loss) mid-run leaves
  its `pgms-*.pgpass` in the user's temporary directory, mode 0600. No
  sweep at start-up: another pgMS may be mid-run, and a pg_dump -j or
  pg_dumpall reads the file all along its run, so no age is safe.
- **A client key passphrase (`sslpassword`) is refused**: libpq reads it
  from no file or variable. pgMS's Connect dialog never sets one.

## P13.3 Backup dialog: what it leaves out

- **Validate's command line is clipped** to the status line's three rows:
  the `--dbname` text alone takes most of one. No way to copy it yet.
- **No per-method compression level** (`gzip:9`, `zstd:19`): the method's
  default level only. pg_dump 15 gets gzip at 6 and refuses lz4/zstd.
- **No other pg_dump switches** (`--no-owner`, `--no-privileges`,
  `--clean`, `--create`, `--exclude-table-data`, `--section`): the plan
  named the ones here; the restore side (P13.4) carries owner and
  privilege choices.
- **An exclude pattern that matches nothing is not reported**: pg_dump's
  `--strict-names` covers the included ones only, so a mistyped exclusion
  leaves the table in the backup.
- **The last folder is the session's, then the history's** (P13.6): a
  backup that failed is not recorded, so only a success carries its folder
  to the next session.

## P13.4 Restore dialog: what it leaves out

- **No selective restore**: no entry picker over the `--list` (`--use-list`),
  no `--schema`/`--table`/`--section`, no `--data-only`/`--schema-only`.
- **No `--role`, `--no-comments`, `--disable-triggers`, `--no-tablespaces`**
  or other pg_restore switches: the plan named the ones here.
- **A database pgMS creates takes the server's defaults** (encoding, locale,
  owner = the connected role): `--create` is the way to keep the dumped
  database's.
- **Other sessions on a `--create --clean` target are not terminated**:
  pgMS releases its own idle connections; another session makes
  pg_restore's DROP DATABASE fail, which is the failure shown.
- **The percentage is approximate**: a few entries (an ACL, the encoding)
  print no step line, so a run can jump from below 100.
- **Validate's command line is POSIX-shell quoted on every platform** (this
  dialog's, Back Up's and Back Up Globals'): on Windows a path is shown as
  `'C:\…\app.dump'` and the `--dbname` value's `'\''` escapes do not paste
  into cmd or PowerShell. Found at P15.1.6; display only — the run passes
  arguments directly, not through a shell.

## P13.5 Back Up Globals: what it leaves out

- **No restore of a globals script in pgMS**: it is replayed with psql;
  a query window would need its `\restrict` lines stripped (StripRestrict)
  and a role that exists already fails its CREATE ROLE.
- **No `--no-comments`, `--no-security-labels`, `--no-tablespaces`,
  `--binary-upgrade`** or a roles' filter: the plan named roles and
  tablespaces.
- **Not driven as a role that is not a superuser**: the Connect dialog
  would not open a session with a `role` Custom Property; the forced
  box is unit-tested over a probed fake, pg_dumpall's refusal live.

## P13.6 Backup history: what it leaves out

- **Only backups pgMS ran on this machine**: a `pg_dump` run elsewhere, or
  by another pgMS, is not in it; a restore is not recorded (gossms's msdb
  restorehistory has no counterpart read anywhere either).
- **No delete or prune** from the list: the file keeps the newest 1000; a
  missing file stays listed, marked.
- **Failed and cancelled backups are not recorded**: msdb records only the
  sets written, and the list is for restoring from.
- **The cluster key is the resolved host and port**: a cluster reached by
  two names (`ubusql1` and its IP address) keeps two histories.

## P14.3 Replication: what it leaves out

- **The standby half is unit-tested only**: no lab cluster is a standby
  (§ Environment), so the dashboard's standby summary (replayed and
  received positions, replay delay, the WAL receiver) and a standby's
  synced slots have never been driven live.
- **A role without pg_read_all_stats** was not driven live: the note
  saying the server withheld sender details, and the "—" cells, are
  unit-tested; pgmo's live suite covers the read.
- **Properties are read only** and only a publication's and a
  subscription's (W11): a slot has none, Details shows every field pgmo
  reads. A publication's and subscription's tables are Properties pages,
  not child folders, and their leaf Details stays the record, not gossms's
  list of articles; a publication's comment is shown, not edited. gossms's
  Snapshot, Subscription Options and publisher-side Subscriptions pages
  have no PostgreSQL counterpart.
- **No WAL Senders folder** in the tree: a sender is a process, not a
  catalog object; its lag is the dashboard's. Nor a cluster-wide
  Subscriptions folder under Replication (gossms's Local Subscriptions):
  each database lists its own, and the dashboard lists every one.
- **Writes** (create or drop a slot, publication or subscription, enable,
  disable, refresh, skip) are P16.3's deferred family (D4: read-only v1).
- **The dashboard reads on Object Explorer's connection**, as gossms's
  Always On dashboard does, not on a connection of its own as Activity
  Monitor does: seven short reads per tick, every 10 s by default.
- **No history**: each reading replaces the last; lag over time would be
  an Activity Monitor–style collector.

## Packaging: .sql file association

- **macOS has no `.sql` association** (as gossms). Linux lists pgMS under
  Open With via `MimeType=` in `packaging/linux/pgms.desktop`; pgms has no
  Windows Store package (out of plan), so the Windows archive registers
  nothing. A Homebrew formula cannot add one, because LaunchServices learns
  document types only from an `.app` bundle's `Info.plist`
  (`CFBundleDocumentTypes` plus a `UTImportedTypeDeclarations` entry for
  `.sql`). Closing this would take a launcher `pgMS.app` that runs
  `pgms <file>` in a terminal, a Homebrew Cask that installs it, and
  Developer ID signing plus notarization.
- **The Linux association was checked with `gio mime`, not a double-click in
  a desktop session** (P15.2.4), and under Linuxbrew it is usually invisible:
  `/home/linuxbrew/.linuxbrew/share` is not on `XDG_DATA_DIRS` by default.
  The same applies to the launcher itself.

## P15.2 packaging: what a release run still needs

- **Homebrew deploy key** (P15.2.2): the `homebrew` job checks out
  `radix29/homebrew-tap` with `secrets.HOMEBREW_TAP_DEPLOY_KEY`, which
  radix29/pgms does not have yet (it has no secrets at all), and the tap's
  only deploy key is gossms's. Before the first tag the author adds a
  write-enabled deploy key "pgms release workflow" on the tap and its
  private half as that secret on radix29/pgms. Until then the job fails at
  checkout, after the release itself has published (it does not block it).
- **APT deploy key and signing key** (P15.2.3): the `apt` job needs
  `secrets.APT_REPO_DEPLOY_KEY` (a write-enabled deploy key "pgms release
  workflow" on `radix29/apt`, whose only key is gossms's) and
  `secrets.APT_REPO_GPG_KEY` (the private half of the existing repository
  key, the one published as `gossms.asc` — the same value gossms holds).
  Both are the author's to add on radix29/pgms. Missing either fails the job
  at checkout or signing, after the release has published.
- **radix29/apt's README** documents only gossms, and its keyring/list
  file names are `gossms.*`. The workflow never touches it; the author adds
  a pgms install section (`apt-get install pgms`, same key and source line —
  one source line serves both packages).
- **gossms's `apt` job omits `dpkg-scanpackages --multiversion`** (gossms
  bug, at the baseline and on `origin/main`): its comment says the index
  lists every version, but it keeps only the newest per package — the live
  index lists gossms 1.0.2 alone though the pool holds 15 versions. pgms's
  job passes `--multiversion`, so a pgms release republishes every gossms
  version; the next gossms release drops older versions again, of both
  packages (`apt-get install pgms=<old>` breaks until pgms's next release).
  Not ported as-is; report to gossms.
- **Concurrent pushes to radix29/apt**: gossms and pgms both push there; if
  both release at once the second push is rejected (non-fast-forward) and
  its `apt` job fails — re-run it.
- **Never run in Actions**: the render, commit and verify steps were
  dry-run locally only; the first real run is the v0.1.0 tag.

## P15.2.5 Check for Updates by install channel: what was not exercised

- **No live success against radix29/pgms**: it has no published release, so
  the real check reports "github returned 404 Not Found" until v0.1.0. The success path was driven against gossms's releases API in a
  throwaway build.
- **APT detection was not run against a real install**: `pgms.list` matching
  is unit-tested on a stand-in list; installing the `.deb` needs root. The
  Homebrew path was driven from a fake `Cellar/pgms/<v>/bin` with the
  `bin/` symlink on Linux, not a real `brew install` or macOS.
- **The Store channel is still gossms's `AppxManifest.xml` file check**
  (`version.StoreInstall`), not `GetCurrentPackageFullName`: a Win32 call
  needs a `_windows.go` file, which the existing comment rules out. Hiding
  the menu item has not been seen in a real MSIX install (no Store package
  yet).
- **gossms has no install-channel check**: report to gossms (its Homebrew
  and APT users are sent to the GitHub download).
