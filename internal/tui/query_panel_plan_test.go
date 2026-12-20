package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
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
	if !qp.planTabActive() || qp.gridTabActive() || qp.textTabActive() || qp.FocusedClipboardTarget() != qp.planView.FocusedClipboardTarget() {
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

// setPlanFilter gives n a Filter long enough to be clipped in the Tree tab's
// Properties, its end marked HOVER_PREVIEW_END.
func setPlanFilter(n *explain.Node) {
	long := strings.Repeat("name LIKE 'Clinic%' OR ", 9) + "visit_id > 0 /* HOVER_PREVIEW_END */"
	n.Properties = append(n.Properties, pgmo.PlanProperty{Key: "Filter", Value: long})
}

// findPropertyValue is where the Filter row's value starts on screen.
func findPropertyValue(t *testing.T, rows []string) (int, int) {
	t.Helper()
	for y, line := range rows {
		if strings.Contains(line, "Filter") {
			at := strings.Index(line, "name")
			if at < 0 {
				t.Fatalf("no visible Filter value on %q", line)
			}
			return core.DisplayWidth(line[:at]), y
		}
	}
	t.Fatal("Filter was not drawn")
	return -1, -1
}

func TestPlanStripFocusRecoversAfterResultsCollapse(t *testing.T) {
	a, _ := newStatusTestApp(t, 150, 40)
	q := NewQueryPanel(a, "Query")
	t.Cleanup(q.Close)
	a.jumpToPanel(a.panels.AddPanel(q))
	q.setEstimatedPlan(testPlanResult(), false)
	a.focusPanels()
	a.layoutAll()
	q.setResultsFocused(true)
	a.handleKey(tcell.NewEventKey(tcell.KeyEnter, "", 0))
	a.handleKey(tcell.NewEventKey(tcell.KeyBacktab, "", 0))
	a.draw()
	view := q.planView
	if !q.resultsHasFocus() || !view.Focused() || view.FocusedClipboardTarget() != nil {
		t.Fatal("fixture did not focus the native PlanView strip")
	}
	for range 12 {
		a.handleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModCtrl))
		if view.Bounds().H == 1 {
			break
		}
	}
	if view.Bounds().H != 1 {
		t.Fatalf("native splitter did not leave only the view strip: %v", view.Bounds())
	}
	a.handleKey(tcell.NewEventKey(tcell.KeyRight, "", 0))
	q.splitter.SetRatio(0.5)
	q.layoutChildren()
	r := view.Bounds()
	s := core.NewBuffer(150, 40)
	view.Draw(s)
	var content strings.Builder
	for row := r.Y; row < r.Bottom(); row++ {
		content.WriteString(s.Row(row))
		content.WriteByte('\n')
	}
	if !strings.Contains(content.String(), "[-]") {
		t.Fatal("collapsed results lost keyboard navigation to the Tree view")
	}
}

func TestHostedPlanHoverSurvivesEditorFocusedDraw(t *testing.T) {
	a := newTestApp()
	qp := NewQueryPanel(a, "Query")
	t.Cleanup(qp.Close)
	qp.setEstimatedPlan(testPlanResult(), false)
	plan := qp.planView.Plan()
	setPlanFilter(plan.Statements[0].Root)
	qp.planView.SetPlan(plan)
	const width, height = 120, 70
	qp.SetBounds(0, 0, width, height)
	qp.SetActive(true)
	qp.setResultsFocused(true)
	clickPlanViewTab(t, qp.planView, "Tree", qp.HandleMouse)
	qp.setResultsFocused(false)
	if !qp.editorHasFocus() || qp.FocusedClipboardTarget() != qp.editor {
		t.Fatal("fixture did not establish the SQL editor's keyboard and clipboard ownership")
	}

	s := core.NewBuffer(width, height)
	qp.DrawContent(s)
	if strings.Contains(strings.Join(s.Rows(), "\n"), "HOVER_PREVIEW_END") {
		t.Fatal("fixture needs a clipped Filter")
	}
	x, y := findPropertyValue(t, s.Rows())
	qp.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	qp.Draw(s)
	if !strings.Contains(strings.Join(s.Rows(), "\n"), "HOVER_PREVIEW_END") {
		t.Fatal("normal hosted drawing lost the passive property preview")
	}
	if !qp.editorHasFocus() || qp.planView.Focused() || qp.FocusedClipboardTarget() != qp.editor {
		t.Fatal("passive hover transferred keyboard focus from the SQL editor")
	}
	for _, r := range []core.Rect{qp.editor.Bounds(), qp.tabs.Rects().Tabs, qp.tabs.Rects().Footer} {
		if r.W <= 0 || r.H <= 0 {
			t.Fatal("fixture needs an editor, strip and footer")
		}
		qp.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
		qp.Draw(s)
		qp.HandleMouse(tcell.NewEventMouse(r.X, r.Y, tcell.ButtonNone, tcell.ModNone))
		qp.Draw(s)
		if strings.Contains(strings.Join(s.Rows(), "\n"), "HOVER_PREVIEW_END") {
			t.Errorf("passive preview survived leaving the plan for %+v", r)
		}
	}
}

