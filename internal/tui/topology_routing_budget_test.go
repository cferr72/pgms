package tui

import (
	"fmt"
	"github.com/gdamore/tcell/v3"
	"os"
	"reflect"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/core"
)

func auditGraph(n int, shape string) (topology.Snapshot, []string, []topologySemanticLink) {
	var snapshot topology.Snapshot
	var ids []string
	var links []topologySemanticLink
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("n%04d", i)
		ids = append(ids, id)
		snapshot.Nodes = append(snapshot.Nodes, topology.Node{ID: id, Label: id, Role: topology.RoleStandby, Open: true})
	}
	add := func(from, to int) {
		id := fmt.Sprintf("e%06d", len(links))
		r := topology.Relationship{ID: id, FromID: ids[from], ToID: ids[to], Kind: topology.Physical, State: topology.LinkCurrent, Confidence: topology.Inferred, Sender: &topology.SenderObservation{SyncState: "async"}}
		if shape == "cyclic" || shape == "dense" {
			r.Kind = topology.Logical
		}
		snapshot.Relationships = append(snapshot.Relationships, r)
		links = append(links, topologySemanticLink{r.FromID, r.ToID, topologyDisplayRow{relationship: &r}})
		slot := id
		snapshot.Senders = append(snapshot.Senders, topology.SenderObservation{ObserverID: r.FromID, PID: len(links), SlotName: slot, SlotType: string(r.Kind)})
		if r.Kind == topology.Physical {
			snapshot.Receivers = append(snapshot.Receivers, topology.ReceiverObservation{ObserverID: r.ToID, PID: len(links), Status: "streaming", SlotName: slot})
		} else {
			snapshot.Subscriptions = append(snapshot.Subscriptions, topology.SubscriptionObservation{ObserverID: r.ToID, Name: slot, SlotName: slot, Enabled: true})
		}
	}
	for i := 1; i < n; i++ {
		switch shape {
		case "sparse":
			add((i-1)/2, i)
		case "disconnected":
			if i%10 != 0 {
				add(i-1, i)
			}
		case "cyclic":
			add(i-1, i)
		case "pathological":
			add(0, i)
		case "dense":
			for k := 1; k <= 8; k++ {
				add(i, (i+k)%n)
			}
		}
	}
	if shape == "cyclic" {
		add(n-1, 0)
	}
	return snapshot, ids, links
}

func scopedDashboard(n int, shape string) *TopologyDashboard {
	snapshot, _, _ := auditGraph(n, shape)
	view := "physical"
	if shape == "dense" || shape == "cyclic" {
		view = "logical"
	}
	return &TopologyDashboard{snapshot: snapshot, semanticView: view, semanticOrientation: "auto", graphCanvas: core.Rect{W: 159, H: 45}}
}

func TestScopedDenseRoutingPreservesEvidence(t *testing.T) {
	d := scopedDashboard(50, "dense")
	d.rebuildSemanticGraph()
	l := d.graphLayout
	if !l.simplified || len(l.edges) != len(d.snapshot.Relationships) {
		t.Fatal("expected simplified routing with every relationship retained")
	}
	rows := topologyDisplayRows(d.snapshot)
	ledger := map[string]topology.Relationship{}
	for _, row := range rows {
		if row.relationship != nil {
			ledger[row.relationship.ID] = *row.relationship
		}
	}
	seen := map[string]bool{}
	drawn := 0
	for _, edge := range l.edges {
		r := edge.item.row.relationship
		expected, ok := ledger[r.ID]
		if !ok || seen[r.ID] || expected.FromID != r.FromID || expected.ToID != r.ToID {
			t.Fatalf("lost or redirected edge %s", r.ID)
		}
		seen[r.ID] = true
		if len(edge.path) > 1 {
			drawn++
			if !semanticSegmentsClear(edge.path, l.tiles) {
				t.Fatalf("route crosses a card: %s", r.ID)
			}
			source, target := edge.path[0], edge.path[len(edge.path)-1]
			adjacent := func(point topologyPoint, rect core.Rect) bool {
				for _, port := range semanticPorts(rect) {
					if point == port.p {
						return true
					}
				}
				return false
			}
			if !adjacent(source, edge.parent) || !adjacent(target, edge.child) {
				t.Fatalf("reversed or detached route: %s", r.ID)
			}
		}
	}
	if len(seen) != len(ledger) || drawn == 0 {
		t.Fatal("missing relationship evidence or all drawing lost")
	}
	d.rebuildSemanticGraph()
	for i, edge := range d.graphLayout.edges {
		if !reflect.DeepEqual(edge.path, l.edges[i].path) {
			t.Fatalf("non-deterministic route %d", i)
		}
	}
}

