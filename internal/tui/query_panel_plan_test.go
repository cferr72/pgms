package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/query"
)

// planDoc is a merged EXPLAIN document of two statements, as
// query.mergePlans writes one.
const planDoc = `[
  {"Query Text": "SELECT 1", "Plan": {"Node Type": "Result", "Startup Cost": 0.00, "Total Cost": 0.01, "Plan Rows": 1, "Plan Width": 4}},
  {"Query Text": "SELECT 2", "Plan": {"Node Type": "Result", "Startup Cost": 0.00, "Total Cost": 0.01, "Plan Rows": 1, "Plan Width": 4}}
]`

// An Execute that captured actual plans gets an Execution Plan tab between
// its Results and Messages; one that returned no rows opens on it.
func TestActualPlanTab(t *testing.T) {
	a := newFrameApp(120, 40)
	qp := a.openQueryWithText(nil, "", "SELECT 1")
	set := query.ResultSet{Columns: []string{"a"}, ColumnOIDs: []uint32{23}, Rows: [][]string{{"1"}}}
	qp.setResult(&query.Result{Sets: []query.ResultSet{set}, PlanJSON: []byte(planDoc)}, false)
	if got := qp.resultTabs(); !slices.Equal(got, []string{"Results", "Execution Plan", "Messages"}) {
		t.Fatalf("tabs %q", got)
	}
	if qp.planTabActive() || qp.tabs.ActiveIndex() != 0 {
		t.Fatalf("opened on tab %d", qp.tabs.ActiveIndex())
	}
	qp.tabs.SetActiveIndex(1)
	qp.setResultsFocused(true)
	if !qp.planTabActive() || qp.gridTabActive() || qp.textTabActive() || qp.FocusedClipboardTarget() != qp.planView {
		t.Fatal("plan tab not active")
	}
	if got := qp.statusDetailText(); !strings.HasSuffix(got, "Actual execution plan (rolled back)") {
		t.Errorf("status %q", got)
	}
	if n := len(qp.planView.Plan().Statements); n != 2 {
		t.Errorf("statements %d", n)
	}
	a.draw() // the plan view draws in the results area

	qp.setResult(&query.Result{PlanJSON: []byte(planDoc)}, false)
	if got := qp.resultTabs(); !slices.Equal(got, []string{"Execution Plan", "Messages"}) || !qp.planTabActive() {
		t.Fatalf("no rows: tabs %q, tab %d", got, qp.tabs.ActiveIndex())
	}
	// A run without plans drops the tab; an unreadable plan says so.
	qp.setResult(&query.Result{PlanJSON: []byte("[1]")}, false)
	if qp.planView != nil || !qp.result.HasErrors() || !qp.onMessagesTab() {
		t.Errorf("unreadable plan: %v", qp.result.Messages)
	}
}

// An estimated plan replaces Results: its tabs are the plan and Messages,
// which holds the run's notes; a failure shows Messages alone.
func TestEstimatedPlanTab(t *testing.T) {
	a := newFrameApp(120, 40)
	qp := a.openQueryWithText(nil, "", "SELECT 1")
	notes := []query.Message{{Text: "Plan 1: SELECT planned, not executed."}}
	qp.setEstimatedPlan(&query.Result{PlanJSON: []byte(planDoc), Messages: notes}, false)
	if qp.result != nil || !qp.planTabActive() || !slices.Equal(qp.resultTabs(), []string{"Execution Plan", "Messages"}) {
		t.Fatalf("tabs %q", qp.resultTabs())
	}
	if qp.statusDetailText() != "Estimated execution plan" || !strings.Contains(a.statusText, "2 statement(s) planned") {
		t.Errorf("status %q / %q", qp.statusDetailText(), a.statusText)
	}
	qp.tabs.SetActiveIndex(1)
	if !qp.onMessagesTab() || qp.messages.Text() != notes[0].Text {
		t.Errorf("messages %q", qp.messages.Text())
	}
	a.draw()

	qp.setEstimatedPlan(&query.Result{Messages: []query.Message{{Text: "ERROR:  boom", IsError: true}}}, false)
	if qp.planView != nil || qp.result == nil || !slices.Equal(qp.resultTabs(), []string{"Messages"}) {
		t.Fatalf("failure: tabs %q", qp.resultTabs())
	}
	qp.setEstimatedPlan(&query.Result{}, false)
	if qp.planView != nil || !qp.result.HasErrors() {
		t.Error("nothing planned: no error")
	}
}

// The prompt names the writing statements EXPLAIN takes, once each.
func TestWritingStatements(t *testing.T) {
	got := writingStatements("CREATE TABLE t (a int); INSERT INTO t VALUES (1); SELECT * FROM t;\nupdate t set a = 2; INSERT INTO t VALUES (3); DROP TABLE t")
	if !slices.Equal(got, []string{"INSERT", "UPDATE"}) {
		t.Errorf("got %q", got)
	}
	if got := writingStatements("SELECT 1; SET x = 1"); got != nil {
		t.Errorf("reads: %q", got)
	}
}

// Actual Execution Plan is a toggle in the Query menu and on the toolbar;
// Estimated Execution Plan needs a query window.
func TestPlanMenuAndToolbar(t *testing.T) {
	a := newFrameApp(120, 40)
	var est, act bool
	for _, b := range a.queryToolbar() {
		switch b.Tooltip {
		case "Show Estimated Execution Plan":
			est = !b.Enabled()
		case "Include Actual Execution Plan":
			b.Action()
			act = b.On()
		}
	}
	if !est || !act || !a.actualPlanEnabled || !strings.HasSuffix(a.statusText, ": on") {
		t.Fatalf("toolbar: est disabled %v, act on %v", est, act)
	}
	var labels []string
	for _, it := range a.queryMenu().Items {
		labels = append(labels, it.Label)
		if it.Label == "Actual Execution Plan" && !it.Checked() {
			t.Error("not checked")
		}
	}
	if !slices.Contains(labels, "Estimated Execution Plan") || !slices.Contains(labels, "Actual Execution Plan") {
		t.Errorf("menu %q", labels)
	}
	a.toggleActualExecutionPlan()
	if a.actualPlanEnabled {
		t.Error("still on")
	}
}

// gossms 538d479: an estimated plan, planned or failed, releases the previous
// run's rows, text rendering and sorts instead of keeping them behind the
// plan.
func TestSetEstimatedPlanReleasesPreviousResultData(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failed], func(t *testing.T) {
			qp, _ := sortTestQueryPanel(t)
			res := qp.result
			qp.results.SortByColumn(0)
			qp.SetResultsMode(ResultsModeText)
			qp.SetResultsMode(ResultsModeGrid)
			if qp.results.SourceRow(0) < 0 || qp.resultsText.Text() == "" || qp.sorts.result != res {
				t.Fatal("fixture did not retain the old grid, text and sort data")
			}
			next := &query.Result{PlanJSON: []byte(planDoc)}
			if failed {
				next = &query.Result{Messages: []query.Message{{Text: "ERROR:  boom", IsError: true}}}
			}
			qp.setEstimatedPlan(next, false)
			if qp.results.SourceRow(0) >= 0 || qp.results.Data().Rows != nil {
				t.Fatal("an estimated-plan result retained the previous hidden grid source")
			}
			if qp.resultsText.Text() != "" || qp.textMemo.lines != nil ||
				qp.sorts.result != nil || len(qp.sorts.byTab) != 0 || qp.sortRunKey.result != nil {
				t.Fatal("an estimated-plan result retained the previous text or sort data")
			}
		})
	}
}
