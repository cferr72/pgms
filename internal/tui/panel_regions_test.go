package tui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// Input routing of the multi-grid panels: gossms's ReportRegions tests
// (panel_overlay_routing_test.go at origin/main) over its panels' pgMS twins,
// and what the composition gives every one of them.

// A panel whose HandleMouse gives a child popup first refusal reports it
// through layout.OverlayPanel, or App routes a press outside the panel by
// position and the popup never sees it.
var (
	_ layout.LayeredPanel = (*PlanComparePanel)(nil)
	_ layout.LayeredPanel = (*TopQueriesPanel)(nil)
	_ layout.LayeredPanel = (*ReplicationDashboard)(nil)
	_ layout.LayeredPanel = (*TopologyDashboard)(nil)

	_ layout.OverlayPanel = (*PlanComparePanel)(nil)
	_ layout.OverlayPanel = (*TopQueriesPanel)(nil)
	_ layout.OverlayPanel = (*ReplicationDashboard)(nil)
	_ layout.OverlayPanel = (*TopologyDashboard)(nil)
)

// A press loses its grid when the panel resizes, blurs or opens a popup under
// it, and hands the rest of the gesture to nobody.
func TestMultiGridPanelRetiresOriginalCapture(t *testing.T) {
	type eventPanel interface {
		SetBounds(int, int, int, int)
		SetActive(bool)
		HandleMouse(*tcell.EventMouse) bool
		HandleKey(*tcell.EventKey) bool
	}
	type fixture struct {
		panel eventPanel
		grid  *controls.DataGrid
		split *layout.Splitter
	}
	for _, kind := range []string{"compare", "top-queries"} {
		for _, action := range []string{"popup-release", "resize", "blur", "callback-resize"} {
			t.Run(kind+"/"+action, func(t *testing.T) {
				a := newTestApp()
				var f fixture
				switch kind {
				case "compare":
					plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
					p := NewPlanComparePanel(a, "Compare", plan, plan)
					f = fixture{p, p.props, p.split}
				case "top-queries":
					p := NewTopQueriesPanel(a, nil, "app", false)
					f = fixture{p, p.grid, p.detailSplit}
				}
				f.panel.SetBounds(0, 0, 120, 60)
				f.panel.SetActive(true)
				rows := make([][]string, 80)
				for i := range rows {
					rows[i] = []string{fmt.Sprintf("owned-row-%03d", i)}
				}
				f.grid.OnSelectRow = nil
				f.grid.OnShowValue = nil
				f.grid.SetMaxCellWidth(40)
				f.grid.SetData([]string{"Value"}, rows)
				screen := core.NewBuffer(120, 60)
				f.grid.Draw(screen)
				x, y := -1, -1
				for row := range 60 {
					if col := strings.Index(screen.Row(row), "owned-row-001"); col >= 0 {
						x, y = col, row
						break
					}
				}
				if x < 0 {
					t.Fatal("fixture did not render the second actual data row")
				}
				if action == "callback-resize" {
					f.grid.OnSelectRow = func(int) { f.panel.SetBounds(1, 0, 119, 60) }
				}
				f.panel.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
				if f.grid.SelectedRow() != 1 {
					t.Fatal("fixture did not capture the actual grid press")
				}
				if action == "popup-release" {
					f.grid.ShowValue()
					if !f.grid.OverlayActive() {
						t.Fatal("fixture did not open the actual value viewer")
					}
				} else {
					switch action {
					case "resize":
						f.panel.SetBounds(1, 0, 119, 60)
					case "blur":
						f.panel.SetActive(false)
						f.panel.SetActive(true)
					}
					snapshot := func() string {
						screen := core.NewBuffer(120, 60)
						f.grid.Draw(screen)
						var text strings.Builder
						for row := range 60 {
							text.WriteString(screen.Row(row))
						}
						return text.String()
					}
					before, split := snapshot(), f.split.SplitPos()
					f.panel.HandleMouse(tcell.NewEventMouse(x, y+1, tcell.Button1, 0))
					f.panel.HandleMouse(tcell.NewEventMouse(x, f.split.SplitPos(), tcell.Button1, 0))
					f.panel.HandleMouse(tcell.NewEventMouse(x, y, tcell.WheelDown, 0))
					if snapshot() != before || f.split.SplitPos() != split {
						t.Fatal("held motion or wheel reached the retired owner's layout")
					}
				}
				f.panel.HandleMouse(tcell.NewEventMouse(-1, -1, tcell.ButtonNone, 0))
				if action == "popup-release" {
					f.panel.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", 0))
					if f.grid.OverlayActive() {
						t.Fatal("Escape did not dismiss the viewer")
					}
				}
				x, y = f.split.Bounds().X+2, f.split.SplitPos()
				f.panel.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
				f.panel.HandleMouse(tcell.NewEventMouse(x, y+2, tcell.Button1, 0))
				f.panel.HandleMouse(tcell.NewEventMouse(x, y+2, tcell.ButtonNone, 0))
				if f.split.SplitPos() != y+2 {
					t.Fatal("the first fresh splitter drag was lost after physical release")
				}
			})
		}
	}
}

