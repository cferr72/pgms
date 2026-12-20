package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/tui/planview"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// testPlanJSON is a small estimated plan, gossms's testPlanXML in EXPLAIN's
// terms: a Limit over a Seq Scan, one statement, no runtime figures.
const testPlanJSON = `[{"Plan": {"Node Type": "Limit", "Startup Cost": 0.00, "Total Cost": 0.0065,
  "Plan Rows": 5, "Plan Width": 60,
  "Plans": [{"Node Type": "Seq Scan", "Parent Relationship": "Outer", "Relation Name": "doctors",
    "Alias": "doctors", "Startup Cost": 0.00, "Total Cost": 0.0064, "Plan Rows": 409, "Plan Width": 60}]}}]`

// testPlanResult is a successful estimated-plan Result of testPlanJSON.
func testPlanResult() *query.Result {
	return &query.Result{PlanJSON: []byte(testPlanJSON)}
}

// loadTestPlan parses testPlanJSON.
func loadTestPlan(t *testing.T) *explain.Plan {
	t.Helper()
	return mustParsePlan(t, testPlanJSON)
}

// newStatusTestApp is newFrameApp with its screen, as gossms's helper of the
// name returns them.
func newStatusTestApp(t testing.TB, w, h int) (*App, *tuikittest.Screen) {
	t.Helper()
	a := newFrameApp(w, h)
	return a, screenOf(a)
}

// clickPlanViewTab selects the native strip and enters its content stop.
func clickPlanViewTab(t *testing.T, view *planview.PlanView, label string, mouse func(*tcell.EventMouse) bool) {
	t.Helper()
	r := view.Bounds()
	s := core.NewBuffer(r.Right()+1, r.Bottom()+1)
	view.Draw(s)
	line := s.Row(r.Y)
	at := strings.Index(line, label)
	if at < 0 {
		t.Fatalf("%q is not on the actual plan strip: %q", label, line)
	}
	x := core.DisplayWidth(line[:at])
	mouse(tcell.NewEventMouse(x, r.Y, tcell.Button1, 0))
	mouse(tcell.NewEventMouse(x, r.Y, tcell.ButtonNone, 0))
	view.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
}

func TestDetachedPlanPanelBodyBounds(t *testing.T) {
	a := newTestApp()
	p := NewPlanPanel(a, "Plan", loadTestPlan(t))
	checkTitledBodyBounds(t, p, p.planView.Bounds)
}

// planPopupScreen counts the fills of the Summary's 60×12 value viewer.
type planPopupScreen struct {
	frameScreen
	popupFills int
}

func (s *planPopupScreen) FillArea(x, y, w, h int, ch rune, style tcell.Style) {
	if w == 60 && h == 12 && style == theme.StyleDialog() {
		s.popupFills++
	}
	s.Screen.FillArea(x, y, w, h, ch, style)
}

