package planview

import (
	"slices"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/controls"
)

func summaryPageFixture(root *explain.Node) *PlanView {
	v := New()
	v.SetBounds(0, 0, 150, 35)
	v.SetPlan(planOf(root))
	v.SetActive(true)
	v.setActiveTab(TabSummary)
	return v
}

func summaryPageColumn(t *testing.T, grid *controls.DataGrid, header string) int {
	t.Helper()
	column := slices.Index(grid.Data().Columns, header)
	if column < 0 {
		t.Fatalf("missing Summary column %q in %v", header, grid.Data().Columns)
	}
	return column
}

func summaryPageIDs(v *PlanView) []int {
	source, grid := v.summarySt.source, v.summarySt.grid
	ids := make([]int, source.Len())
	for i := range ids {
		ids[i] = source.nodes[grid.SourceRow(i)].ID
	}
	return ids
}

func TestSummaryPageNavigationRevealsDestination(t *testing.T) {
	for _, route := range []string{"menu-tree", "menu-plan", "enter-plan"} {
		for _, same := range []bool{false, true} {
			t.Run(route+"/"+map[bool]string{false: "new", true: "selected"}[same], func(t *testing.T) {
				var kids []*explain.Node
				for id := 1; id <= 80; id++ {
					kids = append(kids, pnode(id, "Scan", 0))
				}
				root := pnode(0, "Root", 1, kids...)
				v := summaryPageFixture(root)
				v.SetBounds(0, 0, 100, 18)
				target := 70
				if same {
					target = root.ID
					v.setActiveTab(TabPlan)
					v.graphView().ScrollTo(0, 300)
					v.setActiveTab(TabSummary)
				}
				grid := v.summarySt.grid
				found := false
				for row := range v.summarySt.source.Len() {
					if v.summarySt.source.nodes[grid.SourceRow(row)].ID == target {
						grid.SetCursorCell(row, 0)
						found = true
						break
					}
				}
				if !found {
					t.Fatal("target operator is absent from Summary")
				}
				tab := TabPlan
				switch route {
				case "menu-tree":
					tab = TabTree
					grid.OnMenuItems()[1].Action()
				case "menu-plan":
					grid.OnMenuItems()[0].Action()
				case "enter-plan":
					v.HandleKey(namedKey(tcell.KeyEnter))
				}
				if v.activeTab() != tab || v.selectedID != target {
					t.Fatal("Summary navigation selected the wrong destination or operator")
				}
				if tab == TabTree {
					vp := v.treeView()
					_, height := vp.Visible()
					row := v.selectedRowIndex()
					if row < vp.Y || row >= vp.Y+height {
						t.Fatalf("selected row %d is outside [%d,%d)", row, vp.Y, vp.Y+height)
					}
				} else {
					vp := v.graphView()
					width, height := vp.Visible()
					r := v.graphSt.layout.rects[target]
					if r.Right() <= vp.X || r.X >= vp.X+width || r.Bottom() <= vp.Y || r.Y >= vp.Y+height {
						t.Fatalf("selected tile %v is outside viewport %v", r, vp)
					}
				}
			})
		}
	}
}

func TestSummaryPageNativeSortPreservesIntegersAndMissingLast(t *testing.T) {
	const low = 1 << 40
	root := analyzed(pnode(0, "Root", 0,
		analyzed(pnode(1, "Z", 0), low, -1),
		analyzed(pnode(2, "A", 0), low+1, 0),
		analyzed(pnode(3, "B", 0), low, -1),
		pnode(4, "C", 0), // not reached by ANALYZE: no actual figures
	), 0, -1)
	v := summaryPageFixture(root)
	grid := v.summarySt.grid
	rows := summaryPageColumn(t, grid, "Actual rows (total)")
	grid.SortByColumn(summaryPageColumn(t, grid, "Node"))
	grid.SortByColumn(rows)
	if got := summaryPageIDs(v); !slices.Equal(got, []int{0, 1, 3, 2, 4}) {
		t.Fatalf("ascending actual rows = %v; want exact integers, preorder ties, unavailable last", got)
	}
	grid.SortByColumn(rows)
	if got := summaryPageIDs(v); !slices.Equal(got, []int{2, 1, 3, 0, 4}) {
		t.Fatalf("descending actual rows = %v; want exact integers, preorder ties, unavailable last", got)
	}
	if got := v.summarySt.source.Row(2)[rows]; got != "1,099,511,627,777" {
		t.Fatalf("actual rows lost their exact value: %q", got)
	}
	own := summaryPageColumn(t, grid, "Own time")
	if got := v.summarySt.source.Row(2)[own]; got != "0.000 ms" {
		t.Fatalf("measured zero own time = %q, want 0.000 ms", got)
	}
	if got := v.summarySt.source.Row(1)[own]; got != "—" {
		t.Fatalf("unmeasured own time = %q, want a dash", got)
	}
}

