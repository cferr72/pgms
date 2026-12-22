package tui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/radix29/pgmo"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
)

// detail_browser_principal.go is the tabbed Details of a principal — in
// PostgreSQL a role, login or group (gossms's detail_browser_principal.go,
// e87fac0, on tuikit's GridTabs, f2b60ef): one read-only grid per page
// under a tab bar (General, a record, is a Form: gossms 2f6a416), the
// panel's title and refresh button its header. Each
// page loads when first shown, caches under its own hidden folder node
// (NodeRoleMembers…) and keeps its sort; the pages' content is
// detail_browser_roles.go's.

// principalDetailLoader reads one page: node is the page's folder (the
// role's own node for General).
type principalDetailLoader func(context.Context, *dbconn.ServerConn, *explorerNode) *detailResult

// principalDetailConfig is a principal type's pages: types are the node
// types of its pages, the principal's own first (General), tabs their
// labels, info each page's description line, load the reader.
type principalDetailConfig struct {
	types []NodeType
	tabs  []string
	info  func(*explorerNode, int) string
	load  principalDetailLoader
}

var principalDetailConfigs = []principalDetailConfig{
	{roleDetailTypes(NodeLoginRole), roleDetailTabs, roleDetailsInfo, roleDetailsResult},
	{roleDetailTypes(NodeGroupRole), roleDetailTabs, roleDetailsInfo, roleDetailsResult},
}

// principalDetailConfigFor is the config whose pages include typ.
func principalDetailConfigFor(typ NodeType) (principalDetailConfig, bool) {
	for _, config := range principalDetailConfigs {
		if slices.Contains(config.types, typ) {
			return config, true
		}
	}
	return principalDetailConfig{}, false
}

// summaryRetryable reports whether any of errs says nothing lasting about
// what was read (a timeout, a cancel, a transient failure), whose result must
// therefore not be cached. Reads whose failures are shown one by one are
// passed one by one: pgmo.IsRetryable judges a joined error by its first.
func summaryRetryable(errs ...error) bool {
	return slices.ContainsFunc(errs, func(err error) bool {
		return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || pgmo.IsRetryable(err)
	})
}

// fetchPrincipalDetail runs load under the Details fetch timeout, marking
// a result the timeout or a transient failure cut short as not to cache.
func fetchPrincipalDetail(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode, load principalDetailLoader) *detailResult {
	ctx, cancel := context.WithTimeout(ctx, childFetchTimeout)
	defer cancel()
	result := load(ctx, sc, node)
	result.uncacheable = result.uncacheable || ctx.Err() != nil || summaryRetryable(result.err)
	return result
}

// principalDetailPane is a data binding, not a second browser or UI router.
type principalDetailPane struct {
	app      *App
	node     *explorerNode
	load     principalDetailLoader
	group    *controls.GridTabs
	loadedAt time.Time // the shown page's read time (title bar)
	pages    []*principalDetailPage
	cache    map[*explorerNode]*detailResult
	attached func() bool
}

// principalDetailPage is one page's binding: the folder node its rows are
// cached under, its fetch, and whether its rows are final.
type principalDetailPage struct {
	currentNode *explorerNode
	run         detailRuns
	ready       bool
	detached    bool

	// form is General's, whose record is a read-only form rather than a
	// grid; note is its first row, the page's status. nil on a grid page.
	form *propsheet.Form
	note *propsheet.NoteRow
}

