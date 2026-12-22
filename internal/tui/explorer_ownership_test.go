package tui

import (
	"context"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// Object Explorer actions and presses stay with what they started on
// (gossms 688a309, e1059aa, e6c9e0c).

// relationFillOf is a folder fill whose one read fails with err.
func relationFillOf(err error) *detailFill {
	fill := relationSizesFill("test sizes", NodeTable, func(context.Context) ([]*pgmo.TableSizeRow, error) { return nil, err })
	fill.width = 1
	return fill
}

// Move to Schema's list opens only if nothing happened since it was asked
// for: a key, a press, a selection, an open menu or a reload that replaced the
// object drops it. The release of the press that asked does not.
func TestMoveToSchemaListYieldsToNewInput(t *testing.T) {
	for name, tc := range map[string]struct {
		input func(a *App, n *explorerNode)
		opens bool
	}{
		"release":  {func(a *App, _ *explorerNode) { release(a, 5, 5) }, true},
		"key":      {func(a *App, _ *explorerNode) { a.handleKey(key(tcell.KeyDown)) }, false},
		"press":    {func(a *App, _ *explorerNode) { press(a, 60, 12) }, false},
		"wheel":    {func(a *App, _ *explorerNode) { a.handleMouse(tcell.NewEventMouse(60, 12, tcell.WheelDown, 0)) }, false},
		"select":   {func(a *App, _ *explorerNode) { a.explorer.handleSelect(a.explorer.tree.Roots()[0]) }, false},
		"replaced": {func(a *App, n *explorerNode) { a.explorer.tree.Retire(n) }, false},
		"dialog":   {func(a *App, _ *explorerNode) { a.helpDialog().Show() }, false},
	} {
		t.Run(name, func(t *testing.T) {
			a := newFrameApp(100, 30)
			addTestConn(a, "srv")
			sc, f := opFake(t)
			gate := make(chan struct{})
			list := rowsOf(schemaTypes, schemaRow("app"), schemaRow("other"))
			f.On("FROM pg_catalog.pg_namespace n", func(q pgmotest.Query) pgmotest.Result { <-gate; return list(q) })
			n := opNode(sc, NodeView, "app", "v")
			a.draw()
			a.moveObjectToSchema(n)
			if a.schemaMoveRun.Idle() {
				t.Fatal("fixture: the list is not being read")
			}
			tc.input(a, n)
			landed := false
			close(gate)
			drainUntil(t, a, func() bool {
				landed = landed || len(f.Queries()) > 0
				return landed && (a.contextMenu.OverlayActive() || a.schemaMoveRun.Idle())
			}, "the schema list's read")
			settleDetails(a)
			if got := a.contextMenu.OverlayActive(); got != tc.opens {
				t.Errorf("the list opened: %v, want %v", got, tc.opens)
			}
			if tc.opens {
				usePalette(t, theme.Classic)
				if got := menuFrame(t, a.contextMenu); got != theme.StyleContextMenuBorder() {
					t.Errorf("the list's frame = %v, want a context menu's", got)
				}
			}
		})
	}
}

// The pick is refused once the object it was made for has been replaced.
func TestMoveToSchemaConfirmChecksTheObject(t *testing.T) {
	a := newTestApp()
	sc, f := opFake(t)
	n := opNode(sc, NodeView, "app", "v")
	live := true
	a.confirmMoveToSchema(sc, n, objectOpFor(n.data), "other", func() bool { return live })
	live = false
	answerConfirm(t, a, false)
	if got := writes(f); len(got) != 0 || a.progressDialog().Visible() {
		t.Errorf("a stale move sent %q", got)
	}
}

// Filter Settings answered after its folder was replaced installs nothing and
// says so.
func TestAFilterOnAReplacedFolderIsRefused(t *testing.T) {
	a := newTestApp()
	sc := addTestConn(a, "srv")
	folder := &explorerNode{label: "Tables", data: nodeData{Type: NodeTables, DBName: "app", conn: sc}}
	a.explorer.SetChildren(a.explorer.tree.Roots()[0], []*explorerNode{folder})
	a.explorer.tree.Retire(folder)
	a.applyNodeFilter(folder, nameFilter("ord"))
	if folder.data.Filter.active() || a.statusText != "Folder changed; reopen Filter Settings" {
		t.Errorf("filter %v, status %q", folder.data.Filter, a.statusText)
	}
}

// A collapsed folder's Refresh cancels the load still in flight: its result
// must not land as the folder's children.
func TestACollapsedReloadDropsTheLoadInFlight(t *testing.T) {
	a := newTestApp()
	sc := addTestConn(a, "srv")
	folder := &explorerNode{label: "Tables", data: nodeData{Type: NodeTables, DBName: "app", conn: sc}}
	a.explorer.SetChildren(a.explorer.tree.Roots()[0], []*explorerNode{folder})
	ctx, seq := folder.load.Begin(t.Context())
	a.explorer.Reload(folder)
	if ctx.Err() == nil || folder.load.Done(seq) {
		t.Error("the superseded load is still current")
	}
}

// A press that collapses a node arms the drag from what it hit: the row the
// collapse scrolls under the pointer was not pressed.
func TestACollapsingPressDoesNotArmWhatScrolledUnderIt(t *testing.T) {
	a := newDragTestApp(t, 60)
	y := draggableRow(t, a)
	pressed := a.explorer.NodeAt(dragLabelX, y)
	// Any press rebuilds to a tree whose row y is another node.
	onSelect := a.explorer.tree.OnSelect
	a.explorer.tree.OnSelect = func(n *explorerNode) {
		onSelect(n)
		root := a.explorer.tree.Roots()[0]
		root.Children = append([]*explorerNode{}, root.Children[1:]...)
		a.explorer.rebuild()
	}
	press(a, dragLabelX, y)
	if got := draggedNode(a); got != pressed {
		t.Errorf("armed %p, want the pressed %p", got, pressed)
	}
	release(a, dragLabelX, y)
}

// A key during a node drag cancels it, and a popup that opened over it takes
// the drop.
func TestADragInterruptedDropsNothing(t *testing.T) {
	a := newDragTestApp(t, 5)
	y := draggableRow(t, a)
	press(a, dragLabelX, y)
	press(a, 60, 12)
	a.handleKey(key(tcell.KeyEscape))
	if a.drag.Armed() {
		t.Error("a key left the drag armed")
	}
	release(a, 60, 12)

	a = newDragTestApp(t, 5)
	press(a, dragLabelX, y)
	press(a, 60, 12)
	before := a.statusText
	a.contextMenu.Show(70, 20, []controls.MenuItem{{Label: "x"}})
	release(a, 60, 12)
	if a.statusText != before || a.drag.Armed() {
		t.Errorf("a drop under a menu set the status %q", a.statusText)
	}
}

// While a Details popup is open, moving over the closed menu bar lights no
// header; with it closed, it does.
func TestMenuHeadersStayUnlitUnderADetailsPopup(t *testing.T) {
	a := newFrameApp(100, 30)
	db := a.detailBrowser
	db.showRows([]string{"Name"}, [][]string{{"alice"}}, nil)
	a.draw()
	x, y, ok := screenOf(a).Find("File")
	if !ok || y != 0 {
		t.Fatalf("no File header at (%d,%d)", x, y)
	}
	style := func() tcell.Style { a.draw(); _, st, _ := a.screen.Get(x, 0); return st }
	plain := style()
	release(a, x, 0)
	if style() == plain {
		t.Fatal("fixture: hover does not light a header")
	}
	release(a, 60, 15)
	db.grid.ShowValue()
	before := style() // the viewer dims what is under it
	release(a, x, 0)
	if style() != before {
		t.Error("a header lit under an open popup")
	}
}

var _ core.Focusable = (*DetailBrowser)(nil)
