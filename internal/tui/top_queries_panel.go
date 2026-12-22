package tui

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// top_queries_panel.go is pg_stat_statements as one panel: gossms's Query
// Store panel (query_store_panel.go at 1613e24866d7) ported, its seven
// reports one ranking here — the statements the extension counts, ordered by
// a selectable measure — over a chart, the ranking's grid, and the selected
// statement's every counter where gossms had its plans (pg_stat_statements
// keeps none). Show Plan EXPLAINs the normalised text (generic on 16+). This
// file is state, construction, layout and drawing; see
// top_queries_panel_toolbar.go, _choices.go (the selectors), _load.go (the read
// and the details pane), _actions.go (Show Plan, Open, Reset) and _input.go.

// tqReadTimeout bounds one read or one EXPLAIN. pg_stat_statements rereads
// its query-text file on every call, which on a server keeping many long
// statements is the slow part.
const tqReadTimeout = 60 * time.Second

// tqOrder is one entry of the Order selector: pgmo's ranking, its label, and
// the value the chart plots for it.
type tqOrder struct {
	label string
	order pgmo.StatementOrder
	// value is what the ranking ranks by, as the chart's bar; unit names it.
	value func(*pgmo.StatementStats) float64
	unit  string
}

// tqOrders are the rankings the Order selector offers, pgmo's every
// StatementOrder. One table rather than parallel lists: a label that ranked
// by another measure is invisible in every unit test.
var tqOrders = []tqOrder{
	{"Total time", pgmo.StatementsByTotalTime,
		func(s *pgmo.StatementStats) float64 { return tqMillis(s.TotalExecTime + s.TotalPlanTime) }, "ms"},
	{"Mean time", pgmo.StatementsByMeanTime,
		func(s *pgmo.StatementStats) float64 { return tqMillis(s.MeanExecTime) }, "ms per call"},
	{"Calls", pgmo.StatementsByCalls,
		func(s *pgmo.StatementStats) float64 { return float64(s.Calls) }, "calls"},
	{"Rows", pgmo.StatementsByRows,
		func(s *pgmo.StatementStats) float64 { return float64(s.Rows) }, "rows"},
	{"Shared blocks", pgmo.StatementsBySharedBlocks,
		func(s *pgmo.StatementStats) float64 { return float64(s.SharedBlocksHit + s.SharedBlocksRead) }, "blocks hit or read"},
	{"Blocks read", pgmo.StatementsBySharedBlocksRead,
		func(s *pgmo.StatementStats) float64 { return float64(s.SharedBlocksRead) }, "blocks read"},
	{"Temp blocks", pgmo.StatementsByTempBlocks,
		func(s *pgmo.StatementStats) float64 { return float64(s.TempBlocksRead + s.TempBlocksWritten) }, "temp blocks"},
}

// tqTopCounts are the row caps the Top selector offers; tqDefaultTopIdx is
// 25, gossms's.
var tqTopCounts = []int{10, 25, 50, 100}

const tqDefaultTopIdx = 1

// tqFocus names which grid has the keyboard.
type tqFocus int

const (
	tqFocusReport tqFocus = iota
	tqFocusDetails
)

