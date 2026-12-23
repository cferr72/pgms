package tui

import (
	"container/heap"
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

type topologyPoint struct{ x, y int }
type topologySemanticLink struct {
	from, to string
	row      topologyDisplayRow
}
type topologyComponent struct {
	coords map[string]topologyPoint
	w, h   int
	key    string
}

func semanticGroups(ids []string, links []topologySemanticLink) [][]string {
	parent := map[string]string{}
	for _, id := range ids {
		parent[id] = id
	}
	var find func(string) string
	find = func(id string) string {
		if parent[id] != id {
			parent[id] = find(parent[id])
		}
		return parent[id]
	}
	for _, link := range links {
		if link.row.relationship.Kind != topology.Physical {
			continue
		}
		a, b := find(link.from), find(link.to)
		if a != b {
			parent[max(a, b)] = min(a, b)
		}
	}
	groups := map[string][]string{}
	for _, id := range ids {
		root := find(id)
		groups[root] = append(groups[root], id)
	}
	result := [][]string{}
	for _, group := range groups {
		sort.Strings(group)
		result = append(result, group)
	}
	sort.Slice(result, func(i, j int) bool { return result[i][0] < result[j][0] })
	return result
}

func semanticExtent(coords map[string]topologyPoint, w, h int) (int, int) {
	right, bottom := 0, 0
	for _, p := range coords {
		right = max(right, p.x+w)
		bottom = max(bottom, p.y+h)
	}
	return right, bottom
}

func semanticOverflow(w, h, vw, vh int) float64 {
	return max(1, float64(w)/float64(max(1, vw))) * max(1, float64(h)/float64(max(1, vh)))
}

func semanticTree(ids []string, links []topologySemanticLink, w, h, vw, vh int, vertical bool) map[string]topologyPoint {
	children := map[string][]string{}
	indegree := map[string]int{}
	for _, link := range links {
		children[link.from] = append(children[link.from], link.to)
		indegree[link.to]++
	}
	for _, ch := range children {
		sort.Strings(ch)
	}
	breadth, depth := w+5, h+2
	if !vertical {
		breadth, depth = h+3, w+12
	}
	seen := map[string]bool{}
	var place func(string) map[string]topologyPoint
	place = func(id string) map[string]topologyPoint {
		seen[id] = true
		coords := map[string]topologyPoint{}
		contour := map[int]int{}
		first, last := -1, 0
		for _, child := range children[id] {
			if seen[child] {
				continue
			}
			branch := place(child)
			shift := 0
			for _, p := range branch {
				if right, ok := contour[p.y+1]; ok {
					shift = max(shift, right+breadth-p.x)
				}
			}
			for n, p := range branch {
				p.x += shift
				p.y++
				coords[n] = p
				contour[p.y] = max(contour[p.y], p.x)
			}
			if first < 0 {
				first = coords[child].x
			}
			last = coords[child].x
		}
		center := 0
		if first >= 0 {
			center = (first + last) / 2
		}
		coords[id] = topologyPoint{center, 0}
		return coords
	}
	components := []topologyComponent{}
	for _, group := range semanticGroups(ids, links) {
		roots := append([]string(nil), group...)
		sort.SliceStable(roots, func(i, j int) bool { return indegree[roots[i]] == 0 && indegree[roots[j]] != 0 })
		raw := map[string]topologyPoint{}
		offset := 0
		for _, root := range roots {
			if seen[root] {
				continue
			}
			branch := place(root)
			right := offset
			for id, p := range branch {
				p.x += offset
				raw[id] = p
				right = max(right, p.x+breadth)
			}
			offset = right
		}
		for id, p := range raw {
			if vertical {
				p.y *= depth
			} else {
				p = topologyPoint{p.y * depth, p.x}
			}
			raw[id] = p
		}
		cw, ch := semanticExtent(raw, w, h)
		components = append(components, topologyComponent{raw, cw, ch, group[0]})
	}
	return semanticPack(components, w, h, vw, vh)
}

func semanticPack(components []topologyComponent, w, h, vw, vh int) map[string]topologyPoint {
	var best map[string]topologyPoint
	bestOverflow := 1e100
	bestArea, bestWidth := 0, 0
	for order := 0; order < 3; order++ {
		sort.SliceStable(components, func(i, j int) bool {
			a, b := components[i], components[j]
			av, bv := a.w, b.w
			if order == 1 {
				av, bv = a.h, b.h
			}
			if order == 2 {
				av, bv = a.w*a.h, b.w*b.h
			}
			if av != bv {
				return av > bv
			}
			if order == 0 && a.h != b.h {
				return a.h > b.h
			}
			if order == 1 && a.w != b.w {
				return a.w > b.w
			}
			return a.key < b.key
		})
		for _, column := range []bool{false, true} {
			coords := map[string]topologyPoint{}
			placed := []core.Rect{}
			right, bottom := 0, 0
			x, y, rowH := 0, 0, 0
			for _, c := range components {
				if len(components) > 24 {
					if x > 0 && x+c.w > vw {
						x = 0
						y += rowH + 2
						rowH = 0
					}
				} else {
					xs, ys := []int{0}, []int{0}
					for _, r := range placed {
						xs = append(xs, r.Right()+3)
						ys = append(ys, r.Bottom()+2)
					}
					score := 1e100
					primary, secondary, area := 0, 0, 0
					for _, cx := range xs {
						for _, cy := range ys {
							candidate := core.Rect{X: cx, Y: cy, W: c.w + 3, H: c.h + 2}
							clear := true
							for _, r := range placed {
								padded := r
								padded.W += 3
								padded.H += 2
								if topologyGraphRectsOverlap(candidate, padded) {
									clear = false
									break
								}
							}
							if !clear {
								continue
							}
							rw, rh := max(right, cx+c.w), max(bottom, cy+c.h)
							s := semanticOverflow(rw, rh, vw, vh)
							p, q := cy, cx
							if column {
								p, q = cx, cy
							}
							if s < score || s == score && (p < primary || p == primary && (q < secondary || q == secondary && rw*rh < area)) {
								score, primary, secondary, area = s, p, q, rw*rh
								x, y = cx, cy
							}
						}
					}
				}
				for id, p := range c.coords {
					coords[id] = topologyPoint{p.x + x, p.y + y}
				}
				placed = append(placed, core.Rect{X: x, Y: y, W: c.w, H: c.h})
				right, bottom = max(right, x+c.w), max(bottom, y+c.h)
				if len(components) > 24 {
					x += c.w + 3
					rowH = max(rowH, c.h)
				}
			}
			score := semanticOverflow(right, bottom, vw, vh)
			if score < bestOverflow || score == bestOverflow && (right*bottom < bestArea || right*bottom == bestArea && right < bestWidth) {
				best, bestOverflow, bestArea, bestWidth = coords, score, right*bottom, right
			}
		}
	}
	return best
}

func semanticRoles(row topologyDisplayRow, relay bool) []string {
	roles := []string{}
	switch row.node.Role {
	case topology.RolePrimary:
		if relay {
			roles = append(roles, "PHYSICAL PRIMARY")
		}
	case topology.RoleStandby:
		roles = append(roles, "PHYSICAL STANDBY")
	default:
		roles = append(roles, "PHYSICAL UNKNOWN")
	}
	if relay && row.node.Role == topology.RoleStandby {
		roles = append(roles, "PHYSICAL RELAY")
	}
	if strings.Contains(row.logicalRole, "publisher") {
		roles = append(roles, "LOGICAL PUBLISHER")
	}
	if strings.Contains(row.logicalRole, "subscriber") {
		roles = append(roles, "LOGICAL SUBSCRIBER")
	}
	if len(roles) == 0 {
		roles = append(roles, "SERVER")
	}
	return roles
}

// rebuildTopologyGraph lays out the view chosen: overview, physical, logical
// or focus.
func (d *TopologyDashboard) rebuildTopologyGraph() {
	rows := topologyDisplayRows(d.snapshot, d.knownLabels)
	items := map[string]*topologyTreeItem{}
	ids := []string{}
	allLinks := []topologySemanticLink{}
	relay := map[string]bool{}
	for _, row := range rows {
		if row.node == nil {
			continue
		}
		id := row.node.ID
		items[id] = &topologyTreeItem{key: topologyDisplayRowKey(row), label: row.label, row: row}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := items[ids[i]].label, items[ids[j]].label
		if a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
	for _, row := range rows {
		r := row.relationship
		if r == nil || r.State != topology.LinkCurrent || items[r.FromID] == nil || items[r.ToID] == nil {
			continue
		}
		allLinks = append(allLinks, topologySemanticLink{r.FromID, r.ToID, row})
		if r.Kind == topology.Physical {
			relay[r.FromID] = true
		}
	}
	sort.Slice(allLinks, func(i, j int) bool { return allLinks[i].row.relationship.ID < allLinks[j].row.relationship.ID })
	if d.filterText != "" {
		included := map[string]bool{}
		var visit func([]*topologyTreeItem)
		visit = func(roots []*topologyTreeItem) {
			for _, root := range roots {
				if root.row.node != nil {
					included[root.row.node.ID] = true
				}
				visit(root.children)
			}
		}
		visit(buildTopologyTree(d.snapshot, d.knownLabels, d.filterText))
		subset := []string{}
		for _, id := range ids {
			if included[id] {
				subset = append(subset, id)
			} else {
				delete(items, id)
			}
		}
		ids = subset
		filtered := []topologySemanticLink{}
		for _, link := range allLinks {
			if included[link.from] && included[link.to] {
				filtered = append(filtered, link)
			}
		}
		allLinks = filtered
	}

	if items[d.semanticSelected] == nil && len(ids) > 0 {
		d.semanticSelected = ids[0]
		for _, id := range ids {
			if relay[id] && items[id].row.node.Role == topology.RolePrimary {
				d.semanticSelected = id
				break
			}
		}
	}
	d.semanticServers = append([]string(nil), ids...)
	roles := map[string][]string{}
	notes := map[string][]string{}
	for id, item := range items {
		roles[id] = semanticRoles(item.row, relay[id])
	}
	links := []topologySemanticLink{}
	for _, link := range allLinks {
		kind := link.row.relationship.Kind
		if d.semanticView == "physical" && kind == topology.Physical ||
			d.semanticView == "logical" && kind == topology.Logical ||
			d.semanticView == "focus" && (link.from == d.semanticSelected || link.to == d.semanticSelected) {
			links = append(links, link)
		}
	}
	if d.semanticView == "overview" {
		groupIDs := []string{}
		groupOf := map[string]string{}
		groups := semanticGroups(ids, allLinks)
		for _, group := range groups {
			sort.Slice(group, func(i, j int) bool {
				a, b := items[group[i]].label, items[group[j]].label
				if a != b {
					return a < b
				}
				return group[i] < group[j]
			})
		}
		sort.Slice(groups, func(i, j int) bool {
			a, b := items[groups[i][0]].label, items[groups[j][0]].label
			if a != b {
				return a < b
			}
			return groups[i][0] < groups[j][0]
		})
		for i, group := range groups {
			id := fmt.Sprintf("P%02d", i+1)
			groupIDs = append(groupIDs, id)
			names := []string{}
			rep := group[0]
			selectedRep := ""
			for _, member := range group {
				groupOf[member] = id
				names = append(names, items[member].label)
				if items[member].row.node.Role == topology.RolePrimary {
					rep = member
				}
				if member == d.semanticSelected {
					selectedRep = member
				}
			}
			sort.Strings(names)
			representative := items[rep].label
			if selectedRep != "" {
				rep = selectedRep
			}
			row := items[rep].row
			row.detailLines = append([]string{"Physical group: " + strings.Join(names, ", ")}, topologyDetailLines(row)...)
			items[id] = &topologyTreeItem{key: "group:" + id, label: id + " physical group", row: row}
			roles[id] = []string{"PHYSICAL GROUP"}
			notes[id] = []string{fmt.Sprintf("%d servers", len(group)), representative}
			if len(group) == 1 {
				notes[id][0] = "1 server"
			}
			if len(group) > 1 {
				notes[id][1] += fmt.Sprintf(" +%d", len(group)-1)
			}
		}
		for _, link := range allLinks {
			if link.row.relationship.Kind == topology.Logical {
				link.from, link.to = groupOf[link.from], groupOf[link.to]
				links = append(links, link)
			}
		}
		ids = groupIDs
		d.graphSelected = "group:" + groupOf[d.semanticSelected]
	} else {
		if d.semanticView != "physical" {
			visible := map[string]bool{}
			if d.semanticView == "focus" {
				visible[d.semanticSelected] = true
			}
			for _, link := range links {
				visible[link.from] = true
				visible[link.to] = true
			}
			filtered := []string{}
			for _, id := range ids {
				if visible[id] {
					filtered = append(filtered, id)
				}
			}
			ids = filtered
			if d.semanticView == "logical" && len(ids) > 0 && !visible[d.semanticSelected] {
				d.semanticSelected = ids[0]
			}
			if d.semanticView == "logical" {
				d.semanticServers = append([]string(nil), ids...)
			}
		}
		if item := items[d.semanticSelected]; item != nil {
			d.graphSelected = item.key
		}
	}
	w, h := 30, 7
	for _, id := range ids {
		w = max(w, core.DisplayWidth(items[id].label)+2)
		for _, line := range notes[id] {
			w = max(w, core.DisplayWidth(line)+2)
		}
		h = max(h, 5+len(roles[id])+len(notes[id]))
	}
	w = min(44, w)
	vw, vh := max(1, d.graphCanvas.W-1), max(1, d.graphCanvas.H-1)
	var coords map[string]topologyPoint
	vertical := d.semanticOrientation != "horizontal"
	if d.semanticView == "physical" {
		coords = semanticTree(ids, links, w, h, vw, vh, vertical)
		if d.semanticOrientation == "auto" {
			other := semanticTree(ids, links, w, h, vw, vh, false)
			aw, ah := semanticExtent(coords, w, h)
			bw, bh := semanticExtent(other, w, h)
			a, b := semanticOverflow(aw, ah, vw, vh), semanticOverflow(bw, bh, vw, vh)
			if b < a || b == a && bw*bh < aw*ah {
				coords = other
				vertical = false
			}
		}
		d.semanticActual = "vertical"
		if !vertical {
			d.semanticActual = "horizontal"
		}
	} else {
		coords = semanticNonPhysicalPlacement(ids, links, w, h, vw, vh, d.semanticView, d.semanticSelected)
	}
	layout := &topologyGraphLayout{byKey: map[string]int{}}
	for _, id := range ids {
		p := coords[id]
		tile := topologyGraphTile{item: items[id], rect: core.Rect{X: p.x, Y: p.y, W: w, H: h}, semanticRoles: roles[id], semanticNotes: notes[id]}
		layout.byKey[tile.item.key] = len(layout.tiles)
		layout.tiles = append(layout.tiles, tile)
	}
	byID := map[string]core.Rect{}
	for i, id := range ids {
		byID[id] = layout.tiles[i].rect
	}
	for _, link := range links {
		a, b := byID[link.from], byID[link.to]
		edge := topologyGraphEdge{parent: a, child: b, item: &topologyTreeItem{row: link.row}}
		layout.edges = append(layout.edges, edge)
	}
	semanticRoutes(layout, links, d.semanticView == "physical", vertical)
	layout.canvasW, layout.canvasH = semanticExtent(coords, w, h)
	for _, edge := range layout.edges {
		for _, p := range edge.path {
			layout.canvasW = max(layout.canvasW, p.x+1)
			layout.canvasH = max(layout.canvasH, p.y+1)
		}
		layout.canvasW = max(layout.canvasW, edge.badge.x+len(edge.badgeText))
	}
	d.graphLayout = layout
	d.graphViewport.View = d.graphCanvas
	d.graphViewport.BarsInside = true
	d.graphViewport.ContentW, d.graphViewport.ContentH = layout.canvasW, layout.canvasH
	d.graphViewport.Clamp()
}

func semanticNonPhysicalPlacement(ids []string, links []topologySemanticLink, w, h, vw, vh int, view, selected string) map[string]topologyPoint {
	coords := map[string]topologyPoint{}
	if view == "overview" {
		slots := []topologyPoint{{w + 12, 0}, {0, 0}, {0, h + 2}, {0, 2 * (h + 2)}, {2 * (w + 12), 2 * (h + 2)}}
		for i, id := range ids {
			p := topologyPoint{0, i * (h + 2)}
			if i < len(slots) {
				p = slots[i]
			}
			coords[id] = topologyPoint{p.x + 4, p.y + 4}
		}
		return coords
	}
	if view == "focus" {
		incoming, outgoing := map[string]bool{}, map[string]bool{}
		for _, link := range links {
			if link.to == selected {
				incoming[link.from] = true
			}
			if link.from == selected {
				outgoing[link.to] = true
			}
		}
		left, right := 0, 0
		for _, id := range ids {
			if id == selected {
				coords[id] = topologyPoint{w + 12, h + 2}
				continue
			}
			if outgoing[id] {
				coords[id] = topologyPoint{2 * (w + 12), right * (h + 2)}
				right++
			} else {
				coords[id] = topologyPoint{0, left * (h + 2)}
				left++
			}
		}
		return coords
	}
	if coords := semanticSmallPlacement(ids, links, w, h, vw, vh); coords != nil {
		return coords
	}
	if view == "logical" && len(ids) > 6 {
		layout := &topologyGraphLayout{}
		for i, id := range ids {
			layout.tiles = append(layout.tiles, topologyGraphTile{item: &topologyTreeItem{key: id, row: topologyDisplayRow{node: &topology.Node{ID: id}}}, rect: core.Rect{Y: i * (h + 2), W: w, H: h}})
		}
		for _, link := range links {
			layout.edges = append(layout.edges, topologyGraphEdge{item: &topologyTreeItem{row: link.row}})
		}
		layoutTopologyLayers(layout)
		for _, tile := range layout.tiles {
			coords[tile.item.key] = topologyPoint{tile.rect.X + 4, tile.rect.Y + 4}
		}
		return coords
	}
	// Pack compact rectangular cards.
	columns := max(1, min(3, vw/(w+12)))
	for i, id := range ids {
		coords[id] = topologyPoint{2 + (i%columns)*(w+12), 2 + (i/columns)*(h+4)}
	}
	return coords
}

// Visit the cells of orthogonal route segments, counting a shared bend once.
func semanticPathCells(path []topologyPoint, visit func(topologyPoint)) {
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		for x := min(a.x, b.x); x <= max(a.x, b.x); x++ {
			for y := min(a.y, b.y); y <= max(a.y, b.y); y++ {
				p := topologyPoint{x, y}
				if i > 1 && p == a {
					continue
				}
				visit(p)
			}
		}
	}
}

func semanticPointCells(path []topologyPoint) map[topologyPoint]bool {
	cells := map[topologyPoint]bool{}
	semanticPathCells(path, func(p topologyPoint) { cells[p] = true })
	return cells
}

func semanticCompact(path []topologyPoint) []topologyPoint {
	out := []topologyPoint{}
	for _, p := range path {
		n := len(out)
		if n > 0 && out[n-1] == p {
			continue
		}
		if n > 1 && (out[n-2].x == out[n-1].x && out[n-1].x == p.x || out[n-2].y == out[n-1].y && out[n-1].y == p.y) {
			out = out[:n-1]
		}
		out = append(out, p)
	}
	return out
}

// Limit detailed routing before allocating per-cell occupancy maps. The
// estimate covers port-pair candidate scans, and searches share a pop budget.
const semanticDetailedCellBudget = 2_000_000
const semanticSearchBudget = 24_000

func semanticRoutes(layout *topologyGraphLayout, links []topologySemanticLink, physical, vertical bool) {
	work := 0
	for _, edge := range layout.edges {
		a, b := edge.parent, edge.child
		span := topologyGraphAbs(a.X-b.X) + topologyGraphAbs(a.Y-b.Y) + a.W + b.W + a.H + b.H
		work += 128 * span
		if work > semanticDetailedCellBudget || !physical && len(layout.edges) > 2*len(layout.tiles) {
			semanticSimplifiedRoutes(layout)
			return
		}
	}
	searchBudget := semanticSearchBudget
	used := map[topologyPoint]bool{}
	blocked := map[topologyPoint]bool{}
	for _, tile := range layout.tiles {
		r := tile.rect
		for x := r.X; x < r.Right(); x++ {
			for y := r.Y; y < r.Bottom(); y++ {
				blocked[topologyPoint{x, y}] = true
			}
		}
	}
	outgoing := map[string][]int{}
	for i, link := range links {
		outgoing[link.from] = append(outgoing[link.from], i)
	}
	for _, indices := range outgoing {
		sort.SliceStable(indices, func(i, j int) bool {
			a, b := layout.edges[indices[i]].child, layout.edges[indices[j]].child
			if vertical {
				return a.X < b.X
			}
			return a.Y < b.Y
		})
	}
	for i := range layout.edges {
		e := &layout.edges[i]
		a, b := e.parent, e.child
		if physical {
			rank, count := 0, len(outgoing[links[i].from])
			for j, index := range outgoing[links[i].from] {
				if index == i {
					rank = j
				}
			}
			if vertical {
				port := a.W / 2
				if count > 1 {
					port = 2 + rank*(a.W-5)/(count-1)
				}
				start, end := topologyPoint{a.X + port, a.Bottom() - 1}, topologyPoint{b.X + b.W/2, b.Y - 1}
				e.path = semanticCompact([]topologyPoint{start, {start.x, a.Bottom()}, {end.x, a.Bottom()}, end})
			} else {
				port := a.H / 2
				if count > 1 {
					port = 1 + rank*(a.H-3)/(count-1)
				}
				start, end := topologyPoint{a.Right() - 1, a.Y + port}, topologyPoint{b.X - 1, b.Y + b.H/2}
				e.path = semanticCompact([]topologyPoint{start, {a.Right() + 1, start.y}, {a.Right() + 1, end.y}, end})
			}
			if !semanticPathClear(e.path, blocked, true) {
				e.path = semanticClearRouteBudget(a, b, blocked, used, &searchBudget)
			}
		} else {
			e.path = semanticClearRouteBudget(a, b, blocked, used, &searchBudget)
		}
		if searchBudget == 0 {
			semanticSimplifiedRoutes(layout)
			return
		}
		semanticPathCells(e.path, func(p topologyPoint) { used[p] = true })
	}
	if !physical && semanticDisjointRoutes(layout, blocked) {
		clear(used)
		for _, edge := range layout.edges {
			semanticPathCells(edge.path, func(p topologyPoint) { used[p] = true })
		}
	}
	semanticBadges(layout, blocked, used)
}

// Simplified routes use a fixed number of orthogonal candidates and test
// segment/card intersections directly. Every edge retains its source, target
// and evidence, including edges that cannot be safely drawn.
func semanticSimplifiedRoutes(layout *topologyGraphLayout) {
	layout.simplified = true
	for i := range layout.edges {
		e := &layout.edges[i]
		e.path = nil
		e.badgeText = ""
		e.badge = topologyPoint{}
		a, b := e.parent, e.child
		source, target := semanticPorts(a), semanticPorts(b)
		best := int(^uint(0) >> 1)
		consider := func(points ...topologyPoint) {
			// Compact into stack storage. Only the winning candidate needs
			// to survive this edge's routing.
			var storage [4]topologyPoint
			path := storage[:0]
			for _, point := range points {
				n := len(path)
				if n > 0 && path[n-1] == point {
					continue
				}
				if n > 1 && (path[n-2].x == path[n-1].x && path[n-1].x == point.x ||
					path[n-2].y == path[n-1].y && path[n-1].y == point.y) {
					path = path[:n-1]
				}
				path = append(path, point)
			}
			if len(path) < 2 {
				return
			}
			cost := 20 * (len(path) - 2)
			for j := 1; j < len(path); j++ {
				cost += topologyGraphAbs(path[j].x-path[j-1].x) + topologyGraphAbs(path[j].y-path[j-1].y)
			}
			if cost >= best || !semanticSegmentsClear(path, layout.tiles) {
				return
			}
			best, e.path = cost, append(e.path[:0], path...)
		}
		if a == b {
			s, t := source[1].p, target[3].p
			consider(s, topologyPoint{s.x + 2, s.y}, topologyPoint{t.x + 2, t.y}, t)
		}
		for _, si := range []int{0, 1, 6, 7} {
			for _, ti := range []int{0, 1, 6, 7} {
				s, t := source[si], target[ti]
				// For perpendicular ports, only one corner respects both
				// directions. For parallel ports, try a dogleg in the gap
				// or just outside the two cards.
				if s.direction.x != 0 && t.direction.y != 0 {
					corner := topologyPoint{t.p.x, s.p.y}
					if (corner.x-s.p.x)*s.direction.x > 0 && (corner.y-t.p.y)*t.direction.y > 0 {
						consider(s.p, corner, t.p)
					}
				} else if s.direction.y != 0 && t.direction.x != 0 {
					corner := topologyPoint{s.p.x, t.p.y}
					if (corner.y-s.p.y)*s.direction.y > 0 && (corner.x-t.p.x)*t.direction.x > 0 {
						consider(s.p, corner, t.p)
					}
				} else if s.direction.x != 0 {
					for _, x := range []int{(s.p.x + t.p.x) / 2, min(s.p.x, t.p.x) - 2, max(s.p.x, t.p.x) + 2} {
						if (x-s.p.x)*s.direction.x > 0 && (x-t.p.x)*t.direction.x > 0 && (s.p.y != t.p.y || s.direction.x != t.direction.x) {
							consider(s.p, topologyPoint{x, s.p.y}, topologyPoint{x, t.p.y}, t.p)
						}
					}
				} else {
					for _, y := range []int{(s.p.y + t.p.y) / 2, min(s.p.y, t.p.y) - 2, max(s.p.y, t.p.y) + 2} {
						if (y-s.p.y)*s.direction.y > 0 && (y-t.p.y)*t.direction.y > 0 && (s.p.x != t.p.x || s.direction.y != t.direction.y) {
							consider(s.p, topologyPoint{s.p.x, y}, topologyPoint{t.p.x, y}, t.p)
						}
					}
				}
			}
		}
	}
}

func semanticSegmentsClear(path []topologyPoint, tiles []topologyGraphTile) bool {
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		if min(a.x, b.x) < 0 || min(a.y, b.y) < 0 {
			return false
		}
		for _, tile := range tiles {
			r := tile.rect
			if max(a.x, b.x) >= r.X && min(a.x, b.x) < r.Right() &&
				max(a.y, b.y) >= r.Y && min(a.y, b.y) < r.Bottom() {
				return false
			}
		}
	}
	return true
}

