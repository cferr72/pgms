//go:build livedb

package query

import (
	"context"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
)

// An estimated plan plans every statement EXPLAIN takes on the session —
// its temporary table included — runs none, skips the rest, and leaves
// an idle session idle.
func TestLiveExplainEstimated(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	if res := s.Execute(ctx, "CREATE TEMP TABLE t AS SELECT g AS a FROM generate_series(1, 100) g"); res.HasErrors() {
		t.Fatal(texts(res))
	}
	res := s.ExplainEstimated(ctx, "SELECT * FROM t WHERE a < 10;\nSET work_mem = '8MB';\nDELETE FROM t;\n")
	if res.HasErrors() || res.Tx != TxIdle || len(res.Sets) != 0 {
		t.Fatalf("messages %q, tx %v", texts(res), res.Tx)
	}
	plans, err := pgmo.ParseExplainJSON(res.PlanJSON)
	if err != nil || len(plans) != 2 {
		t.Fatalf("plans %d, %v\n%s", len(plans), err, res.PlanJSON)
	}
	if plans[0].QueryText != "SELECT * FROM t WHERE a < 10;" || plans[1].Plan.NodeType != "ModifyTable" || plans[0].Plan.Analyzed {
		t.Errorf("plans: %q %s", plans[0].QueryText, plans[1].Plan.NodeType)
	}
	if got := strings.Join(texts(res), "|"); !strings.Contains(got, "Statement 2 (SET) was not planned") {
		t.Errorf("messages %q", got)
	}
	if n := s.Execute(ctx, "SELECT count(*) FROM t; SHOW work_mem"); n.Sets[0].Rows[0][0] != "100" || n.Sets[1].Rows[0][0] == "8MB" {
		t.Errorf("something ran: %v %v", n.Sets[0].Rows, n.Sets[1].Rows)
	}
}

// Include Actual Execution Plan runs each explainable statement under
// EXPLAIN ANALYZE and rolls it back — in a block of its own when idle, to
// a savepoint inside the user's block, which stays open and healthy —
// while the script's other statements run and are kept.
func TestLiveActualPlan(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	script := "CREATE TEMP TABLE t (a int);\nINSERT INTO t SELECT generate_series(1, 50);\nSELECT count(*) FROM t;\n"
	res := s.Execute(ctx, script, WithActualPlan())
	if res.HasErrors() || res.Tx != TxIdle || len(res.Sets) != 0 {
		t.Fatalf("messages %q, tx %v, sets %d", texts(res), res.Tx, len(res.Sets))
	}
	plans, err := pgmo.ParseExplainJSON(res.PlanJSON)
	if err != nil || len(plans) != 2 {
		t.Fatalf("plans %d, %v", len(plans), err)
	}
	if !plans[0].Plan.Analyzed || plans[1].Plan.ActualRows != 1 || plans[0].ExecutionTime <= 0 {
		t.Errorf("not analyzed: %+v", plans[1].Plan)
	}
	// The INSERT was rolled back; the CREATE was kept.
	if n := s.Execute(ctx, "SELECT count(*) FROM t"); n.HasErrors() || n.Sets[0].Rows[0][0] != "0" {
		t.Fatalf("after: %q %v", texts(n), n.Sets)
	}

	// Inside a block: the savepoint undoes the INSERT, and a failing
	// EXPLAIN leaves the block usable.
	s.Execute(ctx, "BEGIN; INSERT INTO t VALUES (1)")
	res = s.Execute(ctx, "INSERT INTO t VALUES (2), (3)", WithActualPlan())
	if res.HasErrors() || res.Tx != TxActive || len(res.PlanJSON) == 0 {
		t.Fatalf("in a block: %q, tx %v", texts(res), res.Tx)
	}
	res = s.Execute(ctx, "SELECT\n  nosuch FROM t", WithActualPlan())
	if !res.HasErrors() || res.Tx != TxActive || res.Messages[0].Line != 2 {
		t.Fatalf("failing EXPLAIN: %q, tx %v, line %d", texts(res), res.Tx, res.Messages[0].Line)
	}
	if !strings.Contains(res.Messages[0].Text, "LINE 2:   nosuch FROM t\n          ^") {
		t.Errorf("caret: %q", res.Messages[0].Text)
	}
	if n := s.Execute(ctx, "SELECT count(*) FROM t; ROLLBACK"); n.HasErrors() || n.Sets[0].Rows[0][0] != "1" {
		t.Fatalf("block after: %q %v", texts(n), n.Sets)
	}

	// A failed block refuses the EXPLAIN as it refuses everything.
	s.Execute(ctx, "BEGIN; SELECT 1/0")
	res = s.Execute(ctx, "SELECT 1", WithActualPlan())
	if !res.HasErrors() || res.Tx != TxFailed || res.PlanJSON != nil {
		t.Errorf("failed block: %q, tx %v", texts(res), res.Tx)
	}
	s.Execute(ctx, "ROLLBACK")
}