func TestHostedPlanPreservesPanAcrossResultsTabs(t *testing.T) {
	for _, tab := range []string{"Plan", "Tree"} {
		t.Run(tab, func(t *testing.T) {
			a := newTestApp()
			qp := NewQueryPanel(a, "Query")
			t.Cleanup(qp.Close)
			qp.setEstimatedPlan(testPlanResult(), false)
			plan := qp.planView.Plan()
			parent := plan.Statements[0].Root.Children[0]
			for id := range 26 {
				child := &explain.Node{ID: id + 2, PlanNode: &pgmo.PlanNode{NodeType: "Index Scan"}}
				parent.Children = []*explain.Node{child}
				parent = child
			}
			qp.planView.SetPlan(plan)
			const width, height = 90, 30
			qp.SetBounds(0, 0, width, height)
			qp.SetActive(true)
			qp.setResultsFocused(true)
			clickPlanViewTab(t, qp.planView, tab, qp.HandleMouse)
			frame := func() string {
				s := core.NewBuffer(width, height)
				qp.DrawContent(s)
				return strings.Join(s.Rows(), "\n")
			}
			initial := frame()
			stmt, operator := qp.planView.SelectedOperator()
			r := qp.planView.Bounds()
			wheel := tcell.WheelRight
			if tab == "Tree" {
				wheel = tcell.WheelDown
			}
			for range 5 {
				qp.HandleMouse(tcell.NewEventMouse(r.X+1, r.Y+3, wheel, tcell.ModNone))
			}
			panned := frame()
			if panned == initial {
				t.Fatal("fixture did not pan away from the initial viewport")
			}
			qp.HandleKey(tcell.NewEventKey(tcell.KeyPgDn, "", tcell.ModCtrl))
			if !qp.onMessagesTab() || qp.planView.Bounds().W != 0 {
				t.Fatal("paging did not hide the hosted plan")
			}
			qp.HandleKey(tcell.NewEventKey(tcell.KeyPgUp, "", tcell.ModCtrl))
			if !qp.planTabActive() {
				t.Fatal("paging did not return to the hosted plan")
			}
			if gotStmt, gotOperator := qp.planView.SelectedOperator(); gotStmt != stmt || gotOperator != operator {
				t.Fatal("panning or paging changed the selected node")
			}
			if got := frame(); got != panned {
				t.Fatalf("returning to the plan changed its panned viewport:\nbefore:\n%s\nafter:\n%s", panned, got)
			}
		})
	}
}

func TestHostedPlanRightClickAfterReleaseOnAnotherTab(t *testing.T) {
	for _, tab := range []string{"Plan", "Tree"} {
		t.Run(tab, func(t *testing.T) {
			a, _ := newStatusTestApp(t, 160, 40)
			qp := NewQueryPanel(a, "Query")
			t.Cleanup(qp.Close)
			a.jumpToPanel(a.panels.AddPanel(qp))
			a.focusPanels()
			qp.setEstimatedPlan(testPlanResult(), false)
			a.layoutAll()
			qp.setResultsFocused(true)
			clickPlanViewTab(t, qp.planView, tab, qp.HandleMouse)
			opens := 0
			openMenu := qp.planView.OnContextMenu
			qp.planView.OnContextMenu = func(x, y int, items []controls.MenuItem) {
				opens++
				openMenu(x, y, items)
			}
			r := qp.planView.Bounds()
			press := tcell.NewEventMouse(r.X+1, r.Y+3, tcell.Button2, tcell.ModNone)
			a.handleMouse(press)
			a.modals.Sync()
			if opens != 1 {
				t.Fatal("initial right press did not open the plan context menu")
			}
			a.handleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
			a.modals.Sync()
			a.handleKey(tcell.NewEventKey(tcell.KeyPgDn, "", tcell.ModCtrl))
			if !qp.onMessagesTab() {
				t.Fatal("paging did not select Messages while the right button was held")
			}
			a.handleMouse(tcell.NewEventMouse(r.X+1, r.Y+3, tcell.ButtonNone, tcell.ModNone))
			a.handleKey(tcell.NewEventKey(tcell.KeyPgUp, "", tcell.ModCtrl))
			if !qp.planTabActive() {
				t.Fatal("paging did not return to the plan")
			}
			a.handleMouse(press)
			a.modals.Sync()
			if opens != 2 {
				t.Fatalf("first fresh right press opened the menu %d times, want 2 total", opens)
			}
			a.handleMouse(press)
			if opens != 2 {
				t.Fatal("holding the right button reopened the plan context menu")
			}
			a.handleMouse(tcell.NewEventMouse(r.X+1, r.Y+3, tcell.ButtonNone, tcell.ModNone))
			a.handleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
			a.modals.Sync()
		})
	}
}

