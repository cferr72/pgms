1. Pass `-p <profile>` to every command that connects. Never put a password
   on the command line: a profile carries its own, and libpq's password file
   and service file are read as psql reads them.
2. The default is read-only. `query run` refuses a script above `--allow`
   (default `read`; `write`, `ddl`, `admin`) with exit 7 before connecting,
   and the profile's ceiling caps `--allow`. Raise it only with the user's
   explicit approval of that change.
3. Before a change: `--dry-run` (classify only), then `--transaction
   rollback` (run and undo — PostgreSQL rolls back DDL too), then the real
   run, with `--max-rows-affected <n>` where the row count is known. A command that is itself a change (`monitor kill`, `security role
   add-member`) has `--dry-run` too: it prints the SQL and sends nothing.
4. Send SQL through stdin (`--file -`) or `--sql-base64`, not `--sql`: no
   shell quoting can damage them.
5. Output is capped: 200 rows per set, 256 characters per cell. Check
   `truncated`; use `--max-rows 0` or `--out-file <path>` for everything.
6. Never run `pgms` without a command: that starts the interactive UI.
7. Read the exit code first. On an error, `hint` names the next step; follow
   it rather than guessing a spelling.
<!-- full -->

- The safety check is a guardrail, not the security boundary — the role's
  privileges are. It fails closed: a function that is not a built-in read
  function, a `DO` block, `CALL` and anything it does not recognise count as
  `write` at least. Under `--allow read` the session is read-only as well:
  SQLSTATE `25006` means the script tried a write the check could not see.
- `pgms query classify --file fix.sql` shows each statement's class and
  why, without connecting.
- When no password is saved and libpq finds none, pass it as
  `--password-env <VAR>` or `--password-stdin`, never as an argument.