// Through App: a wheel during a held press stays with the grid pressed, and a
// popup takes Escape.
func TestPanelAppRouteKeepsHeldWheelAndPopupOwnership(t *testing.T) {
	for _, kind := range []string{"top-queries", "compare", "replication"} {
		t.Run(kind, func(t *testing.T) {
			a, _ := newStatusTestApp(t, 150, 60)
			var panel layout.Panel
			var first, second *controls.DataGrid
			switch kind {
			case "top-queries":
				p := NewTopQueriesPanel(a, nil, "app", false)
				panel, first, second = p, p.grid, p.details
			case "compare":
				plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
				p := NewPlanComparePanel(a, "Compare", plan, plan)
				panel, first, second = p, p.props, p.ops
			case "replication":
				p := rdTestDashboard(t, rdTestSnapshot(), 120, 40)
				p.app = a
				panel, first, second = p, p.sections[rdSenders].grid, p.sections[rdSubscriptions].grid
			}
			a.panels.SetActiveIndex(a.panels.AddPanel(panel))
			a.focusPanels()
			a.layoutAll()
			for _, grid := range []*controls.DataGrid{first, second} {
				grid.OnSelectRow, grid.OnShowValue = nil, nil
				grid.SetMaxCellWidth(40)
				rows := make([][]string, 100)
				for i := range rows {
					rows[i] = []string{fmt.Sprintf("record-%03d", i)}
				}
				grid.SetData([]string{"Value"}, rows)
			}
			snapshot := func(grid *controls.DataGrid) string {
				buffer := core.NewBuffer(150, 60)
				grid.Draw(buffer)
				var text strings.Builder
				for y := range 60 {
					text.WriteString(buffer.Row(y))
				}
				return text.String()
			}
			if first.Bounds().H < 4 || second.Bounds().H < 4 ||
				!strings.Contains(snapshot(second), "record-000") {
				t.Fatal("fixture did not expose both actual populated report grids")
			}
			x, y := first.Bounds().X+2, first.Bounds().Y+2
			a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
			before := snapshot(second)
			x, y = second.Bounds().X+2, second.Bounds().Y+2
			a.handleMouse(tcell.NewEventMouse(x, y, tcell.WheelDown, 0))
			if snapshot(second) != before || a.activeClipboardTarget() != clipboardTarget(first) {
				t.Fatal("App-level held wheel escaped the original report child")
			}
			a.handleMouse(tcell.NewEventMouse(-1, -1, tcell.ButtonNone, 0))
			a.handleMouse(tcell.NewEventMouse(x, y, tcell.WheelDown, 0))
			if snapshot(second) == before {
				t.Fatal("first independent wheel after physical release did not scroll the second grid")
			}
			a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
			a.handleMouse(tcell.NewEventMouse(-1, -1, tcell.ButtonNone, 0))
			second.ShowValue()
			if !a.panels.OverlayActive() {
				t.Fatal("the actual replacement focus child could not open its popup")
			}
			a.handleKey(tcell.NewEventKey(tcell.KeyEscape, "", 0))
			if a.panels.OverlayActive() {
				t.Fatal("App Escape did not reach the native report overlay")
			}
		})
	}
}

