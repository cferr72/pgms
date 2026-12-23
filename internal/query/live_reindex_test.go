//go:build livedb

package query

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

func TestLiveReindexAutocommit(t *testing.T) {
	// REINDEX DATABASE takes only the session's own database, and rebuilds all
	// of it: a throwaway one, dropped after the sessions on it are closed.
	admin := liveSession(t)
	ctx := context.Background()
	name := fmt.Sprintf("pgms_test_reindex_%d", time.Now().UnixNano())
	if r := admin.Execute(ctx, "CREATE DATABASE "+pgsql.QuoteIdent(name)); r.HasErrors() {
		t.Fatal(texts(r))
	}
	t.Cleanup(func() {
		if r := admin.Execute(ctx, "DROP DATABASE "+pgsql.QuoteIdent(name)+" WITH (FORCE)"); r.HasErrors() {
			t.Errorf("drop %s: %v", name, texts(r))
		}
	})
	s := liveSessionOn(t, name)
	observer := liveSessionOn(t, name)
	off := WithAutocommit(false)
	check := func(sql string, tx TxStatus, wantError bool, opts ...Option) *Result {
		t.Helper()
		r := s.Execute(ctx, sql, opts...)
		if r.HasErrors() != wantError || r.Tx != tx || s.State().Tx != tx {
			t.Fatalf("%s: tx=%v state=%v errors=%v messages=%v", sql, r.Tx, s.State().Tx, r.HasErrors(), texts(r))
		}
		return r
	}
	check(`CREATE SCHEMA reindex_test; CREATE TABLE reindex_test.t (id int); CREATE INDEX i ON reindex_test.t(id)`, TxIdle, false)
	for _, sql := range []string{
		`REINDEX SCHEMA reindex_test`,
		`REINDEX (VERBOSE) DATABASE ` + pgsql.QuoteIdent(name),
		`REINDEX (CONCURRENTLY) INDEX reindex_test.i`,
		`REINDEX (VERBOSE, CONCURRENTLY) TABLE reindex_test.t`,
		`REINDEX INDEX CONCURRENTLY reindex_test.i`,
		`REINDEX (CONCURRENTLY TRUE, VERBOSE FALSE) INDEX reindex_test.i`,
	} {
		check(sql, TxIdle, false, off)
		check(sql, TxIdle, false, WithAutocommit(true))
	}
	check(`REINDEX (CONCURRENTLY FALSE) TABLE reindex_test.t`, TxActive, false, off)
	check(`ROLLBACK`, TxIdle, false, off)
	check(`INSERT INTO reindex_test.t VALUES (42)`, TxActive, false, off)
	check(`ROLLBACK`, TxIdle, false, off)
	check(`BEGIN; INSERT INTO reindex_test.t VALUES (99)`, TxActive, false, off)
	before := observer.Execute(ctx, `SELECT count(*) FROM reindex_test.t`)
	if before.HasErrors() || before.Sets[0].Rows[0][0] != "0" {
		t.Fatalf("pending write visible before REINDEX: %v", texts(before))
	}
	r := check(`REINDEX SCHEMA reindex_test`, TxFailed, true, off)
	after := observer.Execute(ctx, `SELECT count(*) FROM reindex_test.t`)
	if after.HasErrors() || after.Sets[0].Rows[0][0] != "0" {
		t.Fatalf("REINDEX committed pending write: %v", texts(after))
	}
	if !strings.Contains(strings.Join(texts(r), " "), "cannot run inside a transaction block") {
		t.Fatalf("unexpected error: %v", texts(r))
	}
	check(`ROLLBACK`, TxIdle, false, off)
	r = check(`SELECT count(*) FROM reindex_test.t`, TxIdle, false)
	if r.Sets[0].Rows[0][0] != "0" {
		t.Fatal("uncommitted changes survived rollback")
	}
	r = check(`REINDEX (VERBOSE, ) DATABASE `+pgsql.QuoteIdent(name), TxFailed, true, off)
	if !strings.Contains(strings.Join(texts(r), " "), "syntax error") {
		t.Fatalf("unexpected malformed SQL result: %v", texts(r))
	}
	check(`ROLLBACK`, TxIdle, false, off)
}