type semanticPort struct{ p, direction topologyPoint }

func semanticPorts(r core.Rect) []semanticPort {
	out := []semanticPort{}
	for _, row := range []int{r.H / 2, 1, r.H - 2} {
		out = append(out, semanticPort{topologyPoint{r.X - 1, r.Y + row}, topologyPoint{-1, 0}}, semanticPort{topologyPoint{r.Right(), r.Y + row}, topologyPoint{1, 0}})
	}
	return append(out, semanticPort{topologyPoint{r.X + r.W/2, r.Y - 1}, topologyPoint{0, -1}}, semanticPort{topologyPoint{r.X + r.W/2, r.Bottom()}, topologyPoint{0, 1}})
}

type semanticRouteCandidate struct {
	path []topologyPoint
	cost int
}

func semanticRouteCandidates(a, b core.Rect, blocked, used map[topologyPoint]bool) []semanticRouteCandidate {
	candidates := []semanticRouteCandidate{}
	for _, s := range semanticPorts(a) {
		for _, t := range semanticPorts(b) {
			for _, corner := range []topologyPoint{{s.p.x, t.p.y}, {t.p.x, s.p.y}} {
				path := semanticCompact([]topologyPoint{s.p, corner, t.p})
				if len(path) < 2 {
					continue
				}
				p, q := path[1], path[len(path)-2]
				if (p.x-s.p.x)*s.direction.x+(p.y-s.p.y)*s.direction.y <= 0 || (q.x-t.p.x)*t.direction.x+(q.y-t.p.y)*t.direction.y <= 0 {
					continue
				}
				cost := 20 * (len(path) - 2)
				for i := 1; i < len(path); i++ {
					a, b := path[i-1], path[i]
					for x := min(a.x, b.x); x <= max(a.x, b.x); x++ {
						for y := min(a.y, b.y); y <= max(a.y, b.y); y++ {
							p := topologyPoint{x, y}
							cost++
							if blocked[p] || x < 0 || y < 0 {
								cost += 100000
							}
							if used[p] {
								cost += 1000
							}
						}
					}
				}
				candidates = append(candidates, semanticRouteCandidate{path, cost})
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].cost < candidates[j].cost })
	return candidates
}

