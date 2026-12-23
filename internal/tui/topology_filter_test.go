package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/core"
)

func topologyPress(d *TopologyDashboard, k tcell.Key, s string) {
	d.HandleKey(tcell.NewEventKey(k, s, tcell.ModNone))
}

// The filter line is a text field: a caret, whole graphemes, paste, and the
// panel's letters typed into it.
func TestTopologyFilterEditsAsAField(t *testing.T) {
	d := topologyGridPanel(t, 12)
	d.SetActive(true)
	topologyPress(d, tcell.KeyRune, "/")
	topologyPress(d, tcell.KeyRune, "v")
	topologyPress(d, tcell.KeyRune, "e\u0301")
	topologyPress(d, tcell.KeyBackspace2, "")
	if d.filterText != "v" || d.view != topologyObservationsView {
		t.Fatalf("filter %q on view %d, want one grapheme gone and the same view", d.filterText, d.view)
	}
	topologyPress(d, tcell.KeyBackspace2, "")
	target := d.FocusedClipboardTarget()
	if target == nil || !target.CanPaste() {
		t.Fatal("the open filter takes no paste")
	}
	target.Paste("ode-07\nnode-08")
	topologyPress(d, tcell.KeyHome, "")
	topologyPress(d, tcell.KeyRune, "n")
	if d.filterText != "node-07" || len(d.rows) != 1 {
		t.Fatalf("filter %q left %d rows", d.filterText, len(d.rows))
	}
	d.Draw(core.NewBuffer(100, 30))
	if d.panes.Selected() != topologyFilterZone || !d.filter.Focused() || d.grid.Focused() {
		t.Error("the open filter is not what has the focus")
	}
	topologyPress(d, tcell.KeyEnter, "")
	if d.filterEditing || d.filterText != "node-07" || !d.grid.Focused() {
		t.Errorf("after Enter: editing %v, filter %q, grid focused %v", d.filterEditing, d.filterText, d.grid.Focused())
	}
	// Esc brings the applied one back.
	topologyPress(d, tcell.KeyRune, "/")
	topologyPress(d, tcell.KeyRune, "zzz")
	topologyPress(d, tcell.KeyEscape, "")
	if d.filterEditing || d.filterText != "node-07" || len(d.rows) != 1 {
		t.Errorf("after Esc: editing %v, filter %q, %d rows", d.filterEditing, d.filterText, len(d.rows))
	}
}

// A press in the field places its caret; one elsewhere applies the filter and
// does what it does.
func TestTopologyFilterMouse(t *testing.T) {
	d := topologyGridPanel(t, 12)
	d.SetActive(true)
	topologyPress(d, tcell.KeyRune, "/")
	topologyPress(d, tcell.KeyRune, "ode")
	buf := core.NewBuffer(100, 30)
	d.Draw(buf)
	if row := buf.Rows()[29]; !strings.Contains(row, "Filter: [ode") || !strings.Contains(row, topologyFilterHint) {
		t.Fatalf("footer: %q", row)
	}
	topologyMouse(d, d.filter.InputX()+1, 29, tcell.Button1)
	topologyMouse(d, d.filter.InputX()+1, 29, tcell.ButtonNone)
	topologyPress(d, tcell.KeyRune, "n")
	if !d.filterEditing || d.filterText != "node" {
		t.Fatalf("after a press at the start: editing %v, filter %q", d.filterEditing, d.filterText)
	}
	row, r := d.grid.SelectedRow(), d.grid.Bounds()
	topologyMouse(d, r.X+5, r.Y+6, tcell.Button1)
	topologyMouse(d, r.X+5, r.Y+6, tcell.ButtonNone)
	if d.filterEditing || d.filterText != "node" || d.grid.SelectedRow() == row || !d.grid.Focused() {
		t.Errorf("after a press in the grid: editing %v, filter %q, row %d", d.filterEditing, d.filterText, d.grid.SelectedRow())
	}
}

// The field stays inside a panel too narrow for it.
func TestTopologyFilterInANarrowPanel(t *testing.T) {
	d := topologyGridPanel(t, 3)
	d.SetBounds(0, 0, 14, 12)
	topologyPress(d, tcell.KeyRune, "/")
	buf := core.NewBuffer(40, 12)
	d.Draw(buf)
	if rest := []rune(buf.Rows()[11])[14:]; strings.TrimSpace(strings.Trim(string(rest), "\x00")) != "" {
		t.Errorf("the filter draws outside the panel: %q", string(rest))
	}
}

// The placement and routes are worked out again only for another graph, view,
// filter or canvas.
func TestTopologyGraphIsPlacedOncePerChange(t *testing.T) {
	d := NewTopologyDashboard(newFrameApp(160, 50))
	defer d.Close()
	d.snapshot = semanticFixture(t)["enterprise"]
	d.hasSnapshot, d.modeSelect = true, false
	d.semanticView = "logical"
	d.SetBounds(0, 0, 160, 50)
	d.refreshTopologyRows()
	step := func(what string, again bool, do func()) {
		t.Helper()
		before := d.graphPlaced
		do()
		if (d.graphPlaced != before) != again {
			t.Errorf("%s: placed again %v, want %v", what, !again, again)
		}
	}
	step("a refresh finding the same", false, func() {
		s := d.snapshot
		s.Nodes = append([]topology.Node(nil), s.Nodes...)
		s.Relationships = append([]topology.Relationship(nil), s.Relationships...)
		d.snapshot = s
		d.refreshTopologyRows()
	})
	step("another tab", false, func() { d.setView(topologyObservationsView); d.setView(topologyGraphView) })
	step("a filter keeping every server", false, func() { d.setFilter("server:") })
	step("a filter", true, func() { d.setFilter(d.snapshot.Nodes[0].Label) })
	step("no filter", true, func() { d.setFilter("") })
	step("a resize", true, func() { d.SetBounds(0, 0, 120, 40) })
	step("Overview", true, func() { topologyPress(d, tcell.KeyRune, "o") })
	step("a resize in Overview", false, func() { d.SetBounds(0, 0, 160, 50) })
	step("Tab in Overview", false, func() { topologyPress(d, tcell.KeyTab, "") })
	step("a link gone", true, func() {
		s := d.snapshot
		s.Relationships = nil
		d.snapshot = s
		d.refreshTopologyRows()
	})
}
