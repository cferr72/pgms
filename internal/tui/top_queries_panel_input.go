package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
)

// top_queries_panel_input.go is the Top Queries panel's keyboard and mouse
// handling, routed by its ReportRegions (gossms's query_store_panel_input.go),
// and how the app opens the panel.

// HandleKey offers an open popup the key, then F5, the splitters, the focused
// grid and Tab, returning false for what none acted on so App's own bindings
// (Tab out, Escape, the menus) still work.
func (p *TopQueriesPanel) HandleKey(ev *tcell.EventKey) bool { return p.regions.HandleKey(ev) }

// handleReportKey is the panel's own key, F5, through the Refresh cell's
// gate: a key must not do what a dimmed button refuses.
func (p *TopQueriesPanel) handleReportKey(ev *tcell.EventKey) bool {
	if ev.Key() == tcell.KeyF5 {
		p.sel.RunCell(tqToolRefresh)
		return true
	}
	return false
}

// OverlayActive implements layout.OverlayPanel.
func (p *TopQueriesPanel) OverlayActive() bool { return p.regions.OverlayActive() }

// FocusEntry implements core.FocusEntrant: Tab from Object Explorer enters
// the ranking, Shift+Tab the details (gossms 2b5ebf9).
func (p *TopQueriesPanel) FocusEntry(reverse bool) { p.regions.FocusEntry(reverse) }

// CancelMouseDrag implements core.DragCanceller.
func (p *TopQueriesPanel) CancelMouseDrag() { p.regions.CancelMouseDrag() }

// HandleMouse routes by region: a press claims the gesture until its
// release, which reaches every grid and splitter wherever the pointer ended.
func (p *TopQueriesPanel) HandleMouse(ev *tcell.EventMouse) bool { return p.regions.HandleMouse(ev) }

// FocusedClipboardTarget implements core.ClipboardHost: the grid with the
// keyboard.
func (p *TopQueriesPanel) FocusedClipboardTarget() core.ClipboardTarget {
	return p.regions.FocusedClipboardTarget()
}

// showTopQueries runs Tools > Top Queries: on the selected node's database,
// narrowed to it, or else on the connection's own database, listing every
// database's statements.
func (a *App) showTopQueries() {
	sc, dbName := a.selectedConnTarget()
	if sc == nil {
		a.setStatus(notConnectedMessage)
		return
	}
	a.showTopQueriesFor(sc, dbName)
}

// showTopQueriesFor opens Top Queries on dbName of sc — "" for the
// connection's own database, then listing every database's statements, as
// from the server's node. One panel per (connection, database), like
// gossms's showQueryStorePanelFor: asking again raises it.
func (a *App) showTopQueriesFor(sc *db.ServerConn, dbName string) {
	if !a.requireConn(sc) {
		return
	}
	allDBs := dbName == ""
	if allDBs {
		dbName = sc.Server.CurrentDatabase()
	}
	idx := a.panels.FindIndex(func(lp layout.Panel) bool {
		p, ok := lp.(*TopQueriesPanel)
		return ok && p.conn == sc && p.dbName == dbName
	})
	if idx < 0 {
		p := NewTopQueriesPanel(a, sc, dbName, allDBs)
		idx = a.panels.AddPanel(p)
		p.Load()
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
}
