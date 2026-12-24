package explain

import (
	"math"
	"strings"
	"testing"
)

func TestRank(t *testing.T) {
	st := mustParseFile(t, "testdata/pg15_sort_spill.json").Statements[0]
	if got := st.Rank(RankByTime)[0]; got.NodeType != "Sort" {
		t.Errorf("most time: %s", got.Label())
	}
	if got := st.Rank(RankByCost)[0]; got.NodeType != "Gather Merge" {
		t.Errorf("most cost: %s", got.Label())
	}
	nl := mustParseFile(t, "testdata/pg15_nested_loop.json").Statements[0]
	byEst := nl.Rank(RankByEstimate)
	// The outer scan (1 estimated, 49 returned) and the join it fed (150,
	// 7,350) tie at 49; preorder breaks the tie.
	if byEst[0] != nl.Root || byEst[1].ID != 1 {
		t.Errorf("worst estimates: %s, %s", byEst[0].Label(), byEst[1].Label())
	}
	if got := nl.Rank(RankByRows)[0]; got.NodeType != "Nested Loop" && got.NodeType != "Bitmap Heap Scan" {
		t.Errorf("most rows: %s", got.Label())
	}
	// Across statements, a trivial statement's lone node does not outrank
	// another's expensive one.
	plan := mustParseFile(t, "testdata/pg15_parallel.json")
	other := mustParseFile(t, "testdata/pg15_never_executed.json")
	plan.Statements = append(plan.Statements, other.Statements...)
	if r := plan.Rank(RankByCost)[0]; r.Stmt != 0 {
		t.Errorf("plan rank: statement %d %s", r.Stmt, r.Node.Label())
	}
}

// A node counts for the part of its cost its parent includes: all of it but
// below a Limit, where the plans EXPLAIN writes cost more than their parent.
func TestOwnCostUnderLimit(t *testing.T) {
	for _, c := range []struct {
		doc string
		own []float64 // by node ID
	}{
		// SELECT * FROM orders ORDER BY id LIMIT 10
		{`[{"Plan": {"Node Type": "Limit", "Startup Cost": 0.29, "Total Cost": 0.49, "Plan Rows": 10, "Plan Width": 8, "Plans": [
			{"Node Type": "Index Scan", "Parent Relationship": "Outer", "Startup Cost": 0.29, "Total Cost": 408.29, "Plan Rows": 10000, "Plan Width": 8}]}}]`,
			[]float64{0, 0.49}},
		// A sort has read all its input before the Limit's first row.
		{`[{"Plan": {"Node Type": "Limit", "Startup Cost": 100, "Total Cost": 101, "Plan Rows": 10, "Plan Width": 8, "Plans": [
			{"Node Type": "Sort", "Parent Relationship": "Outer", "Startup Cost": 100, "Total Cost": 120, "Plan Rows": 200, "Plan Width": 8, "Plans": [
			{"Node Type": "Seq Scan", "Parent Relationship": "Outer", "Startup Cost": 0, "Total Cost": 80, "Plan Rows": 200, "Plan Width": 8}]}]}}]`,
			[]float64{0, 21, 80}},
		// Read a quarter of the way: a join takes a quarter of its input.
		{`[{"Plan": {"Node Type": "Limit", "Startup Cost": 0, "Total Cost": 100, "Plan Rows": 10, "Plan Width": 8, "Plans": [
			{"Node Type": "Nested Loop", "Parent Relationship": "Outer", "Startup Cost": 0, "Total Cost": 400, "Plan Rows": 40, "Plan Width": 8, "Plans": [
			{"Node Type": "Seq Scan", "Parent Relationship": "Outer", "Startup Cost": 0, "Total Cost": 80, "Plan Rows": 40, "Plan Width": 8},
			{"Node Type": "Index Scan", "Parent Relationship": "Inner", "Startup Cost": 0, "Total Cost": 8, "Plan Rows": 1, "Plan Width": 8}]}]}}]`,
			[]float64{0, 78, 20, 2}},
		// Nothing stops early: total less the children's.
		{`[{"Plan": {"Node Type": "Aggregate", "Strategy": "Plain", "Startup Cost": 100, "Total Cost": 100.01, "Plan Rows": 1, "Plan Width": 8, "Plans": [
			{"Node Type": "Seq Scan", "Parent Relationship": "Outer", "Startup Cost": 0, "Total Cost": 80, "Plan Rows": 200, "Plan Width": 8}]}}]`,
			[]float64{20.01, 80}},
	} {
		plan, err := Parse([]byte(c.doc))
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range plan.Statements[0].Nodes() {
			if got := n.OwnCost(); math.Abs(got-c.own[n.ID]) > 1e-9 {
				t.Errorf("%s below %s: own cost %v, want %v", n.NodeType, plan.Statements[0].Root.NodeType, got, c.own[n.ID])
			}
		}
	}
}

// Each kind of warning, on the corpus plan that has it.
func TestWarnings(t *testing.T) {
	has := func(file string, pick func(*Node) bool, prefix string) {
		t.Helper()
		for _, n := range mustParseFile(t, "testdata/"+file).Statements[0].Nodes() {
			if !pick(n) {
				continue
			}
			for _, w := range n.Warnings {
				if strings.HasPrefix(w, prefix) {
					return
				}
			}
			t.Errorf("%s: %s warnings %q, want %q…", file, n.Label(), n.Warnings, prefix)
			return
		}
		t.Errorf("%s: no such node", file)
	}
	sort := func(n *Node) bool { return n.NodeType == "Sort" }
	has("pg18_sort_spill.json", sort, "Sort spilled to disk: 6672 kB")
	has("pg15_sort_spill.json", sort, "Sort spilled to disk")
	has("pg18_parallel.json", func(n *Node) bool { return n.NodeType == "Seq Scan" }, "Sequential scan of a large relation: 299,999 rows read")
	// The Nested Loop and its outer side are both 49 times under: the first in
	// preorder is the one.
	has("pg15_nested_loop.json", func(n *Node) bool { return n.ID == 0 }, "Worst row estimate: 49× underestimated (150 rows planned, 7,350 per loop)")
	has("pg18_analyze_buffers.json", func(n *Node) bool { return n.NodeType == "Hash Join" }, "Most time: 11.452 ms (38% of the plan's)")
	// Its Sort returned 10 of 200 rows because a Limit stopped it.
	for _, n := range mustParseFile(t, "testdata/pg18_analyze_buffers.json").Statements[0].Nodes() {
		for _, w := range n.Warnings {
			if strings.HasPrefix(w, "Worst row estimate") {
				t.Errorf("%s: %q", n.Label(), w)
			}
		}
	}
	// An estimated plan has no times and no actual rows: only a scan's
	// estimate can warn.
	for _, n := range mustParseFile(t, "testdata/pg18_estimated.json").Statements[0].Nodes() {
		for _, w := range n.Warnings {
			if !strings.HasPrefix(w, "Sequential scan") {
				t.Errorf("estimated %s: %q", n.Label(), w)
			}
		}
	}
	if got := FormatCount(-1234567); got != "-1,234,567" {
		t.Errorf("FormatCount = %q", got)
	}
}
