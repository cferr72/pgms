package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

const (
	topologyLayerGap  = 24
	topologyBranchGap = 6
)

type topologyGraphTile struct {
	item                         *topologyTreeItem
	rect                         core.Rect
	semanticRoles, semanticNotes []string
}

type topologyGraphEdge struct {
	parent, child core.Rect
	item          *topologyTreeItem
	path          []topologyPoint
	badge         topologyPoint
	badgeText     string
}

type topologyGraphLayout struct {
	simplified bool
	tiles      []topologyGraphTile
	edges      []topologyGraphEdge
	byKey      map[string]int
	canvasW    int
	canvasH    int
}

// layoutTopologyLayers assigns registered nodes to Sugiyama-style layers.
// Strongly connected components are collapsed before assigning longest-path
// ranks, so cycles cannot make layer assignment recurse forever.
// reduceTopologyCrossings then orders nodes within each layer to reduce crossings.
func layoutTopologyLayers(layout *topologyGraphLayout) {
	components := make(map[string]int)
	nodes := make(map[string]int)
	for i, tile := range layout.tiles {
		if tile.item != nil && tile.item.row.node != nil {
			nodes[tile.item.row.node.ID] = i
		}
	}
	if len(nodes) == 0 || len(nodes) != len(layout.tiles) {
		return
	}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	adj := make(map[string][]string, len(nodes))
	for _, edge := range layout.edges {
		if edge.item == nil || edge.item.row.relationship == nil || edge.item.row.relationship.State != topology.LinkCurrent {
			continue
		}
		rel := edge.item.row.relationship
		if _, ok := nodes[rel.FromID]; !ok {
			continue
		}
		if _, ok := nodes[rel.ToID]; !ok {
			continue
		}
		adj[rel.FromID] = append(adj[rel.FromID], rel.ToID)
	}
	for id := range adj {
		sort.Strings(adj[id])
	}

	index, low := map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	componentNames := make([]string, 0, len(nodes))
	next := 1
	var visit func(string)
	visit = func(id string) {
		index[id], low[id] = next, next
		next++
		stack = append(stack, id)
		onStack[id] = true
		for _, to := range adj[id] {
			if index[to] == 0 {
				visit(to)
				low[id] = min(low[id], low[to])
			} else if onStack[to] {
				low[id] = min(low[id], index[to])
			}
		}
		if low[id] != index[id] {
			return
		}
		component := len(componentNames)
		name := ""
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[last] = false
			components[last] = component
			if name == "" || last < name {
				name = last
			}
			if last == id {
				break
			}
		}
		componentNames = append(componentNames, name)
	}
	for _, id := range ids {
		if index[id] == 0 {
			visit(id)
		}
	}

	count := len(componentNames)
	dag := make([]map[int]bool, count)
	indegree := make([]int, count)
	for i := range dag {
		dag[i] = map[int]bool{}
	}
	for _, edge := range layout.edges {
		if edge.item == nil || edge.item.row.relationship == nil || edge.item.row.relationship.State != topology.LinkCurrent {
			continue
		}
		rel := edge.item.row.relationship
		a, aok := components[rel.FromID]
		b, bok := components[rel.ToID]
		if aok && bok && a != b && !dag[a][b] {
			dag[a][b] = true
			indegree[b]++
		}
	}
	queue := make([]int, 0, count)
	for i, degree := range indegree {
		if degree == 0 {
			queue = append(queue, i)
		}
	}
	lessComponent := func(a, b int) bool { return componentNames[a] < componentNames[b] }
	var componentLayer = make([]int, count)
	order := make([]int, 0, count)
	for len(queue) > 0 {
		sort.Slice(queue, func(i, j int) bool { return lessComponent(queue[i], queue[j]) })
		component := queue[0]
		queue = queue[1:]
		order = append(order, component)
		for nextComponent := range dag[component] {
			componentLayer[nextComponent] = max(componentLayer[nextComponent], componentLayer[component]+1)
			indegree[nextComponent]--
			if indegree[nextComponent] == 0 {
				queue = append(queue, nextComponent)
			}
		}
	}
	if len(order) != count {
		return
	}

	type laneGroup struct{ from, to int }
	laneCounts := map[laneGroup]int{}
	maxBadge := 0
	for _, edge := range layout.edges {
		if edge.item == nil || edge.item.row.relationship == nil {
			continue
		}
		rel := edge.item.row.relationship
		a, aok := components[rel.FromID]
		b, bok := components[rel.ToID]
		if !aok || !bok {
			continue
		}
		laneCounts[laneGroup{componentLayer[a], componentLayer[b]}]++
		maxBadge = max(maxBadge, core.DisplayWidth(topologyGraphLinkBadge(rel)))
	}
	maxLanes := 1
	for _, n := range laneCounts {
		maxLanes = max(maxLanes, n)
	}
	gap := max(topologyLayerGap, maxBadge+5+2*maxLanes)
	width := layout.tiles[0].rect.W
	layerByNode := make(map[string]int, len(nodes))
	for _, id := range ids {
		component := components[id]
		layer := componentLayer[component]
		layerByNode[id] = layer
		tile := &layout.tiles[nodes[id]]
		tile.rect.X = layer * (width + gap)
	}
	// Keep SCC members ordered by their previous vertical positions. The
	// crossing sweeps below may reorder components' members only where links
	// between layers provide useful evidence.
	columns := map[int][]int{}
	for i, tile := range layout.tiles {
		columns[tile.rect.X] = append(columns[tile.rect.X], i)
	}
	for _, indexes := range columns {
		sort.SliceStable(indexes, func(i, j int) bool {
			a, b := layout.tiles[indexes[i]], layout.tiles[indexes[j]]
			if a.rect.Y != b.rect.Y {
				return a.rect.Y < b.rect.Y
			}
			return a.item.key < b.item.key
		})
		bottom := 0
		for _, i := range indexes {
			layout.tiles[i].rect.Y = bottom
			bottom += layout.tiles[i].rect.H + topologyBranchGap
		}
	}
	reduceTopologyCrossings(layout)
	layout.canvasW, layout.canvasH = 0, 0
	for _, tile := range layout.tiles {
		layout.canvasW = max(layout.canvasW, tile.rect.Right())
		layout.canvasH = max(layout.canvasH, tile.rect.Bottom())
	}
}