// A right-click outside one grid's menu closes it and opens the other grid's in
// the same App event, and a resend of that press over the first grid moves
// nothing.
func TestPlanCompareAppRouteRightClickFallsThrough(t *testing.T) {
	a, screen := newStatusTestApp(t, 150, 60)
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	p := NewPlanComparePanel(a, "Compare", plan, plan)
	a.panels.SetActiveIndex(a.panels.AddPanel(p))
	a.focusPanels()
	a.layoutAll()
	first, second := p.props, p.ops
	builds := map[*controls.DataGrid]int{}
	for i, grid := range []*controls.DataGrid{first, second} {
		grid.OnSelectRow, grid.OnShowValue = nil, nil
		grid.SetMaxCellWidth(40)
		rows := make([][]string, 100)
		for r := range rows {
			rows[r] = []string{fmt.Sprintf("grid%d-%03d", i, r)}
		}
		grid.SetData([]string{"Value"}, rows)
		grid.OnMenuItems = func() []controls.MenuItem {
			builds[grid]++
			return []controls.MenuItem{{Label: fmt.Sprintf("Grid %d Action", i), Action: func() {}}}
		}
	}
	// painted returns a fully painted data cell of grid at least skip rows
	// below its top that the given menu label does not cover.
	painted := func(grid *controls.DataGrid, prefix string, skip int) (int, int) {
		t.Helper()
		a.draw()
		b := grid.Bounds()
		for y := b.Y + skip; y < b.Bottom(); y++ {
			row := screen.Row(y)
			if loc := regexp.MustCompile(prefix + `\d{3}`).FindStringIndex(row); loc != nil &&
				b.Contains(loc[0], y) && !strings.Contains(row, " Action") {
				return loc[0] + 1, y
			}
		}
		t.Fatalf("no painted %s cell outside the open menu", prefix)
		return -1, -1
	}
	mouse := func(x, y int, button tcell.ButtonMask) {
		a.handleEvent(tcell.NewEventMouse(x, y, button, 0))
	}
	x, y := painted(first, "grid0-", 2)
	mouse(x, y, tcell.Button2)
	mouse(x, y, tcell.ButtonNone)
	if !first.OverlayActive() || builds[first] != 1 {
		t.Fatal("setup: the right-click did not open the first grid's menu")
	}
	x, y = painted(second, "grid1-", 2)
	mouse(x, y, tcell.Button2)
	if first.OverlayActive() || !second.OverlayActive() || builds[first] != 1 || builds[second] != 1 {
		t.Fatalf("the right-click did not move the menu: first open=%t second open=%t builds=%v",
			first.OverlayActive(), second.OverlayActive(), builds)
	}
	x, y = painted(first, "grid0-", 2)
	mouse(x, y, tcell.Button2)
	if first.OverlayActive() || !second.OverlayActive() || builds[first] != 1 || builds[second] != 1 {
		t.Fatalf("the resend changed menu ownership: first open=%t second open=%t builds=%v",
			first.OverlayActive(), second.OverlayActive(), builds)
	}
	mouse(x, y, tcell.ButtonNone)
	a.handleEvent(tcell.NewEventKey(tcell.KeyEscape, "", 0))
	if second.OverlayActive() {
		t.Fatal("Escape did not dismiss the second grid's menu")
	}
	x, y = painted(second, "grid1-", 2)
	mouse(x, y, tcell.Button2)
	mouse(x, y, tcell.ButtonNone)
	if !second.OverlayActive() || builds[second] != 2 {
		t.Fatal("a fresh right-click did not reopen the second grid's menu")
	}
}

// Ctrl+C on a grid copies its cell: App swallows the key, so a panel naming no
// target left it dead, whatever its hint row promised.
func TestMultiGridPanelsCopyTheFocusedCell(t *testing.T) {
	for _, kind := range []string{"top-queries", "compare", "replication", "topology"} {
		t.Run(kind, func(t *testing.T) {
			a := newFrameApp(150, 60)
			copied := make(chan string, 1)
			saved := clipboardWriter
			clipboardWriter = func(text string) bool { copied <- text; return true }
			t.Cleanup(func() { clipboardWriter = saved })
			var panel layout.Panel
			var grid *controls.DataGrid
			switch kind {
			case "top-queries":
				p := NewTopQueriesPanel(a, nil, "app", false)
				panel, grid = p, p.grid
			case "compare":
				plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
				p := NewPlanComparePanel(a, "Compare", plan, plan)
				panel, grid = p, p.props
			case "replication":
				p := rdTestDashboard(t, rdTestSnapshot(), 120, 40)
				p.app = a
				panel, grid = p, p.sections[rdSenders].grid
			case "topology":
				p := NewTopologyDashboard(a)
				t.Cleanup(p.Close)
				panel, grid = p, p.grid
			}
			a.panels.SetActiveIndex(a.panels.AddPanel(panel))
			a.focusPanels()
			a.layoutAll()
			grid.OnSelectRow = nil
			grid.SetData([]string{"Value"}, [][]string{{"the cell"}})
			a.handleKey(tcell.NewEventKey(tcell.KeyCtrlC, "", tcell.ModNone))
			if a.statusText != "Copied to clipboard" {
				t.Fatalf("Ctrl+C copied nothing; status %q", a.statusText)
			}
			if got := <-copied; got != "the cell" {
				t.Fatalf("copied %q", got)
			}
		})
	}
}

