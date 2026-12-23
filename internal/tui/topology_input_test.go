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

// S gives the server list the bounds it has in a new panel, from either view,
// with the details open or not (W80).
func TestTopologySelectionListFillsThePanel(t *testing.T) {
	fresh := NewTopologyDashboard(newFrameApp(120, 36))
	t.Cleanup(fresh.Close)
	fresh.SetBounds(0, 0, 100, 30)
	want := fresh.grid.Bounds()
	for _, view := range []topologyView{topologyGraphView, topologyObservationsView} {
		for _, collapsed := range []bool{true, false} {
			d := topologyGridPanel(t, 8)
			d.setView(view)
			d.detailCollapsed = collapsed
			d.SetBounds(0, 0, 100, 30)
			if d.grid.Bounds() == want {
				t.Fatalf("view %d: the view already has the list's bounds %v", view, want)
			}
			d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "s", tcell.ModNone))
			if got := d.grid.Bounds(); !d.modeSelect || got != want {
				t.Errorf("view %d, details collapsed %v: S leaves the list at %v, want %v", view, collapsed, got, want)
			}
		}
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

// Only the view on screen has the keyboard and the mouse; the views share one
// rect, so a hidden one answering would take the press.
func TestTopologyRoutesToTheViewOnScreen(t *testing.T) {
	d := topologyGridPanel(t, 8)
	d.SetActive(true)
	r := d.grid.Bounds()
	for _, c := range []struct {
		view  topologyView
		width int
		want  topologyZone
	}{{1, 100, topologyGridZone}, {0, 60, topologyGraphZone}, {0, 100, topologyGraphZone}, {2, 100, topologyGridZone}} {
		d.setView(c.view)
		d.SetBounds(0, 0, c.width, 30)
		d.Draw(core.NewBuffer(100, 30))
		if d.panes.Selected() != c.want {
			t.Fatalf("view %d: stop %d, want %d", c.view, d.panes.Selected(), c.want)
		}
		if g := d.grid.Focused(); g != (c.want == topologyGridZone) {
			t.Errorf("view %d: grid focused %v", c.view, g)
		}
		row := d.grid.SelectedRow()
		topologyMouse(d, r.X+5, r.Y+6, tcell.Button1)
		topologyMouse(d, r.X+5, r.Y+6, tcell.ButtonNone)
		if moved := d.grid.SelectedRow() != row; moved && c.want != topologyGridZone {
			t.Errorf("view %d: a press reached the hidden grid", c.view)
		}
	}
}