func semanticClearRouteBudget(a, b core.Rect, blocked, used map[topologyPoint]bool, budget *int) []topologyPoint {
	candidates := semanticRouteCandidates(a, b, blocked, used)
	if len(candidates) > 0 && candidates[0].cost < 1000 {
		return candidates[0].path
	}
	if path := semanticObstacleRoute(a, b, blocked, used, budget); len(path) > 1 {
		return path
	}
	if len(candidates) > 0 && candidates[0].cost < 100000 {
		return candidates[0].path
	}
	// An external track also handles loops and cards with no direct L-shaped route.
	s, t := topologyPoint{a.Right(), a.Y + a.H/2}, topologyPoint{b.Right(), b.Y + b.H/2}
	if a == b {
		t.y = a.Y + 1
	}
	x := max(s.x, t.x) + 8
	for p := range blocked {
		x = max(x, p.x+2)
	}
	path := semanticCompact([]topologyPoint{s, {x, s.y}, {x, t.y}, t})
	if semanticPathClear(path, blocked, false) && len(path) > 1 {
		return path
	}
	// A bounded search may fail on crowded or pathological graphs. A false
	// route through a card would misrepresent connectivity.
	return nil
}

// semanticPathClear accepts the origin border cell of a physical tree route.
func semanticPathClear(path []topologyPoint, blocked map[topologyPoint]bool, allowOrigin bool) bool {
	if len(path) < 2 {
		return false
	}
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		if a.x != b.x && a.y != b.y {
			return false
		}
		for x := min(a.x, b.x); x <= max(a.x, b.x); x++ {
			for y := min(a.y, b.y); y <= max(a.y, b.y); y++ {
				p := topologyPoint{x, y}
				if allowOrigin && i == 1 && p == path[0] {
					continue
				}
				if blocked[p] || x < 0 || y < 0 {
					return false
				}
			}
		}
	}
	return true
}

