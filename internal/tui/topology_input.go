package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/tui/topoview"
	"github.com/radix29/tuikit/core"
)

// topology_input.go is the panel's keys and mouse.

func (d *TopologyDashboard) HandleKey(ev *tcell.EventKey) bool {
	// An open grid popup takes every key.
	if d.OverlayActive() {
		return d.routed(d.panes.HandleKey(ev))
	}
	if d.filterEditing {
		d.handleFilterKey(ev)
		return true
	}
	if d.modeSelect {
		if ev.Key() == tcell.KeyF5 {
			d.refreshRegistrations(nil)
			d.showSelectionRows()
			return true
		}
		if ev.Key() == tcell.KeyRune && (ev.Str() == "a" || ev.Str() == "A") {
			d.monitorAll = true
			d.refreshRegistrations(nil)
			d.showSelectionRows()
			return true
		}
		if ev.Key() == tcell.KeyRune && ev.Str() == " " {
			// Never a row the panel is too short to show.
			if !rdGridHasDataSpace(d.grid.Bounds()) {
				d.app.setStatus("Enlarge the panel to choose connections")
				return true
			}
			d.toggleSelectedRow()
			return true
		}
		if ev.Key() == tcell.KeyEnter {
			d.beginCollection()
			return true
		}
		return d.panes.HandleKey(ev)
	}
	if ev.Modifiers()&tcell.ModCtrl != 0 {
		switch ev.Key() {
		case tcell.KeyUp:
			d.detailOffset = max(0, d.detailOffset-1)
			return true
		case tcell.KeyDown:
			d.detailOffset++
			return true
		}
	}
	if ev.Key() == tcell.KeyF5 {
		d.beginCollection()
		return true
	}
	if d.handleSemanticKey(ev) {
		return true
	}
	if ev.Key() == tcell.KeyRune {
		switch strings.ToLower(ev.Str()) {
		case "m":
			d.maximized = !d.maximized
			d.detailCollapsed = d.maximized
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		case "[":
			d.detailHeight = max(4, d.detailHeight-2)
			d.detailCollapsed = false
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		case "]":
			d.detailHeight += 2
			d.detailCollapsed = false
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		}
	}
	if ev.Key() == tcell.KeyRune && ev.Str() == "/" {
		d.openFilter()
		return true
	}
	if ev.Key() == tcell.KeyRune && ev.Str() == "?" {
		d.grid.SetStatus("Filters: server:<name> role:<primary|standby> type:<physical|logical> status:<text>; combine with spaces")
		return true
	}
	if ev.Key() == tcell.KeyEscape && d.filterText != "" {
		d.setFilter("")
		return true
	}
	if ev.Key() == tcell.KeyRune && (ev.Str() == "s" || ev.Str() == "S") {
		d.monitorAll = false
		d.refreshRegistrations(nil)
		d.modeSelect = true
		d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H) // the list starts higher than the graph
		d.showSelectionRows()
		return true
	}
	if ev.Key() == tcell.KeyRune && (ev.Str() == "v" || ev.Str() == "V") {
		d.setView((d.view + 1) % (topologyDiagnosticsView + 1))
		return true
	}
	if ev.Key() == tcell.KeyRune {
		switch strings.ToLower(ev.Str()) {
		case "w":
			d.showDiagnostics("Warning")
			return true
		case "e":
			d.showDiagnostics("Error")
			return true
		case "d":
			d.showDiagnostics("")
			return true
		}
	}
	return d.panes.HandleKey(ev)
}

func (d *TopologyDashboard) handleSemanticKey(ev *tcell.EventKey) bool {
	if ev.Key() == tcell.KeyRune {
		mode := topoview.View("")
		switch strings.ToLower(ev.Str()) {
		case "o":
			mode = topoview.Overview
		case "p":
			mode = topoview.Physical
		case "l":
			mode = topoview.Logical
		case "f":
			mode = topoview.Focus
		case "h":
			mode = topoview.Physical
			if d.semanticActual == topoview.Horizontal {
				d.semanticOrientation = topoview.Vertical
			} else {
				d.semanticOrientation = topoview.Horizontal
			}
		case "a":
			mode = topoview.Physical
			d.semanticOrientation = topoview.Auto
		case "d":
			if d.view != topologyGraphView {
				return false
			}
			d.detailCollapsed = !d.detailCollapsed
			d.maximized = false
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		}
		if mode != "" {
			d.semanticView = mode
			d.view = topologyGraphView
			d.graphViewport.X, d.graphViewport.Y = 0, 0
			d.rebuildTopologyGraph()
			return true
		}
	}
	if d.view != topologyGraphView {
		return false
	}
	if ev.Key() == tcell.KeyTab || ev.Key() == tcell.KeyBacktab {
		ids := d.semanticServers
		if len(ids) == 0 {
			return true
		}
		index := 0
		for i, id := range ids {
			if id == d.semanticSelected {
				index = i
				break
			}
		}
		step := 1
		if ev.Key() == tcell.KeyBacktab || ev.Modifiers()&tcell.ModShift != 0 {
			step = -1
		}
		d.semanticSelected = ids[(index+step+len(ids))%len(ids)]
		if d.semanticView == topoview.Physical || d.semanticView == topoview.Logical {
			d.graphSelected = "node:" + d.semanticSelected
		} else {
			d.rebuildTopologyGraph()
		}
		if tile := d.graphTileByKey(d.graphSelected); tile != nil {
			d.graphViewport.EnsureVisible(tile.rect)
		}
		return true
	}
	if ev.Modifiers()&tcell.ModCtrl == 0 {
		switch ev.Key() {
		case tcell.KeyUp:
			d.graphViewport.ScrollBy(0, -1)
			return true
		case tcell.KeyDown:
			d.graphViewport.ScrollBy(0, 1)
			return true
		case tcell.KeyLeft:
			d.graphViewport.ScrollBy(-1, 0)
			return true
		case tcell.KeyRight:
			d.graphViewport.ScrollBy(1, 0)
			return true
		}
	}
	return false
}

