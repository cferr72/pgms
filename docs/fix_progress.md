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
3. **A procedure and its overload with an OUT argument could not be altered**
   (pgmo, pgms): Delete, Rename, owner, comment, GRANT and its script named it by
   its inputs, and the server, which also reads the list as every argument,
   refused `p(integer, integer)` as "not unique". Every argument is written with
   its mode now, as pg_dump does (`RoutineIdentity.SignatureArguments` is new). Found with PostgreSQL's own
   regression database, scripted whole and compared with pg_dump. Live on pg15
   and pg18.
4. **A race in a test** (`TestWriteReloadsUsedBy`, pgms), its only fault: the
   program is sound.
5. **A table's script lost or refused six things** (pgmo; PostgreSQL's regression
   database again, compared with pg_dump on pg15-pg18): a partition's columns
   came back in its parent's order, changing what `INSERT` without a column list
   and `SELECT *` mean; the second of two keys on the same columns, which `CREATE
   TABLE` drops without a word; on 15, an inheritance child repeating a generated
   column could not be created; on 18, a child's own `NOT NULL` beside its primary
   key could not either, a partition's `NOT NULL` lost its name, and one validated
   where the parent's is not came back unvalidated. *Decision:* a partition is made
   on its own and attached only where its order differs; elsewhere it stays the
   shorter `PARTITION OF`.
6. **Conversions, transforms and publications were not scripted** (pgmo, pgms):
   Generate Scripts and `pgms script db` left a comment for each, and for every
   object needing one: on pg15 a single transform lost every SQL function using
   its type, with the views and aggregates over them. All three are scripted now,
   each a choice of its own in the kinds. *Decision:* a subscription stays a
   comment: its connection string may hold a password, and a copy on the same
   publisher slot would take the original's changes. Compared with pg_dump on
   pg15-pg18.
7. **PostgreSQL 18's regression SQL through the splitter and the formatter**
   (pgms): 47,925 statements, each parsed by the server as split and again as
   formatted. No fault: nothing split wrongly, no statement's meaning changed, a
   second format changes nothing; only psql meta-commands and one file that is not
   UTF-8 are refused, as intended. In the part of it also run read-only (the files
   up to `psql.sql`), the one statement classed as a read that the server refused
   there was `lo_open` in write mode. *Decision:* it stays a read: opening changes
   nothing, `lowrite` is a write already, and classing it by name would refuse
   reading a large object. No code changed.

The loop was stopped here by the author. Not reached: the regression SQL of pg15
to pg17, the remaining fuzzers, and most of the two open-threads lists.

## Needs the author

Nothing open.
