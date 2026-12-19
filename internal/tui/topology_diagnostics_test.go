package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/topology"
)

func TestDiagnosticsSeparateUncertaintyWarningsAndErrors(t *testing.T) {
	a := newFrameApp(120, 35)
	d := NewTopologyDashboard(a)
	defer d.Close()
	sub := topology.SubscriptionObservation{ObserverID: "sub", Name: "orders", Database: "db", SlotName: "orders", Enabled: true}
	d.snapshot = topology.Snapshot{
		Nodes:         []topology.Node{{ID: "pub", Label: "Publisher"}, {ID: "sub", Label: "Subscriber", Results: map[topology.Family]topology.FamilyResult{topology.FamilyWorkers: {State: topology.ResultNoRows}}}},
		Subscriptions: []topology.SubscriptionObservation{sub},
		Relationships: []topology.Relationship{
			{ID: "link", FromID: "pub", ToID: "sub", Kind: topology.Logical, Confidence: topology.Inferred, State: topology.LinkCurrent, Sender: &topology.SenderObservation{SlotName: "orders"}},
			{ID: "intent", FromID: "sub", ToID: "unknown:sub", Kind: topology.Logical, Confidence: topology.Confirmed, State: topology.LinkUnresolved, Subscription: &sub},
		},
		Errors: []topology.ConnectionError{{ConnectionID: "pub", State: topology.ResultFailed, Message: "test query failed"}},
	}
	d.hasSnapshot, d.modeSelect = true, false
	d.SetBounds(0, 0, 120, 35)
	d.refreshTopologyRows()
	if len(d.graphLayout.tiles) != 2 || len(d.graphLayout.edges) != 1 {
		t.Fatalf("graph = %+v", d.graphLayout)
	}
	if d.topologyUnresolvedCount() != 1 || d.topologyWarningCount() != 1 || d.topologyErrorCount() != 1 {
		t.Fatalf("summary: %s", d.topologySummary())
	}
	info := d.diagnostics()[0]
	if info.severity != "Info" || !strings.Contains(info.evidence, "matching inferred sender on Publisher") {
		t.Fatalf("info = %+v", info)
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "w", tcell.ModNone))
	if d.view != 2 || len(d.rows) != 1 || d.rows[0].kind != "Warning" {
		t.Fatalf("warning navigation: %+v", d.rows)
	}
	summary := d.topologySummary()
	column := 1 + len([]rune(summary[:strings.Index(summary, "1 errors")]))
	d.HandleMouse(tcell.NewEventMouse(column, 2, tcell.Button1, tcell.ModNone))
	if len(d.rows) != 1 || d.rows[0].kind != "Error" {
		t.Fatalf("error navigation: %+v", d.rows)
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "d", tcell.ModNone))
	if len(d.rows) != 3 {
		t.Fatalf("all diagnostics: %+v", d.rows)
	}
	d.snapshot.Workers = []topology.WorkerObservation{{ObserverID: "sub", Database: "db", Subscription: "orders", Type: "apply", PID: 42}}
	if d.topologyWarningCount() != 0 {
		t.Fatal("active apply worker generated warning")
	}
}
