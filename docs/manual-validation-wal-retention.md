# Manual validation: replication-slot WAL retention

Use the disposable PostgreSQL 18.7 topology in
`pgms-replication-playground`. These steps exercise an extra, inactive physical
slot on the primary; the dashboard reads it alongside the playground's normal
standby and subscription slots. The probe does not feed a standby. The
playground's `wal_keep_size=512MB` keeps the ordinary pressure scenarios
bounded and preserves enough WAL to observe an over-limit, unreserved slot.

## Start the candidate

From the playground directory, build this PR checkout over the playground's
ignored runtime binary, then start the lab and candidate:

```sh
PLAYGROUND=/home/claudio/Documenti/Sviluppo/pgms-replication-playground
(cd /tmp/radix29-pgms-pr5 && go build -o "$PLAYGROUND/build/pgms" ./cmd/pgms)
cd "$PLAYGROUND"
./run.sh up
./run.sh pgms
```

In pgMS connect to **Playground Primary**, open **Server → Replication**, and
choose **Show Dashboard**. Keep that dashboard open through each scenario; it
refreshes every few seconds. The slot section columns are `Slot`, `Type`,
`Database`, `Active`, `PID`, `WAL status`, `WAL distance`, `Safe WAL headroom`,
`Restart LSN`, `Confirmed flush`, and `Issues`.

Define this SQL helper from the playground directory. It connects inside the
primary container, so it needs no host password or port assumptions:

```sh
pg_primary_sql() {
  docker compose --env-file .playground.env exec -T primary \
    psql -X -v ON_ERROR_STOP=1 -U postgres -d playground "$@"
}
```

Run each SQL block with `pg_primary_sql <<'SQL'` before the block and `SQL`
after it. `WAL distance` and LSN values vary by run; the state labels, signed
headroom, and issue text below should match.

## Probe slot setup

Run once on a clean playground. The 64 MB finite limit leaves enough room for a
positive-headroom case while preserving the playground's 512 MB WAL floor.

```sql
ALTER SYSTEM SET max_slot_wal_keep_size = '64MB';
SELECT pg_reload_conf();
SELECT pg_create_physical_replication_slot('walret_pr5');
```

Confirm the probe exists and is inactive:

```sql
SELECT slot_name, slot_type, active, wal_status, safe_wal_size,
       pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)::bigint) AS wal_distance
FROM pg_replication_slots
WHERE slot_name = 'walret_pr5';
```

The query should return one `physical` row with `active = false`. In the
dashboard, find `walret_pr5`; other slot rows are expected and should remain
healthy.

## Scenario checks

### 1. Finite retention with positive headroom

Generate WAL through the playground's bounded traffic command, then checkpoint
the primary so PostgreSQL refreshes slot WAL status:

```sh
./run.sh traffic --seconds 10 --rate 100 --payload-bytes 4096
docker compose --env-file .playground.env exec -T primary \
  psql -X -v ON_ERROR_STOP=1 -U postgres -d playground -c 'CHECKPOINT'
```

Expected `walret_pr5` dashboard row:

| Type | Active | WAL status | WAL distance | Safe WAL headroom | Issues |
| --- | --- | --- | --- | --- | --- |
| `physical` | `false` | `reserved` | positive byte count | positive byte count, less than `64 MB` | `Inactive, retaining WAL` or `Inactive for …, retaining WAL` |

The finite measurement must be numeric. It must not say `Unlimited`, `Unknown`,
or show a negative headroom. The idle probe should make the inactive-retention
issue visible.

### 2. Unlimited retention

Change only the effective slot-retention setting; do not drop and recreate the
probe, so it continues to retain WAL:

```sql
ALTER SYSTEM SET max_slot_wal_keep_size = '-1';
SELECT pg_reload_conf();
```

Expected row: `Safe WAL headroom` is `Unlimited`; `WAL status` is `reserved`
or `extended`; `Issues` is `Inactive for …, retaining WAL; unlimited
retention; WAL may accumulate`. If `inactive_since` is available the first
phrase includes its duration; otherwise it is `Inactive, retaining WAL`.
`WAL distance` remains the measured distance from the probe's restart LSN.
This verifies that SQL NULL is treated as
unlimited only when the setting says `-1` and the slot is usable.

### 3. Zero headroom

Set the limit to zero, reload, and immediately inspect both the SQL value and
the dashboard (before issuing a checkpoint):

```sql
ALTER SYSTEM SET max_slot_wal_keep_size = '0';
SELECT pg_reload_conf();
SELECT safe_wal_size, wal_status
FROM pg_replication_slots
WHERE slot_name = 'walret_pr5';
```

When PostgreSQL reports `safe_wal_size = 0`, expected row: `Safe WAL headroom`
is `0 B`; `Issues` includes `No headroom; checkpoint risks slot loss` and
`Inactive, retaining WAL`. If this local PostgreSQL build has already advanced
past zero by the time the dashboard refreshes, use scenario 4's negative
measurement instead; the dashboard must not display zero as healthy.

