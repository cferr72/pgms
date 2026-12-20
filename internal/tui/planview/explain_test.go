package planview

// The tests here have no gossms counterpart: they cover what PlanView shows
// of an EXPLAIN plan in particular — the JSON and Text tabs, the share of
// time on an analyzed plan, the text format's names, the derived figures.

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/tuikittest"
)

// newCostTreeView is newTreeTabView over the estimated fixture, whose shares
// are of cost.
func newCostTreeView(t *testing.T) *PlanView {
	t.Helper()
	v := New()
	v.SetBounds(0, 0, 120, 40)
	v.SetPlan(loadEstimatedPlan(t))
	v.setActiveTab(TabTree)
	return v
}

// The details read what explain derived, in words: the row estimate's
// error, own buffers, and nothing that needs ANALYZE on an estimated plan.
func TestDetailKVs_Figures(t *testing.T) {
	// Labels are padded to the longest, which varies by node: compared with
	// the padding collapsed.
	text := func(n *explain.Node, st *explain.Statement) string {
		lines := detailLines(n, st)
		for i, l := range lines {
			lines[i] = strings.Join(strings.Fields(l), " ")
		}
		return strings.Join(lines, "\n")
	}
	st := loadPlanFile(t, "pg15_nested_loop.json").Statements[0]
	joined := text(st.Root, st)
	for _, want := range []string{"Row Estimate : 49× under", "Actual Rows : 7,350 (7,350 per loop × 1 loops)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q:\n%s", want, joined)
		}
	}
	buf := loadPlanFile(t, "pg18_analyze_buffers.json").Statements[0]
	scan := buf.Nodes()[7]
	if joined := text(scan, buf); !strings.Contains(joined, "Own Buffers : shared hit=3093") ||
		!strings.Contains(joined, "Processes : 3") || !strings.Contains(joined, "Parallel : Yes") {
		t.Errorf("parallel scan:\n%s", joined)
	}
	est := loadEstimatedPlan(t).Statements[0]
	joined = text(est.Root, est)
	derived := joined[:strings.Index(joined, explainProperties)]
	for _, absent := range []string{"Actual Rows", "Own Time", "Time %", "Row Estimate"} {
		if strings.Contains(derived, absent) {
			t.Errorf("estimated plan shows %q:\n%s", absent, joined)
		}
	}
	if got := estimateText(0.05); got != "20× over" {
		t.Errorf("estimateText(0.05) = %q", got)
	}
	if got := estimateText(1.25); got != "1.2× under" {
		t.Errorf("estimateText(1.25) = %q", got)
	}
}

// Each text tab copies its own selection; the Plan tab's selection is the
// selected node's details, never a text tab's leftover text.
func TestTextTabs_SelectionAndCopy(t *testing.T) {
	for _, tab := range []Tab{TabJSON, TabText} {
		t.Run(tabLabels[tab], func(t *testing.T) {
			v := New()
			v.SetBounds(0, 0, 80, 24)
			v.SetPlan(loadTestPlan(t))
			v.setActiveTab(tab)
			v.SetActive(true)

			v.textEditor().SelectAll()
			if !v.HasSelection() {
				t.Fatalf("HasSelection() = false after SelectAll on the %s tab", tabLabels[tab])
			}
			text := v.SelectedText()
			if text == "" {
				t.Error("SelectedText() is empty after SelectAll")
			}
			if got := v.Cut(); got != "" {
				t.Errorf("Cut() = %q on a read-only view, want \"\" (nothing cut)", got)
			}
			v.setActiveTab(TabPlan)
			if !v.HasSelection() {
				t.Error("HasSelection() = false on the Plan tab with a selected node, want true")
			}
			if planText := v.SelectedText(); planText == text || planText == "" {
				t.Errorf("SelectedText() on the Plan tab = %q, want the selected node's details", planText)
			}
		})
	}
}

// A node shows as EXPLAIN's text names it — its operation on a tile and a
// tree row, what it reads beside — and search finds it by either; the plan's
// JSON and text are the document's.
func TestNodesShowTheTextFormatsNames(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 160, 40)
	v.SetPlan(loadPlanFile(t, "pg18_analyze_buffers.json"))
	for tab, names := range map[Tab][]string{
		TabPlan: {"Limit", "Finalize GroupAggregate"}, // the rest are scrolled off to the right
		TabTree: {"Finalize GroupAggregate", "Parallel Seq Scan", "Hash Join"},
	} {
		v.setActiveTab(tab)
		s := tuikittest.NewScreen(160, 40)
		v.Draw(s)
		for _, want := range names {
			if _, _, found := s.Find(want); !found {
				t.Errorf("tab %v: %q not drawn\n%s", tab, want, s.Snapshot())
			}
		}
	}
	scan := v.currentStatement().Nodes()[7]
	if got := v.treeRowText(treeRow{node: scan}); !strings.Contains(got, "Parallel Seq Scan (") || !strings.Contains(got, "  on orders o  ") {
		t.Errorf("treeRowText = %q", got)
	}
	if tileObject(scan) != "orders o" {
		t.Errorf("tileObject = %q", tileObject(scan))
	}
	for _, q := range []string{"parallel seq", "orders o", "seq scan"} {
		if !nodeMatchesQuery(scan, q) {
			t.Errorf("search does not match %q", q)
		}
	}
	if !strings.HasPrefix(v.json.Text(), "[") || !strings.HasPrefix(v.text.Text(), "Limit  (cost=") {
		t.Errorf("text tabs: %q / %q", v.json.Text()[:20], v.text.Text()[:20])
	}
}

