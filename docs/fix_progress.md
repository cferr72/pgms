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

## Needs the author
