package tui

import (
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// newViewerPanel makes a log viewer's shell (gossms's viewer_panel.go): a
// toolbar row over a grid and a details pane either side of a splitter titled
// title, giving the grid ratio of the height. The composition owns geometry,
// focus and input routing; the grid is a cell-cursor one wired to the app's
// copy-with-status and cell-width setting. The toolbar cells, the filter field
// and the details text stay with the panel; see log_viewer.go.
func newViewerPanel(app *App, title string, ratio float64) *containers.GridDetailView {
	grid := controls.NewDataGrid()
	grid.SetCellCursor(true)
	grid.SetFrameEdges(true, true) // flush in the panel frame: docs/ui-rules.md § Panels
	grid.SetFrameBottom(true)      // above the details splitter bar
	grid.SetStatusStyle(theme.StyleGridStatus)
	grid.OnCopyRequest = app.copyWithStatus
	grid.SetMaxCellWidth(app.cfg.MaxCellLength + 2)
	splitter := layout.NewStackSplitter(title)
	splitter.SetRatio(ratio)
	p := containers.NewGridDetailView(grid, &containers.InfoPane{
		// A message longer than the pane is normal (a statement, a context
		// stack), so say so rather than end mid-sentence.
		LinePane: core.LinePane{More: "▾ more (Alt+↓)"},
	}, splitter)
	p.Menu = app.contextMenu
	return p
}
