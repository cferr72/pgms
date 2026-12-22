package tui

import (
	"context"

	"github.com/gdamore/tcell/v3"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
)

// detail_browser_object_pane.go is the Details pane's object view (gossms's
// detail_browser_object_pane.go, at 1613e24866d7 and as 4c740f39, e87fac0f,
// 092b3de7 and 8953d7ef reworked it): for an object whose type has an
// objectDetailConfig, the record grid gives way to one of two layouts.
//
//   - Definition only (d049b49): a read-only SQL editor over the whole
//     panel body holding a function's, procedure's, trigger's or event
//     trigger's definition (detail_browser_module_definition.go).
//   - Composite (8953d7ef): over the body's whole width on top, a table's
//     metrics (detail_browser_table_summary.go) as a read-only property
//     sheet, or a view's or materialized view's definition
//     (detail_browser_view_summary.go) in the editor; under the
//     "─── Properties ───" splitter bar, the node's folders (its tree
//     loader's children) as tabs sharing one embedded DetailBrowser, which
//     lists the active tab's folder as the folder's own Details would
//     (detail_browser_tabs.go). Ctrl+PgUp/PgDn page the tabs from either
//     part; Tab cycles the top part (a table's property rows one by one)
//     and the folder list, then on to Object Explorer.
//
// The narrow folder selector the composite had beside the top part (gossms
// 7a4eea0) is gone, and with it its │ divider. The definition's wrap waits
// for P9's Edit > Word Wrap. A write's completion that both invalidates the
// node and reloads a folder reads the composite once
// (DetailBrowser.batchInvalidations).

// objectDetailConfig is what an object type's Details view reads.
type objectDetailConfig struct {
	// definition reads the node's definition text, an unreadable one's
	// reason as SQL comments; never fails. Called off the UI goroutine
	// with a snapshot.
	definition func(context.Context, *dbconn.ServerConn, *explorerNode) string
	// summary reads a composite's metrics as Property/Value rows, shown in
	// place of a definition; never fails. Called as definition is.
	summary func(context.Context, *dbconn.ServerConn, *explorerNode) [][]string
	// folders makes the view composite: the node's folders (its tree
	// loader's children) as tabs, the active one's listing below them.
	folders bool
	// topRatio is a composite's top part's share of the body; 0 is
	// objectTopRatio.
	topRatio float64
}

// objectDetailConfigs are the node types whose Details is an object view.
var objectDetailConfigs = map[NodeType]objectDetailConfig{
	NodeFunction:     {definition: moduleDefinitionText},
	NodeProcedure:    {definition: moduleDefinitionText},
	NodeTrigger:      {definition: moduleDefinitionText},
	NodeEventTrigger: {definition: moduleDefinitionText},

	NodeTable:            {summary: tableSummaryRows, folders: true},
	NodeView:             {definition: viewDefinitionText, folders: true, topRatio: 0.5},
	NodeMaterializedView: {definition: viewDefinitionText, folders: true, topRatio: 0.5},
}

// objectTopRatio is a composite's top part's share of the body by default.
const objectTopRatio = 0.4

// objectDetailConfigFor is typ's config, and whether it has one.
func objectDetailConfigFor(typ NodeType) (objectDetailConfig, bool) {
	config, ok := objectDetailConfigs[typ]
	if config.topRatio <= 0 || config.topRatio >= 1 {
		config.topRatio = objectTopRatio
	}
	return config, ok && (config.definition != nil || config.summary != nil)
}