func TestSummaryPageNativeSortUsesUnroundedCostAndFractionalEstimate(t *testing.T) {
	child := pnode(1, "Scan", 0.5000001)
	child.PlanRows = 2e-8
	root := pnode(0, "Root", 1.0000001, child)
	root.PlanRows = 1e-8
	v := summaryPageFixture(root)
	if got := summaryPageIDs(v); !slices.Equal(got, []int{1, 0}) {
		t.Fatalf("default Cost descending = %v; rounded percentages hid the larger child", got)
	}
	grid := v.summarySt.grid
	estimate := summaryPageColumn(t, grid, "Estimated rows / loop")
	grid.SortByColumn(estimate)
	if got := summaryPageIDs(v); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("fractional estimate order = %v", got)
	}
	if got := v.summarySt.source.value(0, summaryEstimate).floating; got != 1e-8 {
		t.Fatalf("exact estimate = %v", got)
	}
	if slices.Contains(grid.Data().Columns, "Actual rows (total)") || slices.Contains(grid.Data().Columns, "Own time") {
		t.Fatal("estimated-only Summary fabricated actual counters")
	}
}

func TestSummaryPageJumpsUseDisplayedSourceRow(t *testing.T) {
	child := pnode(7, "Scan", 0)
	child.PlanRows = 100
	root := pnode(3, "Root", 0, child)
	root.PlanRows = 1
	v := summaryPageFixture(root)
	grid := v.summarySt.grid
	estimate := summaryPageColumn(t, grid, "Estimated rows / loop")
	grid.SortByColumn(estimate)
	grid.SortByColumn(estimate)
	grid.SetCursorCell(0, estimate)
	if got := v.selectedSummaryNode(); got != child {
		t.Fatalf("selected displayed row resolves to %v, want child", got)
	}
	if v.selectedID != root.ID {
		t.Fatal("moving/sorting the Summary cursor committed operator selection")
	}
	v.treeSt.collapsed[root.ID] = true
	v.rebuildTreeRows()
	v.showSummaryNode(TabTree)
	if v.activeTab() != TabTree || v.selectedID != child.ID || v.treeSt.collapsed[root.ID] {
		t.Fatal("Show in Tree did not reveal the sorted row's collapsed ancestor")
	}
	v.setActiveTab(TabSummary)
	grid.SetCursorCell(0, estimate)
	v.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if v.activeTab() != TabPlan || v.selectedID != child.ID {
		t.Fatal("plain Enter did not show the displayed sorted operator in Plan")
	}
}