### 4. Negative headroom, then unreserved WAL

Keep the probe and set a small positive cap. Generate more than that amount of
WAL without checkpointing first, then inspect the dashboard. The traffic
command emits about 4 KiB per row; a 1 MB cap is crossed by a few seconds of
traffic:

```sql
ALTER SYSTEM SET max_slot_wal_keep_size = '1MB';
SELECT pg_reload_conf();
```

```sh
./run.sh traffic --seconds 10 --rate 100 --payload-bytes 4096
```

Before checkpoint, expected row: `Safe WAL headroom` is a negative byte value
and `Issues` includes `WAL limit exceeded; checkpoint risks slot loss`.
`WAL distance` is positive and continues to describe bytes since `Restart LSN`;
it is not the signed headroom value.

Now checkpoint:

```sh
docker compose --env-file .playground.env exec -T primary \
  psql -X -v ON_ERROR_STOP=1 -U postgres -d playground -c 'CHECKPOINT'
```

Expected row while PostgreSQL still retains the required WAL: `WAL status` is
`unreserved`, headroom remains negative, and `Issues` reads `WAL limit
exceeded; removal risks slot loss; Inactive for …, retaining WAL`. The slot
must not yet say `lost` in this bounded 10-second scenario.

### 5. Lost slot and invalidation

The normal playground deliberately keeps 512 MB of WAL. Reaching `lost` in
those volumes requires more than 512 MB of WAL and is outside the bounded
scenario. For a live check, make a separate copy of the playground directory
and use its own Docker project name, network, ports, and volumes. In that copy,
change the primary service's `wal_keep_size=512MB` command argument to
`wal_keep_size=0` and set `min_wal_size=32MB`. PostgreSQL 18.7 requires
`min_wal_size` to be at least twice its default 16 MB WAL segment size; smaller
values prevent the server from starting. Reset only this copied playground.
Set the slot cap to `1MB`, then create the inactive physical probe with an
immediate restart LSN:

```sql
ALTER SYSTEM SET max_slot_wal_keep_size = '1MB';
SELECT pg_reload_conf();
SELECT * FROM pg_create_physical_replication_slot('walret_pr5', true, false);
```

The playground's bounded traffic helper writes highly compressible `x` text,
so it may produce too little WAL for this check. Instead, insert 16,000 rows
with 4 KiB of low-compression text, then checkpoint:

```sql
INSERT INTO public.wal_demo(payload)
SELECT string_agg(md5((r.n * 128 + g.i)::text), '' ORDER BY g.i)
FROM generate_series(1, 16000) AS r(n)
CROSS JOIN generate_series(1, 128) AS g(i)
GROUP BY r.n;
CHECKPOINT;
```

When `pg_replication_slots.wal_status` becomes `lost`, expected dashboard row:
`WAL status` is `lost`, `WAL distance` is `Unknown`, `Safe WAL headroom` is
`Unknown`, and `Issues` is `WAL removed`. The separate volumes keep the shared
playground safe.

To check an explicit invalidation reason, use a logical probe in that same
disposable copy: create it with
`SELECT * FROM pg_create_logical_replication_slot('walret_invalid_pr5', 'pgoutput');`
before generating WAL. Once PostgreSQL reports
`invalidation_reason = 'wal_removed'`, the expected `Issues` value starts with
`Invalidated: wal_removed`; the headroom is `Unknown`. This check is distinct
from the physical slot's `WAL removed` issue.

### 6. Unknown headroom

With a finite limit, a usable slot whose `safe_wal_size` is SQL NULL must render
`Unknown` for `Safe WAL headroom` and append `WAL headroom unknown` to `Issues`;
it must not infer unlimited retention. The live PostgreSQL 18.7 playground
reports a numeric measurement for this finite probe, so this null-measurement
case is covered by the dashboard unit tests rather than by mutating the
catalog. For the ordinary live check, switch back to `-1` and confirm the
`Unlimited` output in scenario 2.

### 7. Full clipped warnings and long slot names

Narrow the terminal until the `Issues` and `Slot` cells clip, then hover each
cell. The tooltip for `Issues` must show the complete warning and inactive
retention text; the tooltip for a clipped slot name must show the full name
`walret_pr5`. A terminal width around 84 columns is sufficient. Widening the
terminal should remove the need for the tooltip.

## Restore the playground

After recording results, remove only the probe and its temporary setting, then
restore the initial playground topology if any slot was invalidated:

```sql
SELECT pg_drop_replication_slot('walret_pr5');
ALTER SYSTEM RESET max_slot_wal_keep_size;
SELECT pg_reload_conf();
```

For an invalidated slot or any replication path that does not recover, run
`./run.sh reset` from the playground directory and reopen the primary
dashboard. This reset deletes only this playground's disposable database
volumes.