// A detached plan's Summary popups draw once a frame, over the Explorer
// splitter, and close when the panel's bounds change or the workspace loses
// focus (gossms 7c815d9).
func TestDetachedPlanHostsComposeSummaryViewerOnce(t *testing.T) {
	a, s := newStatusTestApp(t, 100, 30)
	counted := &planPopupScreen{frameScreen: frameScreen{s}}
	a.setScreen(counted)
	a.explorerSplit.SetRatio(0.25)
	pp := NewPlanPanel(a, "Saved plan", loadTestPlan(t))
	var p layout.Panel = pp
	view := pp.planView
	a.jumpToPanel(a.panels.AddPanel(p))
	a.focusPanels()
	a.layoutAll()
	mouse := func(ev *tcell.EventMouse) bool {
		a.handleMouse(ev)
		a.modals.Sync()
		return true
	}
	click := func(x, y int, button tcell.ButtonMask) {
		mouse(tcell.NewEventMouse(x, y, button, 0))
		mouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
	}
	clickPlanViewTab(t, view, "Summary", mouse)
	a.draw()
	x := view.Bounds().X + 2
	y := s.RowOf("Statement 1 · 2 nodes") + 3
	if y < 3 {
		t.Fatalf("fixture did not open the Summary page:\n%s", s.Snapshot())
	}
	openMenu := func() {
		t.Helper()
		click(x, y, tcell.Button2)
		if !a.panels.OverlayActive() || a.contextMenu.OverlayActive() {
			t.Fatal("right press did not open the native Summary menu")
		}
	}
	openMenu()
	click(2, 7, tcell.Button1)
	if a.panels.OverlayActive() || a.panels.ActivePanel() != p || !view.Focused() {
		t.Fatal("outside press did not dismiss the menu without switching focus")
	}

	openMenu()
	a.draw()
	mx, my, ok := s.Find("Show Value")
	if !ok {
		t.Fatal("fixture has no Show Value command")
	}
	click(mx, my, tcell.Button1)
	if !a.panels.OverlayActive() {
		t.Fatal("fixture did not open the native value viewer")
	}
	counted.popupFills = 0
	a.panels.DrawContent(counted)
	if counted.popupFills != 0 {
		t.Fatalf("manager content painted the popup %d times", counted.popupFills)
	}
	a.draw()
	if counted.popupFills != 1 {
		t.Fatalf("App drew %d popup fills, want one", counted.popupFills)
	}
	counted.popupFills = 0
	p.Draw(counted)
	if counted.popupFills != 1 {
		t.Fatalf("standalone draw painted the popup %d times", counted.popupFills)
	}

	mouse(tcell.NewEventMouse(50, 12, tcell.Button1, 0))
	s.SetSize(98, 29)
	a.layoutAll()
	if a.panels.OverlayActive() {
		t.Fatal("changed bounds did not cancel the viewer")
	}
	mouse(tcell.NewEventMouse(50, 12, tcell.ButtonNone, 0))
	s.SetSize(100, 30)
	a.layoutAll()
	openMenu()
	a.focusExplorer()
	if a.panels.OverlayActive() {
		t.Fatal("leaving the workspace did not cancel the Summary menu")
	}
}

// A right press held while another panel takes the input, then released
// there, leaves the first plan's next right press fresh (gossms c2a9eca).
func TestPlanRightReleaseWhileAnotherPanelOwnsInput(t *testing.T) {
	a, _ := newStatusTestApp(t, 150, 40)
	first := NewPlanPanel(a, "First", loadTestPlan(t))
	second := NewPlanPanel(a, "Second", loadTestPlan(t))
	firstIndex := a.panels.AddPanel(first)
	a.panels.AddPanel(second)
	a.jumpToPanel(firstIndex)
	a.focusPanels()
	a.layoutAll()
	press := func(k tcell.Key, mods tcell.ModMask) {
		a.handleKey(tcell.NewEventKey(k, "", mods))
		a.modals.Sync()
	}
	r := first.planView.Bounds()
	mouse := func(button tcell.ButtonMask) {
		a.handleMouse(tcell.NewEventMouse(r.X+2, r.Y+5, button, 0))
		a.modals.Sync()
	}
	mouse(tcell.Button2)
	if !a.contextMenu.OverlayActive() {
		t.Fatal("fixture did not open the first plan's host menu")
	}
	press(tcell.KeyEscape, 0)
	press(tcell.KeyRight, tcell.ModCtrl|tcell.ModShift)
	if a.panels.ActivePanel() != second || first.planView.Focused() {
		t.Fatal("panel shortcut did not hide the first PlanView")
	}
	mouse(tcell.ButtonNone)
	press(tcell.KeyLeft, tcell.ModCtrl|tcell.ModShift)
	if a.panels.ActivePanel() != first || !first.planView.Focused() {
		t.Fatal("panel shortcut did not reactivate the first PlanView")
	}
	mouse(tcell.Button2)
	if !a.contextMenu.OverlayActive() {
		t.Fatal("first fresh right press was ignored after release in another panel")
	}
}