func TestHostedPlanRightClickAfterReleaseUnderAppMenu(t *testing.T) {
	for _, tab := range []string{"Plan", "Tree"} {
		t.Run(tab, func(t *testing.T) {
			a, _ := newStatusTestApp(t, 160, 40)
			qp := NewQueryPanel(a, "Query")
			t.Cleanup(qp.Close)
			a.jumpToPanel(a.panels.AddPanel(qp))
			a.focusPanels()
			qp.setEstimatedPlan(testPlanResult(), false)
			a.layoutAll()
			qp.setResultsFocused(true)
			clickPlanViewTab(t, qp.planView, tab, qp.HandleMouse)
			opens := 0
			openMenu := qp.planView.OnContextMenu
			qp.planView.OnContextMenu = func(x, y int, items []controls.MenuItem) {
				opens++
				openMenu(x, y, items)
			}
			r := qp.planView.Bounds()
			press := tcell.NewEventMouse(r.X+1, r.Y+3, tcell.Button2, tcell.ModNone)
			a.handleMouse(press)
			a.modals.Sync()
			a.handleMouse(tcell.NewEventMouse(r.X+1, r.Y+3, tcell.ButtonNone, tcell.ModNone))
			a.handleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
			a.modals.Sync()
			if !qp.resultsHasFocus() || !qp.planView.Focused() || opens != 1 {
				t.Fatal("the plan did not remain visible and focused after dismissing its menu")
			}
			a.handleMouse(press)
			a.modals.Sync()
			if opens != 2 {
				t.Fatalf("stationary fresh right press opened the menu %d times, want 2 total", opens)
			}
			a.handleMouse(tcell.NewEventMouse(r.X+1, r.Y+3, tcell.ButtonNone, tcell.ModNone))
			a.handleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
			a.modals.Sync()
		})
	}
}

func TestHostedPlanRestoresInnerFocusAcrossResultsTabs(t *testing.T) {
	for _, mode := range []string{"Plan", "Tree", "Summary"} {
		t.Run(mode, func(t *testing.T) {
			a, screen := newStatusTestApp(t, 160, 70)
			qp := NewQueryPanel(a, "Query")
			t.Cleanup(qp.Close)
			a.jumpToPanel(a.panels.AddPanel(qp))
			a.focusPanels()
			qp.setEstimatedPlan(testPlanResult(), false)
			a.layoutAll()
			qp.setResultsFocused(true)
			clickPlanViewTab(t, qp.planView, mode, qp.HandleMouse)
			summary := mode == "Summary"
			a.draw()
			label := "Operation"
			if summary {
				label = "Cost %"
			}
			x, y, found := screen.Find(label)
			if !found {
				t.Fatalf("fixture did not draw %s", label)
			}
			if summary {
				x, y = x+1, y+2
			} else {
				x += core.DisplayWidth("Operation") + 1
			}
			for _, buttons := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
				a.handleMouse(tcell.NewEventMouse(x, y, buttons, tcell.ModNone))
			}
			a.draw()
			style := screen.StyleAt(x, y)
			stmt, operator := qp.planView.SelectedOperator()
			text := qp.planView.SelectedText()
			target := a.activeClipboardTarget()
			if !summary && text != "Limit" {
				t.Fatalf("fixture did not focus the Operation row: %q", text)
			}
			if summary && (text == "" || strings.Contains(text, "\n")) {
				t.Fatal("fixture did not focus a native Summary cell")
			}
			a.handleKey(tcell.NewEventKey(tcell.KeyPgDn, "", tcell.ModCtrl))
			a.draw()
			if !qp.onMessagesTab() || qp.planView.Focused() || any(a.activeClipboardTarget()) != qp.messages {
				t.Fatal("hidden plan retained effective keyboard or clipboard ownership")
			}
			a.handleKey(tcell.NewEventKey(tcell.KeyPgUp, "", tcell.ModCtrl))
			a.draw()
			if !qp.planTabActive() || target == nil || a.activeClipboardTarget() != target {
				t.Fatal("paging did not restore the plan's actual inner clipboard owner")
			}
			if got := qp.planView.SelectedText(); got != text {
				t.Errorf("returning to the plan changed the copied value from %q to %q", text, got)
			}
			if screen.StyleAt(x, y) != style {
				t.Error("returning to the plan lost the focused value's styling")
			}
			a.handleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
			if !summary {
				// Operation, Node ID, Cost %.
				a.handleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
				if got := qp.planView.SelectedText(); !strings.HasSuffix(got, "%") || strings.Contains(got, "\n") {
					t.Errorf("Down did not navigate to the property Cost %% row: %q", got)
				}
			}
			if gotStmt, gotOperator := qp.planView.SelectedOperator(); gotStmt != stmt || gotOperator != operator {
				t.Fatal("Down changed the node instead of navigating the retained inner owner")
			}
		})
	}
}