func newPrincipalDetailPane(app *App, node *explorerNode, config principalDetailConfig, folders map[nodeKey]*explorerNode,
	cache map[*explorerNode]*detailResult, sorts map[nodeSortKey]controls.GridSort) *principalDetailPane {
	p := &principalDetailPane{app: app, node: node, load: config.load, cache: cache}
	pages := make([]controls.GridTab, 0, len(config.tabs))
	for index, typ := range config.types {
		// General is the role's own node; every other page has its folder.
		folder := node
		if index > 0 {
			data := node.data
			data.Type = typ
			folder = folders[data.key()]
			if folder == nil {
				folder = &explorerNode{label: config.tabs[index], Parent: node, data: data}
				folders[data.key()] = folder
			}
		}
		page := &principalDetailPage{
			currentNode: folder, run: detailRuns{pending: make(map[*explorerNode]int)},
		}
		tab := controls.GridTab{
			Label: config.tabs[index], Text: config.info(node, index),
			Sort: sorts[sortKeyOf(folder)],
		}
		if index == 0 {
			page.note = propsheet.DynamicNote("")
			page.form = propsheet.NewForm(page.note)
			page.form.SetAutoLabelWidth(true)
			page.form.SetReadOnly(true)
			page.form.SetFrameRight(true)
			page.form.SetPane(true)
			tab.Content = page.form
		}
		p.pages = append(p.pages, page)
		pages = append(pages, tab)
	}
	p.group = controls.NewGridTabs(pages, controls.GridTabsOptions{
		Header:    &controls.HeaderBar{Title: true, ActionLabel: refreshButtonLabel},
		AutoAlign: listAutoAlign, OnCopyRequest: app.copyWithStatus,
		OnSelect: p.activate,
		OnSortChanged: func(index int, order controls.GridSort) {
			sorts[sortKeyOf(p.pages[index].currentNode)] = order
		},
	})
	return p
}

// activate loads page index when it has no final rows: from the cache, or
// a read. A page left mid-read is cancelled, and says so.
func (p *principalDetailPane) activate(index int) {
	for i, page := range p.pages {
		if i != index && !page.run.Idle() {
			page.run.supersede()
			p.setPageStatus(i, "Unavailable - load cancelled")
		}
	}
	page := p.pages[index]
	if page.ready || !page.run.Idle() || page.detached || !p.attached() {
		return
	}
	if cached := p.cache[page.currentNode]; cached != nil {
		p.install(index, cached)
		return
	}
	sc := resolveConn(p.node)
	if p.node.Retired() || p.node.Parent != nil && p.node.Parent.Retired() || !isConnected(sc) {
		if page.form != nil {
			p.setPageStatus(index, "Not connected")
			return
		}
		p.group.Grid(index).SetView(controls.GridData{
			Columns: propertyValueColumns, Rows: controls.SliceRowSource{{"Status", "Not connected"}},
			FillLastColumn: true,
		})
		return
	}
	p.setPageStatus(index, "Loading...")
	ctx, seq := page.run.begin(sc.Server.Context(), page.currentNode)
	snap := page.currentNode.snapshot()
	p.app.safegoRepair("loading role details", func() {
		p.finish(index, seq, &detailResult{err: errDetailFetchPanicked, uncacheable: true})
	}, func() {
		result := fetchPrincipalDetail(ctx, sc, snap, p.load)
		p.app.postAndWake(func() { p.finish(index, seq, result) })
	})
}

// finish lands page index's read, if it is still the one wanted and the
// page still showing: cached when final, then installed.
func (p *principalDetailPane) finish(index, seq int, result *detailResult) {
	page := p.pages[index]
	if !p.attached() || page.detached || !page.run.Current(seq) ||
		p.group.ActiveIndex() != index {
		return
	}
	page.run.end(seq)
	page.run.forget(page.currentNode)
	if !result.uncacheable && !summaryRetryable(result.err) {
		p.cache[page.currentNode] = result
	}
	p.install(index, result)
}

// install shows result on page index; one not final says it is partial.
func (p *principalDetailPane) install(index int, result *detailResult) {
	page := p.pages[index]
	p.loadedAt = result.stamp()
	page.ready = !result.uncacheable && !summaryRetryable(result.err)
	if page.form != nil {
		p.installForm(index, result)
		return
	}
	if result.err != nil {
		p.group.Grid(index).SetError(displayError(result.err))
		return
	}
	rows := result.rows
	p.group.Grid(index).SetView(controls.GridData{
		Columns: result.cols, Rows: controls.SliceRowSource(rows),
		RowKey:   func(row int) any { return detailRowIDOf(page.currentNode, rows, nil, row) },
		Sortable: !isPropertyValueColumns(result.cols), FillLastColumn: isPropertyValueColumns(result.cols),
	})
	if !page.ready {
		p.group.Grid(index).SetStatus("Unavailable - partial results; revisit to retry")
	}
}

