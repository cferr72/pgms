package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// compareStatementJSON is one EXPLAIN (FORMAT JSON) entry: a Nested Loop over
// an Index Scan of orders using index. Written out rather than built as a
// struct: the panel takes parsed plans, and a fixture that skipped the parser
// would not notice a change in what the parser fills.
func compareStatementJSON(index string, estRows, cost float64) string {
	return `{"Query Text": "SELECT * FROM orders WHERE customer_id = 1",
  "Plan": {"Node Type": "Nested Loop", "Join Type": "Inner", "Parallel Aware": false,
    "Startup Cost": 0, "Total Cost": ` + ftoa(cost) + `, "Plan Rows": ` + ftoa(estRows) + `, "Plan Width": 8,
    "Plans": [
      {"Node Type": "Index Scan", "Parent Relationship": "Outer", "Parallel Aware": false,
       "Index Name": "` + index + `", "Relation Name": "orders", "Schema": "public", "Alias": "orders",
       "Startup Cost": 0, "Total Cost": ` + ftoa(cost/2) + `, "Plan Rows": ` + ftoa(estRows) + `, "Plan Width": 8}]}}`
}

// sortStatementJSON is a second statement: a Sort over a Seq Scan of lines.
const sortStatementJSON = `{"Query Text": "SELECT line FROM lines ORDER BY line",
  "Plan": {"Node Type": "Sort", "Parallel Aware": false,
    "Startup Cost": 2, "Total Cost": 3, "Plan Rows": 9, "Plan Width": 4,
    "Plans": [
      {"Node Type": "Seq Scan", "Parent Relationship": "Outer", "Parallel Aware": false,
       "Relation Name": "lines", "Schema": "public", "Alias": "lines",
       "Startup Cost": 0, "Total Cost": 1, "Plan Rows": 9, "Plan Width": 4}]}}`

// comparePlanJSON is a one-statement plan document.
func comparePlanJSON(index string, estRows, cost float64) string {
	return "[" + compareStatementJSON(index, estRows, cost) + "]"
}

// twoStatementPlanJSON is the seek query, then the sort: the merged document
// a query window's plan of a two-statement script is. Each statement numbers
// its nodes from 0, so the second can only be told from the first by
// statement.
func twoStatementPlanJSON(index string) string {
	return "[" + compareStatementJSON(index, 10, 1) + ",\n" + sortStatementJSON + "]"
}

func ftoa(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func mustParsePlan(t *testing.T, doc string) *explain.Plan {
	t.Helper()
	p, err := explain.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return p
}

// TestComparePanelRendersBothPlansSideBySide. The pane's whole job is that a
// difference can be read off one row, so the row is checked whole.
func TestComparePanelRendersBothPlansSideBySide(t *testing.T) {
	a := newTestApp()
	left := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	right := mustParsePlan(t, comparePlanJSON("orders_customer", 4000, 8))
	p := NewPlanComparePanel(a, "Compare plans 1 and 2", left, right)
	p.SetBounds(0, 0, 160, 40)

	scan := gridRowStartingWith(t, p.ops, "  Index Scan")
	if got := scan[1]; got != "Changed" {
		t.Errorf("the scan reads as %q, want Changed", got)
	}
	if !strings.Contains(scan[len(scan)-1], "orders_date → orders_customer") {
		t.Errorf("the differences cell is %q, want the index change named", scan[len(scan)-1])
	}
	// Both sides' numbers are shown, and they are not the same number.
	if scan[4] == scan[5] || scan[4] != "10" || scan[5] != "4000" {
		t.Errorf("Est rows columns read %q / %q", scan[4], scan[5])
	}
	if scan[6] != "-" {
		t.Errorf("an estimated plan's actual rows read %q, want -", scan[6])
	}
	// The property grid carries the statement-level pair too.
	cost := gridRowStartingWith(t, p.props, "Estimated total cost")
	if cost[1] == cost[2] || cost[3] != "◆" {
		t.Errorf("the cost property row = %v, want two different values marked as changed", cost)
	}
	if !strings.Contains(p.props.Status(), "changed") {
		t.Errorf("the summary = %q, want it to count the changes", p.props.Status())
	}
}

// TestComparePanelSaysWhenNothingDiffers, which is a result and not an empty
// pane: a user who re-planned to the same plan needs to see that it is.
func TestComparePanelSaysWhenNothingDiffers(t *testing.T) {
	a := newTestApp()
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	p := NewPlanComparePanel(a, "Compare", plan, mustParsePlan(t, comparePlanJSON("orders_date", 10, 1)))
	p.SetBounds(0, 0, 160, 40)
	if !strings.Contains(p.props.Status(), "no differences") {
		t.Errorf("summary = %q, want it to say there are none", p.props.Status())
	}
	for i := 0; p.ops.Row(i) != nil; i++ {
		if got := p.ops.Row(i)[1]; got != "Same" {
			t.Errorf("row %d reads as %q against an identical plan", i, got)
		}
	}
}

// TestComparePanelTabLeavesOnTheSecondPress — App only moves focus out of a
// panel that declines the key, and enters it again through FocusEntry.
func TestComparePanelTabLeavesOnTheSecondPress(t *testing.T) {
	a := newTestApp()
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	p := NewPlanComparePanel(a, "Compare", plan, plan)
	p.SetBounds(0, 0, 160, 40)
	p.SetActive(true)

	tab := func() bool { return p.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone)) }
	if !tab() {
		t.Fatal("the first Tab was declined, want it to move to the node grid")
	}
	if !p.regions.Selected() {
		t.Fatal("focus did not move to the node grid")
	}
	if tab() {
		t.Error("the second Tab was consumed — the panel is a keyboard trap")
	}
	// Re-entry is App's FocusEntry, by direction (gossms 2b5ebf9).
	p.FocusEntry(false)
	if p.regions.Selected() {
		t.Error("Tab entry did not land on the property grid")
	}
}