// TopQueriesPanel is pg_stat_statements read through one database — the one
// it was opened on, where the extension must be installed. The counters are
// the cluster's: the Database selector narrows them to that database or
// shows every database's.
//
// Reads go through the Object Explorer connection's pool for the database
// (pgmo's DatabaseRef), each a one-shot query bounded by tqReadTimeout, as
// gossms's panel read on its host connection.
type TopQueriesPanel struct {
	app    *App
	conn   *db.ServerConn
	dbName string

	rect   core.Rect
	active bool

	// What the toolbar selects: orderIdx and topIdx index tqOrders and
	// tqTopCounts; allDBs lists every database's statements; topLevel leaves
	// out those run inside a function.
	orderIdx  int
	windowIdx int
	topIdx    int
	allDBs    bool
	topLevel  bool

	// info is the extension's setup from the last read (nil before one, or
	// after a failed read); rows the ranking on screen, which the chart, the
	// details pane and the actions all address.
	info *pgmo.StatStatements
	rows []*pgmo.StatementStats

	// hist is every reading taken while the panel was open, and what the
	// interval view differences (top_queries_history.go). windowed and
	// winNote describe the rows on screen — the read's window, not the
	// toolbar's, which can have moved on — and seriesMode plots the selected
	// statement's history in place of the ranking's bars.
	hist       tqHistory
	windowed   bool
	winNote    string
	seriesMode bool
	series     tqSeries
	// stopSampler ends the background readings; nil until the first read
	// lands.
	stopSampler context.CancelFunc

	grid    *controls.DataGrid
	details *controls.DataGrid
	// chartSplit divides the chart from the grids below; detailSplit the
	// ranking from the details pane below it, as gossms's planSplit.
	chartSplit  *layout.Splitter
	detailSplit *layout.Splitter

	// sel is the selector row, acts the action row; each collapses what does
	// not fit behind its own More. choices are sel's selectors.
	sel     controls.ToolRow
	acts    controls.ToolRow
	choices tqChoices

	// header names the ranking above the tool rows, lit with the panel's tab.
	header controls.HeaderBar
	// regions composes the header, the tool rows, the chart and the grids
	// around the splitters; chartRegion is the chart's slot.
	regions     *containers.ReportRegions[tqFocus]
	chartRegion *containers.ReportNode

	// busy latches both toolbars while a read or a reset is out, released by
	// the callback the goroutine posts (hence safegoRepair).
	busy bool
	// read discards a superseded read and cancels it; plan does the same for
	// Show Plan's EXPLAIN, independent of it.
	read latest
	plan latest

	// barBuf is the chart's bar slice, reused across draws.
	barBuf []charts.Bar
}

// NewTopQueriesPanel creates the panel reading through dbName, listing every
// database's statements when allDBs. Nothing is read until Load runs.
func NewTopQueriesPanel(app *App, sc *db.ServerConn, dbName string, allDBs bool) *TopQueriesPanel {
	p := new(TopQueriesPanel{
		app:         app,
		conn:        sc,
		dbName:      dbName,
		topIdx:      tqDefaultTopIdx,
		allDBs:      allDBs,
		grid:        newTQGrid(app),
		details:     newTQGrid(app),
		chartSplit:  layout.NewStackSplitter("─── Statements ─── " + layout.ResizeHint),
		detailSplit: layout.NewStackSplitter("─── The selected statement ───"),
	})
	p.chartSplit.SetRatio(0.35)
	p.detailSplit.SetRatio(0.6)
	// The splitter bars are the next row down from both grids' last row.
	p.grid.SetFrameBottom(true)
	p.grid.SetRowNumbers(true)
	// A row change refills the details pane — never the ranking grid itself,
	// whose SetData from its own OnSelectRow would undo the move (the
	// redrawGrid rule).
	p.grid.OnSelectRow = func(int) { p.showDetails() }
	p.grid.OnShowValue = p.showValue
	p.buildTools()
	p.initRegions()
	return p
}

// newTQGrid builds one of the panel's grids, flush in the panel frame
// (docs/ui-rules.md § Panels).
func newTQGrid(app *App) *controls.DataGrid {
	g := controls.NewDataGrid()
	g.SetCellCursor(true)
	g.SetFrameEdges(true, true)
	g.SetStatusStyle(theme.StyleGridStatus)
	g.SetAutoAlign(listAutoAlign)
	g.OnCopyRequest = app.copyWithStatus
	g.SetMaxCellWidth(app.cfg.MaxCellLength + 2)
	return g
}

