//go:build livedb

package query

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestLiveMaxRows cuts a large set at the cap: the read stops, the statement
// is cancelled (not drained), the rest of the script does not run, and the
// session goes on idle.
func TestLiveMaxRows(t *testing.T) {
	s := liveSession(t)
	start := time.Now()
	res := s.Execute(context.Background(), "SELECT a.attnum FROM pg_catalog.pg_attribute a, pg_catalog.pg_attribute b, pg_catalog.pg_attribute c; SELECT 2", WithMaxRows(100))
	if time.Since(start) > 10*time.Second {
		t.Fatal("the set was drained, not cancelled")
	}
	if len(res.Sets) != 1 || len(res.Sets[0].Rows) != 100 || !res.Sets[0].Truncated || res.MaxRows != 100 {
		t.Fatalf("sets %d rows %d", len(res.Sets), len(res.Sets[0].Rows))
	}
	if !res.Stopped || res.HasErrors() || res.Tx != TxIdle || res.SessionLost {
		t.Fatalf("stopped %v tx %v lost %v %q", res.Stopped, res.Tx, res.SessionLost, texts(res))
	}
	want := []string{"Result set 1: only the first 100 rows were fetched (Max fetch rows).",
		"The rest of the script was cancelled at Max fetch rows; its remaining statements did not run."}
	if got := texts(res); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages %q", got)
	}
	// A set at the cap exactly is not cut; the next statement runs.
	res = s.Execute(context.Background(), "SELECT g FROM generate_series(1, 100) g; SELECT 2", WithMaxRows(100))
	if len(res.Sets) != 2 || res.Sets[0].Truncated || res.HasErrors() {
		t.Fatalf("at the cap: %q", texts(res))
	}
}

// TestLiveMaxRowsInTransaction: inside a transaction block the cap leaves
// the transaction open and what it did in place, whatever returned the rows;
// a set at the cap is not cut, an error still fails the block, and so does
// the user's cancel.
func TestLiveMaxRowsInTransaction(t *testing.T) {
	s := liveSession(t)
	bg := context.Background()
	const big = "SELECT a.attnum FROM pg_catalog.pg_attribute a, pg_catalog.pg_attribute b, pg_catalog.pg_attribute c"
	run := func(sql string, tx TxStatus, rows int, cut bool) *Result {
		t.Helper()
		res := s.Execute(bg, sql, WithMaxRows(10))
		if res.Tx != tx || res.SessionLost || res.HasErrors() != (tx == TxFailed) {
			t.Fatalf("%s: tx %v lost %v %q", sql, res.Tx, res.SessionLost, texts(res))
		}
		if rows >= 0 && (len(res.Sets) != 1 || len(res.Sets[0].Rows) != rows || res.Sets[0].Truncated != cut) {
			t.Fatalf("%s: sets %d %q", sql, len(res.Sets), texts(res))
		}
		return res
	}
	start := time.Now()
	run("BEGIN ISOLATION LEVEL REPEATABLE READ; CREATE TEMP TABLE capped (n int); "+big, TxActive, 10, true)
	if time.Since(start) > 10*time.Second {
		t.Fatal("the set was drained")
	}
	// The rows a DML statement returns are cut, not its work.
	run("INSERT INTO capped SELECT generate_series(1, 25) RETURNING n", TxActive, 10, true)
	if res := run("SELECT count(*) FROM capped", TxActive, 1, false); res.Sets[0].Rows[0][0] != "25" {
		t.Fatalf("inserted %v", res.Sets[0].Rows)
	}
	run("SELECT generate_series(1, 10)", TxActive, 10, false)
	run("SELECT generate_series(1, 11)", TxActive, 10, true)
	run("SHOW ALL", TxActive, 10, true)
	run("SAVEPOINT a", TxActive, -1, false)
	run("SELECT 1/(5-g) FROM generate_series(1, 9) g", TxFailed, -1, false)
	run("ROLLBACK TO a", TxActive, -1, false)
	var m memSink
	if res := s.ExecuteToSink(bg, big, &m, WithMaxRows(5)); res.RowsWritten != 5 || res.SinkSetsTruncated != 1 || res.Tx != TxActive {
		t.Fatalf("sink: %d rows, tx %v %q", res.RowsWritten, res.Tx, texts(res))
	}
	run("COMMIT", TxIdle, -1, false)
	// The transaction's own settings are still its first statement.
	run("BEGIN; SET TRANSACTION ISOLATION LEVEL SERIALIZABLE; SHOW transaction_isolation", TxActive, 1, false)
	run("SELECT count(*) FROM capped", TxActive, 1, false)
	// The user's cancel reaches the statement, not the one after it.
	ctx, cancel := context.WithCancel(bg)
	time.AfterFunc(300*time.Millisecond, cancel)
	start = time.Now()
	res := s.Execute(ctx, "SELECT pg_sleep(20)", WithMaxRows(10))
	if res.Tx != TxFailed || res.SessionLost || time.Since(start) > 5*time.Second {
		t.Fatalf("cancel: tx %v lost %v after %v %q", res.Tx, res.SessionLost, time.Since(start), texts(res))
	}
	run("ROLLBACK", TxIdle, -1, false)
	run("SELECT 1", TxIdle, 1, false)
}

