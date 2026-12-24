package tui

import (
	"context"
	"errors"
	"fmt"
	"github.com/radix29/pgms/internal/tui/dashboard"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// detail_browser.go is Object Explorer Details (P8.4c), gossms's
// detail_browser.go at 765e0891e2a3: the always-present panel showing the
// selected Object Explorer node — a folder as a list of its objects, an
// object as a Property/Value record. What the pane fetches is in
// detail_browser_runs.go and detail_browser_loaders.go; its column sort,
// drill-down and Group by Schema views have files of their own.
//
// Its size columns and chart strip (P8.4c2) are detail_browser_backfill.go
// and detail_browser_charts.go. Left for later phases: the cell menu's
// Delete (P8.7, gossms's detail_browser_ops.go).

// DetailBrowser shows details of the selected Object Explorer node — a Panel
// wrapping controls.DataGrid with a title bar and the loading logic.
type DetailBrowser struct {
	// frame places the title bar, which an embedded browser omits, above
	// the body (detailBody).
	frame *layout.TitleFrame
	title string
	// tabTitle is the fixed tab label; loadedAt the shown result's read time.
	tabTitle string
	loadedAt time.Time
	grid     *controls.DataGrid
	active   bool

	// OnRefresh runs on a click of the title bar's refresh button. Nil makes
	// the button a no-op.
	OnRefresh func()

	// OnRowEnter opens the selected row's child after the grid declines plain
	// Enter, as a double-click does (gossms 8032d32); false when the row
	// names none.
	OnRowEnter func(row int) bool

	// header is the title bar with the refresh button; it owns the button's
	// geometry and click.
	header *controls.HeaderBar

	// dragZone is what claimed the current gesture's press — the grid, or the
	// panel itself (the refresh button) — and the rest of the gesture goes
	// there until release (the mouseDragging idiom), so a grid drag released
	// over the title bar can't leave the grid latched.
	dragZone core.Gesture[dbDragZone]

	// currentNode is the node ShowNodeDetails last displayed, so Invalidate can
	// tell whether to refetch immediately or just drop the cache entry.
	currentNode *explorerNode

	// invalidationDepth counts the batchInvalidations open around a write's
	// completion; while it is above zero a refetch of the node on screen is
	// recorded in invalidatedNode and run once, as the last batch ends
	// (gossms 7a4eea0): a REINDEX's own Invalidate and its index folder's
	// reload would otherwise read the composite twice.
	invalidationDepth int
	invalidatedNode   *explorerNode

	// cache holds the last successful fetch per node, so reselecting a node
	// already shown doesn't re-hit the network. Only a Refresh or a fresh node
	// forces a refetch (a folder reload replaces its children with new
	// *explorerNode values, which miss the cache). Final results only.
	cache map[*explorerNode]*detailResult

	// childCache is cache for the folders an object view or a role's pages
	// list, owned here so it outlives one object's pane; embeddedFolders are
	// the folder nodes each object's pane built, by the object's node, so
	// coming back to it hits childCache. Both go with the owner (Forget,
	// PurgeConn).
	childCache      map[*explorerNode]*detailResult
	embeddedFolders map[*explorerNode]map[nodeKey]*explorerNode

	// rowRevision counts the grid's row replacements and reorders
	// (dismissRowMenu): a row action or a pending drill taken under an older
	// one is stale.
	rowRevision uint64

	// rowObjs is the object each loader row describes, in the loader's
	// order (see detailResult.objs); rowObject maps a grid row to it through
	// the grid's native order. Empty for a view whose rows are not objects.
	// Every path that changes the display resets it, so it never describes
	// the previous node's rows.
	rowObjs []nodeData

	// rowObjsNode is the node rowObjs was installed for: the drill-down
	// trusts rowObjs only for that node, and P8.7's Delete refuses when
	// it is not currentNode, so a reset missed on some new path costs the
	// action, not a DROP of the previous node's objects.
	rowObjsNode *explorerNode

	// charts are the composition bars drawn under the grid for the node on
	// screen (detail_browser_charts.go). Reset like rowObjs.
	charts []detailChart

	// tooltip is the chart readout pinned by the last click on the strip,
	// nil when none shows — see detail_browser_charts.go.
	tooltip *charts.Pin

	// sorts remembers the order picked (by column name, the grid's GridSort)
	// for every node, so reselecting one and a Refresh keep it. Keyed by what
	// the node stands for, not its pointer: a folder reload replaces its
	// children with new nodes, and the sort carries over to them. The entries
	// go with their connection (PurgeConn).
	sorts map[nodeSortKey]controls.GridSort

	// base is the list view on screen as its loader handed it over; nil cols
	// while nothing sortable shows (an error, a Refresh still loading).
	base detailRows

	// reload is the node being refetched by a Refresh of the node on screen:
	// the first rows it shows keep the retained grid's view (showRows). The
	// grid's RowKey binding to the old rows stays readable while it loads.
	reload *explorerNode

	// run is the fetch lifecycle: which run's result is still wanted, and the
	// cancel that stops a superseded one's reads.
	run detailRuns

	// objectPane is the object view of a node whose type has one
	// (detail_browser_object_pane.go): a definition in place of the grid,
	// or a summary over a tab per folder and an embedded browser. nil
	// otherwise.
	objectPane *objectDetailPane

	// principalPane is a role's tabbed Details (detail_browser_principal.go)
	// in place of the grid; nil otherwise.
	principalPane *principalDetailPane

	// embedded marks the browser a composite's objectPane lists the
	// selected folder in: no title bar, no object view of its own, and a
	// double-click drills through the live tree's folder
	// (detail_browser_drill.go).
	embedded bool

	// discardMouseGesture swallows the rest of a press held while the
	// object view came or went: the part that took it is gone.
	discardMouseGesture bool

	// folderPrefix and icons are the palette's GridFolderPrefix and the
	// Details icon style the columns were last measured with
	// (refreshDecoration); detailIcons, when set, recomputes the icon style
	// at each draw.
	folderPrefix string
	icons        config.IconStyle
	detailIcons  func() config.IconStyle
}

// detailResult is a cached or in-flight-result payload for one node.
type detailResult struct {
	cols []string
	rows [][]string
	// objs identifies the object each row describes, for views whose rows
	// are objects: what the drill-down matches a tree child by, since a row is
	// [][]string and its Name cell only a rendering. nil elsewhere.
	objs []nodeData
	// charts are the composition bars drawn under the grid, empty for every
	// view but a database's record.
	charts []detailChart
	// fill is a list view's slow columns, still "…" in rows: the fetch
	// shows the rows, runs it, and caches the result once it has landed
	// (detail_browser_backfill.go). Never set on a cached result.
	fill *detailFill
	// usage reads a database record's size and chart strip, its last row
	// "…" until they land (postUsage). Never set on a cached result.
	usage func(ctx context.Context) databaseUsage
	// definition is an object view's text (objectDetailConfig): the
	// definition, or why it could not be read.
	definition string
	// properties are a composite's metrics (objectDetailConfig.summary).
	properties [][]string
	err        error

	// note, when set, ends the grid's status line: what a list cannot show
	// (usedByGap).
	note string

	// uncacheable marks a result cut short — a timeout, a transient
	// failure, a role page with Unavailable rows — that is shown but not
	// cached, so the next visit reads again (cacheIfCurrent).
	uncacheable bool

	// at is when the read landed: the title's refresh time.
	at time.Time
}

// stamp is the read time, set the first time the result is shown.
func (r *detailResult) stamp() time.Time {
	if r.at.IsZero() {
		r.at = time.Now()
	}
	return r.at
}

// snapshot gives the UI loop an independently owned result with its read time
// fixed before publication. The loader goroutine must not share the at field
// with applyResult, which stamps results on the UI loop.
func (r *detailResult) snapshot() *detailResult {
	snapshot := *r
	if snapshot.at.IsZero() {
		snapshot.at = time.Now()
	}
	return &snapshot
}

// detailTitlePrefix is the panel's title, and its tab's, before a node is
// named in it.
const detailTitlePrefix = "Object Explorer Details"

// NewDetailBrowser creates a detail browser.
func NewDetailBrowser() *DetailBrowser {
	grid := controls.NewDataGrid()
	grid.SetCellCursor(true)
	grid.SetFrameEdges(true, true) // flush in the panel frame: docs/ui-rules.md § Panels
	grid.SetLeadingSeparator(theme.Active().ShowGridLeadingSeparator)
	grid.SetTrailingSeparator(theme.Active().ShowGridTrailingSeparator)
	// Numeric columns right-align.
	grid.SetAutoAlign(listAutoAlign)
	db := new(DetailBrowser{
		title: detailTitlePrefix, tabTitle: detailTitlePrefix,
		grid:  grid,
		cache: make(map[*explorerNode]*detailResult),
		sorts: make(map[nodeSortKey]controls.GridSort),
		run:   detailRuns{pending: make(map[*explorerNode]int)},

		childCache:      make(map[*explorerNode]*detailResult),
		embeddedFolders: make(map[*explorerNode]map[nodeKey]*explorerNode),
	})
	db.frame = layout.NewTitleFrame(detailBody{db})
	db.header = newRefreshHeader(func() {
		if db.OnRefresh != nil {
			db.OnRefresh()
		}
	})
	db.frame.SetHeader(db.header)
	// Here, not in App.newDetailBrowser: sorting is the pane's own, needing no
	// app. The grid sorts; the pane only remembers the order per node, and
	// withholds sorting while a Refresh's old rows wait under "Loading...".
	grid.CanSort = func() bool { return db.base.cols != nil }
	grid.OnSourceChanging = db.dismissRowMenu
	grid.OnSortChanged = func(order controls.GridSort) {
		if db.currentNode != nil {
			db.sorts[sortKeyOf(db.currentNode)] = order
		}
	}
	db.showEmpty()
	return db
}

// listAutoAlign right-aligns a list view's numeric columns; a Property/Value
// record keeps every value left, as a mixed column of text and figures reads
// best.
func listAutoAlign(columns []string) func(cell string) controls.CellClass {
	if isPropertyValueColumns(columns) {
		return nil
	}
	return controls.ClassifyTextCell
}

// Title returns the fixed tab label (Panel interface); the panel's own title
// is the connection caption (detailTitle).
func (db *DetailBrowser) Title() string { return db.tabTitle }

// refreshButtonLabel is drawn at the right end of the title bar and
// clicking it runs OnRefresh.
const refreshButtonLabel = "[⟳]"

// SetBounds positions the panel, reserving the first row for the title bar
// and its right-aligned refresh button; an embedded browser has neither.
func (db *DetailBrowser) SetBounds(x, y, w, h int) { db.frame.SetBounds(x, y, w, h) }

// Bounds is the whole panel, title bar included.
func (db *DetailBrowser) Bounds() core.Rect { return db.frame.Bounds() }

// Focus and Focused make an embedded browser a focus stop of its pane
// (core.Focusable): SetActive under the name containers call.
func (db *DetailBrowser) Focus(v bool)  { db.SetActive(v) }
func (db *DetailBrowser) Focused() bool { return db.active }

// setEmbedded marks a browser hosted inside another one's detail pane, which
// omits the title bar and its refresh button.
func (db *DetailBrowser) setEmbedded(on bool) {
	db.embedded = on
	db.frame.SetTitleRow(!on)
}

// refreshButton is the title bar's refresh button as last placed; zero while
// the title row is hidden or too narrow for it.
func (db *DetailBrowser) refreshButton() core.Rect {
	if db.embedded {
		return core.Rect{}
	}
	return db.header.ActionRect()
}

// detailBody is the browser below its title bar: the grid and chart strip,
// or the object view in their place.
type detailBody struct{ db *DetailBrowser }

func (b detailBody) SetBounds(x, y, w, h int)   { b.db.layout() }
func (b detailBody) Draw(s tcell.Screen)        { b.db.drawBody(s) }
func (b detailBody) DrawOverlay(s tcell.Screen) { b.db.drawBodyOverlay(s) }

// SetActive marks this panel focused: the title bar's colour, and the
// grid's own, so the cursor's row draws as a selection rather than in the
// alternating-row grey an inactive grid falls back to.
func (db *DetailBrowser) SetActive(v bool) {
	if p := db.objectPane; !v && p != nil && p.summary != nil {
		p.summary.CancelMouseDrag()
	}
	db.active = v
	db.grid.Focus(v)
	if db.objectPane != nil {
		db.objectPane.focus()
	}
	if db.principalPane != nil {
		db.grid.Focus(false)
		db.syncPrincipalPane()
	}
}

// close stops whatever the browser is loading, an embedded one's included:
// for a composite's child leaving with its pane.
func (db *DetailBrowser) close() {
	db.invalidatedNode = nil
	db.run.supersede()
	if db.principalPane != nil {
		db.principalPane.close()
		db.principalPane = nil
	}
	if p := db.objectPane; p != nil {
		p.child.close()
	}
}

// Closable reports false: Object Explorer Details is a fixed, always-present
// panel, so the tab bar's [x] and Ctrl+W can't close it.
func (db *DetailBrowser) Closable() bool { return false }

// ShowNodeDetails loads detail data for node asynchronously: every fetch is a
// network round trip and this fires on every tree-selection change, so running
// it inline would freeze the app on each arrow key against a slow server. A
// node already shown is served from cache. Nil-safe like Invalidate.
//
// Whatever was in flight is cancelled first: this call supersedes it, same
// node or not.
func (db *DetailBrowser) ShowNodeDetails(app *App, node *explorerNode) {
	if db == nil || app.wake.Closed() {
		return
	}
	db.run.supersede()
	db.invalidatedNode = nil
	prev := db.currentNode
	db.currentNode = node
	if db.preparePrincipalPane(app, node) {
		db.title = detailTitle(app, node)
		db.syncPrincipalPane()
		db.principalPane.activate(db.principalPane.group.ActiveIndex())
		return
	}
	db.prepareObjectPane(app, node)
	db.reload = nil
	if prev != node {
		// Another node's view: nothing of it (cursor, scroll, widths) carries
		// over, even when its columns are the same.
		db.grid.SetData(nil, nil)
	}
	if order := db.sorts[sortKeyOf(node)]; db.grid.Sort() != order {
		db.grid.SetSort(order)
	}

	if node == nil {
		db.showEmpty()
		return
	}

	db.title = detailTitle(app, node)
	sc := resolveConn(node)

	if node.Retired() || node.Parent != nil && node.Parent.Retired() || !isConnected(sc) {
		// Not showEmpty: that rewrites the title, and this pane is showing a
		// node. Reached when a node outlives its connection's close: a
		// selection change queued behind one, or a write replaced it. File > Disconnect goes to
		// showEmpty (PurgeConn).
		db.resetForNewNode()
		db.grid.SetFillLastColumn(true)
		db.grid.SetData(propertyValueColumns, [][]string{{"Status", "Not connected"}})
		if db.objectPane != nil {
			db.objectPane.setStatus("-- Not connected.", "Not connected")
		}
		return
	}

	if cached, ok := db.cache[node]; ok {
		db.applyResult(cached)
		return
	}

	// A different node's rows must not stay on screen under "Loading...": the
	// fetch can take childFetchTimeout, and until it lands a double-click
	// would drill from those rows into this node. A Refresh of the node on
	// screen keeps its rows but not their objects, as nothing pins which of
	// them the reload removes.
	if prev == node {
		db.reload = node
	}
	db.resetForNewNode()
	if prev != node {
		db.grid.SetFillLastColumn(false)
	}
	db.grid.SetStatus("Loading...")
	ctx, seq := db.run.begin(sc.Server.Context(), node)
	db.fetch(ctx, app, sc, node, seq)
}

// isConnected reports whether sc is an open connection; nil-safe.
func isConnected(sc *dbconn.ServerConn) bool { return sc != nil && sc.IsOpen() }

// showEmpty resets the panel to its nothing-selected state.
func (db *DetailBrowser) showEmpty() {
	db.preparePrincipalPane(nil, nil)
	db.prepareObjectPane(nil, nil)
	db.title = detailTitlePrefix
	db.grid.SetFillLastColumn(false)
	db.grid.SetData([]string{"Name", "Type"}, nil)
	db.resetForNewNode()
}

// resetForNewNode drops everything that described the node leaving the
// screen. applyResult and postPartial reset the same fields by installing new
// ones; every path that installs none (showEmpty, and the "Not connected" and
// loading branches of ShowNodeDetails) calls this instead.
//
// setCharts, not `db.charts = nil`: it also re-splits the panel, giving the
// grid the rows the strip held, and drops the pinned tooltip, which nothing
// else clears.
func (db *DetailBrowser) resetForNewNode() {
	db.loadedAt = time.Time{}
	db.rowObjs, db.rowObjsNode = nil, nil
	db.clearRows()
	db.setCharts(nil)
}

// applyResult renders a completed (cached or freshly finished) result.
func (db *DetailBrowser) applyResult(r *detailResult) {
	db.loadedAt = r.stamp()
	if r.err != nil {
		db.reload = nil
		db.setRowObjects(nil, nil)
		db.clearRows()
		db.setCharts(nil)
		db.grid.SetError(displayError(r.err))
		if db.objectPane != nil {
			db.objectPane.setStatus(definitionErrorText(r.err), displayError(r.err).Error())
		}
		return
	}
	if p := db.objectPane; p != nil && p.tabs == nil {
		db.resetForNewNode()
		p.setDefinition(r.definition)
		return
	}
	db.setCharts(r.charts)
	db.showRows(r.cols, r.rows, r.objs)
	if r.note != "" {
		db.grid.SetStatus(db.grid.Status() + " | " + r.note)
	}
	if db.objectPane != nil {
		db.objectPane.setResult(r)
	}
}

// setCharts installs the chart strip for what is now on screen and re-splits
// the panel: the strip's presence decides the grid's height, and the two are
// set together so a repaint never draws a grid over it.
func (db *DetailBrowser) setCharts(c []detailChart) {
	db.charts = c
	db.layout()
}

// setRowObjects installs the row-to-object mapping for what is now on screen,
// and refuses one that does not line up with the rows: a mapping one short
// would drill (and, from P8.7, delete) the *next* row's object. Losing the
// mapping is the safe failure.
func (db *DetailBrowser) setRowObjects(rows [][]string, objs []nodeData) {
	if len(objs) != len(rows) {
		db.rowObjs, db.rowObjsNode = nil, nil
		return
	}
	db.rowObjs, db.rowObjsNode = objs, db.currentNode
}

// rowObject is the object grid row row describes, through the grid's native
// order; ok false when the row stands for none or the objects are another
// node's.
func (db *DetailBrowser) rowObject(row int) (nodeData, bool) {
	index := db.grid.SourceRow(row)
	if db.rowObjsNode != db.currentNode || index < 0 || index >= len(db.rowObjs) {
		return nodeData{}, false
	}
	return db.rowObjs[index], true
}

// propertyValueColumns are a single-record detail view's columns.
var propertyValueColumns = []string{"Property", "Value"}

// isPropertyValueColumns reports whether cols is the Property/Value shape of
// a single-record detail view rather than a list of rows, which decides
// whether the Value column stretches to fill the panel.
func isPropertyValueColumns(cols []string) bool {
	return len(cols) == 2 && cols[0] == "Property" && cols[1] == "Value"
}

// Retitle re-reads the title when node is the one shown: its connection's
// profile was renamed or removed. Nil-safe like Invalidate.
func (db *DetailBrowser) Retitle(app *App, node *explorerNode) {
	if db == nil || node == nil || db.currentNode != node {
		return
	}
	db.title = detailTitle(app, node)
}

// detailTitle names node after the shared connection caption (profile or
// address, with the release); a server root is the caption alone, as its
// identity is not repeated.
func detailTitle(app *App, node *explorerNode) string {
	prefix := detailTitlePrefix
	if sc := resolveConn(node); sc != nil {
		prefix = dashboard.ConnectionTitle(connectionHeader(app, sc))
		if node.Parent == nil && node.data.Type == NodeServer {
			return prefix
		}
	}
	return fmt.Sprintf("%s — %s", prefix, node.label)
}

// displayError is err as a pane shows it in place of content: a permission
// refusal as the server's own sentence ("permission denied for table t")
// rather than the wrapped string pgmo returns; any other failure keeps its
// full text, because a truncated read reported as a permissions problem
// sends the user after the wrong thing.
func displayError(err error) error {
	if pe, ok := pgmo.AsPgError(err); ok && pgmo.IsPermissionDenied(err) {
		return errors.New(pe.Message)
	}
	return err
}

// Invalidate drops any cached detail data for node, so every Refresh action
// reaches the Details pane and not just the tree. A node on screen is
// refetched at once rather than on reselect. Nil-safe.
//
// What node stands for decides, not its pointer: the folder nodes an object
// view or a role's pages cache under are the pane's own, not the tree's. An
// object with such a view takes its folders with it, on screen or not, and a
// change to one of them its summary (a column dropped, an index's size).
func (db *DetailBrowser) Invalidate(app *App, node *explorerNode) {
	if db == nil || node == nil {
		return
	}
	sc, key := resolveConn(node), node.data.key()
	ownsFolders := objectDetailEnabled(node.data.Type)
	var owner *nodeKey
	if p := node.Parent; !ownsFolders && p != nil && isContainerNode(node.data.Type) && objectDetailEnabled(p.data.Type) {
		owner = new(p.data.key())
	}
	db.InvalidateWhere(app, func(n *explorerNode) bool {
		if resolveConn(n) != sc {
			return false
		}
		k := n.data.key()
		return k == key || owner != nil && k == *owner ||
			ownsFolders && n.Parent != nil && n.Parent.data.key() == key ||
			schemaDetailDependsOn(n, node.data)
	})
}

// InvalidateWhere drops every cached and pending entry whose node matches,
// and refetches the one on screen: Invalidate for a change that stales a
// class of nodes.
//
// The predicate runs over cached nodes and over currentNode separately: a
// node whose fetch failed or is in flight has no cache entry and is still
// the one on screen.
func (db *DetailBrowser) InvalidateWhere(app *App, match func(*explorerNode) bool) {
	if db == nil {
		return
	}
	db.batchInvalidations(app, func() { db.invalidateWhere(app, match) })
}

func (db *DetailBrowser) invalidateWhere(app *App, match func(*explorerNode) bool) {
	if !db.embedded {
		app.explorer.staleDetailFolders(match)
	}
	// A composite whose folder changed refetches too, for its metrics.
	folderChanged := false
	if p := db.objectPane; p != nil {
		if folderChanged = p.matches(match); folderChanged {
			p.cancelDrill()
		}
		p.child.invalidateWhere(app, match)
	}
	// A role's pages: those match takes reload (ShowNodeDetails below).
	if p := db.principalPane; p != nil {
		folderChanged = p.invalidate(match) || folderChanged
	}
	for node := range db.cache {
		if match(node) {
			delete(db.cache, node)
			db.run.forget(node)
		}
	}
	for node := range db.childCache {
		if match(node) {
			delete(db.childCache, node)
		}
	}
	for node := range db.run.pending {
		if match(node) {
			db.run.forget(node)
		}
	}
	if cur := db.currentNode; cur != nil && (match(cur) || folderChanged) {
		// A drill waiting on a row of the list being replaced is stale.
		if h := app.explorer.drill; h != nil && h.source == db {
			app.explorer.drill = nil
		}
		delete(db.cache, cur)
		db.run.forget(cur)
		db.refetchInvalidated(app, cur)
	}
}

// refetchInvalidated shows node again, read afresh — or, inside
// batchInvalidations, once the batch ends.
func (db *DetailBrowser) refetchInvalidated(app *App, node *explorerNode) {
	if db.invalidationDepth > 0 {
		db.invalidatedNode = node
		return
	}
	db.ShowNodeDetails(app, node)
}

// batchInvalidations runs action, whose Invalidate and InvalidateWhere
// calls (a tree reload's included) refetch the node on screen, and a
// composite's embedded folder, at most once each, after it. Nil-safe:
// action runs anyway.
func (db *DetailBrowser) batchInvalidations(app *App, action func()) {
	if db == nil {
		action()
		return
	}
	db.invalidationDepth++
	// The pane action shows may not be the one it ends on: the child its
	// first invalidation saw is the one whose batch is closed.
	var child *DetailBrowser
	if p := db.objectPane; p != nil {
		child = p.child
		child.invalidationDepth++
	}
	defer func() {
		if child != nil {
			child.endInvalidations(app)
		}
		db.endInvalidations(app)
	}()
	action()
}

// endInvalidations closes one batchInvalidations level, running the
// refetch it held back when it is the last and the node is still shown.
func (db *DetailBrowser) endInvalidations(app *App) {
	db.invalidationDepth--
	if db.invalidationDepth != 0 {
		return
	}
	node := db.invalidatedNode
	db.invalidatedNode = nil
	if node != nil && db.currentNode == node {
		db.ShowNodeDetails(app, node)
	}
}

// Forget drops every cached and pending entry for nodes that have left the
// tree (the tree's OnRelease, set in NewObjectExplorer, calls it for the
// nodes a Reload replaced or a disconnect removed), so neither map holds
// them alive until the connection closes. Nothing is refetched: a node on
// screen that is among them is detached at once, as the selection the tree
// makes next may be a "Loading..." row, which shows nothing. Nil-safe.
func (db *DetailBrowser) Forget(nodes []*explorerNode) {
	if db == nil {
		return
	}
	for _, n := range nodes {
		if db.run.node == n {
			db.run.stop()
		}
		delete(db.cache, n)
		db.run.forget(n)
		// The folders its view listed go with it.
		for _, folder := range db.embeddedFolders[n] {
			delete(db.childCache, folder)
		}
		delete(db.embeddedFolders, n)
		if db.currentNode == n {
			db.run.supersede()
			db.currentNode = nil
			db.showEmpty()
		}
	}
}

// RefreshCurrent re-fetches whatever node the panel is showing, independently
// of the tree's selection — what the title bar's refresh button runs.
// Nil-safe.
func (db *DetailBrowser) RefreshCurrent(app *App) {
	if db == nil || db.currentNode == nil {
		return
	}
	db.Invalidate(app, db.currentNode)
}

// PurgeConn drops every cached and pending entry belonging to sc, whose nodes
// are about to leave the tree, so neither map holds a disconnected server's
// nodes and rows for the session's life. Nil-safe.
func (db *DetailBrowser) PurgeConn(sc *dbconn.ServerConn) {
	if db == nil {
		return
	}
	if p := db.objectPane; p != nil {
		p.child.PurgeConn(sc)
	}
	// supersede, not stop: the run belongs to a connection being torn down,
	// so its result has nowhere to go and must not stay current.
	if db.run.node != nil && resolveConn(db.run.node) == sc {
		db.run.supersede()
	}
	for node := range db.cache {
		if resolveConn(node) == sc {
			delete(db.cache, node)
		}
	}
	for node := range db.childCache {
		if resolveConn(node) == sc {
			delete(db.childCache, node)
		}
	}
	for owner := range db.embeddedFolders {
		if resolveConn(owner) == sc {
			delete(db.embeddedFolders, owner)
		}
	}
	for k := range db.sorts {
		if k.conn == sc {
			delete(db.sorts, k)
		}
	}
	for node := range db.run.pending {
		if resolveConn(node) == sc {
			db.run.forget(node)
		}
	}
	if db.currentNode != nil && resolveConn(db.currentNode) == sc {
		// Disconnecting the last server empties the tree and fires no
		// OnSelect, so nothing else repaints the grid and it keeps showing the
		// disconnected server's rows.
		db.currentNode = nil
		db.run.supersede()
		db.showEmpty()
	}
}

// Draw renders the title bar (none when embedded), the data grid and the
// chart strip, or the object view in their place.
func (db *DetailBrowser) Draw(s tcell.Screen) {
	db.DrawContent(s)
	db.DrawOverlay(s)
}

// DrawContent is Draw without the overlays (layout.LayeredPanel).
func (db *DetailBrowser) DrawContent(s tcell.Screen) {
	if db.principalPane != nil {
		db.syncPrincipalPane()
		db.principalPane.group.DrawContent(s)
		return
	}
	if !db.embedded {
		db.syncTitleBar()
	}
	db.frame.DrawContent(s, "")
}

// drawBody draws the grid and the chart strip, or the object view in their
// place, clipped to the frame's body.
func (db *DetailBrowser) drawBody(s tcell.Screen) {
	db.refreshDecoration()
	if db.objectPane != nil {
		db.objectPane.draw(s)
		return
	}
	db.grid.SetLeadingSeparator(theme.Active().ShowGridLeadingSeparator)
	db.grid.SetTrailingSeparator(theme.Active().ShowGridTrailingSeparator)
	db.grid.Draw(s)
	db.drawCharts(s)
}

// DrawOverlay draws the object view's popups, or the chart readout and the
// grid's.
func (db *DetailBrowser) DrawOverlay(s tcell.Screen) {
	if db.principalPane != nil {
		db.principalPane.group.DrawOverlay(s)
		return
	}
	db.frame.DrawOverlay(s)
}

// drawBodyOverlay draws the object view's popups (its focused part's: the
// folder tabs' child grid's cell menu or value viewer), else the chart
// readout, then the grid's.
func (db *DetailBrowser) drawBodyOverlay(s tcell.Screen) {
	if p := db.objectPane; p != nil {
		p.focusGroup.DrawOverlay(s)
		return
	}
	db.drawChartTooltip(s)
	// After the strip: the grid's "Show Value" viewer and cell menu open over
	// the whole panel, chart rows included.
	db.grid.DrawOverlay(s)
}

// HandleKey closes a pinned chart readout on Escape, refreshes on F5 and
// otherwise delegates to the data grid. Escape is claimed only while a box is
// showing: with none it belongs to whatever the panel is inside.
func (db *DetailBrowser) HandleKey(ev *tcell.EventKey) bool {
	if p := db.principalPane; p != nil {
		db.syncPrincipalPane()
		if !p.group.OverlayActive() && ev.Key() == tcell.KeyF5 && db.OnRefresh != nil {
			db.OnRefresh()
			return true
		}
		return p.group.HandleKey(ev)
	}
	if db.objectPane != nil {
		return db.objectPane.handleKey(ev)
	}
	if ev.Key() == tcell.KeyEscape && db.tooltip != nil {
		db.tooltip = nil
		return true
	}
	// Before refusesHiddenRowKey: a refresh acts on the listing, not on a row.
	if !db.grid.OverlayActive() && ev.Key() == tcell.KeyF5 && db.OnRefresh != nil {
		db.OnRefresh()
		return true
	}
	if db.refusesHiddenRowKey() {
		return false
	}
	if db.grid.HandleKey(ev) {
		return true
	}
	if ev.Key() == tcell.KeyEnter && ev.Modifiers() == tcell.ModNone && db.OnRowEnter != nil {
		if row := db.grid.SelectedRow(); row >= 0 {
			return db.OnRowEnter(row)
		}
	}
	return false
}

// gridShowsNoRows reports a grid too short to show a data row — its
// header, separator (or /.. row) and status row take every line (tuikit's
// dataRows is 0) — or one with no width.
func gridShowsNoRows(g *controls.DataGrid) bool {
	r := g.Bounds()
	return r.W <= 0 || r.H <= 3
}

// refusesHiddenRowKey reports a key the grid must not get because it
// shows no data row (gossms f47631a): its selected row is hidden, and the
// key would act on what the user cannot see — Enter open an unseen child,
// Ctrl+Space, Shift+F10 or the Menu key a menu for it. When the /.. row
// still shows, the grid owns the key itself (tuikit's parent-only handling,
// gossms 845b3c9): it focuses the /.. row keeping the data cursor, and Enter
// there opens the parent. An open popup still takes its keys.
func (db *DetailBrowser) refusesHiddenRowKey() bool {
	if db.grid.OverlayActive() || !gridShowsNoRows(db.grid) {
		return false
	}
	r := db.grid.Bounds()
	return !db.grid.ParentRowAt(r.X, r.Y+1)
}

// refreshDecoration re-measures the columns when the palette's folder prefix
// or the Details icon style changed (an Options theme or icon switch): a
// decorated name is wider.
func (db *DetailBrowser) refreshDecoration() {
	prefix, icons := theme.Active().GridFolderPrefix, config.IconStyleNone
	if db.detailIcons != nil {
		icons = db.detailIcons()
	}
	if prefix != db.folderPrefix || icons != db.icons {
		db.folderPrefix, db.icons = prefix, icons
		db.grid.RefreshColumnWidths()
	}
}

// inertParentAt reports a press on a /.. row that leads nowhere (a server
// root's): it does nothing, and does not take the focus from the tree.
func (db *DetailBrowser) inertParentAt(x, y int) bool {
	return db.grid.ParentRowAt(x, y) && db.grid.CanNavigateParent != nil && !db.grid.CanNavigateParent()
}

// dbDragZone names what owns the current mouse gesture.
type dbDragZone int

const (
	dbZoneGrid  dbDragZone = iota
	dbZonePanel            // the panel acted on the press; the rest of the gesture is swallowed
)

// OverlayActive implements layout.OverlayPanel: the grid's cell menu or Show
// Value popup is open, one of an object view's parts' included, so a press
// anywhere on screen reaches it first.
func (db *DetailBrowser) OverlayActive() bool {
	if db.principalPane != nil {
		return db.principalPane.group.OverlayActive()
	}
	if p := db.objectPane; p != nil {
		return p.focusGroup.OverlayActive()
	}
	return db.grid.OverlayActive()
}

// HandleMouse fires OnRefresh for a press on the title bar's refresh button,
// pins or dismisses a chart readout for one on the strip, and delegates the
// rest to the grid.
func (db *DetailBrowser) HandleMouse(ev *tcell.EventMouse) bool {
	if db.discardMouseGesture {
		if ev.Buttons() != tcell.ButtonNone {
			return true
		}
		db.discardMouseGesture = false
		db.dragZone.Release()
	}
	if db.principalPane != nil {
		db.syncPrincipalPane()
		return db.principalPane.group.HandleMouse(ev)
	}
	if db.objectPane != nil {
		return db.objectPane.handleMouse(ev)
	}
	if ev.Buttons() == tcell.ButtonNone {
		// The release reaches the grid wherever it lands, strip and refresh
		// button included, so its latch can't stick.
		db.dragZone.Release()
		return db.grid.HandleMouse(ev)
	}
	// The grid's "Show Value" viewer and cell menu open over the whole
	// panel, chart rows included, so they get first refusal.
	if db.grid.OverlayActive() {
		return db.grid.HandleMouse(ev)
	}
	if zone, held := db.dragZone.Owner(); held {
		// The grid takes every button mid-gesture, the wheel included.
		return zone == dbZonePanel || db.grid.HandleMouse(ev)
	}
	mx, my := ev.Position()
	strip := db.chartsRect()
	if ev.Buttons() == tcell.Button1 {
		// A press elsewhere breaks a /.. double-click in two.
		switch {
		case db.tooltip != nil:
			// A showing box is dismissed by the next click wherever it lands,
			// so one click never both closes a box and opens another.
			db.grid.ResetParentClickPair()
			db.dragZone.Arm(ev, dbZonePanel)
			db.tooltip = nil
			return true
		case strip.Contains(mx, my):
			db.grid.ResetParentClickPair()
			db.dragZone.Arm(ev, dbZonePanel)
			db.tooltip = db.pinChartTooltip(mx, my)
			return true
		case db.frame.HandleHeaderMouse(ev, true):
			// The header ran its refresh action (or refused a disabled one).
			db.grid.ResetParentClickPair()
			db.dragZone.Arm(ev, dbZonePanel)
			return true
		}
		db.dragZone.Arm(ev, dbZoneGrid)
		return db.grid.HandleMouse(ev)
	}
	if strip.Contains(mx, my) {
		// The strip is not the grid: a wheel or right-click on it must not
		// scroll or select behind the charts.
		return true
	}
	return db.grid.HandleMouse(ev)
}

// FocusedClipboardTarget implements core.ClipboardHost: the grid, but only
// while its "Show Value" viewer is open — the one time it holds a selection.
// Otherwise nil, so Ctrl+C in Object Explorer Details leaves the clipboard
// alone rather than copying the cell under the cursor.
func (db *DetailBrowser) FocusedClipboardTarget() core.ClipboardTarget {
	if db.principalPane != nil {
		return db.principalPane.group.FocusedClipboardTarget()
	}
	if p := db.objectPane; p != nil {
		if p.tabs != nil && (p.focusGroup.Selected() == objectChild || p.tabs.OverlayActive()) {
			return p.tabs.FocusedClipboardTarget()
		}
		if p.definition == nil {
			return p.summary.FocusedClipboardTarget()
		}
		if p.definition.Focused() {
			return p.definition
		}
		return nil
	}
	if db.grid.HasSelection() {
		return db.grid
	}
	return nil
}

// newDetailBrowser builds the Object Explorer Details panel wired to this
// app: the title bar's refresh button, the double-click drill-down
// (detail_browser_drill.go) and the cell menu's sort items
// (detail_browser_sort.go).
func (a *App) newDetailBrowser() *DetailBrowser {
	db := NewDetailBrowser()
	db.OnRefresh = func() { db.RefreshCurrent(a) }
	// The /.. row above the data (palettes with GridShowParentRow: MC
	// Retro) opens the node's parent, as the footer's Up does; inert at a
	// server root (gossms 8032d32).
	db.grid.CanNavigateParent = func() bool { return a.detailParent(db) != nil }
	db.grid.OnParentClick = func() {
		if parent := a.detailParent(db); parent != nil {
			a.explorer.tree.Select(parent)
		}
	}
	// A double-click navigates into the row's child node, as in SSMS; a row
	// standing for none shows the clicked cell's value.
	db.grid.OnRowDoubleClick = func(row int) {
		if !a.enterDetailRow(db, row) {
			db.grid.ShowValue()
		}
	}
	// Enter opens the same child; on a row naming none it does nothing.
	db.OnRowEnter = func(row int) bool { return a.enterDetailRow(db, row) }
	// The grid puts its own Sort items first.
	db.grid.OnMenuItems = func() []controls.MenuItem { return a.detailMenuItems(db) }
	db.detailIcons = a.detailIconStyle
	return db
}

// detailIconStyle is the glyph set Object Explorer Details draws before
// object names: the Object Explorer icon style when the active palette asks
// for item icons in catalog grids (ShowGridItemIcons, Classic's SSMS 2012
// look), IconStyleNone otherwise (gossms's).
func (a *App) detailIconStyle() config.IconStyle {
	if !theme.Active().ShowGridItemIcons {
		return config.IconStyleNone
	}
	return a.cfg.IconStyle
}

// showObjectExplorerDetails is View > Object Explorer Details: the panel
// raised and focused.
func (a *App) showObjectExplorerDetails() {
	if idx := a.panels.FindIndex(func(p layout.Panel) bool { return p == layout.Panel(a.detailBrowser) }); idx >= 0 {
		a.panels.SetActiveIndex(idx)
	}
	a.focusPanels()
}