// gridRowStartingWith finds a grid row by its first cell, never by index: both
// grids here are built from a comparison whose row order is the thing under
// test, and an index-addressed assertion agrees with a mis-paired tree.
func gridRowStartingWith(t *testing.T, g interface{ Row(int) []string }, prefix string) []string {
	t.Helper()
	for i := 0; ; i++ {
		row := g.Row(i)
		if row == nil {
			t.Fatalf("no row starting with %q", prefix)
		}
		if strings.HasPrefix(row[0], prefix) {
			return row
		}
	}
}

// TestAGestureStaysWithThePaneThatClaimedIt: a gesture belongs to whatever
// claimed its first press, until the release. Each region claims its press,
// keeps the claim while the button is held even as the pointer crosses
// another region, and gives it up on the release — and the splitter resizes
// only for a gesture it claimed. All three zones are exercised, because a
// router that answers the same for every one of them passes any single case.
func TestAGestureStaysWithThePaneThatClaimedIt(t *testing.T) {
	a := newTestApp()
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	p := NewPlanComparePanel(a, "Compare", plan, mustParsePlan(t, comparePlanJSON("orders_customer", 4000, 8)))
	p.SetBounds(0, 0, 80, 24)

	bar := p.split.SplitPos()
	props, ops := p.split.FirstRect(), p.split.SecondRect()
	press := func(x, y int, b tcell.ButtonMask) {
		p.HandleMouse(tcell.NewEventMouse(x, y, b, tcell.ModNone))
	}

	cases := []struct {
		name  string
		y     int
		split bool
	}{
		{"the properties grid", props.Y + 2, false},
		{"the nodes grid", ops.Y + 2, false},
		{"the splitter", bar, true},
	}
	for _, tc := range cases {
		t.Run(tc.name+" keeps the gesture it claimed", func(t *testing.T) {
			press(5, tc.y, tcell.Button1)
			if !p.regions.InteractionBusy() {
				t.Fatalf("the press in %s was not captured", tc.name)
			}
			// The pointer crosses into another region with the button down.
			ratio := p.split.Ratio()
			press(5, bar+2, tcell.Button1)
			if !p.regions.InteractionBusy() {
				t.Errorf("the gesture of %s ended before its release", tc.name)
			}
			if moved := p.split.Ratio() != ratio; moved != tc.split {
				t.Errorf("splitter moved = %v during a gesture owned by %s, want %v", moved, tc.name, tc.split)
			}
			press(5, bar+2, tcell.ButtonNone)
			if p.regions.InteractionBusy() {
				t.Error("the release left the gesture held")
			}
			p.split.SetRatio(0.4)
			p.regions.Relayout()
		})
	}
}

