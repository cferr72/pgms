package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/pgms/internal/tui/topoview"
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
		edge := topologyGraphEdge{Edge: topoview.Edge{Path: []topoview.Point{{X: 2, Y: 2}, {X: 20, Y: 2}}}, item: &topologyTreeItem{row: topologyDisplayRow{relationship: rel}}}
		d.drawSemanticEdge(s, edge, theme.Active(), false)
		if got := s.StyleAt(10, 2).GetAttributes()&tcell.AttrDim != 0; got != c.dim {
			t.Errorf("%s → %s: dim %v, want %v", c.from, c.to, got, c.dim)
		}
	}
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

func TestTopologyGraphLinkBadgeNamesTheSyncState(t *testing.T) {
	for _, c := range []struct {
		name   string
		sender *topology.SenderObservation
		want   string
	}{
		{"sync", &topology.SenderObservation{SyncState: "sync"}, "SYNC"},
		{"quorum", &topology.SenderObservation{SyncState: "quorum"}, "QUORUM"},
		{"async", &topology.SenderObservation{SyncState: "async"}, "ASYNC"},
		{"potential", &topology.SenderObservation{SyncState: "potential"}, "ASYNC"},
		{"withheld", &topology.SenderObservation{DetailsHidden: true}, "PHYSICAL"},
		{"only the receiver seen", nil, "PHYSICAL"},
	} {
		rel := &topology.Relationship{Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkCurrent, Sender: c.sender}
		if got := topologyGraphLinkBadge(rel); got != c.want {
			t.Errorf("%s: badge = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTopologyGraphDrawsAQuorumLinkAsSynchronous(t *testing.T) {
	d := &TopologyDashboard{semanticView: "physical", graphCanvas: core.Rect{W: 40, H: 10}}
	for state, want := range map[string]tcell.Color{
		"sync": theme.Active().Success, "quorum": theme.Active().Success, "async": theme.Active().ChartCyan,
	} {
		s := screenOf(newFrameApp(40, 10))
		rel := &topology.Relationship{Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Confirmed, Sender: &topology.SenderObservation{SyncState: state}}
		// No badge, as on a simplified graph: the color is the link's own.
		edge := topologyGraphEdge{Edge: topoview.Edge{Path: []topoview.Point{{X: 2, Y: 2}, {X: 20, Y: 2}}}, item: &topologyTreeItem{row: topologyDisplayRow{relationship: rel}}}
		d.drawSemanticEdge(s, edge, theme.Active(), false)
		if got := s.StyleAt(10, 2).GetForeground(); got != want {
			t.Errorf("%s: color %v, want %v", state, got, want)
		}
	}
}