// A refresh that keeps the statement (re-showing the tab) installs the new
// source once, keeping the sort, the cursor's node and a dragged width, and
// dropping a block selection and a popup.
func TestSummaryPagePreparedRefreshReplacesSourceOnce(t *testing.T) {
	const low = 1 << 40
	root := analyzed(pnode(0, "Root", 0,
		analyzed(pnode(1, "Scan", 0), low, -1),
		analyzed(pnode(2, "Scan", 0), low+1, -1),
		analyzed(pnode(3, "Scan", 0), low, -1),
	), 0, -1)
	v := summaryPageFixture(root)
	grid := v.summarySt.grid
	column := summaryPageColumn(t, grid, "Actual rows (total)")
	grid.SortByColumn(column)
	grid.SortByColumn(column)
	if got := summaryPageIDs(v); !slices.Equal(got, []int{2, 1, 3, 0}) {
		t.Fatalf("initial exact row order = %v", got)
	}
	grid.SetCursorCell(0, column)
	grid.HandleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModShift))
	if grid.SelectedRowCount() != 2 {
		t.Fatal("fixture has no block selection")
	}
	grid.SetColumnWidth(column, 25)
	grid.ShowText("Old rows", "inspected source")
	replacements := 0
	cancel := grid.OnSourceChanging
	grid.OnSourceChanging = func() { replacements++; cancel() }
	root.Children[0].ActualRows = low + 2
	v.refreshSummary(true)
	if replacements != 1 {
		t.Fatalf("refresh replaced the source %d times, want one prepared installation", replacements)
	}
	if got := summaryPageIDs(v); !slices.Equal(got, []int{1, 2, 3, 0}) {
		t.Fatalf("refreshed exact row order = %v", got)
	}
	if node := v.selectedSummaryNode(); node == nil || node.ID != 1 || grid.SelectedRow() != 0 {
		t.Fatal("refreshed Summary cursor no longer identifies the selected node")
	}
	if grid.ColumnWidthOverrides()[column] != 25 || grid.SelectedRowCount() != 1 || grid.OverlayActive() {
		t.Fatal("refresh lost dragged width or retained obsolete selection/popup state")
	}
	grid.SortByColumn(column)
	if got := summaryPageIDs(v); !slices.Equal(got, []int{0, 3, 2, 1}) {
		t.Fatalf("native sort did not resume from the accepted descending order: %v", got)
	}
}

func TestSummaryPagePreparedRefreshFallsBackWhenMetricDisappears(t *testing.T) {
	root := pnode(0, "Root", 10, pnode(1, "Scan", 7), pnode(2, "Scan", 2))
	v := summaryPageFixture(root)
	grid := v.summarySt.grid
	grid.SetSort(controls.GridSort{Column: "Actual rows (total)"})
	v.refreshSummary(true)
	if got := grid.Sort(); got != (controls.GridSort{Column: "Cost %", Descending: true}) {
		t.Fatalf("unavailable metric did not restore the Summary fallback: %+v", got)
	}
	if got := summaryPageIDs(v); !slices.Equal(got, []int{1, 2, 0}) {
		t.Fatalf("fallback did not use typed operator costs: %v", got)
	}
}

func TestSummaryPagePopupEnterAndRetiredMenuNeverJump(t *testing.T) {
	v := summaryPageFixture(pnode(9, "Root", 0))
	grid := v.summarySt.grid
	actions := grid.OnMenuItems()
	if len(actions) != 2 {
		t.Fatal("Summary cell menu lacks named Plan and Tree actions")
	}
	r := grid.Bounds()
	v.HandleMouse(tcell.NewEventMouse(r.X+2, r.Y+summaryDataRowY, tcell.Button2, tcell.ModNone))
	v.HandleMouse(tcell.NewEventMouse(r.X+2, r.Y+summaryDataRowY, tcell.ButtonNone, tcell.ModNone))
	if !grid.OverlayActive() {
		t.Fatal("native Summary cell menu did not open")
	}
	v.HandleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
	v.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if v.activeTab() != TabSummary {
		t.Fatal("Enter in native popup activated the background operator jump")
	}
	v.refreshSummary(true)
	if grid.OverlayActive() {
		t.Fatal("source refresh retained the old popup")
	}
	actions[0].Action()
	if v.activeTab() != TabSummary {
		t.Fatal("detached menu action navigated the replacement Summary source")
	}
	oldKey := grid.Data().RowKey(0)
	v.SetPlan(planOf(pnode(9, "Root", 0)))
	if grid.Data().RowKey(0) == oldKey {
		t.Fatal("same NodeID from a new plan reused an obsolete row identity")
	}
}
