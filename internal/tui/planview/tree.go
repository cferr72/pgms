package planview

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// treeRow is one visible row of the flattened node tree.
type treeRow struct {
	node      *explain.Node
	depth     int
	prefix    string
	widthKey  treeWidthKey
	textWidth int
}

type treeWidthKey struct {
	nodeType, joinType, strategy, subplan string
	relation, schema, alias, index, badge string
	share, planRows, actualRows           float64
	loops                                 int64
	processes, properties                 int
	analyzed, parallel, collapsed         bool
}

// Indent 1 and LevelWidth 4 put each child's connector under the parent's +/- sign
// (the row text is "[-] ", so the sign sits one column right of the "[").
var treePrefixLayout = core.TreePrefixLayout{Indent: 1, ChildLeaf: 3, LevelWidth: 4}

type treeState struct {
	rows      []treeRow
	vp        core.Viewport
	collapsed map[int]bool
}

func (v *PlanView) treeView() *core.Viewport {
	vp := &v.treeSt.vp
	oldW, oldH := vp.Visible()
	idx := v.selectedRowIndex()
	wasVisible := idx >= vp.Y && idx < vp.Y+oldH
	var title core.Rect
	if wasVisible {
		title = v.treeRowTitleRect(idx)
		right := min(title.Right(), vp.X+oldW)
		title.X = max(title.X, vp.X)
		title.W = right - title.X
	}
	vp.View = v.operators.surfaceRect
	vp.BarsInside = vp.View.W > 2 && vp.View.H > 1
	vp.FrameRight, vp.FrameBottom = true, v.frameBottom
	vp.ContentW, vp.ContentH = 0, len(v.treeSt.rows)
	for i := range v.treeSt.rows {
		row := &v.treeSt.rows[i]
		n := row.node
		share := v.nodeShare(n)
		// The fields the row's text is made of, not the text: formatting it
		// for every row of an unchanged viewport is what the key saves.
		key := treeWidthKey{nodeType: n.NodeType, joinType: n.JoinType, strategy: n.Strategy,
			subplan: n.SubplanName, relation: n.RelationName, schema: n.Schema, alias: n.Alias,
			index: n.IndexName, badge: operatorBadge(n, share), share: share, planRows: n.PlanRows,
			actualRows: n.ActualRows, loops: n.ActualLoops, processes: n.Processes,
			properties: len(n.Properties), analyzed: n.Analyzed, parallel: n.ParallelAware,
			collapsed: v.treeSt.collapsed[n.ID]}
		if row.textWidth == 0 || row.widthKey != key {
			row.widthKey = key
			row.textWidth = core.DisplayWidth(v.treeRowText(*row))
		}
		vp.ContentW = max(vp.ContentW, row.textWidth)
	}
	vp.Clamp()
	w, h := vp.Visible()
	if h <= 0 {
		// A collapsed pane shows nothing to keep; scrolling here would move
		// the offset the pane reopens at. A zero-width pane still keeps the
		// row: that reveal is vertical and leaves X alone.
		return vp
	}
	if wasVisible && h < oldH {
		vp.EnsureVisible(core.Rect{X: vp.X, Y: idx, W: 1, H: 1})
	}
	if wasVisible && w > 0 && w < oldW && title.W > 0 {
		vp.EnsureVisible(title)
	}
	return vp
}

func (v *PlanView) rebuildTreeRows() {
	v.treeSt.rows = nil
	st := v.currentStatement()
	if st == nil || st.Root == nil {
		return
	}
	var depths []int
	var walk func(*explain.Node, int)
	walk = func(n *explain.Node, depth int) {
		v.treeSt.rows = append(v.treeSt.rows, treeRow{node: n, depth: depth})
		depths = append(depths, depth)
		if v.treeSt.collapsed[n.ID] {
			return
		}
		for _, child := range n.Children {
			walk(child, depth+1)
		}
	}
	walk(st.Root, 0)
	for row, prefix := range treePrefixLayout.Prefixes(depths) {
		v.treeSt.rows[row].prefix = prefix
	}
	v.treeView()
}