// loadObjectDetails reads node's object view in the background: a
// definition-only view's text as the run's final result; a composite's
// folders first, shown at once so the embedded grid starts on the first,
// then its definition or metrics, cached with them. Cached as any other
// result, so reselecting the node shows it without a read.
func (db *DetailBrowser) loadObjectDetails(fetchCtx context.Context, app *App, sc *dbconn.ServerConn, node *explorerNode, seq int, config objectDetailConfig) {
	snap := node.snapshot()
	app.safegoRepair("loading object details", db.panicRepair(node, seq), func() {
		ctx, cancel := context.WithTimeout(fetchCtx, childFetchTimeout)
		defer cancel()
		if !config.folders {
			db.postFinalResult(app, node, seq, &detailResult{definition: config.definition(ctx, sc, snap)})
			return
		}
		r := objectFolderDetails(loaderCtx{ctx: ctx, sc: sc}, snap)
		if r.err != nil {
			db.postFinalResult(app, node, seq, r)
			return
		}
		db.postPartial(app, seq, r)
		full := *r
		if config.summary != nil {
			full.properties = config.summary(ctx, sc, snap)
		} else {
			full.definition = config.definition(ctx, sc, snap)
		}
		// A read the timeout cut short is shown, not cached: the next
		// selection reads again.
		expired := ctx.Err() != nil
		app.postAndWake(func() {
			if expired {
				db.run.end(seq)
				db.run.evict(node, seq)
			} else {
				db.cacheIfCurrent(node, seq, &full)
			}
			if db.run.Current(seq) && db.objectPane != nil {
				db.objectPane.setResult(&full)
			}
		})
	})
}

// objectFolderDetails is a composite's folder rows, its tabs: node's folders
// as its tree loader builds them, one Name row each, the rows' objects the
// folders. Called off the UI goroutine with a snapshot.
func objectFolderDetails(l loaderCtx, node *explorerNode) *detailResult {
	cols := []string{"Name"}
	load, ok := childLoaders[node.data.Type]
	if !ok {
		return &detailResult{cols: cols}
	}
	children, err := load(l, node)
	if err != nil {
		return &detailResult{err: err}
	}
	r := &detailResult{cols: cols}
	for _, c := range children {
		if c.data.Type != NodeError {
			r.rows = append(r.rows, []string{c.label})
			r.objs = append(r.objs, c.data)
		}
	}
	return r
}

// objectDetailPane is the object view on screen: one per node shown, made
// by prepareObjectPane and dropped when the selection leaves the node.
type objectDetailPane struct {
	app    *App
	owner  *DetailBrowser
	node   *explorerNode
	key    nodeKey
	config objectDetailConfig

	// definition is the SQL editor: the whole body of a definition-only
	// view, the top of a view's composite; nil for a table's.
	definition *editor.Editor
	// definitionSource is the text last given to the editor, as read: an
	// unchanged Refresh compares against it rather than the editor's text,
	// which the editor normalizes (CRLF, tabs), and so keeps the selection,
	// caret and scroll (gossms 15bcb18).
	definitionSource string

	// The composite's parts, unset in a definition-only view. child lists
	// the active tab's folder; tabs are the folders' strip, child their
	// shared content; tabFolders are the folders the tabs were last built
	// from, which keep the active one across a Refresh; folders are the
	// folder nodes child was shown, reused so its cache serves a folder
	// shown again; split divides the top part from the tabs, at the ratio
	// preferredRatio and layoutRatio keep across resizes
	// (layoutDetailTabs); properties are a table's metrics, summary their
	// sheet in propsRect, the top part.
	child          *DetailBrowser
	tabs           *controls.TabGroup
	tabFolders     []nodeData
	folders        map[nodeKey]*explorerNode
	split          *layout.Splitter
	preferredRatio float64
	layoutRatio    float64
	properties     [][]string
	propsRect      core.Rect
	summary        *propsheet.Form

	// focusGroup holds the panel's keys: the definition, the summary or
	// the folder tabs (focus).
	focusGroup core.FocusGroup[objectDetailZone]

	// gesture is what claimed the current press: the rest of it goes there
	// until release, wherever the pointer moves.
	gesture core.Gesture[objectDetailZone]
}

// objectDetailZone names a part of the pane, for the focus and for what
// owns the current mouse gesture.
type objectDetailZone int

const (
	objectDefinition objectDetailZone = iota
	objectSummary
	objectChild
	objectSplitter
	objectActed // the pane acted on the press; the rest is swallowed
)

// definitionLoading is the editor's text until the first read lands.
const definitionLoading = "-- Loading definition..."