func TestHostedPlanUsesNativeSummarySortInsteadOfHiddenTreeShortcuts(t *testing.T) {
	a, screen := newStatusTestApp(t, 160, 70)
	qp := NewQueryPanel(a, "Query")
	t.Cleanup(qp.Close)
	a.jumpToPanel(a.panels.AddPanel(qp))
	a.focusPanels()
	// The Limit's own cost above the scan's: it ranks first.
	result := &query.Result{PlanJSON: []byte(strings.Replace(testPlanJSON, `"Total Cost": 0.0065`, `"Total Cost": 0.1`, 1))}
	qp.setEstimatedPlan(result, false)
	a.layoutAll()
	qp.setResultsFocused(true)
	clickPlanViewTab(t, qp.planView, "Tree", qp.HandleMouse)
	a.draw()
	x, y, found := screen.Find("Operation")
	if !found {
		t.Fatal("fixture did not draw node properties")
	}
	x += core.DisplayWidth("Operation") + 1
	for _, buttons := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
		a.handleMouse(tcell.NewEventMouse(x, y, buttons, tcell.ModNone))
	}
	a.draw()
	style := screen.StyleAt(x, y)
	stmt, operator := qp.planView.SelectedOperator()
	if qp.planView.SelectedText() != "Limit" {
		t.Fatal("fixture did not focus the Operation row")
	}
	for _, key := range []string{"r", "c", "t", "e", "o", "p", "n", "N", "w", "1", "2", "3", "4"} {
		a.handleKey(tcell.NewEventKey(tcell.KeyRune, key, tcell.ModNone))
		a.draw()
		if qp.planView.SelectedText() != "Limit" || screen.StyleAt(x, y) != style {
			t.Errorf("retired %s changed property ownership", key)
		}
	}
	clickPlanViewTab(t, qp.planView, "Summary", qp.HandleMouse)
	a.draw()
	sortX, sortY, found := screen.Find("Cost %")
	if !found || !strings.Contains(screen.Row(sortY+2), "Limit") {
		t.Fatalf("the actual native Summary header or first ranked node is absent:\n%s", screen.Snapshot())
	}
	for _, first := range []string{"Seq Scan", "Limit"} {
		for _, buttons := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
			a.handleMouse(tcell.NewEventMouse(sortX, sortY, buttons, tcell.ModNone))
		}
		a.draw()
		if !strings.Contains(screen.Row(sortY+2), first) {
			t.Errorf("native header sort did not put %s first", first)
		}
	}
	if gotStmt, gotOperator := qp.planView.SelectedOperator(); gotStmt != stmt || gotOperator != operator {
		t.Fatal("sorting Summary changed the committed node")
	}
}

