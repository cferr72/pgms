# Fix progress

Log of the bug-fixing loop over pgms and pgmo restarted 2026-12-24 on branch
`fix/open-threads` (pgms) and `fix/open_threads` (pgmo). The previous loop's
log is in git history. One entry per issue, with any decision taken; what could
not be decided is under § Needs the author.

## Fixed

1. **A role could not delete its own user mapping** (pgms): Delete was gated on
   the foreign server's owner alone. It is now also offered to the mapped role
   itself with USAGE on the server, the rule confirmed on pg15 and pg18 with
   throwaway roles (not to a member of the mapped role, nor for PUBLIC's).
2. **A renamed database's folder filters were lost** (pgms), and a dropped
   one's came back on a new database of the same name. Rename moves them, Delete
   forgets them.
3. **A killed pgMS left a run's password file in the temporary directory for
   good** (pgms). *Decision:* no age makes a sweep safe (pg_dump -j rereads the
   file), so each file now names the processes that need it, pgMS and the tool,
   and the next pgMS to start removes those whose processes have all ended.
   Tested on Linux and Windows, live on pg15 and pg18.
4. **Cluster on This Index was offered where the server refuses it** (pgms): on
   a hash, GIN, SP-GiST, BRIN, partial or invalid index it is now greyed with the
   reason (checked on pg15 and pg18). *Decision:* an extension's access method
   stays offered, since pgMS cannot tell.
5. **A scripted typed table lost its type, and a table or materialized view its
   access method** (pgmo): `CREATE TABLE … OF type` came back as a plain table,
   and `USING` was dropped without a note. Both are read now
   (`Table.OfType`, `AccessMethod`) and restated, a partition's access method
   where it is not its parent's (17+). Checked against pg_dump on pg15-pg18.
   *Decision:* the default, heap, is left unsaid, as the default tablespace is.
   A typed table's identity column is written as an ALTER, its CREATE being
   refused one.
6. **A database's script left out its privileges** (pgmo): one closed to PUBLIC
   (`REVOKE CONNECT … FROM PUBLIC`) was recreated open to every role. The ACL,
   already read for Database Properties, is restated now. Replayed on pg15 and
   pg18.
7. **A wider pg_dump comparison found seven faults in the whole-database script**
   (pgmo), all fixed and compared on pg15-pg18 with no difference left
   (`TestLiveScriptFidelityMore`): a false dependency-loop warning on every
   partitioned table with a key; a key's fillfactor and index tablespace lost;
   invalid SQL for a hypothetical-set aggregate over `VARIADIC "any"`; an
   `ALTER DEFAULT PRIVILEGES … REVOKE` lost, leaving new functions open to
   PUBLIC; a schema's default privileges set before its objects, which then
   gained them; a foreign table's extended statistics and a foreign partition's
   trigger state lost. *Decision:* an invalid index left by a failed `CREATE
   INDEX CONCURRENTLY` is a note in the script, not an index: pg_dump leaves it
   out too.
8. **A password only SASLprep prepares as the server does could not log in**
   (pgmo): one with full-width letters, ligatures or the like worked in psql and
   not in pgMS. `Connect` now tries a refused one again as the server prepares
   it. *Decision:* the typed form is still tried first, since md5 and LDAP
   servers compare it as typed. Live on pg15 and pg18.
9. **A range type with a CANONICAL function did not replay** (pgmo; its shell is
   scripted first now, live on pg15 and pg18), and **an exclusion constraint's
   index lost its tablespace** (unit-tested: the lab has no extra tablespace).
10. **Small ones** (pgms, unit-tested): a money column sorts by amount, not as
    text; the search_path prompt takes `''` or `""` for none; a role created,
    renamed or dropped here is known to the permission gate at once, not after a
    server Refresh.
11. **Validate's command line could not be read whole or copied** (pgms): Back
    Up Database, Back Up Globals and Restore have a Copy button beside it.
    Driven in the built program. **Activity Monitor's Sample cut database and
    wait event names** at a third of their panel; they get up to half now.
12. **Every node under a LIMIT was reported as badly overestimated** (pgms, plan
    viewer and `plan` command): it returned few rows because the Limit stopped
    it. Such a node has no estimate verdict now, unless the Limit came up short
    and so read its input to the end. Checked on pg15 and pg18.
13. **A failed concurrent index build left an invalid index and New Index did not
    say so** (pgms): a retry then failed with "already exists". The message now
    says an invalid index may be left, and the Indexes folder is re-read. Which
    errors leave one was probed on pg15 and pg18. *Decision:* "may", since the
    server gives one failing WHERE clause the same code before the index exists.

### Loop restarted 2026-12-24 on `feat/catchup` (both repositories)

14. **Four things a whole-database script lost without a word** (pgmo; found by a
    third, harsher comparison with pg_dump, checked on pg15-pg18): `REVOKE USAGE
    ON SCHEMA public FROM PUBLIC`; every GRANT and REVOKE run on a system object
    or an extension's member (`pg_sleep` closed to PUBLIC came back open); `ALTER
    … DEPENDS ON EXTENSION`; an identity sequence LOGGED on an unlogged table, or
    the reverse. *Decisions:* a member's privileges are written with its CREATE
    EXTENSION, so `Script Extension as` has them too; `information_schema`'s are
    left out, as pg_dump does, since the server records no starting state to
    compare with.
15. **An object of a kind pgmo does not script was left out silently** (pgmo): a
    conversion, transform, access method, operator class or family, publication
    or subscription is now a "not scripted" note, counted in pgMS's result.
    *Decisions:* an attached partition whose columns are in another order comes
    back in its parent's, and an invalid partitioned index comes back valid; both
    are recorded in pgmo's `OPEN-THREADS.md`, not changed.
16. **`-o json` named no type for 60-odd built-in ones** (pgms): a `timetz`,
    `money`, `regclass`, `tsquery` or `void` column had `"type": null`, which
    `docs/cli.md` keeps for a user's type. pgMS now has the names pgx lacks. Live
    on pg15 and pg18.
17. **`data profile` failed for a whole table with an array or composite column
    whose type does not sort** (pgms; `point[]`, a row holding json) once it held
    two values: the server prepares `min()` over one and refuses to run it. Such
    a column has no min and max now. Live on pg15 and pg18.
18. **`maint backup-history` with no argument asked for "a relation"** (pgms): it
    asks for a database now.
19. **Used by listed operators of one name as identical rows** (pgms; `ext.~~`
    twice), so choosing one could open another. An operator now shows its operand
    types, an operator class or family its access method. Seen in the built
    program on pg18.
20. **A table's script lost the sequences its columns own** (pgmo). DROP TABLE
    drops a serial's sequence, so DROP AND CREATE failed on the default's
    `nextval`. The table's (and foreign table's) script now creates them first
    and attaches them after, each given its owner before `OWNED BY`, which the
    server refuses between two owners.
    **Decision:** a partitioned table's DROP takes its partitions and their
    rows; the script does not recreate them, and now opens with a warning
    naming them.
21. **New dialogs: a list's grid row lagged behind its detail rows** until another
    row was selected (pgms). It follows each edit now, Kind's drop-down
    included. *Decision:* tuikit is not changed: the rows' own `SetOnChange`
    commits and redraws, as gossms's policy categories do. Compared with the old
    build on pg18.
22. **A mistyped exclude pattern in Back Up Database went unreported** (pgms),
    and the table was in the backup. Before the backup, pg_dump now matches the
    exclude patterns itself: run with them as included ones under
    `--strict-names`, and stopped once it is past them (0.1 s, plus one more
    run per pattern that matches nothing). **Decision (the author):** the dialog
    asks "Back up anyway?", No the default; `maint backup` backs up and warns.
    Live on pg15 and pg18.
23. **One server reached by name and by address had two backup histories**
    (pgms; pgmo gained `Server.SystemIdentifier`). They are joined by the
    server's system identifier. **Decision (the author):** a standby or a file
    copy shares its original's history, a backup taken at another address
    naming it (`maint backup-history` has a `server` column); a record with
    the same host and port still matches, so old ones need no migration.
24. **A partition lost what an index made with its parent's had of its own**
    (pgmo; `Index.Root` is new), in a whole-database script and in its own:
    replica identity, CLUSTER ON, name, comments, tablespace, storage parameters
    and statistics targets. *Decision:* not pg_dump's index-by-index ATTACH: only
    an index with something of its own gets statements, the first a DO block
    that finds it by the topmost index's name and renames it.
    Storage parameters on a partition itself partitioned, which the server
    refuses to change, take a DETACH, its indexes made anew, and an ATTACH; where
    that would drop a view's primary key or a constraint of a partition below,
    the replay warns and leaves the parent's.
    Live on pg15-pg18, no difference from pg_dump.
25. **Operator classes and families are scripted** (pgmo; `OperatorClasses`,
    `OperatorFamilies`, `ScriptOperatorClass` and `ScriptOperatorFamily` are
    new), and so is what needs one: an index, an exclusion constraint, a
    partition key, a range type. Generate Scripts has a row for each kind. Live
    on pg15-pg18, no difference from pg_dump. *Decisions:* two things pg_dump
    loses are kept: an operator added to a built-in or an extension's family,
    and a family with an operator over a range type of one of its own classes.
26. **Access methods are scripted** (pgmo; `AccessMethods` and
    `ScriptAccessMethod` are new), with the classes, indexes, tables and
    materialized views on one, which were notes; Generate Scripts has a row for
    them. **A built-in or an extension's operator added by hand to an
    extension's operator family** is no longer left out. *Decision:* the server
    does not record who added it, so one written by the transaction that created
    or updated an extension is taken for the extension's, and any other is added
    only where it is missing. Live on pg15-pg18.

## Needs the author

Nothing open.
