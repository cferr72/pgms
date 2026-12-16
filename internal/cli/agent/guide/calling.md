```text
pgms <group> <command> [arguments] -p <profile> [-o text|json]
```

- A command reads the profile's database; `-d <database>` picks another.
  PostgreSQL has no `USE`: a call works in one database.
- `-o json` is a stable envelope to parse; text, the default, is compact.
- `pgms profile test <profile>` connects and reports the server version,
  the role and where the password came from.
<!-- full -->
- `--name value` and `--name=value` are the same; a bool is `--name` or
  `--no-name`; a list repeats or takes commas. An unknown option is an
  error, never ignored.
- `@args.txt` reads arguments from a file, one per line — no shell quoting.
- `pgms <command> --help` is one command's usage, options and examples;
  `pgms agent schema` is every command as JSON, to build tool definitions
  or check a call before making it.
- `pgms profile list` lists the profiles. Without one, `--server` (or
  `--service`) with `--port`, `--database` and `--user` connect ad hoc;
  what they leave empty comes from libpq's chain (the service file, the PG*
  variables, the password file).
