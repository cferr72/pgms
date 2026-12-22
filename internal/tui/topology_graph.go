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
	topologyCardHeight = 5
	topologyLayerGap   = 24
	topologyBranchGap  = 6
)

type topologyGraphTile struct {
	item                         *topologyTreeItem
	rect                         core.Rect
	semanticRoles, semanticNotes []string
}

type topologyGraphEdge struct {
	parent, child core.Rect
	item          *topologyTreeItem
	routeOffset   int
	startY, endY  int
	labelLane     int
	sameComponent bool
	semantic      bool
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

func firstTopologyGraphKey(roots []*topologyTreeItem) string {
	for _, root := range roots {
		if root != nil {
			return root.key
		}
	}
	return ""
}

func layoutTopologyGraphWithGap(roots []*topologyTreeItem, width, layerGap int) *topologyGraphLayout {
	if width < 20 {
		width = 20
	}
	layerGap = max(topologyLayerGap, layerGap)
	l := &topologyGraphLayout{byKey: make(map[string]int)}
	var place func(*topologyTreeItem, int, int) (int, int)
	place = func(item *topologyTreeItem, depth, top int) (int, int) {
		if item == nil {
			return top, top
		}
		children := item.children
		if !item.expanded {
			children = nil
		}
		x := depth * (width + layerGap)
		selfY := top
		bottom := top + topologyCardHeight
		if len(children) > 0 {
			cursor := top
			firstY, lastY := -1, -1
			for _, child := range children {
				childBottom, childY := place(child, depth+1, cursor)
				if firstY < 0 {
					firstY = childY
				}
				lastY = childY
				cursor = childBottom + topologyBranchGap
			}
			selfY = firstY + (lastY-firstY)/2
			bottom = max(cursor-topologyBranchGap, selfY+topologyCardHeight)
		}
		r := core.Rect{X: x, Y: selfY, W: width, H: topologyCardHeight}
		index := len(l.tiles)
		l.tiles = append(l.tiles, topologyGraphTile{item: item, rect: r})
		l.byKey[item.key] = index
		l.canvasW = max(l.canvasW, r.Right())
		l.canvasH = max(l.canvasH, bottom)
		for _, child := range children {
			if childIndex, ok := l.byKey[child.key]; ok {
				l.edges = append(l.edges, topologyGraphEdge{parent: r, child: l.tiles[childIndex].rect, item: child})
			}
		}
		return bottom, selfY
	}
	cursor := 0
	for _, root := range roots {
		if root == nil {
			continue
		}
		bottom, _ := place(root, 0, cursor)
		cursor = bottom + topologyBranchGap*2
	}
	sort.SliceStable(l.tiles, func(i, j int) bool {
		if l.tiles[i].rect.Y != l.tiles[j].rect.Y {
			return l.tiles[i].rect.Y < l.tiles[j].rect.Y
		}
		return l.tiles[i].rect.X < l.tiles[j].rect.X
	})
	clear(l.byKey)
	for i, tile := range l.tiles {
		l.byKey[tile.item.key] = i
	}
	l.canvasH = max(l.canvasH, cursor-topologyBranchGap*2)
	return l
}

func (d *TopologyDashboard) rebuildTopologyGraph() {
	if d.semanticView != "" {
		d.rebuildSemanticGraph()
		return
	}
	if len(d.graphRoots) == 0 {
		d.graphLayout = &topologyGraphLayout{byKey: map[string]int{}}
		d.graphViewport.View = d.graphCanvas
		d.graphViewport.ContentW = 0
		d.graphViewport.ContentH = 0
		d.graphViewport.Clamp()
		return
	}
	width := min(34, max(25, (d.graphCanvas.W-topologyLayerGap)/2))
	var registered func([]*topologyTreeItem) []*topologyTreeItem
	registered = func(items []*topologyTreeItem) []*topologyTreeItem {
		var out []*topologyTreeItem
		for _, item := range items {
			if item.row.node == nil {
				continue
			}
			copy := *item
			copy.children = registered(item.children)
			out = append(out, &copy)
		}
		return out
	}
	d.graphLayout = layoutTopologyGraphWithGap(registered(d.graphRoots), width, topologyLayerGap)
	// The hierarchy is a spanning forest. Add every other current registered
	// edge (cycles and multi-parent links included) as a directed graph edge.
	// Historical and unresolved relationships remain observation rows only.
	nodeTiles := make(map[string]core.Rect, len(d.graphLayout.tiles))
	for _, tile := range d.graphLayout.tiles {
		if tile.item.row.node != nil {
			nodeTiles[tile.item.row.node.ID] = tile.rect
		}
	}
	rowsByRelationship := make(map[string]topologyDisplayRow, len(d.snapshot.Relationships))
	for _, row := range topologyDisplayRows(d.snapshot, d.knownLabels) {
		if row.relationship != nil {
			rowsByRelationship[row.relationship.ID] = row
		}
	}
	edgeIDs := make(map[string]bool, len(d.graphLayout.edges))
	for _, edge := range d.graphLayout.edges {
		if edge.item != nil && edge.item.row.relationship != nil {
			edgeIDs[edge.item.row.relationship.ID] = true
		}
	}
	for i := range d.snapshot.Relationships {
		rel := &d.snapshot.Relationships[i]
		from, fromOK := nodeTiles[rel.FromID]
		to, toOK := nodeTiles[rel.ToID]
		if rel.State != topology.LinkCurrent || !fromOK || !toOK || edgeIDs[rel.ID] {
			continue
		}
		row := rowsByRelationship[rel.ID]
		item := &topologyTreeItem{key: "link:" + rel.ID, label: row.label, row: row}
		d.graphLayout.edges = append(d.graphLayout.edges, topologyGraphEdge{parent: from, child: to, item: item})
		edgeIDs[rel.ID] = true
	}
	components := layoutTopologyLayers(d.graphLayout)
	clear(nodeTiles)
	for _, tile := range d.graphLayout.tiles {
		if tile.item.row.node != nil {
			nodeTiles[tile.item.row.node.ID] = tile.rect
		}
	}
	for i := range d.graphLayout.edges {
		rel := d.graphLayout.edges[i].item.row.relationship
		if rel != nil {
			d.graphLayout.edges[i].sameComponent = components[rel.FromID] == components[rel.ToID]
		}
	}
	// Give each relationship its own source/target anchor and route lane.
	// Sorting by stable relationship identity keeps captures and navigation
	// deterministic even when the collector returns rows in a different order.
	parallel := make(map[string][]int)
	incoming := make(map[string][]int)
	outgoing := make(map[string][]int)
	for i, edge := range d.graphLayout.edges {
		rel := edge.item.row.relationship
		if rel == nil || rel.State != topology.LinkCurrent {
			continue
		}
		incoming[rel.ToID] = append(incoming[rel.ToID], i)
		outgoing[rel.FromID] = append(outgoing[rel.FromID], i)
		a, b := rel.FromID, rel.ToID
		if a > b {
			a, b = b, a
		}
		parallel[a+"\x00"+b] = append(parallel[a+"\x00"+b], i)
	}
	orderEdges := func(indexes []int) {
		sort.Slice(indexes, func(i, j int) bool {
			return d.graphLayout.edges[indexes[i]].item.row.relationship.ID < d.graphLayout.edges[indexes[j]].item.row.relationship.ID
		})
	}
	anchorRows := func(rect core.Rect, count, rank int) int {
		// Ports occupy the interior rows. One relationship uses the card's
		// center; several are spread evenly and symmetrically around it.
		numerator, denominator := (rank+1)*(rect.H-1), count+1
		return rect.Y + (numerator+denominator/2)/denominator
	}
	for nodeID, indexes := range incoming {
		sort.Slice(indexes, func(i, j int) bool {
			a, b := d.graphLayout.edges[indexes[i]], d.graphLayout.edges[indexes[j]]
			ay, by := nodeTiles[a.item.row.relationship.FromID].Y, nodeTiles[b.item.row.relationship.FromID].Y
			if ay != by {
				return ay < by
			}
			return a.item.row.relationship.ID < b.item.row.relationship.ID
		})
		if tile, ok := nodeTiles[nodeID]; ok {
			for rank, index := range indexes {
				d.graphLayout.edges[index].endY = anchorRows(tile, len(indexes), rank)
				if len(indexes) > 1 {
					d.graphLayout.edges[index].routeOffset = rank
					d.graphLayout.edges[index].labelLane = rank
				}
			}
		}
	}
	for nodeID, indexes := range outgoing {
		sort.Slice(indexes, func(i, j int) bool {
			a, b := d.graphLayout.edges[indexes[i]], d.graphLayout.edges[indexes[j]]
			ay, by := nodeTiles[a.item.row.relationship.ToID].Y, nodeTiles[b.item.row.relationship.ToID].Y
			if ay != by {
				return ay < by
			}
			return a.item.row.relationship.ID < b.item.row.relationship.ID
		})
		if tile, ok := nodeTiles[nodeID]; ok {
			for rank, index := range indexes {
				d.graphLayout.edges[index].startY = anchorRows(tile, len(indexes), rank)
			}
		}
	}
	for _, indexes := range parallel {
		orderEdges(indexes)
		if len(indexes) < 2 {
			continue
		}
		for i, index := range indexes {
			d.graphLayout.edges[index].routeOffset = i
			d.graphLayout.edges[index].labelLane = i
		}
	}
	// Every directed relationship crossing the same layer gap gets its own
	// trunk lane, including unrelated pairs of cards in that gap.
	lanes := make(map[string][]int)
	for i, edge := range d.graphLayout.edges {
		if edge.item == nil || edge.item.row.relationship == nil || edge.item.row.relationship.State != topology.LinkCurrent {
			continue
		}
		left, right := edge.parent.X, edge.child.X
		if right < left {
			left, right = right, left
		}
		routeForward := edge.child.X > edge.parent.X
		if edge.sameComponent && edge.item != nil && edge.item.row.relationship != nil {
			routeForward = true // SCC routes use the same external side, with distinct lanes.
		}
		key := fmt.Sprintf("%d:%d:%t", left, right, routeForward)
		lanes[key] = append(lanes[key], i)
	}
	for _, indexes := range lanes {
		sort.Slice(indexes, func(i, j int) bool {
			a, b := d.graphLayout.edges[indexes[i]], d.graphLayout.edges[indexes[j]]
			if a.startY != b.startY {
				return a.startY > b.startY
			}
			if a.endY != b.endY {
				return a.endY > b.endY
			}
			return a.item.row.relationship.ID < b.item.row.relationship.ID
		})
		for rank, index := range indexes {
			d.graphLayout.edges[index].routeOffset = rank + 1
			d.graphLayout.edges[index].labelLane = rank
		}
	}
	// Refresh edge endpoints and anchors from the final card positions.
	for i := range d.graphLayout.edges {
		e := &d.graphLayout.edges[i]
		rel := e.item.row.relationship
		if rel == nil {
			continue
		}
		if from, ok := nodeTiles[rel.FromID]; ok {
			e.parent = from
		}
		if to, ok := nodeTiles[rel.ToID]; ok {
			e.child = to
		}
		if indexes := outgoing[rel.FromID]; len(indexes) > 0 {
			for rank, index := range indexes {
				if index == i {
					e.startY = anchorRows(e.parent, len(indexes), rank)
					break
				}
			}
		}
		if indexes := incoming[rel.ToID]; len(indexes) > 0 {
			for rank, index := range indexes {
				if index == i {
					e.endY = anchorRows(e.child, len(indexes), rank)
					break
				}
			}
		}
	}
	for _, indexes := range parallel {
		if len(indexes) < 2 {
			continue
		}
		for rank, index := range indexes {
			e := &d.graphLayout.edges[index]
			// Reciprocal links otherwise use the center port at both ends and
			// overwrite each other's arrowheads. Opposite ports give each
			// directed relationship a separately traceable row at both cards.
			e.startY = anchorRows(e.parent, len(indexes), rank)
			e.endY = anchorRows(e.child, len(indexes), len(indexes)-1-rank)
		}
	}
	for _, tile := range d.graphLayout.tiles {
		d.graphLayout.canvasH = max(d.graphLayout.canvasH, tile.rect.Bottom())
	}
	if d.graphLayout.byKey[d.graphSelected] == 0 {
		if _, ok := d.graphLayout.byKey[d.graphSelected]; !ok {
			d.graphSelected = firstTopologyGraphKey(d.graphRoots)
		}
	}
	d.graphViewport.View = d.graphCanvas
	d.graphViewport.BarsInside = true
	d.graphViewport.ContentW = d.graphLayout.canvasW
	d.graphViewport.ContentH = d.graphLayout.canvasH
	d.graphViewport.Clamp()
}

// layoutTopologyLayers assigns registered nodes to Sugiyama-style layers.
// Strongly connected components are collapsed before assigning longest-path
// ranks, so cycles cannot make layer assignment recurse forever. The existing
// median sweeps then order nodes within each layer to reduce crossings.
func layoutTopologyLayers(layout *topologyGraphLayout) map[string]int {
	components := make(map[string]int)
	nodes := make(map[string]int)
	for i, tile := range layout.tiles {
		if tile.item != nil && tile.item.row.node != nil {
			nodes[tile.item.row.node.ID] = i
		}
	}
	if len(nodes) == 0 || len(nodes) != len(layout.tiles) {
		return components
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
		return components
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
	return components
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
	if d.semanticView == "" || d.graphLayout == nil {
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
		d.drawTopologyEdgeStage(clipped, edge, pal, false)
	}
	for _, edge := range d.graphLayout.edges {
		d.drawTopologyEdgeStage(clipped, edge, pal, true)
	}
	for _, tile := range d.graphLayout.tiles {
		d.drawTopologyTile(clipped, tile, pal)
	}
	track := tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.Border)
	vp.DrawScrollbars(s, track, theme.StyleScrollThumb())
}

func (d *TopologyDashboard) drawTopologyEdgeStage(s tcell.Screen, edge topologyGraphEdge, pal *theme.Palette, annotations bool) {
	if edge.semantic {
		d.drawSemanticEdge(s, edge, pal, annotations)
		return
	}
	r := d.graphCanvas
	xoff, yoff := d.graphViewport.X, d.graphViewport.Y
	p := edge.parent
	c := edge.child
	y1 := r.Y + p.Y + p.H/2 - yoff
	y2 := r.Y + c.Y + c.H/2 - yoff
	if edge.startY != 0 {
		y1 = r.Y + edge.startY - yoff
	}
	if edge.endY != 0 {
		y2 = r.Y + edge.endY - yoff
	}
	x1, x2 := 0, 0
	forward := c.X > p.X
	cycleForward := true
	if edge.sameComponent && edge.item != nil && edge.item.row.relationship != nil {
		rel := edge.item.row.relationship
		cycleForward = rel.FromID < rel.ToID
		forward = true
	}
	if edge.sameComponent {
		// Intra-SCC routes use separate external tracks. This preserves cycles
		// without running their connectors through a card in the component.
		x1, x2 = r.X+p.Right()-1-xoff, r.X+c.Right()-1-xoff
	} else if forward {
		x1 = r.X + p.Right() - 1 - xoff
		x2 = r.X + c.X - xoff
	} else {
		x1 = r.X + p.X - xoff
		x2 = r.X + c.Right() - 1 - xoff
	}
	// Keep the trunk in the destination half of the gap. This leaves a long,
	// clean source-side horizontal for the relationship badge. Parallel routes
	// shift the trunk within the gap, never by adding a loose segment beside a
	// card.
	direction := 1
	if !forward {
		direction = -1
	}
	gap := topologyGraphAbs(x2 - x1)
	badgeWidth := core.DisplayWidth(topologyGraphLinkBadge(edge.item.row.relationship))
	minSourceSpan := badgeWidth + 6 // label plus clear space before the corner
	trunkOffset := min(gap-3, minSourceSpan+edge.routeOffset*2)
	if edge.sameComponent {
		trunkOffset = minSourceSpan + edge.routeOffset*2
	}
	mid := x1 + direction*trunkOffset
	rel := edge.item.row.relationship
	style := tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.TextDim)
	if rel != nil {
		selectedID := ""
		if selected := d.graphTileByKey(d.graphSelected); selected != nil && selected.item.row.node != nil {
			selectedID = selected.item.row.node.ID
		}
		style = topologyGraphEdgeStyle(rel, selectedID, pal)
	}
	line := func(x, y, width int) {
		for col := x; col < x+width; col++ {
			glyph := '─'
			if rel != nil && rel.Confidence == topology.Inferred && (col-x1)%2 == 0 {
				glyph = '┄'
			}
			core.PutRune(s, col, y, glyph, style)
		}
	}
	arrowX := x2 - 1
	if edge.sameComponent || !forward {
		arrowX = x2 + 1
	}
	if !annotations {
		line(min(x1, mid), y1, topologyGraphAbs(mid-x1)+1)
		if y1 != y2 {
			top, height := min(y1, y2), topologyGraphAbs(y2-y1)+1
			for row := top; row < top+height; row++ {
				glyph := '│'
				if rel != nil && rel.Confidence == topology.Inferred && (row-top)%2 == 0 {
					glyph = '┆'
				}
				core.PutRune(s, mid, row, glyph, style)
			}
		}
		line(min(mid, arrowX), y2, topologyGraphAbs(arrowX-mid)+1)
		return
	}
	if rel != nil && (len(rel.Candidates) > 0 || rel.Kind == topology.UnknownLink) {
		core.PutRune(s, arrowX, y2, '?', style)
	} else {
		if edge.sameComponent && cycleForward {
			core.PutRune(s, x2+1, y2, '◀', style)
		} else if edge.sameComponent {
			core.PutRune(s, x2+1, y2, '▶', style)
		} else if forward {
			core.PutRune(s, x2-1, y2, '▶', style)
		} else {
			core.PutRune(s, x2+1, y2, '◀', style)
		}
	}
	label := topologyGraphLinkBadge(rel)
	labelW := core.DisplayWidth(label)
	labelY := y1
	labelX := x1 + direction*2
	if !forward {
		labelX -= labelW
	}
	available := topologyGraphAbs(mid-x1) - 4
	if label == "" || available < labelW+2 {
		return
	}
	label = " " + label + " "
	labelX += direction
	badgeStyle := topologyRelationshipStyle(rel, pal)
	core.DrawTextClipped(s, labelX, labelY, labelW+2, badgeStyle, label)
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

func topologyGraphEdgeStyle(rel *topology.Relationship, selectedNodeID string, pal *theme.Palette) tcell.Style {
	style := topologyRelationshipStyle(rel, pal)
	if selectedNodeID == "" {
		return style
	}
	if rel == nil || rel.FromID != selectedNodeID && rel.ToID != selectedNodeID {
		return tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.TextDim)
	}
	return style.Bold(true)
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
	role := topologyCardRole(tile.item)
	if strings.Contains(role, "AMBIGUOUS") || strings.Contains(role, "UNKNOWN") {
		border = tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.Warning)
	}
	core.DrawBoxWith(s, r, border, box)
	inner := r.Inner(1)
	if len(tile.semanticRoles) > 0 {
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
		return
	}
	name := topologyCardName(tile.item)
	core.DrawTextClipped(s, inner.X, inner.Y, inner.W, text.Bold(true), name)
	badgeStyle := topologyRoleStyle(tile.item, pal)
	core.DrawTextClipped(s, inner.X, inner.Y+1, inner.W, badgeStyle, role)
	state := topologyCardState(tile.item)
	core.DrawTextClipped(s, inner.X, inner.Y+2, inner.W, topologyStateStyle(tile.item, pal), state)
	if len(tile.item.children) > 0 {
		mark := "−"
		if !tile.item.expanded {
			mark = "+"
		}
		core.DrawText(s, inner.Right()-1, inner.Y, text, mark)
	}
}