func TestSetPlanJSON_InvalidReportsError(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	if err := v.SetPlanJSON([]byte("QUERY PLAN")); err == nil {
		t.Fatal("SetPlanJSON(garbage) returned nil error")
	}
	if v.Plan() != nil {
		t.Error("Plan() should stay nil after a failed SetPlanJSON")
	}
	s := tuikittest.NewScreen(80, 24)
	v.Draw(s)
	if _, _, found := s.Find("Error parsing the plan"); !found {
		t.Errorf("parse error not drawn\n%s", s.Snapshot())
	}
}

// On a timed plan a node's share — the percent its tile and row show, and
// what its badge ranks by — is of the time every node took, not of cost.
func TestNodeShareIsTimeOnATimedPlan(t *testing.T) {
	v := newTreeTabView(t)
	st := v.currentStatement()
	for _, n := range st.Nodes() {
		want, _ := st.TimeShare(n)
		if got := v.nodeShare(n); got != want {
			t.Errorf("%s: share %v, want its time share %v (cost share %v)", n.Label(), got, want, n.Cost(st.TotalCost()))
		}
	}
	est := newCostTreeView(t)
	for _, n := range est.currentStatement().Nodes() {
		if got, want := est.nodeShare(n), n.Cost(est.currentStatement().TotalCost()); got != want {
			t.Errorf("estimated %s: share %v, want its cost share %v", n.Label(), got, want)
		}
	}
}

// The Summary shows the actual columns only on an analyzed plan, its own
// time only on a timed one, and sorts the row estimate worst first either
// way off.
func TestSummaryColumnsFollowThePlan(t *testing.T) {
	headers := func(v *PlanView) string {
		v.setActiveTab(TabSummary)
		return strings.Join(v.summarySt.source.data().Columns, "|")
	}
	if got := headers(newCostTreeView(t)); got != "Cost %|Estimated rows / loop|Node|Object|Warnings" {
		t.Errorf("estimated plan's columns = %s", got)
	}
	v := newTreeTabView(t)
	if got := headers(v); got != "Cost %|Estimated rows / loop|Node|Object|Warnings|Actual rows (total)|Own time|Row estimate" {
		t.Errorf("analyzed plan's columns = %s", got)
	}
	src := v.summarySt.source
	col := len(src.columns) - 1
	order := src.order(col, true)
	last := 0.0
	for i, row := range order {
		value := src.value(row, summaryRowEstimate)
		if value.missing {
			continue
		}
		if i > 0 && value.floating > last {
			t.Fatalf("row estimate order not worst first: %v after %v", value.floating, last)
		}
		last = value.floating
	}
}

// The Row estimate column sorts by how far off, either way: a 10× overestimate
// ranks above a 2× underestimate, though its ratio (0.1) is the smaller.
func TestSummaryRowEstimateSortsByFactorEitherWay(t *testing.T) {
	over := analyzed(pnode(1, "Seq Scan", 0), 10, -1)
	over.PlanRows = 100
	under := analyzed(pnode(2, "Seq Scan", 0), 20, -1)
	under.PlanRows = 10
	root := analyzed(pnode(0, "Append", 0, over, under), 30, -1)
	root.PlanRows = 30
	v := New()
	v.SetBounds(0, 0, 150, 35)
	v.SetPlan(planOf(root))
	v.setActiveTab(TabSummary)
	src := v.summarySt.source
	col := slices.Index(src.columns, summaryRowEstimate)
	if col < 0 {
		t.Fatal("analyzed plan has no Row estimate column")
	}
	order := src.order(col, true)
	if got := []int{src.nodes[order[0]].ID, src.nodes[order[1]].ID}; got[0] != 1 || got[1] != 2 {
		t.Fatalf("descending row estimate = %v, want the overestimate (1) before the underestimate (2)", got)
	}
	if got := src.Row(1)[col]; got != "10× over" {
		t.Errorf("overestimate cell = %q", got)
	}
}