// The JSON tab's right-click menu acts on the editor under the pointer, the
// view's actual child, in a plan panel and in a query window alike.
func TestPlanJSONContextMenuTargetsActualEditor(t *testing.T) {
	for _, host := range []string{"plan", "query"} {
		t.Run(host, func(t *testing.T) {
			a, _ := newStatusTestApp(t, 140, 35)
			var view *planview.PlanView
			switch host {
			case "plan":
				view = addPlanPanel(t, a, "Plan", testPlanJSON).planView
			case "query":
				p := NewQueryPanel(a, "Query")
				t.Cleanup(p.Close)
				a.jumpToPanel(a.panels.AddPanel(p))
				p.setEstimatedPlan(testPlanResult(), false)
				p.setResultsFocused(true)
				view = p.planView
			}
			a.focusPanels()
			a.layoutAll()
			clickPlanViewTab(t, view, "JSON", func(ev *tcell.EventMouse) bool {
				a.handleMouse(ev)
				return true
			})
			target := a.activeClipboardTarget()
			if target == nil || target == view || target.HasSelection() {
				t.Fatal("fixture did not enter the actual unselected JSON editor")
			}
			if query, ok := a.panels.ActivePanel().(*QueryPanel); ok {
				query.setResultsFocused(false)
			}
			r := view.Bounds()
			a.handleMouse(tcell.NewEventMouse(r.X+8, r.Y+3, tcell.Button2, 0))
			a.modals.Sync()
			a.handleMouse(tcell.NewEventMouse(r.X+8, r.Y+3, tcell.ButtonNone, 0))
			if !a.contextMenu.OverlayActive() {
				t.Fatal("the JSON menu did not open")
			}
			activated := false
			for _, item := range a.contextMenu.Items() {
				if item.Label == "Select All" {
					item.Action()
					activated = true
				}
			}
			if !activated || !strings.Contains(target.SelectedText(), `"Node Type": "Limit"`) {
				t.Fatal("Select All from the JSON menu did not select the actual source")
			}
		})
	}
}

// Open Source Plan in New Panel hands the parsed plan over and selects the
// statement and node the source had selected, without changing the source.
func TestOpenSourcePlanTransfersOnlyStatementAndOperator(t *testing.T) {
	a := newTestApp()
	qp := NewQueryPanel(a, "Source")
	t.Cleanup(qp.Close)
	qp.setEstimatedPlan(testPlanResult(), false)
	source := qp.planView
	p := mustParsePlan(t, planDoc)
	source.SetPlan(p)
	source.SetBounds(0, 0, 160, 40)
	if !source.SelectNode(1, 0) {
		t.Fatal("fixture did not select a non-default statement")
	}
	clickPlanViewTab(t, source, "Tree", source.HandleMouse)
	source.OnExpand()
	opened, ok := a.panels.ActivePanel().(*PlanPanel)
	if !ok || opened.planView.Plan() != p {
		t.Fatal("source opening did not reuse the parsed plan")
	}
	if stmt, id := opened.planView.SelectedOperator(); stmt != 1 || id != 0 {
		t.Fatalf("destination selection = (%d,%d), want (1,0)", stmt, id)
	}
	if stmt, id := source.SelectedOperator(); stmt != 1 || id != 0 {
		t.Fatal("opening a new panel mutated source selection")
	}
	opened.SetBounds(0, 0, 160, 40)
	s := core.NewBuffer(160, 40)
	opened.Draw(s)
	if !strings.Contains(strings.Join(s.Rows(), "\n"), "Node Properties") {
		t.Fatal("the opened plan lacks its real shared Properties child")
	}
}

// TestPlanPanelDelegatesToWrappedPlanView: the clipboard goes to the wrapped
// view's actual focused child.
func TestPlanPanelDelegatesToWrappedPlanView(t *testing.T) {
	a := newTestApp()
	pp := NewPlanPanel(a, "Execution Plan — Query 1", loadTestPlan(t))
	pp.SetBounds(0, 0, 80, 24)
	pp.SetActive(true)
	pp.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", 0))
	if got := pp.FocusedClipboardTarget(); got == nil || got != pp.planView.FocusedClipboardTarget() || !got.CanCopy() {
		t.Errorf("FocusedClipboardTarget() = %T, want the copyable node child", got)
	}
}