func reduceTopologyCrossings(layout *topologyGraphLayout) {
	if layout == nil || len(layout.tiles) < 5 || len(layout.edges) < 2 {
		return
	}
	byNode := make(map[string]int, len(layout.tiles))
	columns := make(map[int][]int)
	for i, tile := range layout.tiles {
		columns[tile.rect.X] = append(columns[tile.rect.X], i)
		if tile.item != nil && tile.item.row.node != nil {
			byNode[tile.item.row.node.ID] = i
		}
	}
	var xs []int
	for x := range columns {
		xs = append(xs, x)
		sort.SliceStable(columns[x], func(i, j int) bool {
			a, b := layout.tiles[columns[x][i]], layout.tiles[columns[x][j]]
			if a.rect.Y != b.rect.Y {
				return a.rect.Y < b.rect.Y
			}
			return a.item.key < b.item.key
		})
	}
	sort.Ints(xs)
	neighbors := make(map[int][]int, len(layout.tiles))
	for _, edge := range layout.edges {
		if edge.item == nil || edge.item.row.relationship == nil || edge.item.row.relationship.State != topology.LinkCurrent {
			continue
		}
		rel := edge.item.row.relationship
		a, aok := byNode[rel.FromID]
		b, bok := byNode[rel.ToID]
		if aok && bok && layout.tiles[a].rect.X != layout.tiles[b].rect.X {
			neighbors[a] = append(neighbors[a], b)
			neighbors[b] = append(neighbors[b], a)
		}
	}
	for pass := 0; pass < 4; pass++ {
		for sweep := 0; sweep < 2; sweep++ {
			for step := 1; step < len(xs); step++ {
				column := step
				if sweep == 1 {
					column = len(xs) - 1 - step
				}
				x := xs[column]
				sort.SliceStable(columns[x], func(i, j int) bool {
					a, b := columns[x][i], columns[x][j]
					score := func(node int) float64 {
						var sum float64
						n := 0
						for _, other := range neighbors[node] {
							if (sweep == 0 && layout.tiles[other].rect.X < x) || (sweep == 1 && layout.tiles[other].rect.X > x) {
								sum += float64(layout.tiles[other].rect.Y + layout.tiles[other].rect.H/2)
								n++
							}
						}
						if n == 0 {
							return float64(layout.tiles[node].rect.Y + layout.tiles[node].rect.H/2)
						}
						return sum / float64(n)
					}
					sa, sb := score(a), score(b)
					if sa != sb {
						return sa < sb
					}
					return layout.tiles[a].item.key < layout.tiles[b].item.key
				})
				bottom := 0
				for _, index := range columns[x] {
					layout.tiles[index].rect.Y = bottom
					bottom += layout.tiles[index].rect.H + topologyBranchGap
				}
			}
		}
	}
	layout.canvasH = 0
	for _, tile := range layout.tiles {
		layout.canvasH = max(layout.canvasH, tile.rect.Bottom())
	}
}

