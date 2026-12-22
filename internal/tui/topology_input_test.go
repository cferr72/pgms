package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/tuikittest"
)

// topologyGridPanel is a hosted Topology panel on its Observations grid with n
// servers.
func topologyGridPanel(t *testing.T, n int) *TopologyDashboard {
	t.Helper()
	a := newFrameApp(120, 36)
	d := NewTopologyDashboard(a)
	t.Cleanup(d.Close)
	a.panels.SetActiveIndex(a.panels.AddPanel(d))
	d.modeSelect = false
	d.receive(topologyReading{snapshot: topologyNodes(n)})
	d.setView(1)
	d.SetBounds(0, 0, 100, 30)
	return d
}

func topologyNodes(n int) topology.Snapshot {
	var s topology.Snapshot
	for i := range n {
		id := fmt.Sprintf("node-%02d", i)
		s.Nodes = append(s.Nodes, topology.Node{ID: id, Label: id, Open: true, Role: topology.RoleStandby})
	}
	return s
}

func topologyMouse(d *TopologyDashboard, x, y int, b tcell.ButtonMask) bool {
	return d.HandleMouse(tcell.NewEventMouse(x, y, b, tcell.ModNone))
}

// A pass finishing under a held press waits for the release; only the newest
// waiting one is installed.
func TestTopologyPassWaitsForAHeldGesture(t *testing.T) {
	d := topologyGridPanel(t, 8)
	r := d.grid.Bounds()
	topologyMouse(d, r.X+5, r.Y+3, tcell.Button1)
	d.collecting = true
	d.receive(topologyReading{err: errors.New("superseded")})
	d.receive(topologyReading{snapshot: topologyNodes(3)})
	if len(d.rows) != 8 || !d.collecting || d.err != nil {
		t.Fatalf("a pass replaced the rows under a held press: %d rows, err %v", len(d.rows), d.err)
	}
	topologyMouse(d, -1, -1, tcell.ButtonNone)
	if len(d.snapshot.Nodes) != 3 || d.collecting || d.err != nil || d.deferred != nil {
		t.Fatalf("after the release: %d nodes, collecting %v, err %v", len(d.snapshot.Nodes), d.collecting, d.err)
	}
}

// The grid's cell menu and Show Value popup are drawn and take the input; a
// pass finishing meanwhile waits for them.
func TestTopologyGridPopupIsDrawnAndOwnsInput(t *testing.T) {
	d := topologyGridPanel(t, 8)
	d.grid.ShowText("Observation", "topology popup text")
	if !d.OverlayActive() {
		t.Fatal("the open popup is not reported")
	}
	c := core.NewBuffer(100, 30)
	d.Draw(c)
	if !strings.Contains(strings.Join(c.Rows(), "\n"), "topology popup text") {
		t.Fatal("the popup is not drawn")
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "v", tcell.ModNone))
	if d.view != 1 {
		t.Fatal("a key under the popup switched the view")
	}
	d.receive(topologyReading{snapshot: topologyNodes(3)})
	if len(d.rows) != 8 {
		t.Fatal("a pass replaced the rows under an open popup")
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if d.OverlayActive() || len(d.snapshot.Nodes) != 3 {
		t.Fatalf("after Esc: popup %v, %d nodes", d.OverlayActive(), len(d.snapshot.Nodes))
	}
}

// Hovering a clipped value previews it whole; the panel's empty DrawOverlay
// used to drop the preview.
func TestTopologyHoverPreviewsAClippedValue(t *testing.T) {
	d := topologyGridPanel(t, 1)
	d.view = 2
	long := strings.Repeat("evidence ", 20) + "END-OF-IT"
	d.grid.SetData([]string{"Evidence"}, [][]string{{long}})
	screen := tuikittest.NewScreen(100, 30)
	d.Draw(frameScreen{screen})
	x, y, ok := screen.Find("evidence evidence")
	if !ok || strings.Contains(screen.Snapshot(), "END-OF-IT") {
		t.Fatal("fixture: the value is not clipped")
	}
	topologyMouse(d, x, y, tcell.ButtonNone)
	d.Draw(frameScreen{screen})
	if !strings.Contains(screen.Snapshot(), "END-OF-IT") {
		t.Fatal("no preview of the clipped value")
	}
}

