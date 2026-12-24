# Fix progress

Log of the bug-fixing loop over pgms and pgmo started 2026-12-24 on branch
`fix/open_threads` of both repositories. One entry per issue, with any
decision taken; what could not be decided is under § Needs the author.

## Fixed

1. **pgms tests failed after changes in the siblings** (pgms). `internal/cli`:
   the security grant fake answered 40 columns where pgmo's column read now
   takes 46 (the identity sequence's ACL and comment), and
   `TestSecurityGrantDryRun` panicked on it. `sqledit`: tuikit `72d4129` gave
   the Default palette a green `EditorSystemObject`, which the test still
   expected to be plain text. *Decision:* the tuikit colour is deliberate
   ("as SSMS pairs them"), so the test follows it; plain text stays tested with
   a palette that leaves the role unset.
2. **pgmo's per-database pool test was called flaky in three threads** (pgmo,
   docs only). Already fixed by `c948c99` (each open of a fake has its own
   handle): 30 of 100 runs fail on the commit before it, 0 of 450 now. The
   threads are closed.
3. **Server Log: a stale press on "Follow: On" restarted Follow** after it had
   stopped itself (pgms). The cell now carries its state (`ToolCell.LiveID`),
   so a press on the old state does nothing.
4. **Server Log: Follow grew the grid without bound** (pgms). *Decision:* it
   keeps the newest 100,000 entries, or as many as the last read brought when
   that is more; the status line says how many were dropped.
5. **A password in a service file entry beat the one typed** for pg_dump,
   pg_restore and pg_dumpall (pgms). *Decision:* the run reads a private copy
   of the entry without the password, rather than having its keywords expanded
   on the command line, which would show them in a process list. Live-tested on
   pg15 and pg18; the unfixed code fails the same test.
6. **The Connect dialog showed no fields on an 80x12 terminal** (pgms). Custom
   Properties kept its full height there; it now gives rows to the tab, as
   gossms `3fc8ac5` (on its unmerged `fix/open_threads`). The Entra note in the
   same place is cut with it. A service list longer than the room beside its
   field scrolls. Driven at 80x12.
7. **F1 help was wrong about Ctrl+Up/Down in a query window** (pgms): it gave
   the directions the wrong way round, and did not say that the keys move the
   bar only while the results have the focus.
8. **Signals on an autovacuum worker were withheld from holders of
   pg_signal_autovacuum_worker** (18; pgmo and pgms). pgmo now probes the role
   and the gate offers Cancel Query and Terminate Session on workers, not on
   the launcher. The rule was confirmed on pg18 with throwaway roles against a
   running worker. The command line's `monitor kill` still signals client
   sessions only, by design.
9. **The scripter lost what an inherited column has of its own** (pgmo): an
   inheritance child's identity and generation expression (17+), a partition's
   identity (15 and 16), and foreign column options of either (postgres_fdw's
   `column_name`, so the scripted table read the wrong remote column). All are
   restated now. Checked against pg_dump on pg15-pg18; where a parent's default
   was dropped for an identity, pg_dump's own script fails to restore and
   pgmo's does. Left documented: a partition's replica identity or CLUSTER ON
   over an index its parent created, whose name the server chooses anew.

## Needs the author