// expensiveCostThreshold is the share cutoff above which a node is flagged
// expensive (🔴 badge, red border/text) on Plan tiles and Tree rows, as in
// gossms. Half and a quarter of it add 🟠 and 🟡 badges only (no border or
// text color).
const expensiveCostThreshold = 0.80

// costAtLeast reports whether share fraction pct reaches threshold as the
// rounded percentage shown beside it does, so badge and figure agree.
// Compared raw, a 19.6% node showed "(20%)" without its 🟡 and a 79.6% one
// "(80%)" without its 🔴.
func costAtLeast(pct, threshold float64) bool {
	return math.RoundToEven(pct*100) >= math.RoundToEven(threshold*100)
}

// operatorBadge is a node's badge: at most one of share and warning, the 🔴
// of an expensive node first, then a warning's ⚠, then 🟠 and 🟡 for half and
// a quarter of the expensive share; "" for none.
func operatorBadge(n *explain.Node, share float64) string {
	switch {
	case costAtLeast(share, expensiveCostThreshold):
		return "🔴"
	case len(n.Warnings) > 0:
		return "⚠"
	case costAtLeast(share, expensiveCostThreshold/2):
		return "🟠"
	case costAtLeast(share, expensiveCostThreshold/4):
		return "🟡"
	default:
		return ""
	}
}

// shareCache memoizes Statement.TimeShare's denominator, the statement's
// total own time, for the statement and root it was counted on: nodeShare
// runs for every row and tile drawn, and recounting it each time made a
// frame quadratic in the plan's size.
type shareCache struct {
	st    *explain.Statement
	root  *explain.Node
	timed bool
	total time.Duration
}

// nodeShare returns n's share of the statement, the figure tiles and rows
// show and badges rank by: of its time on a timed plan (EXPLAIN ANALYZE),
// where time is what a reader is after, else of its estimated cost; 0 if no
// statement. The time share is Statement.TimeShare's, its total memoized.
func (v *PlanView) nodeShare(n *explain.Node) float64 {
	st := v.currentStatement()
	if st == nil {
		return 0
	}
	c := &v.shares
	if c.st != st || c.root != st.Root {
		*c = shareCache{st: st, root: st.Root, timed: st.Root != nil && st.Root.Timed()}
		if c.timed {
			for _, m := range st.Nodes() {
				c.total += m.ExclusiveTime
			}
		}
	}
	if !c.timed {
		return n.Cost(st.TotalCost())
	}
	if c.total <= 0 {
		return 0
	}
	return float64(n.ExclusiveTime) / float64(c.total)
}

// tileRowsText renders a node's row count: the rows returned over every loop
// when the plan was analyzed, else the planner's estimate per loop, "~"
// before it.
func (v *PlanView) tileRowsText(n *explain.Node) string {
	if n.Analyzed {
		return explain.FormatCount(n.ActualRowsTotal()) + " rows"
	}
	return "~" + explain.FormatCount(int64(math.Round(n.PlanRows))) + " rows"
}

func (v *PlanView) drawTreeTab(s tcell.Screen) {
	if st := v.currentStatement(); st == nil || st.Root == nil {
		v.drawMessage(s, "No plan tree for this statement")
		return
	}
	v.drawTreePane(s)
	v.drawDetails(s)
}

// drawStatementMetrics renders the statement-level metrics row: the estimated
// cost, the planning and execution times when EXPLAIN reported them, and the
// query identifier (VERBOSE).
func (v *PlanView) drawStatementMetrics(s tcell.Screen, st *explain.Statement) {
	r := v.metricsRect
	hs := tcell.StyleDefault.Background(theme.Active().PanelBg).Foreground(theme.Active().TextHighlight)
	text := fmt.Sprintf("Cost: %.2f  Planning: %s  Execution: %s  Query Id: %s",
		st.TotalCost(), durationOrDash(st.PlanningTime), durationOrDash(st.ExecutionTime), queryIDOrDash(st.QueryIdentifier))
	bar := controls.HeaderBar{Left: text, Style: hs, LeftStyle: hs}
	bar.SetBounds(r.X, r.Y, r.W, r.H)
	bar.Draw(s)
}