func TestScopedRoutingKeepsNormalAppearance(t *testing.T) {
	d := scopedDashboard(20, "sparse")
	d.rebuildSemanticGraph()
	if d.graphLayout.simplified {
		t.Fatal("normal physical tree should retain detailed routing")
	}
	for _, edge := range d.graphLayout.edges {
		if len(edge.path) < 2 {
			t.Fatal("normal physical tree lost a route")
		}
	}
}

func TestScopedLayoutMeasurements(t *testing.T) {
	if os.Getenv("C5_SCOPED_BENCH") != "1" {
		t.Skip("explicit performance measurement")
	}
	for _, n := range []int{10, 20, 50, 100, 250} {
		for _, shape := range []string{"sparse", "dense", "disconnected", "cyclic", "pathological"} {
			t.Run(fmt.Sprintf("%d/%s", n, shape), func(t *testing.T) {
				d := scopedDashboard(n, shape)
				runtime.GC()
				var before, after, retained runtime.MemStats
				runtime.ReadMemStats(&before)
				start := time.Now()
				d.rebuildSemanticGraph()
				elapsed := time.Since(start)
				runtime.ReadMemStats(&after)
				runtime.GC()
				runtime.ReadMemStats(&retained)
				cumulative := after.TotalAlloc - before.TotalAlloc
				retainedDelta := int64(retained.HeapAlloc) - int64(before.HeapAlloc)
				for range 2 {
					d.rebuildSemanticGraph()
					runtime.GC()
					runtime.ReadMemStats(&retained)
					retainedDelta = max(retainedDelta, int64(retained.HeapAlloc)-int64(before.HeapAlloc))
				}
				// Separate peak heap sampling from the latency/allocations run.
				d.graphLayout = nil
				runtime.GC()
				runtime.ReadMemStats(&before)
				var peak atomic.Uint64
				peak.Store(before.HeapAlloc)
				done, stopped := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(stopped)
					samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
					ticker := time.NewTicker(time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-done:
							return
						case <-ticker.C:
							metrics.Read(samples)
							peak.Store(max(peak.Load(), samples[0].Value.Uint64()))
						}
					}
				}()
				d.rebuildSemanticGraph()
				close(done)
				<-stopped
				var end runtime.MemStats
				runtime.ReadMemStats(&end)
				peakDelta := int64(max(peak.Load(), end.HeapAlloc)) - int64(before.HeapAlloc)
				unrouted := 0
				for _, edge := range d.graphLayout.edges {
					if len(edge.path) < 2 {
						unrouted++
					}
				}
				a := newFrameApp(160, 46)
				screen := screenOf(a)
				start = time.Now()
				for range 5 {
					d.handleSemanticKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
					d.handleSemanticKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
					d.drawTopologyGraph(screen)
				}
				interaction := time.Since(start) / 5
				t.Logf("nodes=%d shape=%s edges=%d simplified=%t ledger_only=%d layout_ms=%.3f cumulative_bytes=%d peak_heap_delta_bytes=%d peak_post_gc_retained_delta_bytes=%d interaction_ms=%.3f",
					n, shape, len(d.graphLayout.edges), d.graphLayout.simplified, unrouted, float64(elapsed)/float64(time.Millisecond), cumulative, peakDelta, retainedDelta, float64(interaction)/float64(time.Millisecond))
				runtime.KeepAlive(d)
			})
		}
	}
}

func TestScopedSimplifiedStatusAndLedger(t *testing.T) {
	a := newFrameApp(100, 28)
	d := NewTopologyDashboard(a)
	defer d.Close()
	d.snapshot, _, _ = auditGraph(50, "dense")
	d.hasSnapshot, d.modeSelect = true, false
	d.semanticView = "logical"
	d.detailCollapsed = true
	d.SetBounds(0, 0, 100, 28)
	d.refreshTopologyRows()
	d.Draw(screenOf(a))
	if status := screenOf(a).Row(3); !strings.Contains(status, "SIMPLIFIED [V ledger]") {
		t.Fatalf("missing fallback indication: %s", status)
	}
	// Exercise the indication for a relationship whose geometry cannot be drawn.
	d.graphLayout.edges[0].path = nil
	d.Draw(screenOf(a))
	if status := screenOf(a).Row(3); !strings.Contains(status, "ledger-only") {
		t.Fatalf("missing ledger-only indication: %s", status)
	}
	if !d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "v", tcell.ModNone)) || d.view != 1 {
		t.Fatal("could not open observations from simplified graph")
	}
	count := 0
	for _, row := range d.rows {
		if row.relationship != nil {
			count++
		}
	}
	if count != len(d.snapshot.Relationships) {
		t.Fatalf("observations lost: %d", count)
	}
}
