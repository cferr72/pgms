package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/tuikittest"
)

// showTestFilterDialog opens the dialog on a Tables folder (the widest set
// of properties: Name, Schema) on a terminal of the given size.
func showTestFilterDialog(t *testing.T, w, h int) (*App, *FilterDialog, *explorerNode) {
	t.Helper()
	a := newTestApp()
	sc := addTestConn(a, "server-one")
	a.setScreen(tuikittest.NewScreen(w, h))
	node := &explorerNode{label: "Tables", data: nodeData{Type: NodeTables, DBName: "app", conn: sc}}
	d := a.filterDialog()
	d.show(node, filterProps(node.data.Type), "server-one")
	d.Draw(a.screen) // lays the rows out
	return a, d, node
}

// filterFocusStop is the flat Tab stop holding focus: row i's operator is 2i,
// its value 2i+1, the button row 2*len(rows); -1 for none.
func filterFocusStop(d *FilterDialog) int {
	if d.FocusedButton() >= 0 {
		return 2 * len(d.rows)
	}
	for i, r := range d.rows {
		switch {
		case r.op.Focused():
			return 2 * i
		case r.value.Focused():
			return 2*i + 1
		}
	}
	return -1
}

// focusFilterStop focuses flat stop i of a row (filterFocusStop's numbering).
func focusFilterStop(d *FilterDialog, i int) {
	r := d.rows[i/2].row
	r.FocusField(i % 2)
	d.FocusRow(slices.Index(d.Form.Rows(), propsheet.Row(r)))
}

// Every row's widgets stay inside the dialog's borders at any terminal
// width: the dialog is clamped to the screen, and columns laid out at full
// width drew the value fields through the right border (gossms).
func TestFilterDialogRowsFitInsideBorders(t *testing.T) {
	for _, w := range []int{120, 80, 74, 66, 55, 44} {
		_, d, _ := showTestFilterDialog(t, w, 30)
		inner := d.InnerRect()
		last := inner.X + inner.W - 1
		if len(d.rows) != 2 {
			t.Fatalf("width %d: %d rows, want Name and Schema", w, len(d.rows))
		}
		for i := range d.rows {
			r := &d.rows[i]
			if right := r.value.Bounds().X + r.value.Width() + 1; right > last {
				t.Errorf("terminal %d: row %d's value field ends at column %d, past %d", w, i, right, last)
			}
			if r.op.Bounds().X < inner.X {
				t.Errorf("terminal %d: row %d's operator starts left of the dialog", w, i)
			}
		}
	}
}

func TestFilterDialogKeepsFullColumnsWhenItFits(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	if d.propColW != filterPropColW || d.opW != filterOpW || d.valueW != filterValueW {
		t.Errorf("columns on a wide terminal = %d/%d/%d, want %d/%d/%d",
			d.propColW, d.opW, d.valueW, filterPropColW, filterOpW, filterValueW)
	}
}

// A folder without a schema shows the Name row alone.
func TestFilterDialogRowsFollowTheFolder(t *testing.T) {
	a, d, node := showTestFilterDialog(t, 120, 30)
	schemas := &explorerNode{label: "Schemas", data: nodeData{Type: NodeSchemas, DBName: "app", conn: node.data.conn}}
	a.showFilterDialog(schemas)
	if len(d.rows) != 1 || d.rows[0].prop.id != fpName {
		t.Errorf("Schemas rows = %+v, want Name alone", d.rows)
	}
	a.showFilterDialog(&explorerNode{label: "Columns", data: nodeData{Type: NodeColumns, conn: node.data.conn}})
	if !strings.Contains(a.statusText, "can't be filtered") {
		t.Errorf("status = %q, want the refusal", a.statusText)
	}
}

