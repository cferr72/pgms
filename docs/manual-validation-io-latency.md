# I/O latency accounting manual acceptance

Manual TUI acceptance: **PASS** (2026-12-20, reported by the user; screenshots
independently reviewed). Validation used PostgreSQL 15.20 and 18.7.

- Sample and History views worked on both versions.
- PostgreSQL 15 used `pg_stat_database` and displayed write latency as `n/a`;
  PostgreSQL 18 used `pg_stat_io`.
- Read and write throughput remained available, as did extend throughput where
  supported. The latency estimation warning was visible, and read and write
  latency availability was independent.

Small values displayed as 0.0 ms, possibly due to rounding, and the History
chart's 0–50 ms scale may make small positive values invisible. Positive
latency rendering was not conclusively verified visually. These are separate
follow-up investigations in `docs/open-threads.md`; they do not invalidate the
accounting acceptance.
