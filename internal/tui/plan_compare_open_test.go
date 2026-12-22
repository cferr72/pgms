package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/dialogs"
)

// addPlanPanel opens doc as a plan panel titled title, as Expand or File >
// Open would.
func addPlanPanel(t *testing.T, a *App, title, doc string) *PlanPanel {
	t.Helper()
	pp := NewPlanPanel(a, title, mustParsePlan(t, doc))
	a.panels.SetActiveIndex(a.panels.AddPanel(pp))
	return pp
}

// Shift+F10 on a plan opens the host's one menu: the selected node's copy
// items joined to Save and Compare, each once (gossms 8579388, 7c815d9).
func TestPlanContextCopyJoinsTheExistingSaveCompareMenu(t *testing.T) {
	a, _ := newStatusTestApp(t, 140, 35)
	pp := addPlanPanel(t, a, "source.json", comparePlanJSON("ix_source", 3, 1))
	a.focusPanels()
	a.layoutAll()
	a.handleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone)) // strip → content
	a.handleKey(tcell.NewEventKey(tcell.KeyF10, "", tcell.ModShift))
	a.modals.Sync()
	if !a.contextMenu.OverlayActive() || pp.planView.OverlayActive() {
		t.Fatal("node copy did not use the existing host context menu exclusively")
	}
	for _, label := range []string{"Copy Node Details", "Copy Property Value", "Save Execution Plan As...", "Compare Showplan..."} {
		count := 0
		for _, item := range a.contextMenu.Items() {
			if item.Label == label {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("existing context menu contains %d copies of %q, want one", count, label)
		}
	}
}