func TestComparePanelRetiresSplitDragOnResizeAndBlur(t *testing.T) {
	for _, blur := range []bool{false, true} {
		t.Run(map[bool]string{false: "resize", true: "blur"}[blur], func(t *testing.T) {
			plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
			p := NewPlanComparePanel(newTestApp(), "Compare", plan, plan)
			p.SetBounds(0, 0, 80, 24)
			p.SetActive(true)
			mouse := func(y int, buttons tcell.ButtonMask) {
				p.HandleMouse(tcell.NewEventMouse(5, y, buttons, 0))
			}
			mouse(p.split.SplitPos(), tcell.Button1)
			if !p.split.Dragging() || !p.regions.InteractionBusy() {
				t.Fatal("setup did not capture the native splitter")
			}
			if blur {
				p.SetActive(false)
				p.SetActive(true)
			} else {
				p.SetBounds(0, 0, 100, 26)
			}
			ratio := p.split.Ratio()
			mouse(p.split.SplitPos()+2, tcell.Button1)
			mouse(p.split.SplitPos()+2, tcell.WheelDown)
			if p.split.Dragging() || p.split.Ratio() != ratio {
				t.Fatal("resize or blur revived the held splitter drag")
			}
			mouse(-1, tcell.ButtonNone)
			if p.regions.InteractionBusy() {
				t.Fatal("outside release left the report capture busy")
			}
			mouse(p.split.SplitPos(), tcell.Button1)
			mouse(p.split.SplitPos()+2, tcell.Button1)
			if !p.split.Dragging() || p.split.Ratio() == ratio {
				t.Fatal("first fresh splitter drag after release did not work")
			}
			mouse(-1, tcell.ButtonNone)
		})
	}
}

func TestComparePanelPopupReleaseLeavesBothBoundGridsUsable(t *testing.T) {
	a := newTestApp()
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	p := NewPlanComparePanel(a, "Compare", plan, plan)
	p.SetBounds(0, 0, 120, 40)
	p.SetActive(true)
	p.props.ShowValue()
	if !p.OverlayActive() {
		t.Fatal("setup did not open the actual property-grid popup")
	}
	r := p.ops.Bounds()
	p.HandleMouse(tcell.NewEventMouse(r.X+5, r.Y+3, tcell.ButtonNone, 0))
	if !p.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", 0)) || p.OverlayActive() {
		t.Fatal("the bound popup did not receive Escape after an off-grid release")
	}
	p.HandleMouse(tcell.NewEventMouse(r.X+5, r.Y+3, tcell.Button1, 0))
	p.HandleMouse(tcell.NewEventMouse(200, 80, tcell.ButtonNone, 0))
	if !p.regions.Selected() || p.FocusedClipboardTarget() != p.ops {
		t.Fatal("the first fresh node click did not rebind focus and clipboard")
	}
	p.ops.ShowValue()
	if !p.OverlayActive() || p.regions.OverlayChild() != p.ops {
		t.Fatal("the other registered grid could not open its own popup")
	}
}

// TestComparePanelPairsTheStatementsTheUserPicks. Each side starts on its first
// statement, and either side moves on its own: two scripts that differ by a
// statement must still be comparable query to query, which a fixed N-with-N
// pairing cannot do.
func TestComparePanelPairsTheStatementsTheUserPicks(t *testing.T) {
	a := newTestApp()
	left := mustParsePlan(t, twoStatementPlanJSON("orders_date"))
	right := mustParsePlan(t, twoStatementPlanJSON("orders_customer"))
	if len(left.Statements) != 2 {
		t.Fatalf("the fixture parsed to %d statements, want the scan and the sort", len(left.Statements))
	}
	p := NewPlanComparePanel(a, "Compare", left, right)
	p.SetBounds(0, 0, 160, 40)

	if p.stmtA != 0 || p.stmtB != 0 {
		t.Fatalf("starts on statements %d and %d, want 0 and 0", p.stmtA, p.stmtB)
	}
	scan := gridRowStartingWith(t, p.ops, "  Index Scan")
	if !strings.Contains(scan[len(scan)-1], "orders_date → orders_customer") {
		t.Errorf("the default pair shows %q, want the scans compared", scan[len(scan)-1])
	}

	// '}' moves B alone, to the sort: the roots pair (CompareStatements always
	// pairs roots), but nothing below them does.
	key := func(r rune) bool { return p.HandleKey(tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone)) }
	if !key('}') {
		t.Fatal("'}' was declined, want it to step plan B's statement")
	}
	if p.stmtA != 0 || p.stmtB != 1 {
		t.Fatalf("after '}' the pair is %d/%d, want 0/1", p.stmtA, p.stmtB)
	}
	if row := gridRowStartingWith(t, p.ops, "  Index Scan"); row[1] != "Only in A" {
		t.Errorf("A's scan reads %q against B's sort, want Only in A", row[1])
	}
	if row := gridRowStartingWith(t, p.ops, "  Seq Scan"); row[1] != "Only in B" {
		t.Errorf("B's scan reads %q, want Only in B", row[1])
	}

	// ']' moves A to its sort too: the same statement both sides, so Same.
	if !key(']') {
		t.Fatal("']' was declined, want it to step plan A's statement")
	}
	for i := 0; p.ops.Row(i) != nil; i++ {
		if got := p.ops.Row(i)[1]; got != "Same" {
			t.Errorf("row %d (%s) reads %q comparing the sort with itself", i, p.ops.Row(i)[0], got)
		}
	}

	// Stepping wraps.
	if key(']'); p.stmtA != 0 {
		t.Errorf("']' from the last statement went to %d, want 0", p.stmtA)
	}
	if !strings.Contains(p.pickers.Cells[pcPickA].Label, "statement 1/2") {
		t.Errorf("picker A reads %q, want it to name the statement compared", p.pickers.Cells[pcPickA].Label)
	}
}