func topologyCardName(item *topologyTreeItem) string {
	if strings.HasPrefix(item.key, "candidate:") {
		return item.label
	}
	if item.row.node != nil {
		return item.row.label
	}
	if item.row.relationship != nil {
		r := item.row.relationship
		if len(r.Candidates) > 0 {
			return "Ambiguous relationship"
		}
		if strings.HasPrefix(item.key, "peer:") {
			if r.Subscription != nil {
				return "Publisher unknown"
			}
			if r.Receiver != nil {
				return "Upstream unknown"
			}
			return "Unknown peer"
		}
	}
	if item.row.connectionError != nil {
		return "Collection error"
	}
	return item.label
}

func topologyCardRole(item *topologyTreeItem) string {
	if item.row.node != nil {
		var physical string
		switch item.row.node.Role {
		case topology.RolePrimary:
			physical = "primary"
		case topology.RoleStandby:
			physical = "standby"
		default:
			physical = "unknown"
		}
		logical := item.row.logicalRole
		if logical == "" || logical == "none observed" {
			return "P: " + physical
		}
		logical = strings.ReplaceAll(logical, "publisher and subscriber", "pub/sub")
		return "P: " + physical + " · L: " + logical
	}
	if item.row.relationship != nil {
		if strings.HasPrefix(item.key, "candidate:") {
			return "CANDIDATE ONLY"
		}
		if len(item.row.relationship.Candidates) > 0 {
			return "! AMBIGUOUS"
		}
		if item.row.relationship.Subscription != nil {
			return "PUBLISHER UNKNOWN"
		}
		if strings.Contains(strings.ToLower(topologyCardName(item)), "unknown") || item.row.relationship.Kind == topology.UnknownLink {
			return "? UNKNOWN PEER"
		}
		return topologyGraphLinkBadge(item.row.relationship)
	}
	if item.row.connectionError != nil {
		return "! COLLECTION ERROR"
	}
	return "OBSERVATION"
}

