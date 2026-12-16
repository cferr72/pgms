- Text: `KEY: value` header lines (`STATUS`, `COMMAND`, `SERVER`,
  `DATABASE`), then a record and/or result sets under fixed markers such as
  `=== RESULT 1 (12 rows, truncated: no) ===`.
- JSON: one envelope, every key always present — `status`, `command`,
  `server`, `database`, `data` (a record), `resultSets[]` (`name`, `columns`,
  `rows`, `totalRowCount`, `truncated`), `messages`, `warnings`, `errors[]`
  (`code`, `message`, `hint`; a server error adds `sqlState`, `severity`,
  `line`, `detail`, `where`).
- An error is in the same format on stdout, plus one line on stderr.
  `status` is `ok`, `error`, `blocked` or `cancelled`.
<!-- full -->
- `-o jsonl` writes one JSON line per row as it arrives, then a `_summary`
  line holding the envelope. `-o csv` and `-o tsv` put rows only on stdout
  and the summary on stderr. `-o markdown` is the text envelope with tables.
- A cell is the server's text output for its type. In JSON, integers and
  floats are numbers, `boolean` is `true`/`false`, `json` and `jsonb` are
  documents, NULL is `null`; `numeric`, `money` and dates are strings, so
  nothing is rounded.
- Limits cut the output, never the run: `--max-rows` (default 200, `0` all),
  `--max-col-width` (256), `--max-output-bytes` (1048576). A cut set says
  `truncated` and a `NOTE:` names the option; `totalRowCount` stays exact.
- `--out-file <path>` writes every row to a `.csv`, `.tsv`, `.jsonl`,
  `.json`, `.md` or `.txt` file and puts the summary on stdout; an existing
  file needs `--force`.
- Server notices (`RAISE NOTICE`) and each statement's command tag are
  `messages`; `--no-messages` leaves them out.