// TestComparePanelPickerMenuChoosesAStatement — the mouse route: a click on a
// picker pops that side's statements, and choosing one re-compares.
func TestComparePanelPickerMenuChoosesAStatement(t *testing.T) {
	a := newTestApp()
	p := NewPlanComparePanel(a, "Compare", mustParsePlan(t, twoStatementPlanJSON("orders_date")),
		mustParsePlan(t, twoStatementPlanJSON("orders_customer")))
	p.SetBounds(0, 0, 160, 40)

	if p.toolRect.H != 1 {
		t.Fatal("no picker row for two multi-statement plans")
	}
	r := p.pickers.Cells[pcPickB].Rect
	if r.IsZero() {
		t.Fatal("picker B did not fit a 160-column pane")
	}
	p.HandleMouse(tcell.NewEventMouse(r.X+1, r.Y, tcell.Button1, tcell.ModNone))
	p.HandleMouse(tcell.NewEventMouse(r.X+1, r.Y, tcell.ButtonNone, tcell.ModNone))
	if !a.contextMenu.OverlayActive() {
		t.Fatal("a click on picker B opened no menu")
	}
	items := a.contextMenu.Items()
	if len(items) != 2 {
		t.Fatalf("the menu lists %d statements, want 2", len(items))
	}
	if !strings.HasPrefix(items[0].Label, "• ") {
		t.Errorf("the statement in force is not marked: %q", items[0].Label)
	}
	items[1].Action()
	if p.stmtB != 1 {
		t.Errorf("choosing statement 2 left B on %d", p.stmtB)
	}
	if row := gridRowStartingWith(t, p.ops, "  Seq Scan"); row[1] != "Only in B" {
		t.Errorf("after choosing B's sort its scan reads %q, want Only in B", row[1])
	}
}

// TestComparePanelHasNoPickerRowForSingleStatementPlans: a toolbar of two
// selectors with nothing to select would take a row from the grids for
// nothing.
func TestComparePanelHasNoPickerRowForSingleStatementPlans(t *testing.T) {
	a := newTestApp()
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	p := NewPlanComparePanel(a, "Compare", plan, mustParsePlan(t, comparePlanJSON("orders_customer", 4000, 8)))
	p.SetBounds(0, 0, 160, 40)
	if p.toolRect.H != 0 {
		t.Error("a picker row for two one-statement plans")
	}
	if got := p.split.FirstRect().Y; got != 1 {
		t.Errorf("the grids start at row %d, want 1 — straight under the title", got)
	}
	if p.HandleKey(tcell.NewEventKey(tcell.KeyRune, "]", tcell.ModNone)) {
		t.Error("']' was consumed with no other statement to step to")
	}
}

// TestComparePanelKeepsBothPickersOnANarrowRow. A toolbar cell that does not fit
// is not drawn or clickable at all, so a long statement on A would take B's
// picker off a narrow row. Both stay, at every width a pane gets.
func TestComparePanelKeepsBothPickersOnANarrowRow(t *testing.T) {
	a := newTestApp()
	p := NewPlanComparePanel(a, "Compare", mustParsePlan(t, twoStatementPlanJSON("orders_date")),
		mustParsePlan(t, twoStatementPlanJSON("orders_customer")))
	p.stepStatement(pcPickA, 1)
	p.stepStatement(pcPickB, 1) // both on the longer ORDER BY statement
	for _, w := range []int{160, 70, 50, 40} {
		p.SetBounds(0, 0, w, 30)
		for i, name := range []string{"A", "B"} {
			r := p.pickers.Cells[i].Rect
			if r.IsZero() {
				t.Errorf("width %d: picker %s was dropped from the row", w, name)
			} else if r.Right() > w {
				t.Errorf("width %d: picker %s runs to column %d", w, name, r.Right())
			}
		}
	}
}

