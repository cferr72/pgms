package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/activity"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// The palette roles Classic and Norton give colours of their own, drawn by
// the host rather than by tuikit (gossms da2c5ca).

var allPalettes = map[string]theme.Palette{
	"Dark": theme.Default, "Light": theme.Light, "Classic": theme.Classic,
	"Midnight": theme.MC, "Midnight Blue": theme.MCRetro, "Norton": theme.Norton,
}

// menuFrame is the style of the open context menu's top-left corner, found
// by its rune as Show may have moved the box to fit.
func menuFrame(t *testing.T, m *controls.ContextMenu) tcell.Style {
	t.Helper()
	if !m.OverlayActive() {
		t.Fatal("no menu is open")
	}
	s := tuikittest.NewScreen(160, 60)
	m.DrawOverlay(s)
	x, y, ok := s.Find("┌")
	if !ok {
		t.Fatal("the menu drew no frame")
	}
	return s.StyleAt(x, y)
}

// A right-click menu draws in the ContextMenu roles, which Classic gives
// their own colours; a drop-down shown through the same menu afterwards does
// not.
func TestRightClickMenusDrawAsContextMenus(t *testing.T) {
	usePalette(t, theme.Classic)
	if theme.StyleContextMenuBorder() == theme.StylePopupMenuBorder() {
		t.Fatal("fixture: Classic draws both menus alike")
	}
	for name, open := range map[string]func(t *testing.T) *App{
		"tree": func(t *testing.T) *App {
			a := newTestApp()
			sc, _ := opFake(t)
			a.showContextMenu(opNode(sc, NodeView, "app", "v"), 2, 2)
			return a
		},
		"dialog field": func(t *testing.T) *App {
			a, d := newConnectApp(t)
			d.Show()
			a.modals.Sync()
			d.Draw(screenOf(a)) // lays the fields out
			if !a.openDialogClipboardMenu(d.fHost.InputX()+1, d.fHost.Bounds().Y) {
				t.Fatal("no field under the pointer")
			}
			return a
		},
		"connection string": func(t *testing.T) *App {
			a, d := newConnectApp(t)
			d.Show()
			d.showConnStrMenu(2, 2)
			return a
		},
		"plan": func(t *testing.T) *App {
			a := newTestApp()
			a.showPlanContextMenu(1, 1, addPlanPanel(t, a, "p.json", comparePlanJSON("ix", 3, 1)))
			return a
		},
		"log filter": func(t *testing.T) *App {
			lv := checklistViewer(t)
			lv.OnFieldMenu(lv.filter, 2, 2)
			return lv.app
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := open(t)
			if got := menuFrame(t, a.contextMenu); got != theme.StyleContextMenuBorder() {
				t.Errorf("menu frame = %v, want the context menu's %v", got, theme.StyleContextMenuBorder())
			}
			a.contextMenu.Show(2, 2, []controls.MenuItem{{Label: "x"}})
			if got := menuFrame(t, a.contextMenu); got != theme.StylePopupMenuBorder() {
				t.Errorf("a later drop-down's frame = %v, want the popup's %v", got, theme.StylePopupMenuBorder())
			}
		})
	}
}

// Classic's Messages are plain text, as SSMS's are; the other palettes keep
// the line-number gutter, and a palette switch applies to an open tab.
func TestMessagesGutterFollowsPalette(t *testing.T) {
	usePalette(t, theme.Default)
	a, qp := newQueryApp(t)
	qp.setResult(&query.Result{Messages: []query.Message{{Text: "Commands completed."}}}, false)
	if !qp.onMessagesTab() {
		t.Fatal("fixture did not select Messages")
	}
	for name, p := range allPalettes {
		theme.SetPalette(p)
		qp.syncMessagesGutter()
		a.draw()
		x, _, ok := screenOf(a).Find("Commands completed.")
		if !ok {
			t.Fatalf("%s: message not drawn", name)
		}
		if indented := x > qp.messages.Bounds().X; indented == p.HideOutputLineNumbers {
			t.Errorf("%s: message at x=%d, pane at x=%d, HideOutputLineNumbers=%v", name, x, qp.messages.Bounds().X, p.HideOutputLineNumbers)
		}
	}
}

