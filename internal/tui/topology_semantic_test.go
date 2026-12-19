package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/core"
)

func semanticFixture(t *testing.T) map[string]topology.Snapshot {
	t.Helper()
	raw, err := os.ReadFile("testdata/topology/semantic-scenarios.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string][]json.RawMessage
	if err = json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	result := map[string]topology.Snapshot{}
	for name, data := range fixtures {
		var nodes []string
		var edges [][]string
		if err = json.Unmarshal(data[0], &nodes); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(data[1], &edges); err != nil {
			t.Fatal(err)
		}
		snapshot := topology.Snapshot{}
		for _, id := range nodes {
			role := topology.RolePrimary
			for _, edge := range edges {
				if edge[1] == id && edge[2] != "LOGICAL" {
					role = topology.RoleStandby
				}
			}
			snapshot.Nodes = append(snapshot.Nodes, topology.Node{ID: id, Label: id, Open: true, Role: role})
		}
		for i, e := range edges {
			rel := topology.Relationship{ID: fmt.Sprint(i), FromID: e[0], ToID: e[1], Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Inferred}
			if e[2] == "LOGICAL" {
				rel.Kind = topology.Logical
				rel.Sender = &topology.SenderObservation{}
				rel.Subscription = &topology.SubscriptionObservation{ObserverID: e[1]}
			} else {
				rel.Sender = &topology.SenderObservation{SyncState: e[2]}
			}
			snapshot.Relationships = append(snapshot.Relationships, rel)
		}
		result[name] = snapshot
	}
	return result
}

func TestTopologySemanticScenarios(t *testing.T) {
	for name, snapshot := range semanticFixture(t) {
		t.Run(name, func(t *testing.T) {
			for _, size := range [][2]int{{120, 40}, {160, 50}, {200, 60}} {
				for _, mode := range []string{"overview", "physical", "logical", "focus"} {
					for _, orientation := range []string{"vertical", "horizontal", "auto"} {
						d := &TopologyDashboard{snapshot: snapshot, semanticView: mode, semanticOrientation: orientation, graphCanvas: core.Rect{W: size[0], H: size[1] - 4}}
						d.rebuildSemanticGraph()
						layout := d.graphLayout
						if layout.simplified {
							t.Fatal("approved fixture unexpectedly uses simplified routing")
						}
						d.rebuildSemanticGraph()
						if !reflect.DeepEqual(layout, d.graphLayout) {
							t.Fatalf("%s %s %v unstable layout", mode, orientation, size)
						}
						for i, tile := range layout.tiles {
							for _, other := range layout.tiles[:i] {
								if topologyGraphRectsOverlap(tile.rect, other.rect) {
									t.Fatalf("%s %s overlapping cards", mode, orientation)
								}
							}
						}
						expected := 0
						for _, r := range snapshot.Relationships {
							if mode == "physical" && r.Kind == topology.Physical || (mode == "logical" || mode == "overview") && r.Kind == topology.Logical || mode == "focus" && (r.FromID == d.semanticSelected || r.ToID == d.semanticSelected) {
								expected++
							}
						}
						if len(layout.edges) != expected {
							t.Fatalf("%s expected %d links got %d", mode, expected, len(layout.edges))
						}
						for _, edge := range layout.edges {
							if len(edge.path) < 2 {
								t.Fatalf("%s empty route", mode)
							}
							for i := 1; i < len(edge.path); i++ {
								a, b := edge.path[i-1], edge.path[i]
								if a.x != b.x && a.y != b.y {
									t.Fatal("diagonal route")
								}
							}
						}
					}
				}
			}
		})
	}
}

func BenchmarkTopologySemanticPhysical(b *testing.B) {
	for _, n := range []int{10, 20, 50, 100, 250} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			snapshot := topology.Snapshot{}
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("node-%03d", i)
				snapshot.Nodes = append(snapshot.Nodes, topology.Node{ID: id, Label: id, Role: topology.RoleStandby, Open: true})
				if i > 0 {
					snapshot.Relationships = append(snapshot.Relationships, topology.Relationship{ID: id, FromID: fmt.Sprintf("node-%03d", (i-1)/2), ToID: id, Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Inferred})
				}
			}
			d := &TopologyDashboard{snapshot: snapshot, semanticView: "physical", semanticOrientation: "auto", graphCanvas: core.Rect{W: 159, H: 45}}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				d.rebuildSemanticGraph()
			}
		})
	}
}

func TestTopologySemanticObstacleRouting(t *testing.T) {
	source := core.Rect{X: 2, Y: 2, W: 30, H: 7}
	target := core.Rect{X: 80, Y: 2, W: 30, H: 7}
	obstacle := core.Rect{X: 40, Y: 0, W: 30, H: 14}
	blocked := map[topologyPoint]bool{}
	for _, rect := range []core.Rect{source, target, obstacle} {
		for x := rect.X; x < rect.Right(); x++ {
			for y := rect.Y; y < rect.Bottom(); y++ {
				blocked[topologyPoint{x, y}] = true
			}
		}
	}
	path := testSemanticClearRoute(source, target, blocked, nil)
	if len(path) < 3 {
		t.Fatalf("expected a route around obstacle, got %v", path)
	}
	for p := range semanticPointCells(path) {
		if blocked[p] {
			t.Fatalf("route enters a card at %v: %v", p, path)
		}
	}
}