func TestHostedPlanCopyFallsBackWhenPropertiesAreUnavailable(t *testing.T) {
	a, screen := newStatusTestApp(t, 160, 70)
	qp := NewQueryPanel(a, "Query")
	t.Cleanup(qp.Close)
	a.jumpToPanel(a.panels.AddPanel(qp))
	a.focusPanels()
	qp.setEstimatedPlan(testPlanResult(), false)
	a.layoutAll()
	qp.setResultsFocused(true)
	clickPlanViewTab(t, qp.planView, "Plan", qp.HandleMouse)
	a.draw()
	operatorText := qp.planView.SelectedText()
	operatorTarget := a.activeClipboardTarget()
	if !strings.Contains(operatorText, "\n") {
		t.Fatal("fixture did not provide full-node copy")
	}
	x, y, found := screen.Find("Operation")
	if !found {
		t.Fatal("fixture did not draw node properties")
	}
	x += core.DisplayWidth("Operation") + 1
	for _, buttons := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
		a.handleMouse(tcell.NewEventMouse(x, y, buttons, tcell.ModNone))
	}
	a.draw()
	style := screen.StyleAt(x, y)
	stmt, operator := qp.planView.SelectedOperator()
	if !qp.planView.HasSelection() || qp.planView.SelectedText() != "Limit" {
		t.Fatal("fixture did not focus the Operation row for copy")
	}
	for range 30 {
		a.handleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModCtrl))
	}
	a.draw()
	if r := qp.planView.Bounds(); r.W <= 0 || r.H != 4 {
		t.Fatalf("splitter did not leave the outer Plan page available with four rows: %v", r)
	}
	if _, _, found := screen.Find("Operation"); found {
		t.Fatal("splitter did not make the inner property Form unavailable")
	}
	target := a.activeClipboardTarget()
	if target == nil || target != operatorTarget || !qp.planView.Focused() || !target.HasSelection() || !target.CanCopy() {
		t.Fatal("available Plan page lost its full-node clipboard target")
	}
	if got := target.SelectedText(); got != operatorText {
		t.Errorf("unavailable property remained the copy owner: %q, want full node %q", got, operatorText)
	}
	for range 30 {
		a.handleKey(tcell.NewEventKey(tcell.KeyUp, "", tcell.ModCtrl))
	}
	a.draw()
	x, y, found = screen.Find("Operation")
	if !found || qp.planView.SelectedText() != operatorText {
		t.Fatal("growing Results did not retain the repaired surface clipboard owner")
	}
	a.handleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	a.draw()
	if !found || qp.planView.SelectedText() != "Limit" ||
		screen.StyleAt(x+core.DisplayWidth("Operation")+1, y) != style {
		t.Fatal("growing Results did not restore the saved property copy and highlight")
	}
	for range 2 {
		a.handleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
	}
	if got := qp.planView.SelectedText(); !strings.HasSuffix(got, "%") || strings.Contains(got, "\n") {
		t.Errorf("growing Results did not restore property-row navigation: %q", got)
	}
	if gotStmt, gotOperator := qp.planView.SelectedOperator(); gotStmt != stmt || gotOperator != operator {
		t.Fatal("splitter/copy restoration changed the selected node")
	}
}

func TestHiddenPlanDoesNotTrackDetailHover(t *testing.T) {
	for _, mode := range []string{"estimated/messages", "actual/messages", "actual/results"} {
		t.Run(mode, func(t *testing.T) {
			a := newTestApp()
			qp := NewQueryPanel(a, "Query 1")
			planTab := 0
			if strings.HasPrefix(mode, "actual/") {
				set := query.ResultSet{Columns: []string{"a"}, ColumnOIDs: []uint32{23}, Rows: [][]string{{"1"}}}
				qp.setResult(&query.Result{Sets: []query.ResultSet{set}, PlanJSON: []byte(testPlanJSON)}, false)
				planTab = 1
				qp.tabs.SetActiveIndex(planTab)
			} else {
				qp.setEstimatedPlan(testPlanResult(), false)
			}
			plan := qp.planView.Plan()
			setPlanFilter(plan.Statements[0].Root)
			qp.planView.SetPlan(plan)
			const width, height = 120, 70
			qp.SetBounds(0, 0, width, height)
			qp.SetActive(true)
			qp.setResultsFocused(true)
			clickPlanViewTab(t, qp.planView, "Tree", qp.HandleMouse)

			s := core.NewBuffer(width, height)
			qp.DrawContent(s)
			x, y := findPropertyValue(t, s.Rows())
			if strings.Contains(strings.Join(s.Rows(), "\n"), "HOVER_PREVIEW_END") {
				t.Fatal("fixture needs a clipped Filter value")
			}
			hasTooltip := func() bool {
				b := core.NewBuffer(width, height)
				qp.planView.DrawOverlay(b)
				return strings.Contains(strings.Join(b.Rows(), "\n"), "HOVER_PREVIEW_END")
			}
			hover := tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone)
			qp.HandleMouse(hover)
			if !hasTooltip() {
				t.Fatal("visible plan did not show a detail tooltip")
			}
			otherTab := qp.messagesTabIndex()
			if mode == "actual/results" {
				otherTab = 0
			}
			qp.tabs.SetActiveIndex(otherTab)
			qp.HandleMouse(hover)
			qp.tabs.SetActiveIndex(planTab)
			if hasTooltip() {
				t.Fatal("hover over another results tab armed a tooltip in the hidden plan")
			}
			qp.HandleMouse(hover)
			if !hasTooltip() {
				t.Fatal("returning to the plan must still allow fresh hover")
			}
		})
	}
}