// A theme switch reaches the Messages pane of a query already open before the
// next draw: clicks are hit-tested against the gutter (gossms 5380d964).
func TestThemeSwitchUpdatesOpenMessagesGutter(t *testing.T) {
	usePalette(t, theme.Default)
	a, qp := newQueryApp(t)
	qp.setResult(&query.Result{Messages: []query.Message{{Text: "Commands completed."}}}, false)
	a.draw()
	for _, tc := range []struct {
		theme  config.ColorTheme
		gutter bool
	}{{config.ThemeClassic, false}, {config.ThemeDark, true}} {
		a.setColorTheme(tc.theme)
		b := qp.messages.Bounds()
		qp.messages.HandleMouse(tcell.NewEventMouse(b.X+10, b.Y, tcell.Button1, tcell.ModNone))
		qp.messages.HandleMouse(tcell.NewEventMouse(b.X+10, b.Y, tcell.ButtonNone, tcell.ModNone))
		if _, col := qp.messages.CursorPos(); (col < 10) != tc.gutter {
			t.Errorf("theme %v: a click 10 columns in, before the draw, put the caret at %d; gutter want %v", tc.theme, col, tc.gutter)
		}
		a.draw()
		x, _, ok := screenOf(a).Find("Commands completed.")
		if !ok {
			t.Fatal("message not drawn")
		}
		if got := x > b.X; got != tc.gutter {
			t.Errorf("theme %v: gutter = %v, want %v", tc.theme, got, tc.gutter)
		}
	}
}

// The query/results bar is the document's own, not a gap between windows.
func TestQuerySplitterIsAnInnerSplitter(t *testing.T) {
	usePalette(t, theme.Classic)
	if theme.StyleInnerSplitter() == theme.StyleSplitter() {
		t.Fatal("fixture: Classic draws both splitters alike")
	}
	a, qp := newQueryApp(t)
	qp.setResult(&query.Result{Messages: []query.Message{{Text: "done"}}}, false)
	a.draw()
	r := qp.splitter.Bounds()
	if got := screenOf(a).StyleAt(r.X+1, qp.splitter.SplitPos()); got != theme.StyleInnerSplitter() {
		t.Errorf("splitter = %v, want %v", got, theme.StyleInnerSplitter())
	}
}

// A role's General page is a form in a panel, so it takes the panel-form
// roles, not a dialog's.
func TestRoleGeneralDrawsAsAPane(t *testing.T) {
	usePalette(t, theme.Norton)
	if theme.StylePropertyPaneLabel() == theme.StyleDialogDim() {
		t.Fatal("fixture: Norton draws both forms alike")
	}
	_, browser, _, _ := newRoleDetailsBrowser(t)
	browser.SetBounds(0, 0, 110, 30)
	s := tuikittest.NewScreen(110, 30)
	browser.Draw(s)
	x, y, ok := s.Find("Role type")
	if !ok {
		t.Fatal("General's rows were not drawn")
	}
	if got := s.StyleAt(x, y); got != theme.StylePropertyPaneLabel() {
		t.Errorf("label style = %v, want %v", got, theme.StylePropertyPaneLabel())
	}
}

// The picture view's ground and its scrollbar thumbs have their own roles.
func TestPicturePanelUsesContentRoles(t *testing.T) {
	usePalette(t, theme.Classic)
	if theme.StyleContent() == theme.StyleDefault() || theme.StyleScrollThumb().GetBackground() == theme.Classic.BorderActive {
		t.Fatal("fixture: Classic does not set the content and thumb roles apart")
	}
	pp := readyPicturePanel(t, newTestApp(), 40, 20)
	s := tuikittest.NewScreen(40, 20)
	pp.Draw(s)
	r, art := pp.viewRect, pp.render()
	if art.Cols >= r.W && art.Rows >= r.H {
		t.Fatal("fixture: the art leaves no ground")
	}
	x, y := r.X, r.Y
	if got := s.StyleAt(x, y); got != theme.StyleContent() {
		t.Errorf("ground = %v, want %v", got, theme.StyleContent())
	}
	pp.zoomActual()
	pp.Draw(s)
	if !hasStyle(s, core.Rect{X: r.X, Y: r.Bottom() - 1, W: r.W, H: 1}, theme.StyleScrollThumb()) {
		t.Error("no thumb in the scrollbar role on the view's last row")
	}
}