func semanticDisjointRoutes(layout *topologyGraphLayout, blocked map[topologyPoint]bool) bool {
	if len(layout.edges) > 6 {
		return false
	}
	options := make([][]semanticRouteCandidate, len(layout.edges))
	order := make([]int, len(layout.edges))
	for i, e := range layout.edges {
		order[i] = i
		for _, candidate := range semanticRouteCandidates(e.parent, e.child, blocked, nil) {
			if candidate.cost >= 100000 {
				break
			}
			options[i] = append(options[i], candidate)
			if len(options[i]) >= 20 {
				break
			}
		}
		if len(options[i]) == 0 {
			return false
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return len(options[order[i]]) < len(options[order[j]]) })
	used := map[topologyPoint]bool{}
	attempts := 0
	chosen := make([][]topologyPoint, len(layout.edges))
	var search func(int) bool
	search = func(index int) bool {
		if index == len(order) {
			return true
		}
		i := order[index]
		for _, candidate := range options[i] {
			attempts++
			if attempts > 160 {
				return false
			}
			cells := semanticPointCells(candidate.path)
			clear := true
			for p := range cells {
				if used[p] {
					clear = false
					break
				}
			}
			if !clear {
				continue
			}
			for p := range cells {
				used[p] = true
			}
			chosen[i] = candidate.path
			if search(index + 1) {
				return true
			}
			for p := range cells {
				delete(used, p)
			}
		}
		return false
	}
	if !search(0) {
		return false
	}
	for i, path := range chosen {
		layout.edges[i].path = path
	}
	return true
}