func TestFilterDialogBuildsCriteriaFromFilledRowsOnly(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	d.rows[1].op.SetSelected(2) // Schema equals
	d.rows[1].value.SetValue(`"Sales"`)

	f, badRow, err := d.buildFilter()
	if err != nil {
		t.Fatalf("buildFilter: %v (row %d)", err, badRow)
	}
	if len(f.criteria) != 1 {
		t.Fatalf("got %d criteria, want 1 — empty rows must not become criteria", len(f.criteria))
	}
	if c := f.criteria[0]; c.prop.id != fpSchema || c.op != opEquals || c.value != `"Sales"` {
		t.Errorf("criterion = %+v, want Schema equals \"Sales\" as typed (pgmo folds it)", c)
	}
}

// A value folding to no name (`""`) is refused on its row: pgmo would drop
// it and the folder would read "(filtered)" over everything.
func TestFilterDialogRejectsAnEmptyQuotedName(t *testing.T) {
	_, d, node := showTestFilterDialog(t, 120, 30)
	d.rows[1].value.SetValue(`""`)
	if _, row, err := d.buildFilter(); err == nil || row != 1 {
		t.Fatalf("buildFilter = row %d, %v; want row 1 refused", row, err)
	}
	d.applyAndClose()
	if !d.Visible() || node.data.Filter != nil {
		t.Error("OK with a refused value closed the dialog or installed a filter")
	}
	if filterFocusStop(d) != 3 || !strings.HasPrefix(d.Status, "Schema:") || !d.StatusError {
		t.Errorf("focus stop %d status %q, want the Schema value field and its message", filterFocusStop(d), d.Status)
	}
	// From the button row too, where a click on OK leaves the focus.
	d.HandleKey(key(tcell.KeyTab))
	d.HandleKey(key(tcell.KeyEnter))
	if filterFocusStop(d) != 3 || d.FocusedButton() >= 0 {
		t.Errorf("OK from the button row: focus stop %d, want the Schema value field", filterFocusStop(d))
	}
	d.clearRows()
	if d.StatusError || d.Status != filterHint(NodeTables) {
		t.Errorf("status after Clear Filter = %q, want the hint back", d.Status)
	}
}

// OK with every row empty means "no filter", which applyNodeFilter takes as
// a removal: Clear Filter + OK clears it. Whitespace counts as empty.
func TestFilterDialogEmptyRowsRemoveTheFilter(t *testing.T) {
	a, d, node := showTestFilterDialog(t, 120, 30)
	a.explorer.tree.Load = func(*explorerNode) {}
	node.data.Filter = nameFilter("x")
	d.clearRows()
	d.rows[0].value.SetValue("   ")
	d.applyAndClose()
	if node.data.Filter != nil {
		t.Error("OK with empty rows must remove the folder's filter")
	}
	if d.Visible() {
		t.Error("OK must close the dialog")
	}
}

func TestFilterDialogTrimsCriterionValues(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	d.rows[0].value.SetValue("  cust  ")
	f, _, err := d.buildFilter()
	if err != nil || len(f.criteria) != 1 || f.criteria[0].value != "cust" {
		t.Errorf("criteria = %+v, %v; want Name contains cust", f, err)
	}
}

// Reopening offers back the filter in force, operator included.
func TestFilterDialogSeedsFromExistingFilter(t *testing.T) {
	_, d, node := showTestFilterDialog(t, 120, 30)
	node.data.Filter = &nodeFilter{criteria: []filterCriterion{{prop: schemaProp(), op: opNotEquals, value: "audit"}}}
	d.show(node, filterProps(node.data.Type), "server-one")
	if got := d.rows[1].value.Value(); got != "audit" {
		t.Errorf("Schema value = %q, want audit", got)
	}
	if got := d.rows[1].ops[d.rows[1].op.Selected()]; got != opNotEquals {
		t.Errorf("Schema operator = %v, want %v", got, opNotEquals)
	}
}

