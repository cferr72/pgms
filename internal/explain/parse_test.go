package explain

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/radix29/pgmo"
)

// testdata/pgNN_<case>.json were written by psql on the lab clusters
// (2026-12-11) as EXPLAIN (FORMAT JSON, …) of each case's statement over
// tables of a throwaway schema (orders: 300,000 rows, customers: 2,000);
// pgNN_<case>.txt is FORMAT TEXT of the same statement, run again.
// pgNN_auto_explain.json is auto_explain's (log_format = json, log_analyze,
// log_buffers) of a catalog join, pg17_initplan_index_cond.json the
// analyzed plan of the live test's statement.

func mustParseFile(t *testing.T, path string) *Plan {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	p, err := Parse(data)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return p
}

func corpus(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("testdata/*.json")
	if err != nil || len(files) < 20 {
		t.Fatalf("corpus: %d files, %v", len(files), err)
	}
	return files
}

// The tree is wired up, and the figures add up: every node's own time and
// buffers, summed, are the root's — what the statement took — but for
// clamping, where parallel averages disagree by a little.
func TestParseCorpus(t *testing.T) {
	for _, file := range corpus(t) {
		plan := mustParseFile(t, file)
		analyzed := !strings.Contains(file, "estimated") && !strings.Contains(file, "labels") &&
			!strings.Contains(file, "generic") && !strings.Contains(file, "verbose_settings")
		if plan.HasActual() != analyzed {
			t.Errorf("%s: HasActual = %v", file, plan.HasActual())
		}
		for _, st := range plan.Statements {
			var own time.Duration
			var hit, temp int64
			var cost float64
			for i, n := range st.Nodes() {
				if n.ID != i || n.Processes < 1 || len(n.Children) != len(n.Plans) ||
					(n.Parent == nil) != (i == 0) || (n.Parent != nil && n.Depth != n.Parent.Depth+1) {
					t.Errorf("%s: node %d (%s): id %d, depth %d, processes %d", file, i, n.NodeType, n.ID, n.Depth, n.Processes)
				}
				if n.ExclusiveTime < 0 || n.ExclusiveTime > n.InclusiveTime || n.ExclusiveBuffers.SharedHit > n.Buffers.SharedHit {
					t.Errorf("%s: %s: exclusive %v of %v, hit %d of %d", file, n.Label(), n.ExclusiveTime, n.InclusiveTime,
						n.ExclusiveBuffers.SharedHit, n.Buffers.SharedHit)
				}
				if n.OwnCost() < 0 || n.EstimateFactor() < 1 {
					t.Errorf("%s: %s: own cost %v, estimate factor %v", file, n.Label(), n.OwnCost(), n.EstimateFactor())
				}
				own += n.ExclusiveTime
				cost += n.Cost(st.TotalCost())
				hit += n.ExclusiveBuffers.SharedHit
				temp += n.ExclusiveBuffers.TempWritten
			}
			root := st.Root
			if cost > 1.000001 {
				t.Errorf("%s: cost shares sum to %v", file, cost)
			}
			if own < root.InclusiveTime || own-root.InclusiveTime > root.InclusiveTime/50 {
				t.Errorf("%s: own times sum to %v, the root took %v", file, own, root.InclusiveTime)
			}
			if hit != root.Buffers.SharedHit || temp != root.Buffers.TempWritten {
				t.Errorf("%s: own buffers sum to %d hit, %d temp written; the root's are %d, %d", file, hit, temp,
					root.Buffers.SharedHit, root.Buffers.TempWritten)
			}
		}
	}
}

// Every node is named as FORMAT TEXT names it, on pg15 and pg18: aggregate
// strategies, join types, set operations, ModifyTable, Parallel, index
// scans, schema-qualified (VERBOSE) and quoted targets, aliases.
func TestLabelsMatchText(t *testing.T) {
	line := regexp.MustCompile(`^\s*(?:->\s+)?(\S.*?)  \(cost=`)
	files, _ := filepath.Glob("testdata/*.txt")
	if len(files) < 20 {
		t.Fatalf("%d text plans", len(files))
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for l := range strings.SplitSeq(string(data), "\n") {
			if m := line.FindStringSubmatch(l); m != nil {
				want = append(want, m[1])
			}
		}
		nodes := mustParseFile(t, strings.TrimSuffix(file, ".txt")+".json").Statements[0].Nodes()
		if len(nodes) != len(want) {
			t.Errorf("%s: %d nodes, %d lines", file, len(nodes), len(want))
			continue
		}
		for i, n := range nodes {
			if got := n.Label(); got != want[i] {
				t.Errorf("%s: node %d: %q, want %q", file, i, got, want[i])
			}
		}
	}
}