// countingComparePanel counts the mouse events App routes to the panel.
type countingComparePanel struct {
	*PlanComparePanel
	mouse int
}

func (p *countingComparePanel) HandleMouse(ev *tcell.EventMouse) bool {
	p.mouse++
	return p.PlanComparePanel.HandleMouse(ev)
}

// A right-click outside one grid's menu closes it and opens the other grid's
// in the same App event, and a resend of that press over the first grid never
// reaches the panel (gossms 24b9517).
func TestPlanCompareAppRouteRightClickFallThroughAndResendGate(t *testing.T) {
	a, screen := newStatusTestApp(t, 150, 60)
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	p := &countingComparePanel{PlanComparePanel: NewPlanComparePanel(a, "Compare", plan, plan)}
	a.panels.SetActiveIndex(a.panels.AddPanel(p))
	a.focusPanels()
	a.layoutAll()
	first, second := p.props, p.ops
	builds := map[*controls.DataGrid]int{}
	for i, grid := range []*controls.DataGrid{first, second} {
		grid.OnSelectRow, grid.OnShowValue = nil, nil
		grid.SetMaxCellWidth(40)
		rows := make([][]string, 100)
		for r := range rows {
			rows[r] = []string{fmt.Sprintf("grid%d-%03d", i, r)}
		}
		grid.SetData([]string{"Value"}, rows)
		grid.OnMenuItems = func() []controls.MenuItem {
			builds[grid]++
			return []controls.MenuItem{{Label: fmt.Sprintf("Grid %d Action", i), Action: func() {}}}
		}
	}
	// painted returns a fully painted data cell of grid that no open menu
	// covers.
	painted := func(grid *controls.DataGrid, prefix string) (int, int) {
		t.Helper()
		a.draw()
		b := grid.Bounds()
		for y := b.Y + 2; y < b.Bottom(); y++ {
			row := screen.Row(y)
			if loc := regexp.MustCompile(prefix + `\d{3}`).FindStringIndex(row); loc != nil && !strings.Contains(row, " Action") {
				if x := core.DisplayWidth(row[:loc[0]]); b.Contains(x, y) {
					return x + 1, y
				}
			}
		}
		t.Fatalf("no painted %s cell outside the open menu", prefix)
		return -1, -1
	}
	mouse := func(x, y int, button tcell.ButtonMask) {
		a.handleEvent(tcell.NewEventMouse(x, y, button, 0))
	}
	x, y := painted(first, "grid0-")
	mouse(x, y, tcell.Button2)
	mouse(x, y, tcell.ButtonNone)
	if !first.OverlayActive() || builds[first] != 1 {
		t.Fatal("setup: the right-click did not open the first grid's menu")
	}
	x, y = painted(second, "grid1-")
	mouse(x, y, tcell.Button2)
	if first.OverlayActive() || !second.OverlayActive() || builds[first] != 1 || builds[second] != 1 {
		t.Fatalf("the right-click did not move the menu: first open=%t second open=%t builds=%v",
			first.OverlayActive(), second.OverlayActive(), builds)
	}
	x, y = painted(first, "grid0-")
	calls := p.mouse
	mouse(x, y, tcell.Button2)
	if p.mouse != calls {
		t.Fatal("the held right-click resend reached the panel")
	}
	if first.OverlayActive() || !second.OverlayActive() || builds[first] != 1 || builds[second] != 1 {
		t.Fatalf("the resend changed menu ownership: first open=%t second open=%t builds=%v",
			first.OverlayActive(), second.OverlayActive(), builds)
	}
	mouse(x, y, tcell.ButtonNone)
	a.handleEvent(tcell.NewEventKey(tcell.KeyEscape, "", 0))
	if second.OverlayActive() {
		t.Fatal("Escape did not dismiss the second grid's menu")
	}
	x, y = painted(second, "grid1-")
	mouse(x, y, tcell.Button2)
	mouse(x, y, tcell.ButtonNone)
	if !second.OverlayActive() || builds[second] != 2 {
		t.Fatal("a fresh right-click did not reopen the second grid's menu")
	}
}