// TestLiveColumnTypeNames: pgx's names for the built-in types, the server's
// for the rest, one an open transaction created included.
func TestLiveColumnTypeNames(t *testing.T) {
	s := liveSession(t)
	res := s.Execute(context.Background(), `BEGIN; CREATE TYPE pg_temp."My mood" AS ENUM ('ok');
		SELECT 1 AS a, 'ok'::pg_temp."My mood" AS b, ARRAY['ok'::pg_temp."My mood"] AS c, 'pg_class'::regclass AS d`)
	if res.HasErrors() || len(res.Sets) != 1 || res.Tx != TxActive {
		t.Fatalf("tx %v %q", res.Tx, texts(res))
	}
	got := res.Sets[0].ColumnTypes
	if got[0] != "int4" || !strings.HasSuffix(got[1], `"My mood"`) || got[2] != got[1]+"[]" || got[3] != "regclass" {
		t.Errorf("types %q", got)
	}
	if res := s.Execute(context.Background(), "ROLLBACK"); res.Tx != TxIdle {
		t.Fatalf("rollback: %q", texts(res))
	}
}

// memSink is a RowSink keeping what it was handed.
type memSink struct {
	sets  [][]string
	oids  [][]uint32
	rows  [][]string
	nulls [][]bool
	ends  []int
}

func (m *memSink) BeginSet(cols []string, oids []uint32) error {
	m.sets, m.oids = append(m.sets, cols), append(m.oids, oids)
	return nil
}

func (m *memSink) Row(cells []string, isNull []bool) error {
	m.rows = append(m.rows, append([]string(nil), cells...))
	m.nulls = append(m.nulls, append([]bool(nil), isNull...))
	return nil
}

func (m *memSink) EndSet(n int) error { m.ends = append(m.ends, n); return nil }

// TestLiveExecuteToSink streams every set to the sink, NULLs marked, and
// cuts at the cap as the grid path does.
func TestLiveExecuteToSink(t *testing.T) {
	s := liveSession(t)
	var m memSink
	res := s.ExecuteToSink(context.Background(), "SELECT 1 AS a, NULL::text AS b; SELECT a.attnum FROM pg_catalog.pg_attribute a, pg_catalog.pg_attribute b, pg_catalog.pg_attribute c", &m, WithMaxRows(5))
	if len(res.Sets) != 0 || res.RowsWritten != 6 || res.SinkSetsTruncated != 1 {
		t.Fatalf("sets %d written %d cut %d %q", len(res.Sets), res.RowsWritten, res.SinkSetsTruncated, texts(res))
	}
	if len(m.sets) != 2 || m.oids[0][0] != 23 || m.ends[0] != 1 || m.ends[1] != 5 {
		t.Fatalf("sink %+v", m)
	}
	if !m.nulls[0][1] || m.rows[0][1] != "NULL" || m.nulls[0][0] {
		t.Fatalf("nulls %v rows %v", m.nulls[0], m.rows[0])
	}
	if res.HasErrors() || res.Tx != TxIdle {
		t.Fatalf("%q", texts(res))
	}
}
