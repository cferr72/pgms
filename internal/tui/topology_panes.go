package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// topology_panes.go adapts the Topology panel's three views to the stops of
// its containers.Panes. Exactly one is on screen, and the views share one
// rect: a hidden one reports no bounds, which takes it out of the focus and of
// the mouse routing while its releases still reach it.

// topologyZone names a view of the panel, as a stop of its Panes.
type topologyZone int

const (
	topologyGridZone topologyZone = iota
	topologyTreeZone
	topologyGraphZone
)

// shownZone is the view on screen.
func (d *TopologyDashboard) shownZone() topologyZone {
	switch {
	case d.modeSelect || d.view != 0:
		return topologyGridZone
	case d.useTreeFallback():
		return topologyTreeZone
	}
	return topologyGraphZone
}

// bindPanes registers the views.
func (d *TopologyDashboard) bindPanes() {
	d.panes.SetStops(
		core.FocusStop[topologyZone]{ID: topologyGridZone, Control: topologyGridPane{d.grid, d}},
		core.FocusStop[topologyZone]{ID: topologyTreeZone, Control: topologyTreePane{d.tree, d}},
		core.FocusStop[topologyZone]{ID: topologyGraphZone, Control: &topologyGraphPane{d: d}},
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

// topologyTreePane is the narrow panel's tree while it is the view on screen.
type topologyTreePane struct {
	*controls.TreeView
	d *TopologyDashboard
}

func (p topologyTreePane) Bounds() core.Rect {
	if p.d.shownZone() != topologyTreeZone {
		return core.Rect{}
	}
	return p.TreeView.Bounds()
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