func TestLabelForms(t *testing.T) {
	for _, tc := range []struct{ json, want string }{
		{`"Node Type": "Index Scan", "Scan Direction": "Backward", "Index Name": "Ix", "Relation Name": "t", "Alias": "t"`,
			`Index Scan Backward using "Ix" on t`},
		{`"Node Type": "Seq Scan", "Parallel Aware": true, "Async Capable": true, "Relation Name": "t", "Alias": "x"`,
			`Parallel Async Seq Scan on t x`},
		{`"Node Type": "Merge Join", "Join Type": "Right Anti"`, `Merge Right Anti Join`},
		{`"Node Type": "Aggregate", "Strategy": "Mixed", "Partial Mode": "Simple"`, `MixedAggregate`},
		{`"Node Type": "SetOp", "Strategy": "Sorted", "Command": "Except"`, `SetOp Except`},
		{`"Node Type": "ModifyTable", "Operation": "Merge", "Relation Name": "t", "Alias": "s"`, `Merge on t s`},
		{`"Node Type": "Foreign Scan", "Operation": "Update", "Relation Name": "f", "Alias": "f"`, `Foreign Update on f`},
		{`"Node Type": "Custom Scan", "Custom Plan Provider": "Citus Adaptive"`, `Custom Scan (Citus Adaptive)`},
		{`"Node Type": "WorkTable Scan", "CTE Name": "r", "Alias": "r1"`, `WorkTable Scan on r r1`},
		{`"Node Type": "Function Scan", "Alias": "f"`, `Function Scan on f`},
	} {
		plan, err := Parse([]byte(`[{"Plan": {` + tc.json + `}}]`))
		if err != nil {
			t.Fatal(err)
		}
		if got := plan.Statements[0].Root.Label(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.json, got, tc.want)
		}
	}
}

// Below a Gather, loops are spread over the processes, and so is time: on
// the processes' wall clock each node took its average per loop.
func TestParallelTimes(t *testing.T) {
	st := mustParseFile(t, "testdata/pg15_parallel.json").Statements[0]
	n := st.Nodes()
	gather, partial, scan := n[1], n[2], n[3]
	if n[0].Processes != 1 || gather.Processes != 1 || partial.Processes != 3 || scan.Processes != 3 {
		t.Errorf("processes %d %d %d %d", n[0].Processes, gather.Processes, partial.Processes, scan.Processes)
	}
	ms := func(f float64) time.Duration { return time.Duration(f * float64(time.Millisecond)) }
	if gather.InclusiveTime != ms(46.18) || partial.InclusiveTime != ms(40.587) || scan.InclusiveTime != ms(21.155) {
		t.Errorf("inclusive %v %v %v", gather.InclusiveTime, partial.InclusiveTime, scan.InclusiveTime)
	}
	if gather.ExclusiveTime != ms(46.18-40.587) || partial.ExclusiveTime != ms(40.587-21.155) {
		t.Errorf("exclusive %v %v", gather.ExclusiveTime, partial.ExclusiveTime)
	}
	if scan.ActualRowsTotal() != 296691 || scan.Rows() != 296691 {
		t.Errorf("scan rows %d", scan.ActualRowsTotal())
	}
	// 18's fractional rows per loop.
	scan18 := mustParseFile(t, "testdata/pg18_parallel.json").Statements[0].Nodes()[3]
	if scan18.ActualRows != 98896.67 || scan18.ActualRowsTotal() != 296690 {
		t.Errorf("pg18 scan rows %v × %d = %d", scan18.ActualRows, scan18.ActualLoops, scan18.ActualRowsTotal())
	}
}

