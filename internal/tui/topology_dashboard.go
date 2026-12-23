package tui

import (
	"context"
	"sync/atomic"

	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/pgms/internal/tui/topoview"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/widgets"
)

// topologyView is a tab of the panel.
type topologyView int

const (
	topologyGraphView topologyView = iota
	topologyObservationsView
	topologyDiagnosticsView
)

// TopologyDashboard samples only the explicitly selected registered sessions.
// It owns its refresh context but borrows every ServerConn from App.
type TopologyDashboard struct {
	app                *App
	collector          *topology.Collector
	registrations      []topologyRegistration
	nextRegistrationID uint64
	knownLabels        map[string]string
	selectedKeys       map[string]bool
	monitorAll         bool
	newRegistrations   int
	grid               *controls.DataGrid
	graphLayout        *topologyGraphLayout
	graphSelected      string
	// graphPlaced is graphRequest laid out.
	graphPlaced  *topoview.Layout
	graphRequest topoview.Request
	semanticView topoview.View
	// semanticActual is the orientation Physical has, under Auto too.
	semanticOrientation, semanticActual topoview.Orientation
	semanticSelected                    string   // the selected server's node ID
	semanticServers                     []string // those Tab goes through
	graphDetail                         core.Rect
	graphCanvas                         core.Rect
	graphViewport                       core.Viewport
	// panes routes focus, keys and mouse to the view on screen
	// (topology_panes.go); deferred is a pass that finished during a gesture
	// or under a popup (receive).
	panes            containers.Panes[topologyZone]
	deferred         *topologyReading
	detailCollapsed  bool
	maximized        bool
	detailHeight     int
	view             topologyView
	diagnosticFilter string
	detailOffset     int
	detailKey        string
	bounds           core.Rect
	modeSelect       bool
	// filter edits filterText on the footer row (topology_filter.go).
	filter        *widgets.InputField
	filterEditing bool
	filterText    string
	filterBefore  string // what Esc brings back
	closed        atomic.Bool
	ctx           context.Context
	cancel        context.CancelFunc
	cancelPass    context.CancelFunc
	passID        uint64 // the newest pass; an older one's outcome is dropped
	collecting    bool
	snapshot      topology.Snapshot
	hasSnapshot   bool
	err           error
	rows          []topologyDisplayRow
	stale         bool
}

func NewTopologyDashboard(app *App) *TopologyDashboard {
	ctx, cancel := context.WithCancel(context.Background())
	d := &TopologyDashboard{app: app, collector: newTopologyCollector(app), ctx: ctx, cancel: cancel, modeSelect: true, detailCollapsed: true,
		semanticView: topoview.Overview, semanticOrientation: topoview.Auto, knownLabels: make(map[string]string), selectedKeys: make(map[string]bool)}
	d.grid = controls.NewDataGrid()
	d.grid.SetFrameEdges(true, true)
	d.grid.SetAutoAlign(listAutoAlign)
	d.grid.SetCellTooltips(true)
	d.grid.SetStatusStyle(theme.StyleGridStatus)
	d.filter = widgets.NewInputField("Filter:", topologyFilterWidth, false)
	d.filter.OnChange = d.setFilter
	d.bindPanes()
	d.refreshRegistrations(nil)
	d.newRegistrations = 0
	d.showSelectionRows()
	return d
}

func (d *TopologyDashboard) Title() string { return "Replication Topology" }

// SetActive marks this panel focused (Activatable interface): its title and
// the view on screen light up.
func (d *TopologyDashboard) SetActive(v bool) { d.panes.Focus(v) }

// CancelMouseDrag implements core.DragCanceller.
func (d *TopologyDashboard) CancelMouseDrag() { d.panes.CancelMouseDrag() }

func (d *TopologyDashboard) SetBounds(x, y, w, h int) {
	d.bounds = core.Rect{X: x, Y: y, W: w, H: h}
	d.panes.SetBounds(x, y, w, h)
	d.placeFilter()
	header := 4
	if d.modeSelect {
		d.grid.SetBounds(x, y+2, w, max(1, h-2))
		return
	}
	footerH := 1
	detailH := min(max(4, h/4), max(1, h-header-footerH-1))
	if d.detailHeight > 0 {
		detailH = min(max(4, d.detailHeight), max(1, h-header-footerH-1))
	}
	if d.detailCollapsed || d.maximized {
		detailH = 0
	}
	canvasH := max(1, h-header-footerH-detailH-1)
	previousCanvas := d.graphCanvas
	d.graphCanvas = core.Rect{X: x, Y: y + header, W: w, H: canvasH}
	d.graphDetail = core.Rect{X: x, Y: y + header + canvasH + 1, W: w, H: detailH}
	d.grid.SetBounds(d.graphCanvas.X, d.graphCanvas.Y, d.graphCanvas.W, d.graphCanvas.H)
	if d.graphLayout == nil || previousCanvas != d.graphCanvas {
		d.rebuildTopologyGraph()
	}
}

// OverlayActive implements layout.OverlayPanel.
func (d *TopologyDashboard) OverlayActive() bool { return d.panes.OverlayActive() }

// FocusedClipboardTarget implements core.ClipboardHost: the grid while it is
// on screen; the graph has nothing to copy.
func (d *TopologyDashboard) FocusedClipboardTarget() core.ClipboardTarget {
	return d.panes.FocusedClipboardTarget()
}

func (d *TopologyDashboard) Close() {
	if !d.closed.CompareAndSwap(false, true) {
		return
	}
	if d.cancelPass != nil {
		d.cancelPass()
	}
	d.cancel()
}

func (a *App) showTopologyDashboard() {
	open := false
	for _, sc := range a.connections {
		if sc != nil && sc.IsOpen() {
			open = true
			break
		}
	}
	if !open {
		a.setStatus("Connect to at least one server before opening Replication Topology")
		return
	}
	idx := a.panels.FindIndex(func(p layout.Panel) bool { _, ok := p.(*TopologyDashboard); return ok })
	if idx < 0 {
		idx = a.panels.AddPanel(NewTopologyDashboard(a))
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
}

var _ layout.Panel = (*TopologyDashboard)(nil)
var _ layout.Disposable = (*TopologyDashboard)(nil)
