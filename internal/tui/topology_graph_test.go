package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

func TestTopologyGraphLinkBadgeMarksInference(t *testing.T) {
	rel := &topology.Relationship{Kind: topology.Physical, Confidence: topology.Inferred, State: topology.LinkCurrent, Sender: &topology.SenderObservation{SyncState: "sync"}}
	if got := topologyGraphLinkBadge(rel); got != "~ SYNC" {
		t.Fatalf("inferred sync badge = %q", got)
	}
}

func TestTopologyGraphNarrowViewportScrollsWithoutCompressingCards(t *testing.T) {
	d := topologyGraphFixture([]topology.Node{
		{ID: "primary", Label: "Primary", Role: topology.RolePrimary},
		{ID: "standby", Label: "Standby", Role: topology.RoleStandby},
	}, []topology.Relationship{
		{ID: "stream", FromID: "primary", ToID: "standby", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
	})
	d.semanticOrientation = "horizontal"
	d.graphCanvas = core.Rect{W: 40, H: 8}
	d.rebuildTopologyGraph()
	app := newFrameApp(40, 8)
	d.drawTopologyGraph(screenOf(app))
	if d.graphLayout.canvasW <= d.graphCanvas.W || d.graphViewport.ContentW != d.graphLayout.canvasW {
		t.Fatalf("narrow graph width=%d, viewport content=%d for view=%d; expected a scrollable canvas", d.graphLayout.canvasW, d.graphViewport.ContentW, d.graphCanvas.W)
	}
	if d.graphLayout.tiles[0].rect.W != d.graphLayout.tiles[1].rect.W {
		t.Fatalf("narrow rendering compressed cards: %+v", d.graphLayout.tiles)
	}
}

func TestTopologyGraphDimsLinksAwayFromTheSelectedServer(t *testing.T) {
	d := &TopologyDashboard{semanticView: "physical", semanticSelected: "selected", graphCanvas: core.Rect{W: 40, H: 10}}
	for _, c := range []struct {
		from, to string
		dim      bool
	}{{"selected", "child", false}, {"parent", "selected", false}, {"other", "other-child", true}} {
		s := screenOf(newFrameApp(40, 10))
		rel := &topology.Relationship{FromID: c.from, ToID: c.to, Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Confirmed}
		edge := topologyGraphEdge{path: []topologyPoint{{2, 2}, {20, 2}}, item: &topologyTreeItem{row: topologyDisplayRow{relationship: rel}}}
		d.drawSemanticEdge(s, edge, theme.Active(), false)
		if got := s.StyleAt(10, 2).GetAttributes()&tcell.AttrDim != 0; got != c.dim {
			t.Errorf("%s → %s: dim %v, want %v", c.from, c.to, got, c.dim)
		}
	}
}

func TestTopologyLayoutReducesCrossings(t *testing.T) {
	items := make([]topologyGraphTile, 6)
	for i, id := range []string{"a", "b", "c", "x", "y", "z"} {
		node := &topology.Node{ID: id, Label: id}
		x, y := 0, i*7
		if i >= 3 {
			x = 70
			y = (i - 3) * 7
		}
		items[i] = topologyGraphTile{item: &topologyTreeItem{key: "server:" + id, row: topologyDisplayRow{node: node}}, rect: core.Rect{X: x, Y: y, W: 20, H: 5}}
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
	reduceTopologyCrossings(layout)
	afterCrossings := topologyGraphCrossings(layout)
	if beforeCrossings != 3 || afterCrossings != 0 {
		t.Fatalf("crossing count before=%d after=%d, want 3 then 0", beforeCrossings, afterCrossings)
	}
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

// topologyGraphFixture is a dashboard with its Physical view laid out.
func topologyGraphFixture(nodes []topology.Node, relationships []topology.Relationship) *TopologyDashboard {
	snapshot := topology.Snapshot{Nodes: nodes, Relationships: relationships}
	d := &TopologyDashboard{snapshot: snapshot, semanticView: "physical", semanticOrientation: "auto",
		graphCanvas: core.Rect{W: 180, H: 60}, knownLabels: map[string]string{}}
	d.rebuildTopologyGraph()
	return d
}

func TestTopologyCardShowsUnavailableMonitoring(t *testing.T) {
	item := &topologyTreeItem{row: topologyDisplayRow{node: &topology.Node{Open: true, Results: map[topology.Family]topology.FamilyResult{topology.FamilyInfo: {State: topology.ResultTimedOut}}}}}
	if got := topologyCardState(item); got != "Monitor unavailable" {
		t.Fatalf("card state %q", got)
	}
}
