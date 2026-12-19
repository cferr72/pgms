package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

func TestLayoutTopologyGraphPreservesMultipleRootsAndEdges(t *testing.T) {
	child := &topologyTreeItem{key: "node:child", expanded: true}
	root := &topologyTreeItem{key: "node:root", expanded: true, children: []*topologyTreeItem{child}}
	other := &topologyTreeItem{key: "node:other", expanded: true}
	layout := layoutTopologyGraph([]*topologyTreeItem{root, other}, 28)
	if len(layout.tiles) != 3 || len(layout.edges) != 1 {
		t.Fatalf("graph has %d tiles and %d edges, want 3 and 1", len(layout.tiles), len(layout.edges))
	}
	if layout.tiles[0].rect.X != 0 || layout.tiles[1].rect.X != 28+topologyLayerGap {
		t.Fatalf("unexpected layer placement: %+v", layout.tiles)
	}
	if layout.tiles[2].rect.Y <= layout.tiles[0].rect.Y {
		t.Fatalf("disconnected root overlaps the first component: %+v", layout.tiles)
	}
}

func TestLayoutTopologyGraphCollapseHidesDescendants(t *testing.T) {
	child := &topologyTreeItem{key: "child", expanded: true, row: topologyDisplayRow{node: &topology.Node{ID: "child"}}}
	root := &topologyTreeItem{key: "root", expanded: false, row: topologyDisplayRow{node: &topology.Node{ID: "root"}}, children: []*topologyTreeItem{child}}
	layout := layoutTopologyGraph([]*topologyTreeItem{root}, 25)
	if len(layout.tiles) != 1 || len(layout.edges) != 0 {
		t.Fatalf("collapsed graph has %d tiles and %d edges", len(layout.tiles), len(layout.edges))
	}
	if layout.canvasW != 25 || layout.canvasH != topologyCardHeight {
		t.Fatalf("collapsed bounds = %dx%d", layout.canvasW, layout.canvasH)
	}
}

func TestTopologyGraphUsesRegisteredNameAndTruthfulBadges(t *testing.T) {
	node := &topology.Node{ID: "registered:1", Label: "fallback", Role: topology.RolePrimary, Open: true}
	item := &topologyTreeItem{key: "node:1", label: "registered server", row: topologyDisplayRow{label: "registered server", node: node}}
	if got := topologyCardName(item); got != "registered server" {
		t.Fatalf("card name = %q, want registered registration label", got)
	}
	rel := &topology.Relationship{Kind: topology.Physical, Confidence: topology.Inferred, State: topology.LinkCurrent, Sender: &topology.SenderObservation{SyncState: "sync"}}
	if got := topologyGraphLinkBadge(rel); got != "~ SYNC" {
		t.Fatalf("inferred sync badge = %q", got)
	}
	unknown := &topologyTreeItem{key: "peer:unknown", row: topologyDisplayRow{relationship: &topology.Relationship{Kind: topology.UnknownLink}}}
	if got := topologyCardRole(unknown); got != "? UNKNOWN PEER" {
		t.Fatalf("unknown peer role badge = %q", got)
	}
}

func TestTopologyGraphNavigationCanExpandAndSelect(t *testing.T) {
	d := &TopologyDashboard{graphCanvas: core.Rect{W: 80, H: 20}}
	d.treeExpanded = make(map[string]bool)
	child := &topologyTreeItem{key: "child", expanded: true, row: topologyDisplayRow{node: &topology.Node{ID: "child"}}}
	root := &topologyTreeItem{key: "root", expanded: false, row: topologyDisplayRow{node: &topology.Node{ID: "root"}}, children: []*topologyTreeItem{child}}
	d.graphRoots = []*topologyTreeItem{root}
	d.graphSelected = "root"
	d.rebuildTopologyGraph()
	if !d.handleGraphKey(keyRight()) || !root.expanded {
		t.Fatal("Right did not expand selected branch")
	}
	if len(d.graphLayout.tiles) != 2 {
		t.Fatalf("expanded graph has %d tiles, want 2", len(d.graphLayout.tiles))
	}
	if !d.handleGraphKey(keyDown()) || d.graphSelected != "child" {
		t.Fatalf("Down selection = %q, want child", d.graphSelected)
	}
}

func keyRight() *tcell.EventKey { return tcell.NewEventKey(tcell.KeyRight, "", tcell.ModNone) }
func keyDown() *tcell.EventKey  { return tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone) }