// showValue is the ranking grid's Show Value: the Query column opens the
// statement as pg_stat_statements holds it, highlighted in a panel of its
// own, not the cell, which is flattened onto one line — where a "-- comment"
// would swallow the rest (gossms's QueryStorePanel.showValue). Every other
// cell is left to the grid's popup.
func (p *TopQueriesPanel) showValue(_ int, column, _ string) bool {
	st := p.selected()
	if column != tqQueryColumn || st == nil || st.Query == "" {
		return false
	}
	return p.app.openValuePanel("Query "+strconv.FormatInt(st.QueryID, 10), format.LangSQL, st.Query)
}

// order is the ranking selected.
func (p *TopQueriesPanel) order() tqOrder { return tqOrders[p.orderIdx] }

// viewTitle names the ranking for the header (gossms's
// QueryStorePanel.viewTitle, which names the report).
func (p *TopQueriesPanel) viewTitle() string { return "Statements by " + lowerFirst(p.order().label) }

// Title returns the panel's tab title (Panel interface).
func (p *TopQueriesPanel) Title() string { return "Top Queries — " + p.dbName }

// SetActive marks this panel focused (Activatable interface). Leaving it
// retires the choices of a menu still open over it.
func (p *TopQueriesPanel) SetActive(v bool) {
	if p.active && !v {
		p.choices.invalidate()
	}
	p.active = v
	p.regions.Focus(v)
}

// initRegions composes the panel (gossms's QueryStorePanel.initRegions).
func (p *TopQueriesPanel) initRegions() {
	report, details := &containers.ReportNode{Child: p.grid}, &containers.ReportNode{Child: p.details}
	p.chartRegion = &containers.ReportNode{Paint: func(s tcell.Screen, _ core.Rect) { p.drawChart(s) }}
	p.header.Title = true
	busy := func() bool { return p.busy }
	p.regions = containers.NewReportRegions(&containers.ReportNode{
		Rows: 1, First: &containers.ReportNode{Child: &p.header},
		Second: &containers.ReportNode{
			Rows: 1, First: &containers.ReportNode{Tools: &p.sel, Menu: p.app.contextMenu, Disabled: busy},
			Second: &containers.ReportNode{
				Rows: 1, First: &containers.ReportNode{Tools: &p.acts, Menu: p.app.contextMenu, Disabled: busy},
				Second: &containers.ReportNode{Splitter: p.chartSplit, First: p.chartRegion,
					Second: &containers.ReportNode{Splitter: p.detailSplit, First: report, Second: details}},
			},
		},
	}, containers.ReportStop[tqFocus]{ID: tqFocusReport, Node: report},
		containers.ReportStop[tqFocus]{ID: tqFocusDetails, Node: details})
	p.regions.BeforeKey = p.handleReportKey
	p.regions.Wrap = p.app.explorerHidden
}

// Close cancels any read or EXPLAIN still out (layout.Disposable); the
// connection is Object Explorer's.
func (p *TopQueriesPanel) Close() {
	if p.stopSampler != nil {
		p.stopSampler()
	}
	p.choices = tqChoices{}
	p.read.Cancel()
	p.plan.Cancel()
}

// SetBounds positions the panel: the header and the two toolbar rows, then
// the chart and the two grids either side of the splitters.
func (p *TopQueriesPanel) SetBounds(x, y, w, h int) {
	p.regions.SetBounds(x, y, w, h)
	p.rect = p.regions.Bounds()
}

// Draw renders the panel (Panel interface).
func (p *TopQueriesPanel) Draw(s tcell.Screen) {
	p.DrawContent(s)
	p.DrawOverlay(s)
}

// DrawContent is Draw without the overlays (layout.LayeredPanel).
func (p *TopQueriesPanel) DrawContent(s tcell.Screen) {
	p.header.Left = "Top Queries — " + p.viewTitle()
	p.header.Active = p.active
	// Every selector is labelled with what it points at, so the labels are
	// refreshed before each draw, which lays the rows out again (gossms's
	// QueryStorePanel.DrawContent).
	p.refreshToolLabels()
	p.regions.DrawContent(s)
}