// propertiesLoading is a composite's metrics until they land.
var propertiesLoading = [][]string{{"Status", "Loading..."}}

// prepareObjectPane installs the object view node's type calls for, or
// removes the one on screen when it calls for none. The same node keeps its
// pane, and with it the editor's selection and scroll and the active
// folder tab, across a Refresh. An embedded browser never has one: it lists
// folders.
func (db *DetailBrowser) prepareObjectPane(app *App, node *explorerNode) {
	if db.embedded {
		return
	}
	var config objectDetailConfig
	enabled := false
	if node != nil {
		config, enabled = objectDetailConfigFor(node.data.Type)
	}
	if p := db.objectPane; p != nil && enabled && p.node == node && p.key == node.data.key() {
		return
	}
	if db.objectPane == nil && !enabled {
		return
	}
	// A press still held over the layout going away cannot be handed to
	// the new one: the rest of it is swallowed (HandleMouse).
	_, held := db.dragZone.Owner()
	if p := db.objectPane; p != nil {
		_, paneHeld := p.gesture.Owner()
		held = held || paneHeld
		if p.child != nil {
			p.child.close()
		}
	}
	db.discardMouseGesture = db.discardMouseGesture || held
	db.objectPane = nil
	if !enabled {
		db.grid.Focus(db.active)
		db.layout()
		return
	}
	p := &objectDetailPane{app: app, owner: db, node: node, key: node.data.key(), config: config}
	if config.definition != nil {
		p.definition = editor.NewEditor(sqledit.Highlighter(theme.Active()))
		sqledit.Configure(p.definition)
		p.definition.SetReadOnly(true)
		// Against the panel frame's side, above the splitter bar (or,
		// definition only, the frame's bottom): docs/ui-rules.md § Panels.
		p.definition.SetFrameEdges(true, true)
		p.definition.SetText(definitionLoading)
		p.definition.OnRightClick = func(x, y int) { app.showClipboardMenu(p.definition, x, y) }
	}
	if config.folders {
		p.child = app.newDetailBrowser()
		p.child.setEmbedded(true)
		// No /.. on the folder list, whatever the palette: the tabs switch
		// folders, and the footer's Up leaves the object (gossms 8953d7ef).
		p.child.grid.OnParentClick = nil
		p.child.sorts = db.sorts
		p.folders = make(map[nodeKey]*explorerNode)
		// The document's own bar, as the query/results splitter: it titles
		// the folder tabs below it.
		p.split = layout.NewStackSplitter("─── Properties ─── " + layout.ResizeHint)
		p.split.SetInner(true)
		p.split.SetRatio(config.topRatio)
		p.tabs = controls.NewTabGroupWithPages(nil, func(int) { p.selectFolder() })
		p.tabs.SharedContent = p.child
		p.tabs.Layout = controls.TabGroupLayout{MinWidth: 4, MinContentRows: 4}
		p.tabs.Navigation = controls.TabNavigation{Paging: true, ConsumeBoundary: true}
		p.tabs.ContentFocusOnly = true
		if p.definition == nil {
			// A press on the strip lands on the list, the only stop below.
			p.tabs.OnFocus = func() { p.focusGroup.Select(objectChild) }
		}
	}
	db.objectPane = p
	if config.summary != nil {
		p.setProperties(propertiesLoading)
	}
	db.layout()
	db.SetActive(db.active)
}

// layout places the view in body: the editor over all of it when
// definition-only, the grid given none so nothing draws or takes a click
// behind it; else the top part and the folder tabs around the splitter
// (layoutDetailTabs).
func (p *objectDetailPane) layout(body core.Rect) {
	if p.child == nil {
		p.owner.grid.SetBounds(body.X, body.Y, 0, 0)
		p.propsRect = body
		p.definition.SetBounds(body.X, body.Y, body.W, body.H)
		p.focus()
		return
	}
	p.layoutDetailTabs(body)
}