// A drag belongs to where it began: from the chrome it selects no row, from
// the grid it presses no counter.
func TestTopologyDragStaysWhereItBegan(t *testing.T) {
	d := topologyGridPanel(t, 8)
	r := d.grid.Bounds()
	before := d.grid.SelectedRow()
	topologyMouse(d, d.bounds.X+1, d.bounds.Y, tcell.Button1)
	topologyMouse(d, r.X+5, r.Y+6, tcell.Button1)
	if d.grid.SelectedRow() != before {
		t.Error("a drag from the title selected a row")
	}
	topologyMouse(d, r.X+5, r.Y+6, tcell.ButtonNone)

	summary := d.topologySummary()
	x := d.bounds.X + 1 + len([]rune(summary[:strings.Index(summary, "warnings [W]")]))
	topologyMouse(d, r.X+5, r.Y+3, tcell.Button1)
	topologyMouse(d, x, d.bounds.Y+2, tcell.Button1)
	if d.view != 1 {
		t.Error("a drag from the grid opened the diagnostics it crossed")
	}
	topologyMouse(d, x, d.bounds.Y+2, tcell.ButtonNone)
	topologyMouse(d, x, d.bounds.Y+2, tcell.Button1)
	if d.view != 2 || d.diagnosticFilter != "Warning" {
		t.Error("a press on the warnings counter did not open them")
	}
}

// The narrow tree gets its release, so its next press is a fresh one.
func TestTopologyNarrowTreeGetsItsRelease(t *testing.T) {
	d := topologyGridPanel(t, 8)
	d.setView(0)
	d.semanticView = ""
	d.SetBounds(0, 0, 60, 30)
	if !d.useTreeFallback() {
		t.Fatal("fixture: no tree at this width")
	}
	click := func(row int) int {
		r := d.tree.Bounds()
		topologyMouse(d, r.X+10, r.Y+1+row, tcell.Button1)
		topologyMouse(d, r.X+10, r.Y+1+row, tcell.ButtonNone)
		return d.tree.SelectedNode().ID
	}
	if a, b := click(1), click(4); a == b {
		t.Errorf("two clicks on different rows both selected node %d", a)
	}
}

// Space never toggles a connection the panel is too short to show.
func TestTopologySpaceNeedsAVisibleRow(t *testing.T) {
	a := newFrameApp(80, 24)
	addTestConn(a, "srv")
	d := NewTopologyDashboard(a)
	defer d.Close()
	space := tcell.NewEventKey(tcell.KeyRune, " ", tcell.ModNone)
	d.SetBounds(0, 0, 60, 2+rdGridChrome)
	if !d.HandleKey(space) || d.selectedCount() != 0 {
		t.Fatal("Space toggled a hidden connection")
	}
	d.SetBounds(0, 0, 60, 2+rdGridChrome+1)
	if d.HandleKey(space); d.selectedCount() != 1 {
		t.Fatal("Space did not toggle the visible connection")
	}
}

// Enter on a panel too short for any grid drills nowhere (gossms 8a9690e).
func TestRDEnterNeedsAVisibleRow(t *testing.T) {
	d := rdTestDashboard(t, rdTestSnapshot(), 120, 40)
	d.SetBounds(0, 0, 120, 6)
	if len(d.shownSections()) != 0 {
		t.Fatal("fixture: a grid still fits")
	}
	if d.HandleKey(key(tcell.KeyEnter)) || d.FocusedClipboardTarget() != nil {
		t.Error("a hidden grid took Enter or the clipboard")
	}
}