// Topology's graph (pgms only) follows the plan graph: a thumb in the
// scrollbar role, and a selected card's border on the canvas ground.
func TestTopologyGraphUsesThumbAndCanvasRoles(t *testing.T) {
	usePalette(t, theme.Classic)
	d := topologyGraphFixture([]topology.Node{
		{ID: "primary", Label: "Primary", Role: topology.RolePrimary},
		{ID: "standby", Label: "Standby", Role: topology.RoleStandby},
	}, []topology.Relationship{
		{ID: "stream", FromID: "primary", ToID: "standby", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkCurrent},
	})
	d.graphCanvas = core.Rect{W: 40, H: 8}
	s := screenOf(newFrameApp(40, 8))
	d.drawTopologyGraph(s)
	d.graphSelected = d.graphLayout.tiles[0].item.key
	d.graphViewport.X, d.graphViewport.Y = d.graphLayout.tiles[0].rect.X, d.graphLayout.tiles[0].rect.Y
	d.drawTopologyGraph(s)
	if !hasStyle(s, d.graphCanvas, theme.StyleScrollThumb()) {
		t.Error("no thumb in the scrollbar role")
	}
	x, y, ok := s.Find("╔")
	if !ok {
		t.Fatal("the selected card's corner is not on screen")
	}
	want := theme.On(theme.Classic.PanelBg, theme.StyleActiveBorder().GetForeground())
	if got := s.StyleAt(x, y); got != want {
		t.Errorf("selected border = %v, want %v", got, want)
	}
}

func hasStyle(s *tuikittest.Screen, r core.Rect, want tcell.Style) bool {
	for y := r.Y; y < r.Bottom(); y++ {
		for x := r.X; x < r.Right(); x++ {
			if s.StyleAt(x, y) == want {
				return true
			}
		}
	}
	return false
}

// Connect's history caption is a heading: bold unless the palette's are plain.
func TestConnectHistoryCaptionWeight(t *testing.T) {
	usePalette(t, theme.Default)
	a, d := newConnectApp(t, config.Connection{Name: "one", Host: "h", Port: 5432})
	d.Show()
	for name, p := range allPalettes {
		theme.SetPalette(p)
		d.Draw(screenOf(a))
		x, y, ok := screenOf(a).Find("Recent Connections")
		if !ok {
			t.Fatalf("%s: no caption", name)
		}
		if bold := screenOf(a).StyleAt(x, y).HasBold(); bold == p.TitlesPlain {
			t.Errorf("%s: bold = %v, TitlesPlain = %v", name, bold, p.TitlesPlain)
		}
	}
}

// Extension and Other take the chart grid's colour, except where that is as
// green as CPU's (Classic), which would stack two like greens.
func TestOtherWaitsStandApartFromCPU(t *testing.T) {
	usePalette(t, theme.Default)
	for name, p := range allPalettes {
		theme.SetPalette(p)
		colors := waitColors()
		if len(colors) != len(activity.WaitCategoryNames) {
			t.Fatalf("%d colours for %d categories", len(colors), len(activity.WaitCategoryNames))
		}
		other := colors[len(colors)-1]
		if colors[len(colors)-2] != other {
			t.Errorf("%s: Extension and Other differ", name)
		}
		if keeps := other == p.ChartGrid; keeps != (name != "Classic") {
			t.Errorf("%s: Other is the grid colour = %v", name, keeps)
		}
		or, og, ob := other.RGB()
		cr, cg, cb := colors[0].RGB()
		if max(abs32(or-cr), abs32(og-cg), abs32(ob-cb)) < 64 {
			t.Errorf("%s: Other %v is too close to CPU %v", name, other, colors[0])
		}
	}
}