func topologyCardState(item *topologyTreeItem) string {
	if item.row.node != nil {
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
	if item.row.relationship != nil {
		r := item.row.relationship
		if r.State == topology.LinkStale {
			return "Link stale"
		}
		if len(r.Candidates) > 0 || r.State == topology.LinkUnresolved {
			return "Link unresolved"
		}
		if r.Confidence == topology.Inferred {
			return "Link inferred"
		}
		return "Link observed"
	}
	return "! ERROR"
}

func topologyRoleStyle(item *topologyTreeItem, pal *theme.Palette) tcell.Style {
	var fg tcell.Color
	if item.row.node != nil {
		switch item.row.node.Role {
		case topology.RolePrimary:
			fg = pal.ChartBlue
		case topology.RoleStandby:
			fg = pal.Success
		default:
			fg = pal.Warning
		}
	} else if item.row.relationship != nil {
		return topologyRelationshipStyle(item.row.relationship, pal)
	} else {
		fg = pal.Error
	}
	return tcell.StyleDefault.Background(pal.PanelBg).Foreground(fg).Bold(true)
}

func topologyStateStyle(item *topologyTreeItem, pal *theme.Palette) tcell.Style {
	state := strings.ToLower(topologyCardState(item))
	fg := pal.Success
	if strings.Contains(state, "error") || strings.Contains(state, "partial") || strings.Contains(state, "disconnected") || strings.Contains(state, "unavailable") {
		fg = pal.Error
	} else if strings.Contains(state, "inferred") || strings.Contains(state, "unresolved") || strings.Contains(state, "restricted") || strings.Contains(state, "stale") {
		fg = pal.Warning
	} else if strings.Contains(state, "observed") {
		fg = pal.Info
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

func (d *TopologyDashboard) handleGraphKey(ev *tcell.EventKey) bool {
	if d.graphLayout == nil || len(d.graphLayout.tiles) == 0 {
		return false
	}
	if ev.Modifiers()&tcell.ModCtrl == 0 && (ev.Key() == tcell.KeyEnter || ev.Key() == tcell.KeyRight || ev.Key() == tcell.KeyLeft) {
		if tile := d.graphTileByKey(d.graphSelected); tile != nil && len(tile.item.children) > 0 {
			open := !tile.item.expanded
			if ev.Key() == tcell.KeyRight {
				open = true
			} else if ev.Key() == tcell.KeyLeft {
				open = false
			}
			if open != tile.item.expanded {
				if d.treeExpanded == nil {
					d.treeExpanded = make(map[string]bool)
				}
				d.treeExpanded[tile.item.key] = open
				tile.item.expanded = open
				for _, root := range d.graphRoots {
					applyTreeExpansion(root, d.treeExpanded, d.filterText)
				}
				d.rebuildTopologyGraph()
				if d.tree != nil && d.hasSnapshot {
					d.refreshTopologyTree()
				}
				return true
			}
		}
	}
	if ev.Key() == tcell.KeyUp || ev.Key() == tcell.KeyDown {
		visible := d.graphLayout.tiles
		index := d.graphLayout.byKey[d.graphSelected]
		if ev.Key() == tcell.KeyUp {
			index = max(0, index-1)
		} else {
			index = min(len(visible)-1, index+1)
		}
		d.graphSelected = visible[index].item.key
		d.selectedTree = d.graphSelected
		if treeID, ok := d.treeIDByKey(d.graphSelected); ok {
			d.tree.SelectID(treeID)
		}
		d.graphViewport.EnsureVisible(visible[index].rect)
		return true
	}
	if ev.Modifiers()&tcell.ModCtrl != 0 && (ev.Key() == tcell.KeyLeft || ev.Key() == tcell.KeyRight) {
		step := core.WheelCells
		if ev.Key() == tcell.KeyLeft {
			step = -step
		}
		return d.graphViewport.ScrollBy(step, 0)
	}
	if ev.Modifiers()&tcell.ModCtrl != 0 && (ev.Key() == tcell.KeyLeft || ev.Key() == tcell.KeyRight) {
		step := core.WheelCells
		if ev.Key() == tcell.KeyLeft {
			step = -step
		}
		return d.graphViewport.ScrollBy(step, 0)
	}
	if bound, moved := d.graphViewport.ScrollKey(ev, max(1, d.graphCanvas.W/2)); bound {
		return moved || ev.Key() != tcell.KeyLeft && ev.Key() != tcell.KeyRight && ev.Key() != tcell.KeyUp && ev.Key() != tcell.KeyDown
	}
	return false
}

func (d *TopologyDashboard) setView(view int) {
	d.view = max(0, min(view, 2))
	d.diagnosticFilter = ""
	if d.grid != nil {
		d.refreshTopologyRows()
	}
	if d.view == 0 && d.semanticView == "" {
		d.graphSelected = d.selectedTree
	}
	if d.graphSelected == "" {
		d.graphSelected = firstTopologyGraphKey(d.graphRoots)
	}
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

func (d *TopologyDashboard) treeIDByKey(key string) (int, bool) {
	for id, item := range d.treeItems {
		if item.key == key {
			return id, true
		}
	}
	return 0, false
}

func (d *TopologyDashboard) topologyTabs() *controls.TabBar {
	bar := &controls.TabBar{Labels: []string{"Topology", "Observations", "Diagnostics"}, Active: d.view, Inset: 1}
	bar.SetBounds(d.bounds.X, d.bounds.Y+1, d.bounds.W)
	bar.OnSelect = d.setView
	return bar
}