// A SubPlan in a Gather's own output or filter is run by the leader alone,
// so its time is not divided among the workers; one below the Gather is
// (figures from pg16: a parallel restricted function in the SELECT list).
func TestSubPlanOfGather(t *testing.T) {
	const node = `{"Node Type": %q, "Parent Relationship": %q%s,
		"Actual Total Time": %s, "Actual Rows": 1, "Actual Loops": %d%s}`
	subPlan := func(name string) string {
		return fmt.Sprintf(node, "Result", "SubPlan", fmt.Sprintf(`, "Subplan Name": %q`, name), "0.1", 900, "")
	}
	for _, gather := range []string{"Gather", "Gather Merge"} {
		scan := fmt.Sprintf(node, "Seq Scan", "Outer", "", "50.0", 3, `, "Plans": [`+subPlan("SubPlan 1")+"]")
		doc := fmt.Sprintf(`[{"Plan": {"Node Type": %q, "Actual Total Time": 150.0, "Actual Rows": 900, "Actual Loops": 1,
			"Plans": [%s, %s]}}]`, gather, scan, subPlan("SubPlan 2"))
		p, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		n := p.Statements[0].Nodes()
		root, below, own := n[0], n[2], n[3]
		if below.Processes != 3 || below.InclusiveTime != 30*time.Millisecond {
			t.Errorf("%s: SubPlan below it: %d processes, %v", gather, below.Processes, below.InclusiveTime)
		}
		if own.Processes != 1 || own.InclusiveTime != 90*time.Millisecond {
			t.Errorf("%s: its own SubPlan: %d processes, %v", gather, own.Processes, own.InclusiveTime)
		}
		if root.ExclusiveTime != 10*time.Millisecond {
			t.Errorf("%s: own time %v", gather, root.ExclusiveTime)
		}
		if len(own.Warnings) != 1 || !strings.HasPrefix(own.Warnings[0], "Most time: 90.000 ms") {
			t.Errorf("%s: SubPlan's warnings %q", gather, own.Warnings)
		}
	}
}

// An InitPlan's time comes out of the node that used it: a CTE's out of its
// CTE Scan, a scalar subquery's out of the scan whose filter compares with
// it — "$3" on 15, "(InitPlan 3).col1" on 18 — not out of the root it is
// listed under.
func TestInitPlansCharged(t *testing.T) {
	for _, v := range []string{"pg15", "pg18"} {
		st := mustParseFile(t, "testdata/"+v+"_subplans.json").Statements[0]
		var cteScan, filtered, cte, initPlan, subPlan *Node
		for _, n := range st.Nodes() {
			switch {
			case n.NodeType == "CTE Scan":
				cteScan = n
			case n.NodeType == "Seq Scan" && n.Alias == "c":
				filtered = n
			case n.SubplanName == "CTE big":
				cte = n
			case strings.HasPrefix(n.SubplanName, "InitPlan 3"):
				initPlan = n
			case n.SubplanName == "SubPlan 2":
				subPlan = n
			}
		}
		if cteScan == nil || filtered == nil || cte == nil || initPlan == nil || subPlan == nil {
			t.Fatalf("%s: nodes not found", v)
		}
		if len(cteScan.charged) != 1 || cteScan.charged[0] != cte || len(filtered.charged) != 1 || filtered.charged[0] != initPlan ||
			len(st.Root.charged) != 0 {
			t.Errorf("%s: charged %v %v %v", v, cteScan.charged, filtered.charged, st.Root.charged)
		}
		if cteScan.ExclusiveTime != cteScan.InclusiveTime-cte.InclusiveTime ||
			filtered.ExclusiveTime != filtered.InclusiveTime-initPlan.InclusiveTime {
			t.Errorf("%s: CTE Scan %v, filtered scan %v", v, cteScan.ExclusiveTime, filtered.ExclusiveTime)
		}
		if !cte.IsSubplan() || !subPlan.IsSubplan() || cteScan.IsSubplan() || subPlan.InclusiveTime <= subPlan.ActualTotalTime {
			t.Errorf("%s: subplans", v)
		}
	}
	// The CTE's buffers likewise: the root's own are what it did itself.
	st := mustParseFile(t, "testdata/pg18_subplans.json").Statements[0]
	if st.Root.ExclusiveBuffers.SharedHit != 0 {
		t.Errorf("root's own hits %d", st.Root.ExclusiveBuffers.SharedHit)
	}
}