func semanticBadges(layout *topologyGraphLayout, blocked, used map[topologyPoint]bool) {
	reserved := map[topologyPoint]bool{}
	routeCounts := map[topologyPoint]int{}
	for _, e := range layout.edges {
		semanticPathCells(e.path, func(p topologyPoint) { routeCounts[p]++ })
		for _, p := range e.path {
			reserved[p] = true
		}
	}
	for i := range layout.edges {
		e := &layout.edges[i]
		label := strings.TrimPrefix(topologyGraphLinkBadge(e.item.row.relationship), "~ ")
		e.badgeText = ""
		bestSpan := -1
		clear := func(x, y int, beside bool) bool {
			if x < 0 || y < 0 {
				return false
			}
			for k := 0; k < len(label); k++ {
				p := topologyPoint{x + k, y}
				if blocked[p] || reserved[p] || routeCounts[p] > 1 || beside && used[p] {
					return false
				}
			}
			return true
		}
		for j := 1; j < len(e.path); j++ {
			a, b := e.path[j-1], e.path[j]
			span := topologyGraphAbs(a.x - b.x)
			if a.y != b.y || span < len(label)+1 || span <= bestSpan {
				continue
			}
			x := min(a.x, b.x) + 1 + (span-1-len(label))/2
			if clear(x, a.y, false) {
				e.badge = topologyPoint{x, a.y}
				bestSpan = span
			}
		}
		if bestSpan < 0 {
			for j := 1; j < len(e.path); j++ {
				a, b := e.path[j-1], e.path[j]
				if a.x != b.x {
					continue
				}
				low, high := min(a.y, b.y), max(a.y, b.y)
				if high-low <= bestSpan {
					continue
				}
				rows := []int{}
				for y := low; y <= high; y++ {
					rows = append(rows, y)
				}
				sort.SliceStable(rows, func(i, j int) bool {
					return topologyGraphAbs(2*rows[i]-low-high) < topologyGraphAbs(2*rows[j]-low-high)
				})
				found := false
				for _, y := range rows {
					for _, x := range []int{a.x + 2, a.x - len(label) - 1} {
						if routeCounts[topologyPoint{a.x, y}] <= 1 && clear(x, y, true) {
							e.badge = topologyPoint{x, y}
							bestSpan = high - low
							found = true
							break
						}
					}
					if found {
						break
					}
				}
			}
		}
		if bestSpan >= 0 {
			e.badgeText = label
			for k := 0; k < len(label); k++ {
				reserved[topologyPoint{e.badge.x + k, e.badge.y}] = true
			}
		}
	}
}