func (d *TopologyDashboard) graphTileByKey(key string) *topologyGraphTile {
	if d.graphLayout == nil {
		return nil
	}
	i, ok := d.graphLayout.byKey[key]
	if !ok || i < 0 || i >= len(d.graphLayout.tiles) {
		return nil
	}
	return &d.graphLayout.tiles[i]
}

func (d *TopologyDashboard) drawTopologyGraph(s tcell.Screen) {
	r := d.graphCanvas
	core.FillRect(s, r, ' ', theme.StylePanel())
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if d.graphLayout == nil {
		d.rebuildTopologyGraph()
	}
	if d.graphLayout == nil || len(d.graphLayout.tiles) == 0 {
		message := "No topology observations yet · F5 to refresh"
		if d.collecting {
			message = "Collecting topology observations…"
		} else if d.err != nil {
			message = "Topology collection failed: " + firstErrorLine(d.err.Error())
		}
		core.DrawTextClipped(s, r.X+1, r.Y, r.W-2, theme.StylePanel(), message)
		return
	}
	vp := &d.graphViewport
	vp.View, vp.BarsInside = r, true
	vp.ContentW, vp.ContentH = d.graphLayout.canvasW, d.graphLayout.canvasH
	vp.Clamp()
	clipped := core.NewClipScreen(s)
	clipped.SetClip(r)
	pal := theme.Active()
	for _, edge := range d.graphLayout.edges {
		d.drawSemanticEdge(clipped, edge, pal, false)
	}
	for _, edge := range d.graphLayout.edges {
		d.drawSemanticEdge(clipped, edge, pal, true)
	}
	for _, tile := range d.graphLayout.tiles {
		d.drawTopologyTile(clipped, tile, pal)
	}
	track := tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.Border)
	vp.DrawScrollbars(s, track, theme.StyleScrollThumb())
}

func topologyGraphLinkBadge(r *topology.Relationship) string {
	if r == nil {
		return ""
	}
	var label string
	switch {
	case len(r.Candidates) > 0:
		label = "AMBIGUOUS"
	case r.Subscription != nil:
		label = "LOGICAL"
	case r.Kind == topology.Physical && r.Sender != nil && strings.EqualFold(r.Sender.SyncState, "sync"):
		label = "SYNC"
	case r.Kind == topology.Physical:
		label = "ASYNC"
	case r.Kind == topology.Logical:
		label = "LOGICAL"
	default:
		label = "UNKNOWN"
	}
	if r.Confidence == topology.Inferred {
		label = "~ " + label
	}
	if r.State == topology.LinkStale {
		label += " STALE"
	}
	return label
}

func topologyRelationshipStyle(r *topology.Relationship, pal *theme.Palette) tcell.Style {
	fg := pal.Text
	if r != nil {
		switch {
		case len(r.Candidates) > 0, r.State == topology.LinkUnresolved:
			fg = pal.Warning
		case r.State == topology.LinkStale:
			fg = pal.Warning
		case r.Kind == topology.Logical:
			fg = pal.ChartPurple
		case r.Kind == topology.Physical && r.Sender != nil && strings.EqualFold(r.Sender.SyncState, "sync"):
			fg = pal.Success
		case r.Kind == topology.Physical:
			fg = pal.ChartCyan
		default:
			fg = pal.Warning
		}
		if r.Confidence == topology.Inferred {
			fg = pal.Warning
		}
	}
	return tcell.StyleDefault.Background(pal.PanelBg).Foreground(fg).Bold(true)
}

