# Fix progress

Log of the bug-fixing loop over pgms and pgmo restarted 2026-12-24 on branches
`fix/open_threads` (pgms) and `fix_open_threads` (pgmo). The previous loop's
log is in git history (`git show 7db46e3:docs/fix_progress.md`). One entry per
issue, with any decision taken; what could not be decided is under § Needs the
author.

## Fixed

1. **A Parameters page's grid showed a typed value only once another row was
   selected** (pgms; Database, Role, Function and Table Properties, New Table
   and New Function). It follows each keystroke now, as the New dialogs' lists
   do. Seen in the built program on pg15.
2. **A node its parent stopped reading was reported as badly overestimated**
   (pgms, plan viewer and `plan` command): the scan behind an `EXISTS`, the
   longer side of a merge join, the inner side of a semi, anti or unique nested
   loop, the outer side of a hash join whose hash table is empty. Such a node has
   no estimate verdict now, as under a Limit since the last loop. *Decision:*
   EXPLAIN does not say which side of a merge join ended first, nor (before 17)
   which subplan is an `EXISTS`, so either is left without a verdict rather than
   accused. Live on pg15-pg18.
3. **A procedure with OUT arguments could not be altered beside an overload**
   (pgmo, pgms): Delete, Rename, owner, comment, GRANT and its script named it by
   its inputs, and the server, which also reads the list as every argument,
   refused `p(integer, integer)` as "not unique". The OUT arguments are named now
   (`RoutineIdentity.SignatureArguments` is new). Found with PostgreSQL's own
   regression database, scripted whole and compared with pg_dump. Live on pg15
   and pg18.
4. **A race in a test** (`TestWriteReloadsUsedBy`, pgms), its only fault: the
   program is sound.

## Needs the author

Nothing open.