// Tab must reach every widget and the button row and come back round — a
// dialog whose cycle strands focus can only be escaped with the mouse. The
// row is one stop: Right walks it, and leaving it resets OK as the default.
func TestFilterDialogTabCyclesEveryStop(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	want := len(d.rows)*2 + 1
	key := func(k tcell.Key) { d.HandleKey(tcell.NewEventKey(k, "", tcell.ModNone)) }
	seen := make(map[int]bool)
	for range want {
		seen[filterFocusStop(d)] = true
		if d.FocusedButton() >= 0 {
			if d.FocusedButton() != filterButtonsOK {
				t.Errorf("the button row was entered on %d, want OK", d.FocusedButton())
			}
			key(tcell.KeyRight) // onto Cancel; Tab off must reset it
		}
		key(tcell.KeyTab)
	}
	if len(seen) != want || seen[-1] {
		t.Errorf("Tab visited %d of %d stops: %v", len(seen), want, seen)
	}
	if filterFocusStop(d) != 0 {
		t.Errorf("after a full cycle stop=%d, want 0", filterFocusStop(d))
	}
	key(tcell.KeyBacktab)
	if d.FocusedButton() != filterButtonsOK {
		t.Errorf("Backtab from the first stop = %d, want the button row on OK", filterFocusStop(d))
	}
}

// Enter opens the focused operator dropdown rather than pressing OK, and
// Escape closes the list rather than the dialog.
func TestFilterDialogOpenDropDownTakesKeysFirst(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if d.openDropDown() == nil || !d.Visible() {
		t.Fatal("Enter on the operator dropdown did not open its list")
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if d.openDropDown() != nil || !d.Visible() {
		t.Error("Escape did not close just the open list")
	}
}

// The message line shows how a value is read until there is a warning, and
// a setting's name is read differently from an object's.
func TestFilterDialogDrawsTheHint(t *testing.T) {
	a, d, _ := showTestFilterDialog(t, 120, 30)
	d.Draw(a.screen)
	if _, _, ok := a.screen.(*tuikittest.Screen).Find(`"Cust" only Cust`); !ok {
		t.Error("the hint is not drawn")
	}
	settings := &explorerNode{label: "Settings", data: nodeData{Type: NodeSettings, conn: d.node.data.conn}}
	a.showFilterDialog(settings)
	d.Draw(a.screen)
	if _, _, ok := a.screen.(*tuikittest.Screen).Find("datestyle finds DateStyle"); !ok {
		t.Error("Settings' hint does not say its names match in any case")
	}
}

// FilterDialog's hit test (propsheet.FieldsRow.FocusClipboardTargetAt) skips
// a disabled value field.
func TestFilterDialogRightClickSkipsADisabledValueField(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	v := d.rows[1].value
	v.SetEnabled(false)
	before := filterFocusStop(d)
	r := v.Bounds()
	if d.FocusClipboardTargetAt(v.InputX()+1, r.Y) {
		t.Error("a right-click on a disabled value field was taken for the clipboard")
	}
	if filterFocusStop(d) != before {
		t.Errorf("focus stop = %d, want %d unchanged", filterFocusStop(d), before)
	}
	v.SetEnabled(true)
	if !d.FocusClipboardTargetAt(v.InputX()+1, r.Y) || filterFocusStop(d) != 3 {
		t.Errorf("an enabled value field: focus stop = %d, want 3", filterFocusStop(d))
	}
}

// FilterDialog's hit test (propsheet.Form.FocusCopyableAt) refuses too while
// an operator list is open over the value fields of the rows below.
func TestFilterDialogRightClickIgnoredWhileAnOperatorListIsOpen(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	focusFilterStop(d, 0)
	d.rows[0].op.HandleKey(tcell.NewEventKey(tcell.KeyF4, "", tcell.ModNone))
	if !d.rows[0].op.OverlayActive() {
		t.Fatal("setup: F4 did not open the operator list")
	}
	v := d.rows[1].value
	if d.FocusClipboardTargetAt(v.InputX()+1, v.Bounds().Y) {
		t.Error("a right-click through the open operator list focused a value field")
	}
	if filterFocusStop(d) != 0 {
		t.Errorf("focus stop = %d, want 0 unchanged", filterFocusStop(d))
	}
}
