package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/controls/editor"
)

// Each case is what the popup holds, exactly, on version 19 unless it says.
func TestCompletionOptionLists(t *testing.T) {
	const explain15 = "ANALYZE VERBOSE COSTS SETTINGS BUFFERS WAL TIMING SUMMARY FORMAT"
	for _, tc := range []struct {
		version pgmo.ServerVersion
		text    string
		want    string
	}{
		{0, "EXPLAIN (|", "ANALYZE VERBOSE COSTS SETTINGS GENERIC_PLAN BUFFERS SERIALIZE WAL TIMING SUMMARY MEMORY IO FORMAT"},
		{pgmo.PostgreSQL15, "EXPLAIN (|) SELECT 1", explain15},
		{pgmo.PostgreSQL16, "EXPLAIN (g|", "GENERIC_PLAN SETTINGS TIMING"},
		{0, "EXPLAIN (ANALYZE, bu|", "BUFFERS"},
		{0, "EXPLAIN (ANALYZE, b|, BUFFERS) SELECT 1", "VERBOSE"},
		{0, "EXPLAIN (ANALYZE |", "on off"},
		{0, "EXPLAIN (FORMAT |", "text xml json yaml"},
		{0, "EXPLAIN (format j|", "json"},
		{0, "EXPLAIN (FORMAT json |", ""},
		{0, "EXPLAIN (\"a|", ""},
		{0, "EXPLAIN (ANALYZE) SELECT (|", ""},
		{pgmo.PostgreSQL15, "VACUUM (|", "FULL FREEZE VERBOSE ANALYZE DISABLE_PAGE_SKIPPING SKIP_LOCKED INDEX_CLEANUP PROCESS_TOAST TRUNCATE PARALLEL"},
		{0, "VACUUM (INDEX_CLEANUP |) x_table", "auto on off"},
		{0, "VACUUM (PARALLEL |", ""},
		{0, "VACUUM x_table (|", "id Note"},
		{pgmo.PostgreSQL15, "ANALYZE (|", "VERBOSE SKIP_LOCKED"},
		{0, "REINDEX (|) TABLE x_table", "CONCURRENTLY TABLESPACE VERBOSE"},
		{0, "REINDEX (TABLESPACE |", "x_default x_fast"},
		{0, "CLUSTER (|", "VERBOSE"},
		{0, "REPACK (|", "VERBOSE ANALYZE CONCURRENTLY"},
		{pgmo.PostgreSQL15, "COPY x_table FROM STDIN WITH (|",
			"FORMAT HEADER FREEZE FORCE_NOT_NULL FORCE_NULL DELIMITER NULL QUOTE ESCAPE ENCODING"},
		{0, "COPY x_table (id) FROM PROGRAM 'cat x' (on|", "ON_ERROR"},
		{pgmo.PostgreSQL18, "COPY x_table FROM 'f' WITH (ON_ERROR |", "stop ignore"},
		{0, "COPY x_table FROM 'f' WITH (ON_ERROR |", "stop ignore set_null"},
		{0, "COPY x_table FROM 'f' WITH (FORMAT csv, FORCE_NULL (a, b), fo|", "FORCE_NOT_NULL"},
		{0, "COPY x_table FROM 'f' WITH (FORCE_NULL (|", ""},
		{pgmo.PostgreSQL18, "COPY x_table TO 'f' WITH (FORMAT |", "text csv binary"},
		{0, "COPY (SELECT 1) TO STDOUT WITH (FORMAT |", "text csv binary json"},
		{0, "COPY x_table TO 'f' WITH (force|", "FORCE_QUOTE FORCE_ARRAY"},
		{0, "DROP DATABASE IF EXISTS d WITH (|", "FORCE"},
		{0, "DROP DATABASE d (|", "FORCE"},
		// Storage parameters.
		{0, "ALTER TABLE x_table SET (fi|", "fillfactor"},
		{0, "ALTER TABLE x_table ADD c int, SET (fi|", "fillfactor"},
		{pgmo.PostgreSQL17, "ALTER TABLE x_table SET (vacuum_max_|", ""},
		{pgmo.PostgreSQL18, "ALTER TABLE x_table SET (vacuum_max_|", "vacuum_max_eager_freeze_failure_rate autovacuum_vacuum_max_threshold toast.autovacuum_vacuum_max_threshold toast.vacuum_max_eager_freeze_failure_rate"},
		{0, "ALTER TABLE x_table SET (toast.trunc|", "vacuum_truncate"},
		{0, "ALTER TABLE x_table SET (toast.vacuum_truncate = off, toast.trunc|", ""},
		{0, "ALTER TABLE x_table SET (toast.vacuum_truncate = |", "on off"},
		{0, "ALTER TABLE x_table SET (toast.analyze|", ""},
		{0, "ALTER TABLE x_table SET (fillfactor |", "="},
		{0, "ALTER TABLE x_table SET (fillfactor = |", ""},
		{0, "ALTER TABLE x_table SET (vacuum_index_cleanup = |)", "auto on off"},
		{0, "ALTER TABLE x_table SET (vacuum_index_cleanup = on |)", ""},
		{0, "ALTER TABLE x_table RESET (fi|", "fillfactor"},
		{0, "ALTER TABLE x_part SET (|", ""},
		{0, "ALTER TABLE x_table ALTER COLUMN id SET (|", "n_distinct n_distinct_inherited"},
		{0, "ALTER TABLE x_table ALTER id RESET (|", "n_distinct n_distinct_inherited"},
		{0, "ALTER TABLE x_table ADD PRIMARY KEY (id) WITH (|", "fillfactor deduplicate_items"},
		{0, "ALTER MATERIALIZED VIEW x_mat SET (fi|", "fillfactor"},
		{0, "ALTER VIEW x_view SET (|", "check_option security_barrier security_invoker"},
		{0, "ALTER VIEW x_view SET (check_option = |", "local cascaded"},
		{0, "ALTER TABLESPACE x_fast SET (|", "seq_page_cost random_page_cost effective_io_concurrency maintenance_io_concurrency"},
		{0, "ALTER INDEX x_app SET (|", "fastupdate gin_pending_list_limit"},
		{0, "ALTER INDEX IF EXISTS sales.x_gist RESET (|", "fillfactor buffering"},
		{0, "ALTER INDEX x_part_i SET (|", ""},
		{0, "ALTER INDEX x_bloom SET (|", ""},
		{0, "ALTER INDEX nowhere SET (|", ""},
		{0, "CREATE INDEX ON x_table (id) WITH (|", "fillfactor deduplicate_items"},
		{0, "CREATE UNIQUE INDEX i ON x_table (id) INCLUDE (\"Note\") WITH (|", "fillfactor deduplicate_items"},
		{0, "CREATE INDEX ON x_table USING BRIN (id) WITH (|", "pages_per_range autosummarize"},
		{0, "CREATE INDEX ON x_table USING spgist (id) WITH (|", "fillfactor"},
		{0, "CREATE INDEX ON x_table USING bloom (id) WITH (|", ""},
		{0, "CREATE TABLE n (a int) WITH (fi|", "fillfactor"},
		{0, "CREATE UNLOGGED TABLE n WITH (fi|) AS SELECT 1", "fillfactor"},
		{0, "CREATE TABLE n PARTITION OF x_part DEFAULT WITH (fi|", "fillfactor"},
		{0, "CREATE TABLE n (a int) PARTITION BY LIST (a) WITH (fi|", ""},
		{0, "CREATE TABLE n PARTITION OF x_part FOR VALUES WITH (|", "MODULUS REMAINDER"},
		{0, "ALTER TABLE x_part ATTACH PARTITION x_table FOR VALUES WITH (MODULUS 2, |", "REMAINDER"},
		{0, "CREATE TABLE n (a int PRIMARY KEY WITH (|", "fillfactor deduplicate_items"},
		{0, "CREATE TABLE n (a int, b int, UNIQUE (a, b) WITH (d|", "deduplicate_items"},
		{0, "CREATE TABLE n (r int4range, EXCLUDE USING gist (r WITH &&) WITH (|", "fillfactor buffering"},
		{0, "CREATE MATERIALIZED VIEW n WITH (fi|", "fillfactor"},
		{0, "CREATE OR REPLACE VIEW n WITH (|", "check_option security_barrier security_invoker"},
		{0, "DO $$ BEGIN ALTER TABLE x_table SET (fi|); END $$", "fillfactor"},
		{0, "SELECT 1\nALTER TABLE x_table SET (fi|", "fillfactor"},
	} {
		inv := namesInventory()
		inv.version = tc.version
		if tc.version == 0 {
			inv.version = pgmo.PostgreSQL19
		}
		items, _ := completeIn(t, inv, tc.text)
		got := slicex.Map(items, func(it editor.CompletionItem) string { return it.Label })
		if want := strings.Fields(tc.want); !slices.Equal(got, want) {
			t.Errorf("%v: %s\n got %q\nwant %q", inv.version, tc.text, got, want)
		}
	}
}