// FocusEntry implements core.FocusEntrant: it lands focus on the view's
// first visible part (Tab from Object Explorer) or its last (Shift+Tab); a
// role's tabs enter at their strip or page. A plain list or a
// definition-only view keeps its one part.
func (db *DetailBrowser) FocusEntry(reverse bool) {
	if p := db.principalPane; p != nil {
		p.group.FocusEntry(reverse)
		return
	}
	p := db.objectPane
	if p == nil {
		return
	}
	p.focus()
	p.focusGroup.FocusEntry(reverse)
}

// focus gives the panel's focus, while it has it, to the focus group's
// selected part alone; the splitter's bar draws as the panel's. The stops
// are the definition, the summary and the folder tabs, each while the
// current size shows it.
func (p *objectDetailPane) focus() {
	p.owner.grid.Focus(false)
	stops := make([]core.FocusStop[objectDetailZone], 0, 3)
	if p.definition != nil {
		stops = append(stops, core.FocusStop[objectDetailZone]{
			ID: objectDefinition, Control: p.definition, Available: p.definitionVisible,
		})
	}
	if p.summary != nil {
		stops = append(stops, core.FocusStop[objectDetailZone]{
			ID: objectSummary, Control: p.summary, Available: p.summaryVisible,
		})
	}
	if p.tabs != nil {
		stops = append(stops, core.FocusStop[objectDetailZone]{
			ID: objectChild, Control: p.tabs, Available: p.childVisible,
		})
	}
	p.focusGroup.SetStops(stops...)
	p.focusGroup.Focus(p.owner.active)
	if p.split != nil {
		p.split.Focus(p.owner.active)
	}
}

// definitionVisible reports the editor has a cell on screen.
func (p *objectDetailPane) definitionVisible() bool {
	return p.definition != nil && p.propsRect.W > 0 && p.propsRect.H > 0
}

// summaryVisible reports the property sheet has rows and a cell on screen.
func (p *objectDetailPane) summaryVisible() bool {
	return p.summary != nil && len(p.summary.Rows()) > 0 && p.propsRect.W > 0 && p.propsRect.H > 0
}

// childVisible reports the folder list shows a data row: its header,
// separator and status row take three.
func (p *objectDetailPane) childVisible() bool {
	if p.child == nil {
		return false
	}
	r := p.child.grid.Bounds()
	return r.W > 0 && r.H > 3
}

// setProperties shows rows, a table's metrics, as a fresh read-only
// property sheet; a drag in the one it replaces ends with it.
func (p *objectDetailPane) setProperties(rows [][]string) {
	p.properties = rows
	if p.definition != nil {
		return
	}
	if p.summary != nil {
		p.summary.CancelMouseDrag()
	}
	if zone, held := p.gesture.Owner(); held && zone == objectSummary {
		p.gesture.Cancel()
	}
	var fields []propsheet.Row
	for _, row := range rows {
		if len(row) >= 2 {
			fields = append(fields, propsheet.Static(row[0], row[1]))
		}
	}
	p.summary = propsheet.NewForm(fields...)
	p.summary.SetAutoLabelWidth(true)
	p.summary.SetPane(true)
	p.summary.SetBounds(p.propsRect.X, p.propsRect.Y, p.propsRect.W, p.propsRect.H)
	p.focus()
}

// setDefinition shows text, unless it is what the editor already holds.
func (p *objectDetailPane) setDefinition(text string) {
	if p.definition == nil || text == p.definitionSource {
		return
	}
	p.definitionSource = text
	p.definition.SetText(text)
}

// setResult shows r's definition or metrics. A composite's partial result
// has neither yet and leaves the loading text up.
func (p *objectDetailPane) setResult(r *detailResult) {
	if r.definition != "" {
		p.setDefinition(r.definition)
	}
	if r.properties != nil {
		p.setProperties(r.properties)
	}
}

// setStatus shows why the view has nothing to show (not connected, a read
// that failed): in the editor as SQL comments, in the summary as a Status
// row, and the folder tabs and their list emptied.
func (p *objectDetailPane) setStatus(comment, status string) {
	p.setDefinition(comment)
	if p.child != nil {
		p.setProperties([][]string{{"Status", status}})
		p.child.ShowNodeDetails(p.app, nil)
		p.setFolderTabs()
	}
}