// The titles outside TitleFrame follow the workspace focus too.
func TestSectionedPanelsLightTitleWithPanelFocus(t *testing.T) {
	a, s := newStatusTestApp(t, 140, 35)
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	topo := NewTopologyDashboard(a)
	t.Cleanup(topo.Close)
	for _, p := range []layout.Panel{NewPlanComparePanel(a, "Compare", plan, plan), topo} {
		a.jumpToPanel(a.panels.AddPanel(p))
		a.focusPanels()
		a.layoutAll()
		a.draw()
		var r core.Rect
		switch p := p.(type) {
		case *PlanComparePanel:
			r = p.rect
		case *TopologyDashboard:
			r = p.bounds
		}
		if s.StyleAt(r.X+1, r.Y) != theme.StyleTitleActive() {
			t.Errorf("%s: the focused title is not active", p.Title())
		}
		a.focusExplorer()
		a.draw()
		if s.StyleAt(r.X+1, r.Y) != theme.StyleTitleInactive() {
			t.Errorf("%s: the title stayed active with Explorer focused", p.Title())
		}
	}
}

// With Object Explorer hidden Tab has nowhere to leave to, so it wraps, either
// way round.
func TestMultiGridPanelsWrapTabWithExplorerHidden(t *testing.T) {
	a := newFrameApp(150, 60)
	plan := mustParsePlan(t, comparePlanJSON("orders_date", 10, 1))
	compare := NewPlanComparePanel(a, "Compare", plan, plan)
	top := NewTopQueriesPanel(a, nil, "app", false)
	rd := rdTestDashboard(t, rdTestSnapshot(), 120, 40)
	rd.app = a
	rd.initRegions()
	a.hideExplorer()
	for _, c := range []struct {
		p       layout.Panel
		stops   int
		atFirst func() bool
	}{
		{compare, 2, func() bool { return !compare.regions.Selected() }},
		{top, 2, func() bool { return top.regions.Selected() == tqFocusReport }},
		{rd, rdSectionCount, func() bool { return rd.regions.Selected() == rdSenders }},
	} {
		a.panels.SetActiveIndex(a.panels.AddPanel(c.p))
		a.focusPanels()
		a.layoutAll()
		for _, k := range []tcell.Key{tcell.KeyTab, tcell.KeyBacktab} {
			for range c.stops {
				if !c.p.HandleKey(tcell.NewEventKey(k, "", tcell.ModNone)) {
					t.Fatalf("%s: %v left the panel", c.p.Title(), k)
				}
			}
			if !c.atFirst() {
				t.Errorf("%s: %v did not wrap round to the first grid", c.p.Title(), k)
			}
		}
	}
}

// A dimmed picker says why it did not open, and the wheel over a grid moves the
// keyboard to it.
func TestComparePanelPickerRefusalAndWheelFocus(t *testing.T) {
	a := newTestApp()
	p := NewPlanComparePanel(a, "Compare", mustParsePlan(t, twoStatementPlanJSON("orders_date")),
		mustParsePlan(t, comparePlanJSON("orders_customer", 4000, 8)))
	p.SetBounds(0, 0, 160, 40)
	r := p.pickers.Cells[pcPickB].Rect
	p.HandleMouse(tcell.NewEventMouse(r.X+1, r.Y, tcell.Button1, 0))
	p.HandleMouse(tcell.NewEventMouse(r.X+1, r.Y, tcell.ButtonNone, 0))
	if a.contextMenu.OverlayActive() || a.statusText != "Plan B has only the one statement" {
		t.Errorf("menu open %v, status %q", a.contextMenu.OverlayActive(), a.statusText)
	}
	b := p.ops.Bounds()
	p.HandleMouse(tcell.NewEventMouse(b.X+5, b.Y+3, tcell.WheelDown, 0))
	if !p.regions.Selected() {
		t.Error("a wheel over the node grid left the keyboard on the properties")
	}
}
