package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// topology_panes.go adapts the Topology panel's two views to the stops of
// its containers.Panes, with the filter field. Exactly one view is on screen, and they share one
// rect: a hidden one reports no bounds, which takes it out of the focus and of
// the mouse routing while its releases still reach it.

// topologyZone names a view of the panel, as a stop of its Panes.
type topologyZone int

const (
	topologyGridZone topologyZone = iota
	topologyGraphZone
	topologyFilterZone // open over the footer row, beside the view
)

// shownZone is the view on screen.
func (d *TopologyDashboard) shownZone() topologyZone {
	if d.modeSelect || d.view != topologyGraphView {
		return topologyGridZone
	}
	return topologyGraphZone
}

// bindPanes registers the views.
func (d *TopologyDashboard) bindPanes() {
	d.panes.SetStops(
		core.FocusStop[topologyZone]{ID: topologyGridZone, Control: topologyGridPane{d.grid, d}},
		core.FocusStop[topologyZone]{ID: topologyGraphZone, Control: &topologyGraphPane{d: d}},
		core.FocusStop[topologyZone]{ID: topologyFilterZone, Control: topologyFilterPane{d.filter, d}},
	)
}

// topologyGridPane is the grid while it is the view on screen.
type topologyGridPane struct {
	*controls.DataGrid
	d *TopologyDashboard
}

func (p topologyGridPane) Bounds() core.Rect {
	if p.d.shownZone() != topologyGridZone {
		return core.Rect{}
	}
	return p.DataGrid.Bounds()
}

func (p topologyGridPane) OverlayActive() bool {
	return p.d.shownZone() == topologyGridZone && p.DataGrid.OverlayActive()
}

// topologyGraphPane is the graph canvas, which the panel draws, as a control.
type topologyGraphPane struct {
	d       *TopologyDashboard
	focused bool
	// press tells the press on a tile from its held repeats.
	press core.PressLatch
}

func (p *topologyGraphPane) Focus(on bool) { p.focused = on }
func (p *topologyGraphPane) Focused() bool { return p.focused }
func (p *topologyGraphPane) Bounds() core.Rect {
	if p.d.shownZone() != topologyGraphZone {
		return core.Rect{}
	}
	return p.d.graphCanvas
}

func (p *topologyGraphPane) HandleKey(ev *tcell.EventKey) bool { return p.d.handleGraphKey(ev) }

// CancelMouseDrag drops a scrollbar drag; the press stays claimed until its
// release.
func (p *topologyGraphPane) CancelMouseDrag() { p.d.graphViewport.Release() }

func (p *topologyGraphPane) HandleMouse(ev *tcell.EventMouse) bool {
	if p.press.Release(ev) {
		return p.d.graphViewport.Release()
	}
	if p.press.Held() {
		p.d.graphViewport.HandleScrollbars(ev, false)
		return true
	}
	p.press.Fresh(ev)
	return p.d.pressGraph(ev)
}
