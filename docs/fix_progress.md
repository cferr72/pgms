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

## Needs the author