// An InitPlan used only in the Index Cond of a Nested Loop's inner side ran
// when the Nested Loop rescanned it, in the Nested Loop's time: the inner
// scan took less than the InitPlan (pg17, a catalog query of the live test).
func TestInitPlanInRescannedIndexCond(t *testing.T) {
	st := mustParseFile(t, "testdata/pg17_initplan_index_cond.json").Statements[0]
	var inner, init *Node
	for _, n := range st.Nodes() {
		if n.ParentRelationship == "Inner" {
			inner = n
		}
		if n.SubplanName == "InitPlan 3" {
			init = n
		}
	}
	if inner == nil || init == nil || !strings.Contains(fmt.Sprint(inner.Properties.Get("Index Cond")), "(InitPlan 3).col1") {
		t.Fatal("fixture: no inner index scan using InitPlan 3")
	}
	if len(inner.charged) != 0 || !slices.Contains(st.Root.charged, init) || inner.ExclusiveTime != inner.InclusiveTime {
		t.Errorf("charged: inner %v, root %v", inner.charged, st.Root.charged)
	}
}

// An InitPlan used below a Gather ran in the Gather, which evaluates it
// before it starts its workers, not in the scan whose filter uses it. Up to
// 16 the Gather names it in "Params Evaluated"; from 17 it does not.
func TestInitPlanBelowGather(t *testing.T) {
	const initPlan = `{"Node Type": "Aggregate", "Parent Relationship": "InitPlan", "Subplan Name": %q,
		"Actual Total Time": 17.0, "Actual Rows": 1, "Actual Loops": 1, "Shared Hit Blocks": 1344}`
	const scan = `{"Node Type": "Seq Scan", "Parent Relationship": %q, "Alias": %q, "Filter": "(id > %s)",
		"Actual Total Time": 104.0, "Actual Rows": 1, "Actual Loops": 3, "Shared Hit Blocks": 9408%s}`
	const gather = `{"Node Type": %q, "Parent Relationship": "Outer"%s,
		"Actual Total Time": 150.0, "Actual Rows": 3, "Actual Loops": 1, "Shared Hit Blocks": 10752, "Plans": [%s]}`
	const root = `[{"Plan": {"Node Type": "Aggregate",
		"Actual Total Time": 151.0, "Actual Rows": 1, "Actual Loops": 1, "Shared Hit Blocks": 10752, "Plans": [%s]}}]`
	const name17, ref17 = "InitPlan 1", "(InitPlan 1).col1"
	const name16, ref16 = "InitPlan 1 (returns $0)", "$0"
	init := func(name string) string { return fmt.Sprintf(initPlan, name) }
	input := func(ref string) string { return fmt.Sprintf(scan, "Outer", "big", ref, "") }
	for _, tc := range []struct{ name, doc, want string }{
		{"17, listed above", fmt.Sprintf(root, init(name17)+","+fmt.Sprintf(gather, "Gather", "", input(ref17))), "Gather"},
		{"17, listed under the Gather", fmt.Sprintf(root, fmt.Sprintf(gather, "Gather", "", init(name17)+","+input(ref17))), "Gather"},
		{"17, Gather Merge", fmt.Sprintf(root, init(name17)+","+fmt.Sprintf(gather, "Gather Merge", "", input(ref17))), "Gather Merge"},
		{"16", fmt.Sprintf(root, init(name16)+","+fmt.Sprintf(gather, "Gather", `, "Params Evaluated": ["$0"]`, input(ref16))), "Gather"},
		{"no Gather", fmt.Sprintf(root, init(name17)+","+input(ref17)), "Seq Scan"},
		// The leader runs the Gather's own SubPlan, after the workers start.
		{"17, in a SubPlan of the Gather", fmt.Sprintf(root, init(name17)+","+fmt.Sprintf(gather, "Gather", "",
			input("1")+","+fmt.Sprintf(scan, "SubPlan", "sub", ref17, `, "Subplan Name": "SubPlan 2"`))), "Seq Scan"},
	} {
		p, err := Parse([]byte(tc.doc))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var charged *Node
		for _, n := range p.Statements[0].Nodes() {
			if len(n.charged) > 0 {
				charged = n
			}
		}
		if charged == nil || charged.NodeType != tc.want {
			t.Errorf("%s: charged to %v, want the %s", tc.name, charged, tc.want)
			continue
		}
		if tc.want == "Seq Scan" {
			continue
		}
		scan := p.Statements[0].Nodes()[3]
		if scan.ExclusiveTime != 104*time.Millisecond || scan.ExclusiveBuffers.SharedHit != 9408 ||
			charged.ExclusiveTime != 29*time.Millisecond || charged.ExclusiveBuffers.SharedHit != 0 {
			t.Errorf("%s: scan %v, %d hits; Gather %v, %d hits", tc.name, scan.ExclusiveTime, scan.ExclusiveBuffers.SharedHit,
				charged.ExclusiveTime, charged.ExclusiveBuffers.SharedHit)
		}
	}
}