// What a commit writes: "=" with a storage parameter, none in a RESET, beside
// one already there or in EXPLAIN; DEFAULT quoted, a reserved word.
func TestCompletionOptionInserts(t *testing.T) {
	for _, tc := range []struct {
		text, label, insert, detail string
		space                       bool
	}{
		{"EXPLAIN (an|", "ANALYZE", "ANALYZE", "boolean", false},
		{"ALTER TABLE x_table SET (fi|", "fillfactor", "fillfactor =", "integer", true},
		{"ALTER TABLE x_table SET (fi|= 70)", "fillfactor", "fillfactor", "integer", false},
		{"ALTER TABLE x_table RESET (fi|", "fillfactor", "fillfactor", "integer", false},
		{"ALTER TABLE x_table SET (toast.t|", "vacuum_truncate", "vacuum_truncate =", "boolean", true},
		{"COPY x_table FROM 'f' WITH (LOG_VERBOSITY |", "default", "'default'", "value", false},
	} {
		items, _ := completeIn(t, namesInventory(), tc.text)
		if it, ok := hasLabel(items, tc.label); !ok || it.Text != tc.insert || it.Detail != tc.detail || it.AppendSpace != tc.space {
			t.Errorf("%s: %q gives %+v; all %q", tc.text, tc.label, it, itemRows(items))
		}
	}
}