// Save from the plan menu saves the plan the menu opened on, even after the
// panel shows another and another panel is active, and does not mark the
// replacement saved (gossms 8579388).
func TestPlanContextSaveKeepsTheMenuSourceAfterReplacement(t *testing.T) {
	a := newTestApp()
	installDialog(a, dialogs.NewFileDialog())
	from := addPlanPanel(t, a, "source.json", comparePlanJSON("ix_source", 3, 1))
	doc := from.PlanJSON()
	a.showPlanContextMenu(1, 1, from)
	save := a.contextMenu.Items()[0].Action
	from.planView.SetPlan(mustParsePlan(t, comparePlanJSON("ix_replacement", 9, 2)))
	addPlanPanel(t, a, "unrelated.json", comparePlanJSON("ix_other", 30, 8))
	save()
	path := filepath.Join(t.TempDir(), "captured.json")
	a.fileDialog().OnChoose(path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSuffix(string(data), "\n") != strings.TrimSuffix(doc, "\n") || from.filePath != "" {
		t.Fatalf("Save retargeted the replacement/active plan or marked a replacement document saved: filePath %q, saved %.60q, want %.60q", from.filePath, data, doc)
	}
}

// Compare with ▸ offers every other open plan — a query panel's plan tab
// included, the plan's own panel and a panel without a plan not — and choosing
// one compares the active plan as A against it as B.
func TestCompareWithListsTheOtherOpenPlans(t *testing.T) {
	a := newTestApp()
	qp := NewQueryPanel(a, "Query 1")
	qp.planView = qp.newPlanView()
	qp.planView.SetPlan(mustParsePlan(t, comparePlanJSON("orders_query", 5, 2)))
	a.panels.AddPanel(qp)
	a.panels.AddPanel(NewQueryPanel(a, "Query 2")) // no plan
	other := addPlanPanel(t, a, "saved.json", comparePlanJSON("orders_customer", 4000, 8))
	from := addPlanPanel(t, a, "Execution Plan — Query 3", comparePlanJSON("orders_date", 10, 1))

	item := a.activeCompareWithItem()
	var labels []string
	for _, s := range item.Sub {
		labels = append(labels, s.Label)
	}
	if strings.Join(labels, "|") != "Query 1 (plan)|saved.json" {
		t.Fatalf("Compare with lists %q, want the query panel's plan and the other plan panel", labels)
	}
	item.Sub[1].Action()

	cp, ok := a.panels.ActivePanel().(*PlanComparePanel)
	if !ok {
		t.Fatalf("active panel = %T, want *PlanComparePanel", a.panels.ActivePanel())
	}
	if cp.planA != from.planView.Plan() || cp.planB != other.planView.Plan() {
		t.Error("the comparison is not the active plan (A) against the chosen one (B)")
	}
	if cp.Title() != "Compare Showplan — A: Execution Plan — Query 3 · B: saved.json" {
		t.Errorf("Title() = %q", cp.Title())
	}
}

// With no other plan open the cascade is withheld and says why, and with no
// plan on screen at all both entry points are.
func TestCompareWithIsWithheldWithNothingToCompare(t *testing.T) {
	a := newTestApp()
	a.panels.SetActiveIndex(a.panels.AddPanel(NewQueryPanel(a, "Query 1")))
	if item := a.activeCompareWithItem(); item.Enabled() || item.Note != "no execution plan" {
		t.Errorf("with no plan: enabled=%v note=%q", item.Enabled(), item.Note)
	}
	if a.activePlan() != nil {
		t.Error("Compare Showplan... would be offered with no plan on screen")
	}
	addPlanPanel(t, a, "only.json", comparePlanJSON("orders_date", 10, 1))
	item := a.activeCompareWithItem()
	if item.Enabled() || item.Note != "no other open plan" || len(item.Sub) != 0 {
		t.Errorf("with one plan: enabled=%v note=%q sub=%d", item.Enabled(), item.Note, len(item.Sub))
	}
}

// utf16File is doc as a Windows editor saves it: UTF-16LE with a BOM.
func utf16File(doc string) []byte {
	out := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(doc)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

// Compare Showplan... reads the chosen plan file — UTF-16 with a BOM here —
// as plan B, against the plan on screen as A.
func TestCompareShowplanComparesAgainstTheChosenFile(t *testing.T) {
	a := newTestApp()
	installDialog(a, dialogs.NewFileDialog())
	from := addPlanPanel(t, a, "Execution Plan — Query 1", comparePlanJSON("orders_date", 10, 1))
	path := filepath.Join(t.TempDir(), "actual.json")
	if err := os.WriteFile(path, utf16File(comparePlanJSON("orders_customer", 4000, 8)), 0o644); err != nil {
		t.Fatal(err)
	}

	a.compareShowplan()
	a.fileDialog().OnChoose(path)

	cp, ok := a.panels.ActivePanel().(*PlanComparePanel)
	if !ok {
		t.Fatalf("active panel = %T, want *PlanComparePanel", a.panels.ActivePanel())
	}
	if cp.planA != from.planView.Plan() || cp.planB == nil || len(cp.planB.Statements) == 0 {
		t.Error("the comparison is not the plan on screen against the file's plan")
	}
	if !strings.HasSuffix(cp.Title(), "B: actual.json") {
		t.Errorf("Title() = %q", cp.Title())
	}
	// A side opened back out is named by its source, not by the whole
	// comparison title — which a Compare with of that panel would nest again.
	cp.openOperator(pcPickB, cp.planB.Statements[cp.stmtB].Root)
	if got := a.panels.ActivePanel().Title(); got != "Plan B: actual.json" {
		t.Errorf("the opened side's title = %q", got)
	}
}

// A file that isn't a plan opens no comparison and says so.
func TestCompareShowplanRefusesAFileThatIsNotAPlan(t *testing.T) {
	a := newTestApp()
	installDialog(a, dialogs.NewFileDialog())
	addPlanPanel(t, a, "p", comparePlanJSON("orders_date", 10, 1))
	path := filepath.Join(t.TempDir(), "notes.json")
	if err := os.WriteFile(path, []byte(`{"not": "a plan"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a.compareShowplan()
	a.fileDialog().OnChoose(path)
	if _, ok := a.panels.ActivePanel().(*PlanComparePanel); ok {
		t.Error("a comparison opened against a file that is not a plan")
	}
	if !strings.Contains(a.statusText, "Could not parse notes.json") {
		t.Errorf("status = %q", a.statusText)
	}
}

// Enter on a node row opens the plan of the column the cursor is on, at that
// node and in the statement being compared — the second of the script here,
// so a node ID opened in the wrong statement shows.
func TestCompareEnterOpensThePlanAtTheNode(t *testing.T) {
	for _, tc := range []struct {
		col   int
		title string
	}{
		{0, "Plan A — Compare"}, // Node
		{5, "Plan B — Compare"}, // Est rows B
	} {
		a := newTestApp()
		left := mustParsePlan(t, twoStatementPlanJSON("orders_date"))
		right := mustParsePlan(t, twoStatementPlanJSON("orders_customer"))
		p := NewPlanComparePanel(a, "Compare", left, right)
		a.panels.SetActiveIndex(a.panels.AddPanel(p))
		p.SetBounds(0, 0, 160, 40)
		p.stepStatement(pcPickA, 1)
		p.stepStatement(pcPickB, 1)
		p.regions.Select(true)
		row := -1
		for i, d := range p.diffs {
			if d.Node().NodeType == "Seq Scan" {
				row = i
			}
		}
		p.ops.SetSelectedCell(row, tc.col)

		if !p.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone)) {
			t.Fatalf("col %d: Enter was not handled", tc.col)
		}
		pp, ok := a.panels.ActivePanel().(*PlanPanel)
		if !ok {
			t.Fatalf("col %d: active panel = %T, want *PlanPanel", tc.col, a.panels.ActivePanel())
		}
		if pp.Title() != tc.title {
			t.Errorf("col %d: Title() = %q, want %q", tc.col, pp.Title(), tc.title)
		}
		want := left
		if tc.col == 5 {
			want = right
		}
		if pp.planView.Plan() != want {
			t.Errorf("col %d: opened the other side's plan", tc.col)
		}
		if stmt, id := pp.planView.SelectedOperator(); stmt != 1 || id != 1 {
			t.Errorf("col %d: selected statement %d node %d, want the scan (1, 1)", tc.col, stmt, id)
		}
	}
}

// A row only one plan has opens that plan whichever column the cursor is on:
// there is nothing on the other side to open.
func TestCompareEnterFallsBackToTheSideThatHasTheNode(t *testing.T) {
	a := newTestApp()
	left := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	right := mustParsePlan(t, strings.Replace(comparePlanJSON("orders_date", 10, 1),
		`"Node Type": "Index Scan"`, `"Node Type": "Seq Scan"`, 1))
	p := NewPlanComparePanel(a, "Compare", left, right)
	p.SetBounds(0, 0, 160, 40)
	row := -1
	for i, d := range p.diffs {
		if d.Left != nil && d.Right == nil {
			row = i
		}
	}
	if row < 0 {
		t.Fatal("the fixture has no A-only node")
	}
	p.ops.SetSelectedCell(row, 5) // a B column
	if side, n := p.operatorSide(); side != pcPickA || n != p.diffs[row].Left {
		t.Errorf("operatorSide() = %d, want A's node", side)
	}
}

// File > Open of a .json that is an EXPLAIN document shows it in a plan
// panel; Save writes it back where it came from; any other .json opens as
// text.
func TestOpenAndSavePlanFile(t *testing.T) {
	a := newTestApp()
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.json")
	doc := comparePlanJSON("orders_date", 10, 1)
	if err := os.WriteFile(path, utf16File(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if qp := a.openPath(path); qp != nil {
		t.Fatal("a plan file opened as a query")
	}
	pp, ok := a.panels.ActivePanel().(*PlanPanel)
	if !ok || pp.Title() != "plan.json" || pp.filePath != path {
		t.Fatalf("active panel = %T %q", a.panels.ActivePanel(), a.panels.ActivePanel().Title())
	}
	if !a.canSaveActivePanel() || a.activePlan() != pp.planView.Plan() {
		t.Error("the plan panel cannot be saved")
	}
	a.saveQuery(false) // straight back to the file, no prompt
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Written back as UTF-8, a newline at the end, and still a plan.
	if string(got) != doc+"\n" {
		t.Errorf("saved %q", got)
	}
	mustParsePlan(t, string(got))

	other := filepath.Join(dir, "config.json")
	if err := os.WriteFile(other, []byte(`{"a": 1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if qp := a.openPath(other); qp == nil {
		t.Error("a .json that is not a plan did not open as text")
	}
}

// Save Execution Plan As... from a query window writes the Execution Plan
// tab's document, not the script.
func TestSaveExecutionPlanAsFromQueryPanel(t *testing.T) {
	a := newTestApp()
	installDialog(a, dialogs.NewFileDialog())
	qp := NewQueryPanel(a, "Query 1")
	qp.editor.SetText("SELECT 1")
	qp.planView = qp.newPlanView()
	doc := twoStatementPlanJSON("orders_date")
	qp.planView.SetPlan(mustParsePlan(t, doc))
	a.panels.SetActiveIndex(a.panels.AddPanel(qp))

	path := filepath.Join(t.TempDir(), "q.json")
	a.saveExecutionPlanAs()
	a.fileDialog().OnChoose(path)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := mustParsePlan(t, string(got)); len(p.Statements) != 2 {
		t.Errorf("saved %d statements, want 2", len(p.Statements))
	}
	if qp.filePath != "" {
		t.Error("saving the plan made the query panel's file the plan")
	}
}

// Compare Showplan... from a plan opened from a file browses that file's
// directory, no file name filled in: the dialog reads a start path without
// its separator as a directory and a name to select in it, so a name typed
// into the File field was appended to the directory's own.
func TestCompareShowplanStartsInThePlanFilesDirectory(t *testing.T) {
	a := newTestApp()
	fd := installDialog(a, dialogs.NewFileDialog())
	dir := t.TempDir()
	for _, name := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(comparePlanJSON("orders_date", 10, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.openPath(filepath.Join(dir, "a.json"))
	a.compareShowplan()
	if f := fd.FocusedField(); f != nil && f.Value() != "" {
		t.Errorf("the File field starts as %q, want it empty", f.Value())
	}
	fd.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	for _, r := range "b.json" {
		fd.HandleKey(tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone))
	}
	fd.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	cp, ok := a.panels.ActivePanel().(*PlanComparePanel)
	if !ok {
		t.Fatalf("active panel = %T, want *PlanComparePanel (status %q)", a.panels.ActivePanel(), a.statusText)
	}
	if !strings.HasSuffix(cp.Title(), "B: b.json") {
		t.Errorf("Title() = %q", cp.Title())
	}
}

// A right-click in a plan's graph or tree offers Save and both Compares, the
// Compare with ▸ listing the other open plans.
func TestPlanContextMenu(t *testing.T) {
	a := newTestApp()
	addPlanPanel(t, a, "other.json", comparePlanJSON("orders_customer", 4000, 8))
	pp := addPlanPanel(t, a, "this.json", comparePlanJSON("orders_date", 10, 1))
	pp.planView.OnContextMenu(5, 5, nil)
	if !a.contextMenu.OverlayActive() {
		t.Fatal("no menu")
	}
	var labels []string
	for _, it := range a.contextMenu.Items() {
		labels = append(labels, it.Label)
	}
	if strings.Join(labels, "|") != "Save Execution Plan As...||Compare Showplan...|Compare with" {
		t.Errorf("menu = %q", labels)
	}
	if sub := a.contextMenu.Items()[3].Sub; len(sub) != 1 || sub[0].Label != "other.json" {
		t.Errorf("Compare with lists %v", sub)
	}
}