func (d *TopologyDashboard) drawSemanticEdge(s tcell.Screen, e topologyGraphEdge, pal *theme.Palette, annotations bool) {
	style := topologyRelationshipStyle(e.item.row.relationship, pal)
	rel := e.item.row.relationship
	// Preserve link-kind colors while keeping inferred confidence in the badge.
	if rel.Kind == topology.Logical {
		style = style.Foreground(pal.ChartPurple)
	} else if strings.Contains(e.badgeText, "SYNC") && !strings.Contains(e.badgeText, "ASYNC") {
		style = style.Foreground(pal.Success)
	} else {
		style = style.Foreground(pal.ChartCyan)
	}
	if d.semanticView != "overview" && d.semanticSelected != rel.FromID && d.semanticSelected != rel.ToID {
		style = style.Dim(true)
	}
	dx, dy := d.graphCanvas.X-d.graphViewport.X, d.graphCanvas.Y-d.graphViewport.Y
	put := func(p topologyPoint, ch rune) { core.PutRune(s, p.x+dx, p.y+dy, ch, style) }
	if annotations {
		if n := len(e.path); n >= 2 {
			a, b := e.path[n-2], e.path[n-1]
			arrow := '▼'
			if a.x < b.x {
				arrow = '▶'
			} else if a.x > b.x {
				arrow = '◀'
			} else if a.y > b.y {
				arrow = '▲'
			}
			put(b, arrow)
		}
		if e.badgeText != "" {
			core.DrawText(s, e.badge.x+dx, e.badge.y+dy, style, e.badgeText)
		}
		return
	}
	for i := 1; i < len(e.path); i++ {
		a, b := e.path[i-1], e.path[i]
		if a.y == b.y {
			if a.y < d.graphViewport.Y || a.y >= d.graphViewport.Y+d.graphCanvas.H {
				continue
			}
			for x := max(min(a.x, b.x), d.graphViewport.X); x <= min(max(a.x, b.x), d.graphViewport.X+d.graphCanvas.W-1); x++ {
				glyph := '─'
				if rel.Confidence == topology.Inferred && (x-a.x)%2 == 0 {
					glyph = '┄'
				}
				put(topologyPoint{x, a.y}, glyph)
			}
		} else {
			if a.x < d.graphViewport.X || a.x >= d.graphViewport.X+d.graphCanvas.W {
				continue
			}
			for y := max(min(a.y, b.y), d.graphViewport.Y); y <= min(max(a.y, b.y), d.graphViewport.Y+d.graphCanvas.H-1); y++ {
				glyph := '│'
				if rel.Confidence == topology.Inferred && (y-a.y)%2 == 0 {
					glyph = '┆'
				}
				put(topologyPoint{a.x, y}, glyph)
			}
		}
		if i > 1 {
			p := e.path[i-2]
			left := p.x < a.x || b.x < a.x
			down := p.y > a.y || b.y > a.y
			ch := '┘'
			if left && down {
				ch = '┐'
			} else if !left && down {
				ch = '┌'
			} else if !left && !down {
				ch = '└'
			}
			put(a, ch)
		}
	}
}