// A press selects the graph card under it once: dragging on over another card
// selects nothing, and a resize ends the gesture until the release.
func TestTopologyGraphPressSelectsOnce(t *testing.T) {
	d := topologyGridPanel(t, 6)
	d.setView(0)
	d.SetBounds(0, 0, 120, 40)
	at := func(i int) (int, int) {
		tile := d.graphLayout.tiles[i].rect
		return d.graphViewport.ToScreen(tile.X+2, tile.Y+1)
	}
	if len(d.graphLayout.tiles) < 2 {
		t.Fatal("fixture: under two cards")
	}
	keys := []string{d.graphLayout.tiles[0].item.key, d.graphLayout.tiles[1].item.key}
	x0, y0 := at(0)
	x1, y1 := at(1)
	topologyMouse(d, x0, y0, tcell.Button1)
	topologyMouse(d, x1, y1, tcell.Button1)
	if d.graphSelected != keys[0] {
		t.Fatalf("selected %q after a drag off card %q", d.graphSelected, keys[0])
	}
	d.SetBounds(0, 0, 110, 40)
	x1, y1 = at(1)
	topologyMouse(d, x1, y1, tcell.Button1)
	if d.graphSelected != keys[0] {
		t.Fatal("the held press landed on the resized graph")
	}
	topologyMouse(d, x1, y1, tcell.ButtonNone)
	topologyMouse(d, x1, y1, tcell.Button1)
	if d.graphSelected != keys[1] {
		t.Fatalf("a fresh press selected %q, want %q", d.graphSelected, keys[1])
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
	for _, sec := range d.sections {
		if rdGridHasDataSpace(sec.node.Bounds()) {
			t.Fatal("fixture: a grid still fits")
		}
	}
	if d.HandleKey(key(tcell.KeyEnter)) || d.FocusedClipboardTarget() != nil {
		t.Error("a hidden grid took Enter or the clipboard")
	}
}

// A press that switched the view is spent: held on over the new view it selects
// nothing.
func TestTopologyTabPressDoesNotReachTheNewView(t *testing.T) {
	d := topologyGridPanel(t, 8)
	d.setView(2)
	tabs := d.topologyTabs()
	x := -1
	for i := range 100 {
		if tabs.TabAt(i, d.bounds.Y+1) == 1 {
			x = i
			break
		}
	}
	topologyMouse(d, x, d.bounds.Y+1, tcell.Button1)
	if d.view != 1 {
		t.Fatalf("fixture: the tab press left view %d", d.view)
	}
	row, r := d.grid.SelectedRow(), d.grid.Bounds()
	topologyMouse(d, r.X+5, r.Y+6, tcell.Button1)
	if d.grid.SelectedRow() != row {
		t.Error("the tab's held press selected a row")
	}
	topologyMouse(d, r.X+5, r.Y+6, tcell.ButtonNone)
	topologyMouse(d, r.X+5, r.Y+6, tcell.Button1)
	if d.grid.SelectedRow() == row {
		t.Error("a fresh press selected nothing")
	}
}

// A resize under a held press ends the gesture until the release.
func TestTopologyResizeRetiresAHeldPress(t *testing.T) {
	d := topologyGridPanel(t, 80)
	r := d.grid.Bounds()
	topologyMouse(d, r.X+5, r.Y+3, tcell.Button1)
	d.SetBounds(0, 0, 90, 30)
	frame := func() string {
		b := core.NewBuffer(100, 30)
		d.Draw(b)
		return strings.Join(b.Rows(), "\n")
	}
	before := frame()
	topologyMouse(d, r.X+5, r.Y+8, tcell.Button1)
	topologyMouse(d, r.X+5, r.Y+8, tcell.WheelDown)
	if !d.panes.Held() || frame() != before {
		t.Error("held input reached the grid after the resize")
	}
	topologyMouse(d, -1, -1, tcell.ButtonNone)
	topologyMouse(d, r.X+5, r.Y+8, tcell.WheelDown)
	if frame() == before {
		t.Error("the first wheel after the release did nothing")
	}
}

// The Replication Dashboard: a reading that lands during a held press or an
// open popup waits for it.
func TestRDReadingWaitsForInput(t *testing.T) {
	d := rdTestDashboard(t, rdTestSnapshot(), 120, 40)
	d.app.panels.AddPanel(d)
	d.SetActive(true)
	mouse := func(x, y int, b tcell.ButtonMask) { d.HandleMouse(tcell.NewEventMouse(x, y, b, 0)) }
	next := rdTestSnapshot()
	next.slots = next.slots[:1]
	g := d.sections[rdSlots].grid
	r := g.Bounds()
	mouse(r.X+2, r.Y+2, tcell.Button1)
	d.apply(next, nil)
	if len(d.snap.slots) != 3 || d.deferred == nil {
		t.Fatal("a reading replaced the rows under a held press")
	}
	mouse(-1, -1, tcell.ButtonNone)
	if len(d.snap.slots) != 1 || d.deferred != nil {
		t.Fatal("the reading was not installed on the release")
	}
	g.ShowText("Slot", "popup")
	d.apply(rdTestSnapshot(), nil)
	if len(d.snap.slots) != 1 {
		t.Fatal("a reading replaced the rows under a popup")
	}
	d.HandleKey(key(tcell.KeyEscape))
	if len(d.snap.slots) != 3 {
		t.Fatal("the reading was not installed once the popup closed")
	}
}