func (d *TopologyDashboard) drawTopologyTile(s tcell.Screen, tile topologyGraphTile, pal *theme.Palette) {
	canvas := d.graphCanvas
	r := core.Rect{X: canvas.X + tile.rect.X - d.graphViewport.X, Y: canvas.Y + tile.rect.Y - d.graphViewport.Y, W: tile.rect.W, H: tile.rect.H}
	if !topologyGraphRectsOverlap(canvas, r) {
		return
	}
	border := tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.Border)
	text := tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.Text)
	box := core.SingleBox
	if tile.item.key == d.graphSelected {
		// The active frame's line on the canvas ground, not the window frame's.
		border = border.Foreground(theme.StyleActiveBorder().GetForeground())
		box = core.DoubleBox
	}
	core.DrawBoxWith(s, r, border, box)
	inner := r.Inner(1)
	core.DrawTextClipped(s, inner.X, inner.Y+1, inner.W, text.Bold(true), tile.item.label)
	y := inner.Y + 2
	for _, role := range tile.semanticRoles {
		style := badgeStyleForSemanticRole(role, pal)
		core.DrawTextClipped(s, inner.X, y, inner.W, style, role)
		y++
	}
	core.DrawTextClipped(s, inner.X, y, inner.W, topologyStateStyle(tile.item, pal), strings.ReplaceAll(strings.ToUpper(strings.Replace(topologyCardState(tile.item), "Monitor ", "MONITORING · ", 1)), "MONITORING · CONNECTED", "MONITORING · ON"))
	y++
	for _, note := range tile.semanticNotes {
		core.DrawTextClipped(s, inner.X, y, inner.W, text, note)
		y++
	}
}

// topologyCardState is a card's monitoring line; every card has a node.
func topologyCardState(item *topologyTreeItem) string {
	switch topologyMonitoringState(item.row.node) {
	case "disconnected":
		return "Monitor disconnected"
	case "partial collection":
		return "Monitor partial"
	case "unavailable (registration open)":
		return "Monitor unavailable"
	}
	if hasHiddenTopologyFamily(item.row.node) {
		return "Monitor restricted"
	}
	return "Monitor connected"
}

func topologyStateStyle(item *topologyTreeItem, pal *theme.Palette) tcell.Style {
	fg := pal.Error
	switch topologyCardState(item) {
	case "Monitor connected":
		fg = pal.Success
	case "Monitor restricted":
		fg = pal.Warning
	}
	return tcell.StyleDefault.Background(pal.PanelBg).Foreground(fg)
}

func (d *TopologyDashboard) topologySummary() string {
	if !d.hasSnapshot {
		if d.collecting {
			return fmt.Sprintf("%d registered · %d connected · %d selected · collecting…", len(d.registrations), d.connectedCount(), d.selectedCount())
		}
		if d.err != nil {
			return fmt.Sprintf("0 servers · 0 inferred links · 0 unresolved · 0 warnings [W] · %d errors [E]", d.topologyErrorCount())
		}
		return fmt.Sprintf("%d registered · %d connected · %d selected · no sample · F5 refresh · S choose sessions", len(d.registrations), d.connectedCount(), d.selectedCount())
	}
	return fmt.Sprintf("%d registered · %d connected · %d selected · %d observed · %d inferred links · %d unresolved · %d warnings [W] · %d errors [E]",
		len(d.registrations), d.connectedCount(), d.selectedCount(), d.observedNodeCount(), d.topologyInferenceCount(), d.topologyUnresolvedCount(), d.topologyWarningCount(), d.topologyErrorCount())
}

func (d *TopologyDashboard) topologyInferenceCount() int {
	inferred := 0
	for _, r := range d.snapshot.Relationships {
		if r.Confidence == topology.Inferred {
			inferred++
		}
	}
	return inferred
}

func (d *TopologyDashboard) topologyUnresolvedCount() int {
	count := 0
	for _, r := range d.snapshot.Relationships {
		if r.State == topology.LinkUnresolved {
			count++
		}
	}
	return count
}
func (d *TopologyDashboard) topologyWarningCount() int { return d.diagnosticCount("Warning") }
func (d *TopologyDashboard) topologyErrorCount() int   { return d.diagnosticCount("Error") }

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

func (d *TopologyDashboard) setView(view int) {
	d.view = max(0, min(view, 2))
	d.diagnosticFilter = ""
	d.refreshTopologyRows()
}

func topologyGraphAbs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func topologyGraphRectsOverlap(a, b core.Rect) bool {
	return a.X < b.Right() && b.X < a.Right() && a.Y < b.Bottom() && b.Y < a.Bottom()
}

func (d *TopologyDashboard) topologyTabs() *controls.TabBar {
	bar := &controls.TabBar{Labels: []string{"Topology", "Observations", "Diagnostics"}, Active: d.view, Inset: 1}
	bar.SetBounds(d.bounds.X, d.bounds.Y+1, d.bounds.W)
	bar.OnSelect = d.setView
	return bar
}