// selectFolder shows the active tab's folder in the child: on a tab
// change, and once the tabs' folders land.
func (p *objectDetailPane) selectFolder() {
	db := p.owner
	if p.tabs == nil || db.currentNode == nil || db.currentNode.Retired() || db.rowObjsNode != db.currentNode {
		return
	}
	row := p.tabs.ActiveIndex()
	if row < 0 || row >= len(db.rowObjs) {
		return
	}
	data := db.rowObjs[row]
	key := data.key()
	if cur := p.child.currentNode; cur != nil {
		if cur.data.key() == key {
			return
		}
		// A double-click in the folder leaving waits on no more.
		p.app.explorer.drill = nil
	}
	node := p.folders[key]
	if node == nil {
		label := ""
		if row < len(db.base.rows) && len(db.base.rows[row]) > 0 {
			label = db.base.rows[row][0]
		}
		node = &explorerNode{label: label, Parent: db.currentNode, data: data}
		p.folders[key] = node
	}
	p.child.ShowNodeDetails(p.app, node)
	p.layout(db.bodyRect())
}

// matches reports whether match accepts one of the composite's folders:
// one the child was shown, or one the tabs list.
func (p *objectDetailPane) matches(match func(*explorerNode) bool) bool {
	if p.child == nil {
		return false
	}
	for _, n := range p.folders {
		if match(n) {
			return true
		}
	}
	for _, data := range p.owner.rowObjs {
		if match(&explorerNode{Parent: p.owner.currentNode, data: data}) {
			return true
		}
	}
	return false
}

// draw renders the view, each part clipped to its bounds: a panel too
// small for it draws nothing outside.
func (p *objectDetailPane) draw(s tcell.Screen) {
	if p.child == nil {
		drawClipped(s, p.definition.Bounds(), p.definition.Draw)
		return
	}
	body := p.owner.bodyRect()
	if body.W <= 0 || body.H <= 0 {
		return
	}
	p.split.Draw(s)
	if p.definition != nil {
		drawClipped(s, p.propsRect, p.definition.Draw)
	} else if p.summary != nil {
		drawClipped(s, p.propsRect, p.summary.Draw)
	}
	// The child's popups are the owner's DrawOverlay's.
	p.tabs.DrawContent(s)
}

// drawClipped runs draw on a screen clipped to r; nothing for an empty r.
func drawClipped(s tcell.Screen, r core.Rect, draw func(tcell.Screen)) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	clip := core.NewClipScreen(s)
	clip.SetClip(r)
	draw(clip)
}

// handleKey routes a key: an open cell menu or value viewer first, F5 for
// a Refresh, Ctrl+PgUp/PgDn to the folder tabs, Tab and Shift+Tab across
// the parts (a table's property rows first), Ctrl+Up/Down to the splitter,
// the rest to the focused part.
//
// A definition-only view declines Tab and Shift+Tab: with nothing else in
// the panel to move to, they belong to the App's focus cycle. A composite
// declines Tab from its last part and Shift+Tab from its first while Object
// Explorer shows, so the App moves the focus there; it re-enters through
// FocusEntry (gossms 30c4947, a048389).
func (p *objectDetailPane) handleKey(ev *tcell.EventKey) bool {
	db := p.owner
	// A key between two clicks on /.. makes them no double-click.
	if p.child != nil {
		p.child.grid.ResetParentClickPair()
	}
	if p.focusGroup.OverlayActive() {
		return p.focusGroup.HandleKey(ev)
	}
	p.focus()
	if ev.Key() == tcell.KeyF5 {
		if db.OnRefresh != nil {
			db.OnRefresh()
		}
		return true
	}
	if p.tabs != nil && p.detailTabsRect().H > 0 && p.tabs.HandleNavigation(ev) {
		return true
	}
	if core.TabDirection(ev) != 0 {
		if p.focusGroup.Selected() == objectSummary && p.summary.HandleKey(ev) {
			return true
		}
		if p.child == nil {
			return false
		}
		p.focusGroup.Wrap = p.app.explorerHidden()
		return p.focusGroup.HandleNavigation(ev)
	}
	if p.split != nil && p.focusGroup.Selected() != objectDefinition {
		ratio := p.split.Ratio()
		if p.split.HandleKey(ev) {
			// The focused list keeps a data row on screen.
			if p.focusGroup.Selected() == objectChild &&
				p.tabs.Layout.Split(p.split.SecondRect()).Content.H <= 3 {
				p.split.SetRatio(ratio)
			}
			p.layout(db.bodyRect())
			return true
		}
	}
	if child, ok := p.focusGroup.Child().(core.KeyHandler); ok {
		return child.HandleKey(ev)
	}
	return false
}