func badgeStyleForSemanticRole(role string, pal *theme.Palette) tcell.Style {
	fg := pal.Text
	switch {
	case strings.Contains(role, "LOGICAL"):
		fg = pal.ChartPurple
	case strings.Contains(role, "PRIMARY"):
		fg = pal.Success
	case strings.Contains(role, "STANDBY") || strings.Contains(role, "RELAY"):
		fg = pal.ChartCyan
	case strings.Contains(role, "UNKNOWN"):
		fg = pal.Warning
	}
	return tcell.StyleDefault.Background(pal.PanelBg).Foreground(fg)
}

func (d *TopologyDashboard) semanticDetails(lines []string) []string {
	if tile := d.graphTileByKey(d.graphSelected); tile != nil && len(tile.item.row.detailLines) > 0 {
		lines = tile.item.row.detailLines
	}
	for _, row := range topologyDisplayRows(d.snapshot, d.knownLabels) {
		r := row.relationship
		if r == nil {
			continue
		}
		if d.semanticView == "physical" && r.Kind != topology.Physical || d.semanticView == "logical" && r.Kind != topology.Logical || d.semanticView == "focus" && r.FromID != d.semanticSelected && r.ToID != d.semanticSelected {
			continue
		}
		lines = append(lines, topologyDetailLines(row)...)
	}
	for _, finding := range d.diagnostics() {
		lines = append(lines, finding.severity+" · "+finding.server+" · "+finding.explanation, finding.evidence, finding.investigation)
	}
	return lines
}

func (d *TopologyDashboard) handleSemanticKey(ev *tcell.EventKey) bool {
	if ev.Key() == tcell.KeyRune {
		mode := ""
		switch strings.ToLower(ev.Str()) {
		case "o":
			mode = "overview"
		case "p":
			mode = "physical"
		case "l":
			mode = "logical"
		case "f":
			mode = "focus"
		case "h":
			mode = "physical"
			if d.semanticActual == "horizontal" {
				d.semanticOrientation = "vertical"
			} else {
				d.semanticOrientation = "horizontal"
			}
		case "a":
			mode = "physical"
			d.semanticOrientation = "auto"
		case "d":
			if d.view != 0 {
				return false
			}
			d.detailCollapsed = !d.detailCollapsed
			d.maximized = false
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		}
		if mode != "" {
			d.semanticView = mode
			d.view = 0
			d.graphViewport.X, d.graphViewport.Y = 0, 0
			d.rebuildTopologyGraph()
			return true
		}
	}
	if d.view != 0 {
		return false
	}
	if ev.Key() == tcell.KeyTab || ev.Key() == tcell.KeyBacktab {
		ids := d.semanticServers
		if len(ids) == 0 {
			return true
		}
		index := 0
		for i, id := range ids {
			if id == d.semanticSelected {
				index = i
				break
			}
		}
		step := 1
		if ev.Key() == tcell.KeyBacktab || ev.Modifiers()&tcell.ModShift != 0 {
			step = -1
		}
		d.semanticSelected = ids[(index+step+len(ids))%len(ids)]
		if d.semanticView == "physical" || d.semanticView == "logical" {
			d.graphSelected = "node:" + d.semanticSelected
		} else {
			d.rebuildTopologyGraph()
		}
		if tile := d.graphTileByKey(d.graphSelected); tile != nil {
			d.graphViewport.EnsureVisible(tile.rect)
		}
		return true
	}
	if ev.Modifiers()&tcell.ModCtrl == 0 {
		switch ev.Key() {
		case tcell.KeyUp:
			d.graphViewport.ScrollBy(0, -1)
			return true
		case tcell.KeyDown:
			d.graphViewport.ScrollBy(0, 1)
			return true
		case tcell.KeyLeft:
			d.graphViewport.ScrollBy(-1, 0)
			return true
		case tcell.KeyRight:
			d.graphViewport.ScrollBy(1, 0)
			return true
		}
	}
	return false
}