func TestInitPlanRefs(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       bool
	}{
		{"InitPlan 1 (returns $0,$1)", "(x > $1)", true},
		{"InitPlan 1 (returns $1)", "(x > $10)", false},
		{"InitPlan 1 (returns $1)", "(x > $10) AND (y = $1)", true},
		{"InitPlan 1", "(x > (InitPlan 1).col1)", true},
		{"InitPlan 1", "(x > (InitPlan 10).col1)", false},
	} {
		got := false
		for _, ref := range initPlanRefs(tc.name) {
			got = got || containsRef(tc.text, ref)
		}
		if got != tc.want {
			t.Errorf("%q in %q: %v", tc.name, tc.text, got)
		}
	}
}

func TestNeverExecutedAndUntimed(t *testing.T) {
	for _, v := range []string{"pg15", "pg18"} {
		n := mustParseFile(t, "testdata/"+v+"_never_executed.json").Statements[0].Nodes()
		limit := n[2]
		if limit.Executed() || !limit.Analyzed || !limit.Timed() || limit.InclusiveTime != 0 || limit.EstimateFactor() != 1 {
			t.Errorf("%s: never executed: %+v", v, *limit)
		}
		if _, ok := limit.EstimateRatio(); ok {
			t.Errorf("%s: a ratio for a node that never ran", v)
		}
		for _, n := range mustParseFile(t, "testdata/"+v+"_timing_off.json").Statements[0].Nodes() {
			if !n.Executed() || n.Timed() || n.InclusiveTime != 0 {
				t.Errorf("%s: TIMING off: %s timed %v", v, n.Label(), n.Timed())
			}
		}
	}
}

// The row estimate's error, either way.
func TestEstimateRatio(t *testing.T) {
	n := mustParseFile(t, "testdata/pg15_nested_loop.json").Statements[0].Nodes()
	// customers c: 1 row estimated, 49 returned.
	if r, ok := n[1].EstimateRatio(); !ok || r != 49 || n[1].EstimateFactor() != 49 {
		t.Errorf("under: %v %v", r, ok)
	}
	// The ANALYZE's Sort under a Limit: 200 estimated, 10 read, the Limit's
	// doing and no overestimate.
	sort := mustParseFile(t, "testdata/pg15_analyze_buffers.json").Statements[0].Nodes()[1]
	if r, ok := sort.EstimateRatio(); ok || sort.EstimateFactor() != 1 {
		t.Errorf("under a Limit: %v %v", r, ok)
	}
	for _, c := range []struct {
		name          string
		limit, actual int // rows the Limit planned and got
		node          string
		scanStartup   float64
		factor        float64
	}{
		{"cut short", 10, 10, "Result", 0, 1},
		{"the Limit came up short", 10, 2, "Result", 0, 500},
		{"read to the end by a Sort", 10, 10, "Sort", 100, 100},
	} {
		plan := fmt.Sprintf(`[{"Plan": {"Node Type": "Limit", "Startup Cost": %v, "Total Cost": %v, "Plan Rows": %d, "Plan Width": 8,
			"Actual Rows": %d, "Actual Loops": 1, "Plans": [
			{"Node Type": %q, "Parent Relationship": "Outer", "Startup Cost": %v, "Total Cost": %v, "Plan Rows": 1000, "Plan Width": 8,
			"Actual Rows": %d, "Actual Loops": 1, "Plans": [
			{"Node Type": "Seq Scan", "Parent Relationship": "Outer", "Startup Cost": 0, "Total Cost": 100, "Plan Rows": 1000, "Plan Width": 8,
			"Actual Rows": %d, "Actual Loops": 1}]}]}}]`,
			c.scanStartup, c.scanStartup+1, c.limit, c.actual, c.node, c.scanStartup, c.scanStartup+100, c.actual, c.actual)
		p, err := Parse([]byte(plan))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Statements[0].Nodes()[2].EstimateFactor(); got != c.factor {
			t.Errorf("%s: the scan is %v× off, want %v", c.name, got, c.factor)
		}
	}
}

