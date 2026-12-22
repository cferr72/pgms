package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// Every panel with more than one focus stop picks its entry stop by Tab
// direction; App finds it only through core.FocusEntrant, so a panel losing
// the method silently enters wherever it last left off (gossms 2b5ebf9).
var (
	_ core.FocusEntrant = (*DetailBrowser)(nil)
	_ core.FocusEntrant = (*PlanComparePanel)(nil)
	_ core.FocusEntrant = (*TopQueriesPanel)(nil)
	_ core.FocusEntrant = (*ReplicationDashboard)(nil)
)

// TestTabFromExplorerEntersPanelByDirection leaves each multi-grid panel at
// either end and comes back from Object Explorer in either direction: a panel
// that kept its last selection would re-enter at the stop it left from.
func TestTabFromExplorerEntersPanelByDirection(t *testing.T) {
	tab := tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone)
	backtab := tcell.NewEventKey(tcell.KeyBacktab, "", tcell.ModNone)
	for _, kind := range []string{"details", "compare", "top-queries", "replication"} {
		t.Run(kind, func(t *testing.T) {
			var a *App
			var first, last func() bool
			var stops int
			switch kind {
			case "details":
				var db *DetailBrowser
				a, db, _ = showComposite(t, compositeFake(t), nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
				a.panels.AddPanel(db)
				p := db.objectPane
				first = func() bool { return p.focusGroup.Selected() == objectSummary }
				last = func() bool { return p.focusGroup.Selected() == objectChild }
				stops = len(p.summary.Rows()) + 1 // Tab walks the metrics' rows
			case "compare":
				a = newTestApp()
				plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
				p := NewPlanComparePanel(a, "Compare", plan, plan)
				a.panels.AddPanel(p)
				first = func() bool { return !p.regions.Selected() }
				last = func() bool { return p.regions.Selected() }
				stops = 2
			case "top-queries":
				f, _ := tqFake(t, 160004, true)
				p := hostedTopQueries(t, f)
				a = p.app
				first = func() bool { return p.regions.Selected() == tqFocusReport }
				last = func() bool { return p.regions.Selected() == tqFocusDetails }
				stops = 2
			case "replication":
				d := rdTestDashboard(t, rdTestSnapshot(), 120, 60)
				a = d.app
				a.panels.AddPanel(d)
				first = func() bool { return d.regions.Selected() == rdSenders }
				last = func() bool { return d.regions.Selected() == rdSubscriptions }
				stops = int(rdSectionCount)
			}
			a.menuBar = controls.NewMenuBar()
			a.panels.SetBounds(0, 0, 160, 60)
			for range 2 {
				// In forward from Explorer: the first stop.
				a.focusExplorer()
				a.handleKey(tab)
				if !a.panels.Focused() || !first() {
					t.Fatal("Tab from Explorer did not enter the first stop")
				}
				// Out forward, back in forward: the first stop again.
				for range stops {
					a.handleKey(tab)
				}
				if a.panels.Focused() {
					t.Fatal("Tab past the last stop did not return to Explorer")
				}
				a.handleKey(tab)
				if !a.panels.Focused() || !first() {
					t.Fatal("Tab from Explorer re-entered at the stop Tab left from")
				}
				for range stops {
					a.handleKey(tab)
				}
				a.handleKey(backtab)
				if !a.panels.Focused() || !last() {
					t.Fatal("Shift+Tab from Explorer did not enter the last stop")
				}
				// Out reversed, back in reversed: the last stop again.
				for range stops {
					a.handleKey(backtab)
				}
				if a.panels.Focused() {
					t.Fatal("Shift+Tab past the first stop did not return to Explorer")
				}
				a.handleKey(backtab)
				if !a.panels.Focused() || !last() {
					t.Fatal("Shift+Tab from Explorer re-entered at the stop Shift+Tab left from")
				}
				// Out reversed through the first stop, back in forward: the first.
				for range stops {
					a.handleKey(backtab)
				}
				a.handleKey(tab)
				if !a.panels.Focused() || !first() {
					t.Fatal("Tab from Explorer re-entered at the stop Shift+Tab left from")
				}
			}
		})
	}
}