func TestTopologySemanticKeyboard(t *testing.T) {
	d := NewTopologyDashboard(newFrameApp(160, 50))
	d.snapshot = semanticFixture(t)["enterprise"]
	d.hasSnapshot = true
	d.modeSelect = false
	d.semanticView = "overview"
	d.semanticOrientation = "auto"
	d.detailCollapsed = true
	d.SetBounds(0, 0, 160, 50)
	d.refreshTopologyRows()
	runeKey := func(ch string) {
		t.Helper()
		if !d.HandleKey(tcell.NewEventKey(tcell.KeyRune, ch, tcell.ModNone)) {
			t.Fatalf("key %s not handled", ch)
		}
	}
	runeKey("H")
	if d.semanticView != "physical" || d.semanticOrientation != "horizontal" {
		t.Fatalf("H did not enter horizontal: %s %s", d.semanticView, d.semanticOrientation)
	}
	runeKey("h")
	if d.semanticOrientation != "vertical" {
		t.Fatal("h did not toggle orientation")
	}
	runeKey("a")
	if d.semanticOrientation != "auto" {
		t.Fatal("a did not choose auto")
	}
	selected := d.semanticSelected
	layoutBeforeSelection := d.graphLayout
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	if d.semanticSelected == selected {
		t.Fatal("Tab did not select another server")
	}
	if d.graphLayout != layoutBeforeSelection || d.graphSelected != "node:"+d.semanticSelected {
		t.Fatal("selection unnecessarily rebuilt the physical graph or failed to highlight the selected node")
	}
	runeKey("f")
	if d.semanticView != "focus" {
		t.Fatal("focus not selected")
	}
	runeKey("d")
	if d.detailCollapsed {
		t.Fatal("details did not open")
	}
	d.SetBounds(0, 0, 120, 40)
	runeKey("l")
	if d.semanticView != "logical" {
		t.Fatal("logical not selected")
	}
	runeKey("o")
	if d.semanticView != "overview" {
		t.Fatal("overview not selected")
	}
	d.Close()
}

func TestTopologySemanticEnterpriseGeometry(t *testing.T) {
	snapshot := semanticFixture(t)["enterprise"]
	for _, size := range [][2]int{{120, 40}, {160, 50}, {200, 60}} {
		for _, mode := range []string{"physical", "logical"} {
			for _, orientation := range []string{"vertical", "horizontal"} {
				d := &TopologyDashboard{snapshot: snapshot, semanticView: mode, semanticOrientation: orientation, graphCanvas: core.Rect{W: size[0], H: size[1] - 4}}
				d.rebuildSemanticGraph()
				layout := d.graphLayout
				shared, missing, intrusions := 0, 0, 0
				routed := map[topologyPoint]bool{}
				for _, edge := range layout.edges {
					if edge.badgeText == "" {
						missing++
					}
					for p := range semanticPointCells(edge.path) {
						if routed[p] {
							shared++
						}
						routed[p] = true
						for _, tile := range layout.tiles {
							if tile.rect.Contains(p.x, p.y) && p != edge.path[0] {
								intrusions++
							}
						}
					}
				}
				t.Logf("%v %s %s: canvas %dx%d, cards=%d links=%d shared=%d missing labels=%d intrusions=%d", size, mode, orientation, layout.canvasW, layout.canvasH, len(layout.tiles), len(layout.edges), shared, missing, intrusions)
				if shared != 0 || missing != 0 || intrusions != 0 {
					t.Errorf("unreadable enterprise geometry at %v %s %s", size, mode, orientation)
				}
			}
		}
	}
}

func TestTopologySemanticFallbackNeverCrossesBlockedCards(t *testing.T) {
	a := core.Rect{X: 2, Y: 2, W: 30, H: 7}
	b := core.Rect{X: 80, Y: 2, W: 30, H: 7}
	blocked := map[topologyPoint]bool{}
	// Completely enclose the source's exterior. No route can be valid.
	for _, r := range []core.Rect{{X: 0, Y: 0, W: 34, H: 11}, b} {
		for x := r.X; x < r.Right(); x++ {
			for y := r.Y; y < r.Bottom(); y++ {
				blocked[topologyPoint{x, y}] = true
			}
		}
	}
	if got := testSemanticClearRoute(a, b, blocked, nil); len(got) != 0 {
		t.Fatalf("unsafe fallback path: %v", got)
	}
}
func TestTopologySemanticDisjointFailurePreservesRoutes(t *testing.T) {
	a := core.Rect{X: 2, Y: 2, W: 30, H: 7}
	b := core.Rect{X: 80, Y: 2, W: 30, H: 7}
	path := []topologyPoint{{32, 5}, {79, 5}}
	layout := &topologyGraphLayout{}
	for range 6 {
		layout.edges = append(layout.edges, topologyGraphEdge{parent: a, child: b, path: append([]topologyPoint(nil), path...)})
	}
	blocked := map[topologyPoint]bool{}
	for _, r := range []core.Rect{a, b} {
		for x := r.X; x < r.Right(); x++ {
			for y := r.Y; y < r.Bottom(); y++ {
				blocked[topologyPoint{x, y}] = true
			}
		}
	}
	// Two distinct cards offer fewer mutually disjoint direct routes than six edges.
	if semanticDisjointRoutes(layout, blocked) {
		t.Fatal("unexpected disjoint solution")
	}
	for _, e := range layout.edges {
		if !reflect.DeepEqual(e.path, path) {
			t.Fatalf("failed search overwrote route: %v", e.path)
		}
	}
}

func TestSemanticPathCellsCountsBendsOnce(t *testing.T) {
	path := []topologyPoint{{2, 2}, {6, 2}, {6, 5}}
	counts := map[topologyPoint]int{}
	semanticPathCells(path, func(p topologyPoint) { counts[p]++ })
	if len(counts) != 8 || counts[topologyPoint{6, 2}] != 1 {
		t.Fatalf("incorrect route cells: %+v", counts)
	}
}

func testSemanticClearRoute(a, b core.Rect, blocked, used map[topologyPoint]bool) []topologyPoint {
	budget := semanticSearchBudget
	return semanticClearRouteBudget(a, b, blocked, used, &budget)
}