func (v *PlanView) drawTreePane(s tcell.Screen) {
	pal := theme.Active()
	bg, r := theme.StylePanel(), v.operators.surfaceRect
	core.FillRect(s, r, ' ', bg)
	if r.H <= 0 || r.W <= 0 {
		return
	}
	vp := v.treeView()
	w, h := vp.Visible()
	rows := v.treeSt.rows[min(vp.Y, len(v.treeSt.rows)):]
	rows = rows[:min(len(rows), h)]
	for row, tr := range rows {
		style := bg
		switch {
		case tr.node.ID == v.selectedID:
			style = theme.StyleTreeSelected()
		case costAtLeast(v.nodeShare(tr.node), expensiveCostThreshold):
			style = bg.Foreground(pal.Error)
		case len(tr.node.Warnings) > 0:
			style = bg.Foreground(pal.Warning)
		case tr.node.Analyzed && !tr.node.Executed():
			style = bg.Foreground(pal.TextDim) // never executed
		}
		core.FillRect(s, core.Rect{X: r.X, Y: r.Y + row, W: w, H: 1}, ' ', style)
		core.DrawTextOffset(s, r.X, r.Y+row, vp.X, w, style, v.treeRowText(tr))
	}
	if vp.BarsInside {
		vp.DrawScrollbars(s, bg.Foreground(pal.Border), bg.Foreground(pal.BorderActive).Background(pal.BorderActive))
	}
}

// treeRowTitle is a row's title, what a resize keeps in view: the badge, the
// subplan the node heads, its operation.
func (v *PlanView) treeRowTitle(tr treeRow) string {
	title := tr.node.DisplayOp()
	if tr.node.SubplanName != "" {
		title = tr.node.SubplanName + ": " + title
	}
	if badge := operatorBadge(tr.node, v.nodeShare(tr.node)); badge != "" {
		title = badge + " " + title
	}
	return title
}

// treeRowText builds one row: the native tree prefix, the expander, the
// title, share%, parallelism, what the node reads and its rows.
func (v *PlanView) treeRowText(tr treeRow) string {
	var sb strings.Builder
	sb.WriteString(tr.prefix)
	if len(tr.node.Children) > 0 {
		if v.treeSt.collapsed[tr.node.ID] {
			sb.WriteString("[+] ")
		} else {
			sb.WriteString("[-] ")
		}
	} else {
		sb.WriteString("    ")
	}
	sb.WriteString(v.treeRowTitle(tr))
	fmt.Fprintf(&sb, " (%.0f%%)", v.nodeShare(tr.node)*100)
	if isParallel(tr.node) {
		sb.WriteString(" ⇄")
	}
	if obj := nodeObject(tr.node); obj != "" {
		sb.WriteString("  " + obj)
	}
	sb.WriteString("  " + v.tileRowsText(tr.node))
	return sb.String()
}

func (v *PlanView) selectedRowIndex() int {
	for i, row := range v.treeSt.rows {
		if row.node.ID == v.selectedID {
			return i
		}
	}
	return -1
}

func (v *PlanView) ensureTreeRowVisible() {
	if idx := v.selectedRowIndex(); idx >= 0 && v.operators.surfaceRect.H > 0 {
		v.treeView().EnsureVisible(v.treeRowTitleRect(idx))
	}
}

func (v *PlanView) treeRowTitleRect(idx int) core.Rect {
	row := v.treeSt.rows[idx]
	start, width := treePrefixLayout.PrefixColumns(core.TreePrefixRow{Depth: row.depth})
	return core.Rect{X: start + width + 4, Y: idx, W: core.DisplayWidth(v.treeRowTitle(row)), H: 1}
}