// DrawOverlay draws the grids' popups, last, over both grids: a cell menu or
// value popup is drawn outside the grid's own rect.
func (p *TopQueriesPanel) DrawOverlay(s tcell.Screen) { p.regions.DrawOverlay(s) }

// drawChart plots the ranking, tallest first as read, or the selected
// statement's history in its place. Bars beyond the pane's height are dropped
// by BarChart itself; with nothing to plot the panel says so instead of
// drawing an empty axis, which reads as "it did nothing".
func (p *TopQueriesPanel) drawChart(s tcell.Screen) {
	panel := charts.Panel{Clear: true}
	if p.seriesMode {
		panel.Title = "Statement history"
		if p.series.queryID != 0 {
			panel.Title = fmt.Sprintf("Query %d — %s, per interval", p.series.queryID, lowerFirst(p.order().unit))
		}
		if p.series.empty() {
			panel.Message = p.series.note
		} else {
			panel.Plot = p.series.chart().DrawHit
		}
	} else {
		panel.Title = "Top statements by " + lowerFirst(p.order().label) + " — " + p.order().unit
		p.barBuf = tqBars(p.barBuf, p.rows, p.order(), theme.Active().ChartCyan)
		if len(p.barBuf) == 0 {
			panel.Message = "Nothing to plot"
		} else {
			panel.Content = (charts.BarChart{Bars: p.barBuf, ShowValues: true}).Draw
		}
	}
	panel.Draw(s, p.chartRegion.Bounds())
}

// refreshSeries rebuilds the history chart for the selected statement, when
// it is shown; from memory, so every cursor move and read may call it.
func (p *TopQueriesPanel) refreshSeries() {
	if !p.seriesMode {
		return
	}
	st := p.selected()
	if st == nil {
		p.series = tqSeries{note: "Select a statement in the ranking below to plot its history"}
		return
	}
	p.series = p.hist.series(st, p.order(), tqWindows[p.windowIdx].back)
}

// tqBarLabelWidth caps a bar's label: its rank and the statement's start.
const tqBarLabelWidth = 28

// tqBars renders rows as chart bars under order, dropping the ones with
// nothing to plot (a zero bar still takes a chart row). buf is reused.
func tqBars(buf []charts.Bar, rows []*pgmo.StatementStats, o tqOrder, color tcell.Color) []charts.Bar {
	out := buf[:0]
	for i, st := range rows {
		v := o.value(st)
		if v <= 0 {
			continue
		}
		rank := strconv.Itoa(i + 1)
		out = append(out, charts.Bar{
			Label: core.Truncate(rank+" "+tqQueryCell(st), tqBarLabelWidth),
			Short: rank,
			Value: v,
			Color: color,
		})
	}
	return out
}

// tqMillis is d in milliseconds, pg_stat_statements' own unit.
func tqMillis(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// tqMs formats d as milliseconds with two decimals, the grid's time unit.
func tqMs(d time.Duration) string { return strconv.FormatFloat(tqMillis(d), 'f', 2, 64) }

// tqCount formats a counter with thousands separators.
func tqCount(n int64) string { return core.FormatThousands(n) }

// lowerFirst lowercases s's first letter, for a label inside a sentence.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]|0x20) + s[1:]
}

// tqQueryID is a statement's query id, or a dash where the server withheld
// it.
func tqQueryID(st *pgmo.StatementStats) string {
	if st.DetailsHidden {
		return "—"
	}
	return strconv.FormatInt(st.QueryID, 10)
}

// tqHiddenText stands for a statement whose text the server withheld.
const tqHiddenText = "(another role's statement: needs that role's privileges or pg_read_all_stats)"

// tqQueryCell is the statement on one line, or what stands for it.
func tqQueryCell(st *pgmo.StatementStats) string {
	if st.DetailsHidden {
		return tqHiddenText
	}
	return oneLine(st.Query)
}

// tqScope names whose statements the ranking lists.
func (p *TopQueriesPanel) tqScope() string {
	if p.allDBs {
		return "every database"
	}
	return fmt.Sprintf("database %s", p.dbName)
}