func TestSortSpill(t *testing.T) {
	n := mustParseFile(t, "testdata/pg18_sort_spill.json").Statements[0].Nodes()
	if n[1].NodeType != "Sort" || n[1].ExclusiveBuffers.TempWritten != 7598 || n[0].ExclusiveBuffers.TempWritten != 0 {
		t.Errorf("temp written: sort %d, gather %d", n[1].ExclusiveBuffers.TempWritten, n[0].ExclusiveBuffers.TempWritten)
	}
}

func TestStatementLevel(t *testing.T) {
	st := mustParseFile(t, "testdata/pg18_insert_trigger.json").Statements[0]
	if st.ExecutionTime <= 0 || st.PlanningTime <= 0 || st.QueryIdentifier == 0 || st.TotalCost() != st.Root.TotalCost {
		t.Errorf("insert: %+v", *st.QueryPlan)
	}
	for _, v := range []string{"pg15", "pg18"} {
		st := mustParseFile(t, "testdata/"+v+"_auto_explain.json").Statements[0]
		if !strings.HasPrefix(st.QueryText, "SELECT count(*)") || !st.Root.Analyzed {
			t.Errorf("%s auto_explain: %q", v, st.QueryText)
		}
	}
	if st := mustParseFile(t, "testdata/pg15_verbose_settings.json").Statements[0]; st.Settings["random_page_cost"] != "1.1" {
		t.Errorf("settings %v", st.Settings)
	}
}

// A plan saved as UTF-16 with a BOM parses, and the document is kept as
// UTF-8.
func TestParseUTF16(t *testing.T) {
	data, err := os.ReadFile("testdata/pg15_estimated.json")
	if err != nil {
		t.Fatal(err)
	}
	u := utf16.Encode([]rune(string(data)))
	b := []byte{0xFF, 0xFE}
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	plan, err := Parse(b)
	if err != nil || plan.JSON != string(data) || plan.Statements[0].Root.NodeType != "Limit" {
		t.Fatalf("utf-16: %v", err)
	}
}

// A utility statement (a NOTIFY a rule adds) is a statement without a tree,
// which every figure of the plan leaves out.
func TestParseUtility(t *testing.T) {
	p, err := Parse([]byte(`["Notify", {"Query Text": "UPDATE t", "Plan": {"Node Type": "Result", "Total Cost": 2.0, "Actual Loops": 1}}]`))
	if err != nil || len(p.Statements) != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	n, u := p.Statements[0], p.Statements[1]
	if n.Root != nil || n.Title() != "Notify" || n.TotalCost() != 0 || len(n.Nodes()) != 0 || u.Title() != "UPDATE t" {
		t.Errorf("titles %q %q, root %v", n.Title(), u.Title(), n.Root)
	}
	if _, ok := n.TimeShare(u.Root); ok || !p.HasActual() || len(p.Rank(RankByCost)) != 1 {
		t.Error("the plan's figures count the utility statement")
	}
	if !strings.HasPrefix(p.Text(), "NOTIFY\n\nQuery Text: UPDATE t\nResult") {
		t.Errorf("text:\n%s", p.Text())
	}
	if d := CompareStatements(n, u); len(d) != 1 || d[0].Kind != ChangeOnlyRight || len(CompareProperties(n, u)) == 0 {
		t.Errorf("compare: %+v", d)
	}
	if p, err := Parse([]byte(`["CREATE TABLE AS"]`)); err != nil || len(p.Statements) != 1 || p.HasActual() || p.Text() != "" {
		t.Errorf("a utility alone: %+v %v", p, err)
	}
}

func TestParseRefused(t *testing.T) {
	for _, doc := range []string{``, `{}`, `[{}]`, `QUERY PLAN`, `[{"Plan": {"Node Type": "Result"}}] x`} {
		if _, err := Parse([]byte(doc)); !errors.Is(err, pgmo.ErrInvalidRequest) {
			t.Errorf("%q: %v", doc, err)
		}
	}
	if _, err := Parse([]byte(`[]`)); err == nil {
		t.Error("an empty document parsed")
	}
}