// routeMouse hands an event to the part zone names.
func (p *objectDetailPane) routeMouse(ev *tcell.EventMouse, zone objectDetailZone) bool {
	switch zone {
	case objectChild:
		return p.tabs.HandleMouseWithFresh(ev, false)
	case objectSplitter:
		p.split.HandleMouse(ev)
		p.layout(p.owner.bodyRect())
	case objectDefinition:
		return p.definition.HandleMouse(ev)
	case objectSummary:
		return p.summary.HandleMouse(ev)
	}
	return true
}

// handleMouse routes a gesture to the part it starts on, or to the title
// bar's refresh button; a press or right-click on a part focuses it. A press
// on the tab strip switches the folder, and on a table also focuses the
// list (the tab group's OnFocus); on a view it leaves the focus. A release
// reaches every part wherever it lands, so none's latch sticks — the grid's
// included, for a press it took before this pane replaced it.
func (p *objectDetailPane) handleMouse(ev *tcell.EventMouse) bool {
	db := p.owner
	press := ev.Buttons() == tcell.Button1
	focusing := press || ev.Buttons() == tcell.Button2
	if ev.Buttons() == tcell.ButtonNone {
		p.gesture.Release()
		db.dragZone.Release()
		db.grid.HandleMouse(ev)
		if p.split != nil {
			p.focusGroup.ReleaseMouse(ev, p.split)
		} else {
			p.focusGroup.ReleaseMouse(ev)
		}
		return true
	}
	if p.tabs != nil && p.tabs.OverlayActive() {
		return p.tabs.HandleMouseWithFresh(ev, true)
	}
	if zone, held := p.gesture.Owner(); held {
		if p.gesture.Cancelled() {
			return true
		}
		return p.routeMouse(ev, zone)
	}
	if p.summary != nil {
		p.summary.HandleMouse(core.ReleaseNowhere(ev))
	}
	x, y := ev.Position()
	// A press off the list breaks a /.. double-click on it in two.
	if press && p.child != nil && !p.child.grid.Bounds().Contains(x, y) {
		p.child.grid.ResetParentClickPair()
	}
	if press && db.frame.HandleHeaderMouse(ev, true) {
		p.gesture.Arm(ev, objectActed)
		return true
	}
	if p.propsRect.Contains(x, y) {
		if p.definition != nil {
			if focusing {
				p.focusGroup.Select(objectDefinition)
			}
			if press {
				p.gesture.Arm(ev, objectDefinition)
			}
			return p.definition.HandleMouse(ev)
		}
		if focusing {
			p.focusGroup.Select(objectSummary)
		}
		p.gesture.Arm(ev, objectSummary)
		p.summary.HandleMouse(ev)
		return true
	}
	if p.child == nil || !p.split.SecondRect().Contains(x, y) {
		if p.split == nil || !p.split.HandleMouse(ev) {
			if press && db.frame.Bounds().Contains(x, y) {
				p.gesture.Arm(ev, objectActed)
				return true
			}
			return false
		}
		p.gesture.Arm(ev, objectSplitter)
		p.layout(db.bodyRect())
		return true
	}
	if focusing && !p.tabs.Rects().Tabs.Contains(x, y) {
		p.focusGroup.Select(objectChild)
	}
	if press {
		p.gesture.Arm(ev, objectChild)
	}
	return p.tabs.HandleMouseWithFresh(ev, true)
}