// handleGraphKey takes the scrolling keys handleSemanticKey leaves.
func (d *TopologyDashboard) handleGraphKey(ev *tcell.EventKey) bool {
	if d.graphLayout == nil || len(d.graphLayout.tiles) == 0 {
		return false
	}
	if ev.Modifiers()&tcell.ModCtrl != 0 && (ev.Key() == tcell.KeyLeft || ev.Key() == tcell.KeyRight) {
		step := core.WheelCells
		if ev.Key() == tcell.KeyLeft {
			step = -step
		}
		return d.graphViewport.ScrollBy(step, 0)
	}
	bound, _ := d.graphViewport.ScrollKey(ev, max(1, d.graphCanvas.W/2))
	return bound
}

func (d *TopologyDashboard) setView(view topologyView) {
	d.view = max(topologyGraphView, min(view, topologyDiagnosticsView))
	d.diagnosticFilter = ""
	d.refreshTopologyRows()
}

// HandleMouse routes a press to what is under it; the rest of the gesture
// follows the press (Panes), so a drag that wanders neither presses a counter
// or tab it crosses nor starts a selection in the grid (gossms 91a6135).
func (d *TopologyDashboard) HandleMouse(ev *tcell.EventMouse) bool {
	if handled, done := d.panes.Intercept(ev); done {
		return d.routed(handled)
	}
	if x, y := ev.Position(); d.filterEditing && ev.Buttons()&(tcell.Button1|tcell.Button2) != 0 && !d.filter.Bounds().Contains(x, y) {
		d.closeFilter() // as Enter
	}
	if !d.modeSelect && d.pressChrome(ev) {
		d.panes.Claim(ev)
		return true
	}
	return d.panes.Dispatch(ev)
}

// pressChrome handles a press on the summary's counters or the view tabs.
func (d *TopologyDashboard) pressChrome(ev *tcell.EventMouse) bool {
	x, y := ev.Position()
	if ev.Buttons()&tcell.Button1 != 0 && y == d.bounds.Y+2 {
		summary := d.topologySummary()
		for _, counter := range []struct{ text, severity string }{
			{fmt.Sprintf("%d warnings [W]", d.topologyWarningCount()), "Warning"},
			{fmt.Sprintf("%d errors [E]", d.topologyErrorCount()), "Error"},
		} {
			if start := strings.Index(summary, counter.text); start >= 0 {
				left := d.bounds.X + 1 + core.DisplayWidth(summary[:start])
				if x >= left && x < left+core.DisplayWidth(counter.text) {
					d.showDiagnostics(counter.severity)
					return true
				}
			}
		}
	}
	tabs := d.topologyTabs()
	if ev.Buttons()&tcell.Button1 != 0 && tabs.TabAt(x, y) == int(topologyDiagnosticsView) {
		d.showDiagnostics("")
		return true
	}
	return tabs.HandleMouse(ev)
}

// pressGraph scrolls the graph by its bars or the wheel, and selects the tile
// pressed.
func (d *TopologyDashboard) pressGraph(ev *tcell.EventMouse) bool {
	if ev.Buttons() == tcell.Button1 && d.graphViewport.HandleScrollbars(ev, true) {
		return true
	}
	if wheel, _ := d.graphViewport.Wheel(ev, core.WheelCells, core.WheelRows*3); wheel {
		return true
	}
	if d.graphLayout == nil {
		return false
	}
	x, y := ev.Position()
	cx := x - d.graphCanvas.X + d.graphViewport.X
	cy := y - d.graphCanvas.Y + d.graphViewport.Y
	for _, tile := range d.graphLayout.tiles {
		if tile.rect.Contains(cx, cy) {
			d.graphSelected = tile.item.key
			if tile.item.row.node != nil {
				d.semanticSelected = tile.item.row.node.ID
				if d.semanticView == topoview.Focus {
					d.rebuildTopologyGraph()
				}
			}
			return true
		}
	}
	return false
}