func (v *PlanView) expandSelected() {
	n := v.selectedNode()
	if n != nil && len(n.Children) > 0 && v.treeSt.collapsed[n.ID] {
		delete(v.treeSt.collapsed, n.ID)
		v.rebuildTreeRows()
	}
}

func (v *PlanView) collapseSelected() bool {
	n := v.selectedNode()
	if n == nil || len(n.Children) == 0 || v.treeSt.collapsed[n.ID] {
		return false
	}
	v.treeSt.collapsed[n.ID] = true
	v.rebuildTreeRows()
	return true
}

func (v *PlanView) toggleSelectedExpand() {
	if n := v.selectedNode(); n != nil && len(n.Children) > 0 {
		if !v.collapseSelected() {
			v.expandSelected()
		}
	}
}

func (v *PlanView) expandAncestorsOf(n *explain.Node, id int) bool {
	if n == nil {
		return false
	}
	if n.ID == id {
		return true
	}
	for _, child := range n.Children {
		if v.expandAncestorsOf(child, id) {
			delete(v.treeSt.collapsed, n.ID)
			return true
		}
	}
	return false
}

// handleTreeTabKey moves through the tree with the navigation keys tuikit
// defines for every tree (core.TreeNav). A navigation key is always consumed.
func (v *PlanView) handleTreeTabKey(ev *tcell.EventKey) bool {
	rows := v.treeSt.rows
	_, h := v.treeView().Visible()
	op, i, nav := core.TreeNav(ev, len(rows), func(i int) core.TreeNavRow {
		n := rows[i].node
		kids := len(n.Children) > 0
		return core.TreeNavRow{Depth: rows[i].depth, HasKids: kids, Expanded: kids && !v.treeSt.collapsed[n.ID]}
	}, v.selectedRowIndex(), h)
	switch op {
	case core.TreeNavSelect:
		v.selectNode(rows[i].node.ID)
	case core.TreeNavExpand:
		v.expandSelected()
	case core.TreeNavCollapse:
		v.collapseSelected()
	}
	return nav
}

func (v *PlanView) handleTreeTabMouse(ev *tcell.EventMouse) bool {
	mx, my := ev.Position()
	vp := v.treeView()
	if !v.operators.surfaceRect.Contains(mx, my) {
		return false
	}
	if wheel, _ := vp.Wheel(ev, core.WheelCells, core.WheelRows); wheel {
		return true
	}
	if ev.Buttons() != tcell.Button1 {
		return false
	}
	if vp.BarsInside && vp.HandleScrollbars(ev, true) {
		v.operators.drag.Arm(ev, pzTreeBar)
		return true
	}
	v.operators.drag.Arm(ev, pzTreeRow)
	_, h := vp.Visible()
	idx := vp.Y + my - v.operators.surfaceRect.Y
	if my >= v.operators.surfaceRect.Y+h || idx < 0 || idx >= len(v.treeSt.rows) {
		return true
	}
	row := v.treeSt.rows[idx]
	start, width := treePrefixLayout.PrefixColumns(core.TreePrefixRow{Depth: row.depth})
	x := mx - v.operators.surfaceRect.X + vp.X
	v.selectNode(row.node.ID)
	if x >= start+width && x < start+width+3 && len(row.node.Children) > 0 {
		v.toggleSelectedExpand()
	}
	return true
}

// durationOrDash writes a statement's time, "—" when EXPLAIN did not report
// it (an estimated plan has no execution time; SUMMARY off, no planning time).
func durationOrDash(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	return explain.FormatDuration(d)
}

// queryIDOrDash writes the query identifier, "—" when EXPLAIN did not report
// it (without VERBOSE, or compute_query_id off).
func queryIDOrDash(id int64) string {
	if id == 0 {
		return "—"
	}
	return strconv.FormatInt(id, 10)
}
