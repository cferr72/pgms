package tui

import (
	"fmt"

	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// top_queries_panel_toolbar.go is the panel's two tool rows: what each cell
// says, when it is dimmed and why (gossms's query_store_panel_toolbar.go).
// The selectors' values and menus are top_queries_panel_choices.go's.

// Selector-row cell indexes, in buildTools' order. HandleKey runs Refresh
// for F5.
const (
	tqToolOrder = iota
	tqToolWindow
	tqToolDatabase
	tqToolTop
	tqToolStatements
	tqToolRefresh
)

// Action-row cell indexes.
const (
	tqActShowPlan = iota
	tqActOpen
	tqActReset
	tqActResetAll
	tqActPlot
)

// tqIDRefresh is the Refresh cell's ID, which F5 runs.
const tqIDRefresh = "refresh"

// buildTools defines both rows in the order the constants name;
// refreshToolLabels rebuilds the selectors' cells every draw.
func (p *TopQueriesPanel) buildTools() {
	p.bindChoices()
	p.sel.Cells = make([]controls.ToolCell, tqToolRefresh+1)
	p.sel.Cells[tqToolRefresh] = controls.ToolCell{ID: tqIDRefresh, Label: "Refresh", Action: p.Refresh}
	p.acts.Cells = []controls.ToolCell{
		{Label: "Show Plan", Action: p.showPlan},
		{Label: "Open in Query Window", Action: p.openInQueryWindow},
		{Label: "Reset Statement...", Action: func() { p.reset(true) }},
		{Label: "Reset All...", Action: func() { p.reset(false) }},
		{Label: "Plot History", Action: p.toggleSeriesMode},
	}
	for _, i := range []int{tqActShowPlan, tqActOpen, tqActReset, tqActPlot} {
		p.acts.Cells[i].LiveID = func() string { return p.actID(i) }
	}
	p.sel.Disabled, p.sel.Status = p.selDisabled, p.setStatus
	p.acts.Disabled, p.acts.Reason, p.acts.Status = p.actDisabled, p.actReason, p.setStatus
	// The reasons are whole sentences (gossms's ReasonOnly).
	p.sel.ReasonOnly, p.acts.ReasonOnly = true, true
	p.refreshToolLabels()
}

// actID names action cell i's command and the statement it would act on now
// (ToolCell.LiveID). A finished read moves the selection without a click, so
// a cell painted, or a More item opened, for one statement would otherwise act
// on the next. A query id alone is not unique: the same text run by another
// role or in another database has its own entry. Reset All acts on no
// statement, and the selectors' ChoiceSelector retires its own.
func (p *TopQueriesPanel) actID(i int) string {
	if i == tqActPlot && p.seriesMode {
		return "plot:ranking"
	}
	st := p.selected()
	if st == nil {
		return fmt.Sprintf("act%d:none", i)
	}
	id := fmt.Sprintf("act%d:%d:%d:%d", i, st.RoleOID, st.DatabaseOID, st.QueryID)
	if i == tqActPlot {
		// The history is kept per tqKey, which tells a nested run apart.
		id += fmt.Sprintf(":%t", st.TopLevel)
	}
	return id
}

// refreshToolLabels labels each selector with what it points at.
func (p *TopQueriesPanel) refreshToolLabels() {
	bounds := func() core.Rect { return p.rect }
	menu := p.app.contextMenu
	p.sel.Cells[tqToolOrder] = p.choices.order.Button(&p.sel, tqToolOrder, menu, bounds)
	p.sel.Cells[tqToolWindow] = p.choices.window.Button(&p.sel, tqToolWindow, menu, bounds)
	p.sel.Cells[tqToolDatabase] = p.choices.database.Button(&p.sel, tqToolDatabase, menu, bounds)
	p.sel.Cells[tqToolTop] = p.choices.top.Button(&p.sel, tqToolTop, menu, bounds)
	p.sel.Cells[tqToolStatements] = p.choices.statements.Button(&p.sel, tqToolStatements, menu, bounds)
	// What the press does, not what is on screen.
	p.acts.Cells[tqActPlot].Label = "Plot History"
	if p.seriesMode {
		p.acts.Cells[tqActPlot].Label = "Plot Ranking"
	}
}

// selDisabled dims the whole selector row while a read or reset is out.
func (p *TopQueriesPanel) selDisabled(int) bool { return p.busy }

// actDisabled reports whether action cell i is inert now: the panel is
// busy, no statement is selected, or the statement or the role refuses it.
// Asked on demand, so it follows the cursor and the last read.
func (p *TopQueriesPanel) actDisabled(i int) bool {
	if p.busy {
		return true
	}
	if i == tqActResetAll {
		return p.resetDenied()
	}
	if i == tqActPlot {
		return !p.seriesMode && p.plotRefusal() != ""
	}
	st := p.selected()
	if st == nil {
		return true
	}
	switch i {
	case tqActShowPlan:
		return p.planRefusal(st) != ""
	case tqActOpen:
		return openRefusal(st) != ""
	case tqActReset:
		return st.DetailsHidden || st.QueryID == 0 || p.resetDenied()
	}
	return false
}

// actReason is what a click on a dimmed action cell says: a dimmed cell
// that swallows its click silently is what the context-gating rule forbids.
func (p *TopQueriesPanel) actReason(i int) string {
	if p.busy {
		return "" // the whole row is grey while a read is out
	}
	if i == tqActResetAll {
		return p.resetDeniedReason()
	}
	if i == tqActPlot {
		return p.plotRefusal()
	}
	st := p.selected()
	if st == nil {
		return "Select a statement in the ranking first"
	}
	switch i {
	case tqActShowPlan:
		return p.planRefusal(st)
	case tqActOpen:
		return openRefusal(st)
	case tqActReset:
		if st.DetailsHidden || st.QueryID == 0 {
			return "The server withholds this statement's query id from your role, so it cannot be reset alone"
		}
		return p.resetDeniedReason()
	}
	return ""
}

// plotRefusal is why the history cannot be plotted for the selected
// statement, "" when it can.
func (p *TopQueriesPanel) plotRefusal() string {
	st := p.selected()
	switch {
	case st == nil:
		return "Select a statement in the ranking first"
	case st.DetailsHidden || st.QueryID == 0:
		return "The server withholds this statement's query id from your role, so its history cannot be followed"
	}
	return ""
}

// toggleSeriesMode switches the chart between the ranking and the selected
// statement's history over the Window.
func (p *TopQueriesPanel) toggleSeriesMode() {
	p.seriesMode = !p.seriesMode
	p.series = tqSeries{}
	p.refreshSeries()
}