// installForm shows result, a Property/Value record, on a form page: its
// status in the note, then a row per property.
func (p *principalDetailPane) installForm(index int, result *detailResult) {
	page := p.pages[index]
	p.group.CancelPageInput(index)
	rows := []propsheet.Row{page.note}
	switch {
	case result.err != nil:
		page.note.SetText(displayError(result.err).Error())
	case !page.ready:
		page.note.SetText("Unavailable - partial results; revisit to retry")
	default:
		page.note.SetText("")
	}
	if result.err == nil {
		for _, row := range result.rows {
			rows = append(rows, propsheet.Static(row[0], row[1]))
		}
	}
	page.form.SetRows(rows...)
}

// setPageStatus shows status on page index over what it already shows.
func (p *principalDetailPane) setPageStatus(index int, status string) {
	if page := p.pages[index]; page.form != nil {
		page.note.SetText(status)
		return
	}
	p.group.Grid(index).SetStatus(status)
}

// invalidate retires every affected generation before any active reload:
// every page when match takes the principal, else the pages it takes. It
// reports whether any page was.
func (p *principalDetailPane) invalidate(match func(*explorerNode) bool) bool {
	ownerChanged, changed := match(p.node), false
	for index, page := range p.pages {
		if !ownerChanged && !match(page.currentNode) {
			continue
		}
		changed = true
		page.run.supersede()
		page.ready = false
		delete(p.cache, page.currentNode)
		p.group.InvalidatePage(index, "Stale - refresh required")
		if page.form != nil {
			p.setPageStatus(index, "Stale - refresh required")
		}
	}
	return changed
}

// close stops every page's read for good and drops the grids.
func (p *principalDetailPane) close() {
	for _, page := range p.pages {
		page.detached = true
		page.run.supersede()
	}
	p.group.SetPages(nil)
}

// preparePrincipalPane installs the tabbed pane node's type calls for, or
// removes the one on screen when it calls for none, reporting whether
// node has one. The same node keeps its pane, its active page and rows,
// across a Refresh.
func (db *DetailBrowser) preparePrincipalPane(app *App, node *explorerNode) bool {
	var config principalDetailConfig
	enabled := false
	if !db.embedded && node != nil {
		config, enabled = principalDetailConfigFor(node.data.Type)
		enabled = enabled && node.data.Type == config.types[0]
	}
	if p := db.principalPane; p != nil {
		if enabled && p.node == node {
			return true
		}
		db.discardMouseGesture = db.discardMouseGesture || p.group.MouseCaptured()
		p.close()
		db.principalPane = nil
	}
	if !enabled {
		return false
	}
	db.prepareObjectPane(app, nil)
	db.resetForNewNode()
	db.grid.SetBounds(0, 0, 0, 0)
	folders := db.embeddedFolders[node]
	if folders == nil {
		folders = make(map[nodeKey]*explorerNode)
		db.embeddedFolders[node] = folders
	}
	p := newPrincipalDetailPane(app, node, config, folders, db.childCache, db.sorts)
	p.attached = func() bool { return db.principalPane == p && db.currentNode == node && !app.wake.Closed() }
	db.principalPane = p
	return true
}

// syncPrincipalPane hands the panel's title, focus, refresh action and
// bounds to the pane, whose header bar is the panel's title bar.
func (db *DetailBrowser) syncPrincipalPane() {
	g := db.principalPane.group
	g.BarStyle = theme.StyleChartSectionText()
	bar := dashboard.MonitorHeader(db.titleHeader())
	g.Header.Left, g.Header.Right, g.Header.RightCaption = bar.Left, bar.Right, bar.RightCaption
	g.Header.Active = db.active
	g.Header.ActionDisabled = db.OnRefresh == nil
	g.Header.OnAction = db.OnRefresh
	r := db.frame.Bounds()
	g.SetBounds(r.X, r.Y, r.W, r.H)
	g.Focus(db.active)
}