// Search compact grid permutations for small logical graphs. Evaluate at most
// 96 placements using the same viewport and relationship-length ordering as
// the prototype.
func semanticSmallPlacement(ids []string, links []topologySemanticLink, w, h, vw, vh int) map[string]topologyPoint {
	if len(ids) < 2 || len(ids) > 6 || len(links) == 0 || len(links) > 6 {
		return nil
	}
	type placement struct {
		coords       map[string]topologyPoint
		overflow     float64
		length, area int
	}
	candidates := []placement{}
	for _, grid := range [][2]int{{2, 2}, {2, 3}, {3, 2}} {
		slots := []topologyPoint{}
		for y := 0; y < grid[1]; y++ {
			for x := 0; x < grid[0]; x++ {
				slots = append(slots, topologyPoint{2 + x*(w+12), 2 + y*(h+4)})
			}
		}
		if len(slots) < len(ids) {
			continue
		}
		coords := map[string]topologyPoint{}
		var visit func(int, uint)
		visit = func(i int, used uint) {
			if i == len(ids) {
				left, top := 100000, 100000
				for _, p := range coords {
					left = min(left, p.x)
					top = min(top, p.y)
				}
				if left != 2 || top != 2 {
					return
				}
				cw, ch := semanticExtent(coords, w, h)
				length := 0
				for _, link := range links {
					a, b := coords[link.from], coords[link.to]
					length += topologyGraphAbs(a.x-b.x) + topologyGraphAbs(a.y-b.y)
				}
				copyCoords := map[string]topologyPoint{}
				for k, v := range coords {
					copyCoords[k] = v
				}
				candidates = append(candidates, placement{copyCoords, semanticOverflow(cw, ch, vw, vh), length, cw * ch})
				return
			}
			for j, p := range slots {
				bit := uint(1) << j
				if used&bit == 0 {
					coords[ids[i]] = p
					visit(i+1, used|bit)
				}
			}
		}
		visit(0, 0)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.overflow != b.overflow {
			return a.overflow < b.overflow
		}
		if a.length != b.length {
			return a.length < b.length
		}
		return a.area < b.area
	})
	var best map[string]topologyPoint
	bestScore := int(^uint(0) >> 1)
	for _, candidate := range candidates[:min(96, len(candidates))] {
		blocked, used := map[topologyPoint]bool{}, map[topologyPoint]bool{}
		for _, p := range candidate.coords {
			for x := p.x; x < p.x+w; x++ {
				for y := p.y; y < p.y+h; y++ {
					blocked[topologyPoint{x, y}] = true
				}
			}
		}
		score := 0
		for _, link := range links {
			a, b := candidate.coords[link.from], candidate.coords[link.to]
			options := semanticRouteCandidates(core.Rect{X: a.x, Y: a.y, W: w, H: h}, core.Rect{X: b.x, Y: b.y, W: w, H: h}, blocked, used)
			if len(options) == 0 {
				score += 100000
				continue
			}
			path := options[0].path
			cells := semanticPointCells(path)
			score += len(cells) + 20*(len(path)-2)
			for p := range cells {
				if blocked[p] || used[p] {
					score += 100000
				}
				used[p] = true
			}
		}
		score += int(candidate.overflow * 1000)
		if score < bestScore {
			bestScore = score
			best = candidate.coords
		}
	}
	return best
}

type semanticRouteState struct {
	p         topologyPoint
	direction int
}
type semanticSearchEntry struct {
	state                    semanticRouteState
	cost, priority, sequence int
}
type semanticSearchQueue []semanticSearchEntry

func (q semanticSearchQueue) Len() int { return len(q) }
func (q semanticSearchQueue) Less(i, j int) bool {
	if q[i].priority != q[j].priority {
		return q[i].priority < q[j].priority
	}
	return q[i].sequence < q[j].sequence
}
func (q semanticSearchQueue) Swap(i, j int)   { q[i], q[j] = q[j], q[i] }
func (q *semanticSearchQueue) Push(value any) { *q = append(*q, value.(semanticSearchEntry)) }
func (q *semanticSearchQueue) Pop() any {
	old := *q
	value := old[len(old)-1]
	*q = old[:len(old)-1]
	return value
}

// Search only when a direct orthogonal route intersects a card or another
// relationship. The expansion bound keeps pathological graphs responsive.
func semanticObstacleRoute(a, b core.Rect, blocked, used map[topologyPoint]bool, budget *int) []topologyPoint {
	directions := []topologyPoint{{1, 0}, {0, 1}, {-1, 0}, {0, -1}}
	directionIndex := func(p topologyPoint) int {
		for i, d := range directions {
			if d == p {
				return i
			}
		}
		return 0
	}
	goals := map[topologyPoint]int{}
	for _, port := range semanticPorts(b) {
		goals[port.p] = directionIndex(topologyPoint{-port.direction.x, -port.direction.y})
	}
	heuristic := func(p topologyPoint) int {
		nearest := int(^uint(0) >> 1)
		for goal := range goals {
			nearest = min(nearest, topologyGraphAbs(goal.x-p.x)+topologyGraphAbs(goal.y-p.y))
		}
		return nearest
	}
	queue := &semanticSearchQueue{}
	cost := map[semanticRouteState]int{}
	previous := map[semanticRouteState]semanticRouteState{}
	sequence := 0
	for _, port := range semanticPorts(a) {
		if blocked[port.p] || port.p.x < 0 || port.p.y < 0 {
			continue
		}
		state := semanticRouteState{port.p, directionIndex(port.direction)}
		cost[state] = 0
		heap.Push(queue, semanticSearchEntry{state, 0, heuristic(port.p), sequence})
		sequence++
	}
	right, bottom := max(a.Right(), b.Right())+24, max(a.Bottom(), b.Bottom())+12
	for tries := 0; queue.Len() > 0 && tries < 4000 && *budget > 0; tries++ {
		*budget--
		entry := heap.Pop(queue).(semanticSearchEntry)
		state := entry.state
		if cost[state] != entry.cost {
			continue
		}
		if direction, ok := goals[state.p]; ok && state.direction == direction {
			path := []topologyPoint{state.p}
			for {
				prior, ok := previous[state]
				if !ok {
					break
				}
				state = prior
				path = append(path, state.p)
			}
			for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
				path[i], path[j] = path[j], path[i]
			}
			if len(path) > 1 {
				return semanticCompact(path)
			}
		}
		for i, d := range directions {
			if _, ok := previous[state]; !ok && i != state.direction {
				continue
			}
			p := topologyPoint{state.p.x + d.x, state.p.y + d.y}
			if p.x < 0 || p.y < 0 || p.x > right || p.y > bottom || blocked[p] {
				continue
			}
			next := semanticRouteState{p, i}
			total := entry.cost + 1
			if i != state.direction {
				total += 6
			}
			if used[p] {
				total += 30
			}
			if best, ok := cost[next]; ok && best <= total {
				continue
			}
			cost[next] = total
			previous[next] = state
			heap.Push(queue, semanticSearchEntry{next, total, total + heuristic(p), sequence})
			sequence++
		}
	}
	return nil
}