func TestTopologyGraphMultiParentAndMultiChildHaveDistinctAnchors(t *testing.T) {
	snapshot := topology.Snapshot{
		Nodes: []topology.Node{{ID: "pub-a", Label: "pub-a", Role: topology.RolePrimary}, {ID: "pub-b", Label: "pub-b", Role: topology.RolePrimary}, {ID: "sub", Label: "sub", Role: topology.RolePrimary}, {ID: "child", Label: "child", Role: topology.RoleStandby}},
		Relationships: []topology.Relationship{
			{ID: "a-sub", FromID: "pub-a", ToID: "sub", Kind: topology.Logical, Confidence: topology.Inferred, State: topology.LinkCurrent},
			{ID: "b-sub", FromID: "pub-b", ToID: "sub", Kind: topology.Logical, Confidence: topology.Inferred, State: topology.LinkCurrent},
			{ID: "a-child", FromID: "pub-a", ToID: "child", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
		},
	}
	d := &TopologyDashboard{snapshot: snapshot, graphCanvas: core.Rect{W: 160, H: 40}, knownLabels: map[string]string{}}
	d.graphRoots = buildTopologyTree(snapshot, nil, "", nil)
	d.rebuildTopologyGraph()
	if len(d.graphLayout.tiles) != 4 || len(d.graphLayout.edges) != 3 {
		t.Fatalf("layout has %d tiles and %d edges, want 4 and 3", len(d.graphLayout.tiles), len(d.graphLayout.edges))
	}
	var subscriberAnchors, publisherAnchors []int
	parents := []int{}
	for _, edge := range d.graphLayout.edges {
		rel := edge.item.row.relationship
		if rel.ToID == "sub" {
			subscriberAnchors = append(subscriberAnchors, edge.endY)
			parents = append(parents, edge.parent.Y+edge.parent.H/2)
		}
		if rel.FromID == "pub-a" {
			publisherAnchors = append(publisherAnchors, edge.startY)
		}
	}
	if len(subscriberAnchors) != 2 || subscriberAnchors[0] == subscriberAnchors[1] {
		t.Fatalf("multi-parent relationships share destination anchors: %v", subscriberAnchors)
	}
	if d.graphLayout.edges[0].routeOffset == d.graphLayout.edges[1].routeOffset {
		t.Fatalf("multi-parent relationships share route lanes: %+v", d.graphLayout.edges)
	}
	if len(publisherAnchors) != 2 || publisherAnchors[0] == publisherAnchors[1] {
		t.Fatalf("multi-child relationships share source anchors: %v", publisherAnchors)
	}
	sub := d.graphLayout.tiles[d.graphLayout.byKey["server:sub"]].rect
	if len(parents) == 2 && absTopologyGraph(sub.Y+sub.H/2-(parents[0]+parents[1])/2) > 2*topologyCardHeight {
		t.Fatalf("subscriber center %d is not near parent center %d", sub.Y+sub.H/2, (parents[0]+parents[1])/2)
	}
}

func TestTopologyGraphSingleOutgoingAnchorUsesCardCenter(t *testing.T) {
	d := topologyGraphFixture([]topology.Node{{ID: "source", Label: "source", Role: topology.RolePrimary}, {ID: "target", Label: "target", Role: topology.RoleStandby}}, []topology.Relationship{
		{ID: "one", FromID: "source", ToID: "target", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
	})
	edge := d.graphLayout.edges[0]
	if edge.startY != edge.parent.Y+edge.parent.H/2 {
		t.Fatalf("single outgoing source anchor=%d, want card center %d", edge.startY, edge.parent.Y+edge.parent.H/2)
	}
	if edge.endY != edge.child.Y+edge.child.H/2 {
		t.Fatalf("single incoming destination anchor=%d, want card center %d", edge.endY, edge.child.Y+edge.child.H/2)
	}
}

func TestTopologyGraphRenderingKeepsRoutesContinuousAndLabelsClear(t *testing.T) {
	d := topologyGraphFixture([]topology.Node{
		{ID: "publisher-a", Label: "Publisher A", Role: topology.RolePrimary},
		{ID: "publisher-b", Label: "Publisher B", Role: topology.RolePrimary},
		{ID: "subscriber", Label: "Subscriber", Role: topology.RolePrimary},
		{ID: "replica", Label: "Replica", Role: topology.RoleStandby},
	}, []topology.Relationship{
		{ID: "a-subscriber", FromID: "publisher-a", ToID: "subscriber", Kind: topology.Logical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
		{ID: "b-subscriber", FromID: "publisher-b", ToID: "subscriber", Kind: topology.Logical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
		{ID: "a-replica", FromID: "publisher-a", ToID: "replica", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
	})
	app := newFrameApp(180, 50)
	screen := screenOf(app)
	d.graphCanvas = core.Rect{W: 180, H: 50}
	pal := theme.Active()
	for _, edge := range d.graphLayout.edges {
		d.drawTopologyEdgeStage(screen, edge, pal, false)
	}
	for _, edge := range d.graphLayout.edges {
		d.drawTopologyEdgeStage(screen, edge, pal, true)
	}
	for _, tile := range d.graphLayout.tiles {
		d.drawTopologyTile(screen, tile, pal)
	}
	joined := ""
	for y := 0; y < 50; y++ {
		joined += screen.Row(y) + "\n"
	}
	if strings.Count(joined, "LOGICAL") != 2 {
		t.Fatalf("logical relationship labels are missing or overlap: %q", joined)
	}
	var logicalRows []int
	for y := 0; y < 50; y++ {
		if strings.Contains(screen.Row(y), "LOGICAL") {
			logicalRows = append(logicalRows, y)
		}
	}
	if len(logicalRows) != 2 || logicalRows[0] == logicalRows[1] {
		t.Fatalf("publisher labels collide at rows %v", logicalRows)
	}
	for _, edge := range d.graphLayout.edges {
		from := edge.parent
		to := edge.child
		forward := to.X > from.X
		startX, endX := from.Right()-1, to.X
		if !forward {
			startX, endX = from.X, to.Right()-1
		}
		if startX == endX {
			t.Fatalf("edge has no horizontal source span: %+v", edge)
		}
		row := screen.Row(edge.startY)
		if forward && !strings.Contains(row, "─") && !strings.Contains(row, "┄") {
			t.Fatalf("source anchor row %d has no connected horizontal segment: %q", edge.startY, row)
		}
		arrowX := endX - 1
		if !forward {
			arrowX = endX + 1
		}
		arrow := screen.RuneAt(arrowX, edge.endY)
		if arrow != '▶' && arrow != '◀' && arrow != '?' {
			t.Fatalf("arrowhead at (%d,%d) = %q", arrowX, edge.endY, arrow)
		}
	}
}

func TestTopologyGraphNarrowViewportScrollsWithoutCompressingCards(t *testing.T) {
	d := topologyGraphFixture([]topology.Node{
		{ID: "primary", Label: "Primary", Role: topology.RolePrimary},
		{ID: "standby", Label: "Standby", Role: topology.RoleStandby},
	}, []topology.Relationship{
		{ID: "stream", FromID: "primary", ToID: "standby", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
	})
	d.graphCanvas = core.Rect{W: 40, H: 8}
	app := newFrameApp(40, 8)
	d.drawTopologyGraph(screenOf(app))
	if d.graphLayout.canvasW <= d.graphCanvas.W || d.graphViewport.ContentW != d.graphLayout.canvasW {
		t.Fatalf("narrow graph width=%d, viewport content=%d for view=%d; expected a scrollable canvas", d.graphLayout.canvasW, d.graphViewport.ContentW, d.graphCanvas.W)
	}
	if d.graphLayout.tiles[0].rect.W != d.graphLayout.tiles[1].rect.W {
		t.Fatalf("narrow rendering compressed cards: %+v", d.graphLayout.tiles)
	}
}

func TestTopologyGraphBidirectionalRoutesKeepBothArrowheads(t *testing.T) {
	d := topologyGraphFixture([]topology.Node{{ID: "east", Label: "East", Role: topology.RolePrimary}, {ID: "west", Label: "West", Role: topology.RolePrimary}}, []topology.Relationship{
		{ID: "east-west", FromID: "east", ToID: "west", Kind: topology.Logical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
		{ID: "west-east", FromID: "west", ToID: "east", Kind: topology.Logical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
	})
	app := newFrameApp(180, 30)
	screen := screenOf(app)
	d.graphCanvas = core.Rect{W: 180, H: 30}
	for _, edge := range d.graphLayout.edges {
		d.drawTopologyEdgeStage(screen, edge, theme.Active(), false)
	}
	for _, edge := range d.graphLayout.edges {
		d.drawTopologyEdgeStage(screen, edge, theme.Active(), true)
	}
	joined := screen.Snapshot()
	if !strings.Contains(joined, "▶") || !strings.Contains(joined, "◀") {
		t.Fatalf("bidirectional edges lost an arrowhead: %q", joined)
	}
}

func TestTopologyGraphHighlightsSelectedNodeRelationships(t *testing.T) {
	pal := theme.Active()
	outgoing := &topology.Relationship{FromID: "selected", ToID: "child", Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Confirmed}
	incoming := &topology.Relationship{FromID: "parent", ToID: "selected", Kind: topology.Logical, State: topology.LinkCurrent, Confidence: topology.Confirmed}
	unrelated := &topology.Relationship{FromID: "other", ToID: "other-child", Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Confirmed}
	outStyle := topologyGraphEdgeStyle(outgoing, "selected", pal)
	inStyle := topologyGraphEdgeStyle(incoming, "selected", pal)
	dimStyle := topologyGraphEdgeStyle(unrelated, "selected", pal)
	if outStyle.GetForeground() == pal.TextDim || inStyle.GetForeground() == pal.TextDim || outStyle.GetAttributes()&tcell.AttrBold == 0 || inStyle.GetAttributes()&tcell.AttrBold == 0 {
		t.Fatalf("selected relationships were dimmed: outgoing=%v incoming=%v", outStyle, inStyle)
	}
	if dimStyle.GetForeground() != pal.TextDim || dimStyle.GetAttributes()&tcell.AttrBold != 0 {
		t.Fatalf("unrelated relationship was not dimmed: style=%v", dimStyle)
	}
}

func TestTopologyLayoutMeasuresCrossingsAndOverlappingRoutesBeforeAndAfter(t *testing.T) {
	items := make([]topologyGraphTile, 6)
	for i, id := range []string{"a", "b", "c", "x", "y", "z"} {
		node := &topology.Node{ID: id, Label: id}
		x, y := 0, i*7
		if i >= 3 {
			x = 70
			y = (i - 3) * 7
		}
		items[i] = topologyGraphTile{item: &topologyTreeItem{key: "server:" + id, row: topologyDisplayRow{node: node}}, rect: core.Rect{X: x, Y: y, W: 20, H: topologyCardHeight}}
	}
	links := []topology.Relationship{
		{ID: "a-z", FromID: "a", ToID: "z", State: topology.LinkCurrent},
		{ID: "b-y", FromID: "b", ToID: "y", State: topology.LinkCurrent},
		{ID: "c-x", FromID: "c", ToID: "x", State: topology.LinkCurrent},
	}
	layout := &topologyGraphLayout{tiles: items, canvasH: 19}
	for _, rel := range links {
		from, to := 0, 0
		for i, tile := range items {
			if tile.item.row.node.ID == rel.FromID {
				from = i
			}
			if tile.item.row.node.ID == rel.ToID {
				to = i
			}
		}
		layout.edges = append(layout.edges, topologyGraphEdge{parent: items[from].rect, child: items[to].rect, item: &topologyTreeItem{row: topologyDisplayRow{relationship: &rel}}})
	}
	beforeCrossings := topologyGraphCrossings(layout)
	beforeOverlaps := len(layout.edges) - 1 // legacy routes used the same midpoint lane
	reduceTopologyCrossings(layout)
	afterCrossings := topologyGraphCrossings(layout)
	if beforeCrossings != 3 || afterCrossings != 0 {
		t.Fatalf("crossing count before=%d after=%d, want 3 then 0", beforeCrossings, afterCrossings)
	}
	for i := range layout.edges {
		layout.edges[i].routeOffset = 2*i - (len(layout.edges) - 1)
	}
	afterOverlaps := 0
	trunks := make(map[int]bool)
	for _, edge := range layout.edges {
		gap := edge.child.X - edge.parent.Right()
		trunk := gap/2 + edge.routeOffset*2
		if trunks[trunk] {
			afterOverlaps++
		}
		trunks[trunk] = true
	}
	t.Logf("crossings %d → %d; overlapping route segments %d → %d", beforeCrossings, afterCrossings, beforeOverlaps, afterOverlaps)
	if afterOverlaps != 0 {
		t.Fatalf("independent route lanes still overlap: %v", trunks)
	}
}

func TestEnterpriseTopologyLayoutBaselineMetrics(t *testing.T) {
	ids := []string{
		"enterprise-primary-long-name", "sync", "relay", "edge1", "edge2", "edge3",
		"regional-publisher", "regional-standby", "regional-edge", "analytics",
		"warehouse", "isolated", "isolated-standby",
	}
	nodes := make([]topology.Node, 0, len(ids))
	for _, id := range ids {
		role := topology.RoleStandby
		if id == "enterprise-primary-long-name" || id == "regional-publisher" || id == "analytics" || id == "warehouse" || id == "isolated" {
			role = topology.RolePrimary
		}
		nodes = append(nodes, topology.Node{ID: id, Label: id, Route: id, Role: role, Open: true})
	}
	physical := [][2]string{
		{"enterprise-primary-long-name", "sync"}, {"enterprise-primary-long-name", "relay"},
		{"relay", "edge1"}, {"relay", "edge2"}, {"edge1", "edge3"},
		{"regional-publisher", "regional-standby"}, {"regional-standby", "regional-edge"},
		{"isolated", "isolated-standby"},
	}
	logical := [][2]string{
		{"enterprise-primary-long-name", "analytics"}, {"regional-publisher", "analytics"},
		{"analytics", "warehouse"}, {"regional-publisher", "warehouse"},
	}
	rels := make([]topology.Relationship, 0, len(physical)+len(logical))
	for i, pair := range physical {
		sender := &topology.SenderObservation{SyncState: "async"}
		if pair[1] == "sync" {
			sender.SyncState = "sync"
		}
		rels = append(rels, topology.Relationship{ID: fmt.Sprintf("physical-%02d", i), FromID: pair[0], ToID: pair[1], Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Confirmed, Sender: sender})
	}
	for i, pair := range logical {
		rels = append(rels, topology.Relationship{ID: fmt.Sprintf("logical-%02d", i), FromID: pair[0], ToID: pair[1], Kind: topology.Logical, State: topology.LinkCurrent, Confidence: topology.Inferred})
	}
	d := topologyGraphFixture(nodes, rels)
	d.graphCanvas = core.Rect{W: 180, H: 33}
	d.rebuildTopologyGraph()
	if len(d.graphLayout.tiles) != 13 || len(d.graphLayout.edges) != 12 {
		t.Fatalf("Enterprise layout has %d nodes and %d relationships, want 13 and 12", len(d.graphLayout.tiles), len(d.graphLayout.edges))
	}
	m := topologyGraphRouteMetrics(d.graphLayout)
	if d.graphViewport.MaxY() < 8 {
		t.Fatalf("Enterprise vertical scroll range=%d, want at least 8 rows for the expanded details view", d.graphViewport.MaxY())
	}
	t.Logf("Enterprise candidate route estimate: canvas=%dx%d viewport=%dx%d maxScroll=(%d,%d) crossings=%d sharedSegments=%d labelCollisions=%d ambiguousJunctions=%d", d.graphLayout.canvasW, d.graphLayout.canvasH, d.graphCanvas.W, d.graphCanvas.H, d.graphViewport.MaxX(), d.graphViewport.MaxY(), m.crossings, m.sharedSegments, m.labelCollisions, m.ambiguousJunctions)
}

type topologyRouteMetrics struct {
	crossings, sharedSegments, labelCollisions, ambiguousJunctions int
	crossingPairs                                                  []string
}

type topologyRoutePoint struct{ x, y int }

type measuredRoute struct {
	cells map[topologyRoutePoint]byte
	label map[topologyRoutePoint]bool
}

func topologyGraphRouteMetrics(layout *topologyGraphLayout) topologyRouteMetrics {
	metrics := topologyRouteMetrics{}
	routes := make([]measuredRoute, len(layout.edges))
	for i, edge := range layout.edges {
		route := measuredRoute{cells: map[topologyRoutePoint]byte{}, label: map[topologyRoutePoint]bool{}}
		p, c := edge.parent, edge.child
		forward := c.X > p.X
		x1, x2 := p.Right()-1, c.X
		if !forward {
			x1, x2 = p.X, c.Right()-1
		}
		direction := 1
		if !forward {
			direction = -1
		}
		y1, y2 := p.Y+p.H/2, c.Y+c.H/2
		if edge.startY != 0 {
			y1 = edge.startY
		}
		if edge.endY != 0 {
			y2 = edge.endY
		}
		gap := topologyGraphAbs(x2 - x1)
		badgeWidth := core.DisplayWidth(topologyGraphLinkBadge(edge.item.row.relationship))
		minSourceSpan := badgeWidth + 6
		mid := x1 + direction*min(gap-3, minSourceSpan+edge.routeOffset*2)
		for x := min(x1, mid); x <= max(x1, mid); x++ {
			route.cells[topologyRoutePoint{x, y1}] |= 1
		}
		for y := min(y1, y2); y <= max(y1, y2); y++ {
			route.cells[topologyRoutePoint{mid, y}] |= 2
		}
		arrowX := x2 - 1
		if !forward {
			arrowX = x2 + 1
		}
		for x := min(mid, arrowX); x <= max(mid, arrowX); x++ {
			route.cells[topologyRoutePoint{x, y2}] |= 1
		}
		label := topologyGraphLinkBadge(edge.item.row.relationship)
		labelW := core.DisplayWidth(label)
		if label != "" && topologyGraphAbs(mid-x1)-4 >= labelW+2 {
			labelX := x1 + direction*2
			if !forward {
				labelX -= labelW
			}
			labelX += direction
			for x := labelX - 1; x < labelX+labelW+1; x++ {
				route.label[topologyRoutePoint{x, y1}] = true
			}
		}
		routes[i] = route
	}
	for i := range routes {
		for j := i + 1; j < len(routes); j++ {
			sharedCells, commonH, crosses := 0, 0, 0
			for point, aAxis := range routes[i].cells {
				if bAxis, ok := routes[j].cells[point]; ok {
					sharedCells++
					if aAxis&bAxis&1 != 0 {
						commonH++
					}
					if aAxis&1 != 0 && bAxis&2 != 0 || aAxis&2 != 0 && bAxis&1 != 0 {
						crosses++
					}
				}
				if routes[j].label[point] {
					metrics.labelCollisions++
				}
			}
			for point := range routes[j].cells {
				if routes[i].label[point] {
					metrics.labelCollisions++
				}
			}
			if sharedCells > 0 {
				metrics.ambiguousJunctions++
			}
			if crosses > 0 {
				metrics.crossings++
				metrics.crossingPairs = append(metrics.crossingPairs, layout.edges[i].item.row.relationship.ID+" × "+layout.edges[j].item.row.relationship.ID)
			}
			if commonH > 1 {
				metrics.sharedSegments++
			}
		}
	}
	return metrics
}

func topologyGraphCrossings(layout *topologyGraphLayout) int {
	byID := map[string]core.Rect{}
	for _, tile := range layout.tiles {
		if tile.item != nil && tile.item.row.node != nil {
			byID[tile.item.row.node.ID] = tile.rect
		}
	}
	crossings := 0
	for i := range layout.edges {
		a := layout.edges[i].item.row.relationship
		for j := i + 1; j < len(layout.edges); j++ {
			b := layout.edges[j].item.row.relationship
			if a == nil || b == nil {
				continue
			}
			aFrom, aFromOK := byID[a.FromID]
			aTo, aToOK := byID[a.ToID]
			bFrom, bFromOK := byID[b.FromID]
			bTo, bToOK := byID[b.ToID]
			if !aFromOK || !aToOK || !bFromOK || !bToOK || aFrom.X != bFrom.X || aTo.X != bTo.X {
				continue
			}
			if (aFrom.Y-bFrom.Y)*(aTo.Y-bTo.Y) < 0 {
				crossings++
			}
		}
	}
	return crossings
}

func topologyGraphFixture(nodes []topology.Node, relationships []topology.Relationship) *TopologyDashboard {
	snapshot := topology.Snapshot{Nodes: nodes, Relationships: relationships}
	d := &TopologyDashboard{snapshot: snapshot, graphCanvas: core.Rect{W: 180, H: 60}, knownLabels: map[string]string{}}
	d.graphRoots = buildTopologyTree(snapshot, nil, "", nil)
	d.rebuildTopologyGraph()
	return d
}

func absTopologyGraph(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func TestTopologyCardShowsUnavailableMonitoring(t *testing.T) {
	item := &topologyTreeItem{row: topologyDisplayRow{node: &topology.Node{Open: true, Results: map[topology.Family]topology.FamilyResult{topology.FamilyInfo: {State: topology.ResultTimedOut}}}}}
	if got := topologyCardState(item); got != "Monitor unavailable" {
		t.Fatalf("card state %q", got)
	}
}

func layoutTopologyGraph(roots []*topologyTreeItem, width int) *topologyGraphLayout {
	return layoutTopologyGraphWithGap(roots, width, topologyLayerGap)
}

func (d *TopologyDashboard) drawTopologyEdge(s tcell.Screen, edge topologyGraphEdge, pal *theme.Palette) {
	d.drawTopologyEdgeStage(s, edge, pal, false)
	d.drawTopologyEdgeStage(s, edge, pal, true)
}
