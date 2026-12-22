package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// ---- MC themes in Details: the /.. row and folder prefixes (gossms
// 8032d32's detail_browser_drill_test.go) ----

// usePalette makes p the active palette for the test.
func usePalette(t *testing.T, p theme.Palette) {
	t.Helper()
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })
	theme.SetPalette(p)
}

// A fixed folder's name takes the palette's prefix and the grid's text
// colour, every other row the item colour; the cells copied, sorted and
// read stay the loader's.
func TestDetailsFixedFolderPrefixFollowsPaletteWithoutChangingData(t *testing.T) {
	usePalette(t, theme.Default)
	pane := NewDetailBrowser()
	pane.SetBounds(0, 0, 100, 20)
	rows := [][]string{
		{"Tables", detailFolderValue},
		{"Views", detailFolderValue},
		{"Login Roles", detailFolderValue},
		{"Settings", detailFolderValue},
		{"Collation", "Folder"},      // a property whose value happens to be "Folder"
		{"Name", "Tables"},           // a property naming a folder
		{"Owner", detailFolderValue}, // "Folder", but no folder kind's name
	}
	pane.showRows(propertyValueColumns, rows, nil)
	s := tuikittest.NewScreen(100, 20)
	custom := theme.Default
	custom.GridFolderPrefix = ">>"
	custom.GridItemText = tcell.NewRGBColor(180, 190, 200)
	retroWithoutPrefix := theme.MCRetro
	retroWithoutPrefix.GridFolderPrefix = ""
	for _, c := range []struct {
		name   string
		p      theme.Palette
		prefix string
	}{
		{"MC Retro", theme.MCRetro, "/"},
		{"custom", custom, ">>"},
		{"MC Retro without prefix", retroWithoutPrefix, ""},
		{"Default", theme.Default, ""},
		{"MC", theme.MC, ""},
		{"MC Retro again", theme.MCRetro, "/"},
	} {
		theme.SetPalette(c.p)
		pane.Draw(s)
		b := pane.grid.Bounds()
		// The first data row: under the header and the separator or /..
		// row (none here: no OnParentClick on a bare browser).
		top := b.Y + 2
		for i, row := range rows {
			prefix := ""
			if i < 4 {
				prefix = c.prefix
			}
			if got, want := strings.TrimLeft(s.Row(top + i)[b.X:], " "), prefix+row[0]; !strings.HasPrefix(got, want) {
				t.Errorf("%s: row %d = %q, want it to start %q", c.name, i, got, want)
			}
			if got := pane.grid.Row(i)[0]; got != row[0] {
				t.Errorf("%s: raw row %d = %q, want %q", c.name, i, got, row[0])
			}
			want := theme.StyleGridRow().GetForeground()
			if i >= 4 {
				want = theme.StyleGridItem().GetForeground()
			}
			x := b.X + pane.grid.ColumnWidth(0) + 2 // the Value cell
			if _, style, _ := s.Get(x, top+i); style.GetForeground() != want {
				t.Errorf("%s: row %d foreground = %v, want %v", c.name, i, style.GetForeground(), want)
			}
		}
		pane.grid.SetSelectedCell(0, 0)
		if got := pane.grid.SelectedCellsText(); got != "Tables" {
			t.Errorf("%s: copy = %q, want the raw Tables", c.name, got)
		}
	}
}

// A list's rows are folders by their objects: a fixed folder is prefixed,
// an object (a role) is not.
func TestDetailsFolderPrefixByRowObject(t *testing.T) {
	usePalette(t, theme.MCRetro)
	st := newSelectionTree(t)
	pane := NewDetailBrowser()
	pane.SetBounds(0, 0, 80, 10)
	pane.showRows([]string{"Name"}, [][]string{{"Login Roles"}, {"alice"}}, []nodeData{st.login.data, st.alice.data})
	s := tuikittest.NewScreen(80, 10)
	pane.Draw(s)
	top := pane.grid.Bounds().Y + 2
	if got := s.Row(top); !strings.Contains(got, "/Login Roles") {
		t.Errorf("folder row %q, want /Login Roles", got)
	}
	if got := s.Row(top + 1); strings.Contains(got, "/alice") || !strings.Contains(got, "alice") {
		t.Errorf("object row %q, want alice unprefixed", got)
	}
}

// parentRouterTree is a frame app over newSelectionTree whose Details
// pane answers from its cache, Login Roles selected: its /.. is Roles.
func parentRouterTree(t *testing.T) *selectionTree {
	t.Helper()
	st := newSelectionTree(t)
	a := st.a
	a.setScreen(frameScreen{tuikittest.NewScreen(100, 30)})
	a.menuBar, a.toolbar = controls.NewMenuBar(), controls.NewToolbar()
	a.explorerSplit = newVerticalSplitter()
	a.explorerSplit.SetBounds(0, 1, 100, 28)
	a.detailBrowser = a.newDetailBrowser()
	pane := a.detailBrowser
	for _, n := range []*explorerNode{st.root, st.roles, st.login} {
		pane.cache[n] = &detailResult{cols: []string{"Name"}, rows: [][]string{{"x"}, {"y"}}}
	}
	a.panels.AddPanel(pane)
	r := a.explorerSplit.SecondRect()
	a.panels.SetBounds(r.X, r.Y, r.W, r.H)
	st.selectNode(t, st.login)
	return st
}

// Under MC Retro the grid's second line is /..; two clicks on it open the
// parent, the same as the footer's Up. A click elsewhere between them
// makes them no double-click.
func TestDetailsParentRowOpensTheParent(t *testing.T) {
	usePalette(t, theme.MCRetro)
	st := parentRouterTree(t)
	a := st.a
	a.focusPanels()
	pane := a.detailBrowser
	b := pane.grid.Bounds()
	if !pane.grid.ParentRowAt(b.X+1, b.Y+1) {
		t.Fatal("no /.. row under MC Retro")
	}
	at := time.Unix(1700000000, 0)
	click := func(x, y int) {
		ev := tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone)
		ev.SetEventTime(at)
		a.handleMouse(ev)
		a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
		at = at.Add(time.Millisecond)
	}
	click(b.X+1, b.Y+1)
	// A key between the clicks, taken by the tree, not the grid (which
	// would reset the pair itself).
	a.focusExplorer()
	a.handleKey(key(tcell.KeyRight))
	click(b.X+1, b.Y+1)
	if a.explorer.Selected() != st.login {
		t.Fatal("a key between two clicks still completed the pair")
	}
	click(b.X+1, b.Y+1)
	if a.explorer.Selected() != st.roles {
		t.Fatalf("two clicks on /.. selected %v, want Roles", a.explorer.Selected().label)
	}
}

// Without a palette that asks for it there is no /.. row: the separator
// stays, and the first data row is where it was.
func TestDetailsNoParentRowWithoutThePalette(t *testing.T) {
	usePalette(t, theme.Default)
	st := parentRouterTree(t)
	b := st.a.detailBrowser.grid.Bounds()
	if st.a.detailBrowser.grid.ParentRowAt(b.X+1, b.Y+1) {
		t.Error("a /.. row under the Default palette")
	}
}

// Focus on /.. withholds the remembered row from the object and clipboard
// actions; Down gives it back.
func TestDetailsParentFocusWithholdsObjectTargets(t *testing.T) {
	usePalette(t, theme.MCRetro)
	st := parentRouterTree(t)
	a, pane := st.a, st.a.detailBrowser
	pane.showRows([]string{"Name"}, [][]string{{"alice"}}, []nodeData{st.alice.data})
	pane.grid.SetSelectedCell(0, 0)
	if len(pane.selectedRowObjects()) != 1 {
		t.Fatal("the data row has no object")
	}
	pane.HandleKey(key(tcell.KeyUp))
	if len(pane.selectedRowObjects()) != 0 || len(a.detailMenuItems(pane)) != 0 || pane.grid.SelectedCellsText() != "" {
		t.Fatal("/.. focused still exposes the remembered row")
	}
	pane.HandleKey(key(tcell.KeyDown))
	if got := pane.selectedRowObjects(); len(got) != 1 || got[0].key() != st.alice.data.key() {
		t.Fatal("Down did not give the data row back")
	}
}

// At a server root /.. leads nowhere: a click on it changes nothing, the
// focus staying on the tree.
func TestDetailsInertParentClickKeepsTheExplorerFocus(t *testing.T) {
	usePalette(t, theme.MCRetro)
	st := parentRouterTree(t)
	a, pane := st.a, st.a.detailBrowser
	st.selectNode(t, st.root)
	a.focusExplorer()
	b := pane.grid.Bounds()
	a.testClickAt(b.X+1, b.Y+1)
	if a.panels.Focused() || a.explorer.Selected() != st.root || pane.currentNode != st.root {
		t.Fatalf("an inert /.. click moved the focus (panels %v) or the selection (%v)", a.panels.Focused(), a.explorer.Selected().label)
	}
}

// A grid too short for a data row but showing /.. focuses it, keeping the
// data cursor; Enter there opens the parent, every other key changes nothing
// (gossms f47631a with its parent branch; the grid owns these keys since
// 845b3c9).
func TestDetailsParentOnlyGridTakesEnterToTheParent(t *testing.T) {
	usePalette(t, theme.MCRetro)
	st := parentRouterTree(t)
	a, pane := st.a, st.a.detailBrowser
	a.focusPanels()
	pane.grid.SetSelectedCell(1, 0)
	r := pane.frame.Bounds()
	pane.SetBounds(r.X, r.Y, r.W, 4) // the title row, then header, /.., status
	if b := pane.grid.Bounds(); b.H != 3 || !pane.grid.ParentRowAt(b.X+1, b.Y+1) {
		t.Fatalf("grid %v: want three rows with /.. showing", b)
	}
	// An open viewer keeps its keys; closing it does not move the focus to /..
	// (gossms 845b3c9).
	pane.grid.ShowValue()
	if !pane.grid.OverlayActive() {
		t.Fatal("fixture did not open the value viewer")
	}
	pane.HandleKey(key(tcell.KeyEscape))
	if pane.grid.OverlayActive() || pane.grid.SelectedRow() != 1 {
		t.Fatal("Escape left the viewer open or moved the focus to /..")
	}
	for _, k := range []tcell.Key{
		tcell.KeyDown, tcell.KeyHome, tcell.KeyEnd, tcell.KeyPgUp,
		tcell.KeyPgDn, tcell.KeyUp, tcell.KeyLeft, tcell.KeyRight,
	} {
		pane.HandleKey(key(k))
		if a.explorer.Selected() != st.login {
			t.Fatalf("key %v on a parent-only grid moved the Explorer", k)
		}
		if row, col := pane.grid.CursorCell(); row != 1 || col != 0 {
			t.Errorf("key %v moved the remembered data cursor to (%d,%d), want (1,0)", k, row, col)
		}
		if pane.grid.SelectedRow() != -1 {
			t.Errorf("key %v exposed the hidden data selection", k)
		}
	}
	if !pane.HandleKey(key(tcell.KeyEnter)) || a.explorer.Selected() != st.roles {
		t.Fatalf("Enter on a parent-only grid selected %v, want Roles", a.explorer.Selected().label)
	}
}

// A composite's summary is a panel property sheet (gossms 8953d7ef): its
// labels draw in the PropertyPaneLabel role, not a dialog's colours.
func TestCompositeSummaryUsesThePropertyPaneColours(t *testing.T) {
	usePalette(t, theme.MCRetro)
	f := compositeFake(t)
	a, db, _ := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	p := db.objectPane
	drainUntil(t, a, func() bool { return propertyValue(p, "Name") != "" }, "the summary")
	s := tuikittest.NewScreen(100, 30)
	db.Draw(s)
	r := p.propsRect
	want := theme.StylePropertyPaneLabel()
	if _, style, _ := s.Get(r.X+1, r.Y); style.GetForeground() != want.GetForeground() || style.GetBackground() != want.GetBackground() {
		t.Errorf("summary label style %v/%v, want the property pane label %v/%v",
			style.GetForeground(), style.GetBackground(), want.GetForeground(), want.GetBackground())
	}
}

// SSMS 2012's Details list draws each object's Object Explorer icon before
// its name: wherever the palette sets ShowGridItemIcons (Classic), in the
// Object Explorer icon style, and never in the cell data (gossms's
// TestDetailsItemIconsFollowShowGridItemIcons). A palette switch reaches rows
// on screen.
func TestDetailsItemIconsFollowShowGridItemIcons(t *testing.T) {
	usePalette(t, theme.MCRetro) // its "/" folder prefix gives way to the folder icon
	a := newTestApp()
	pane := a.newDetailBrowser()
	pane.SetBounds(0, 0, 100, 20)
	pane.currentNode = &explorerNode{data: nodeData{Type: NodeDatabase}}
	rows := [][]string{{"Views"}, {"v1"}, {"t1"}}
	objs := []nodeData{{Type: NodeViews}, {Type: NodeView, Name: "v1"}, {Type: NodeTable, Name: "t1"}}
	pane.showRows([]string{"Name"}, rows, objs)
	s := tuikittest.NewScreen(100, 20)
	// drawn reports whether some grid line starts with want: MC Retro's /..
	// row may sit above the data.
	drawn := func(want string) bool {
		b := pane.grid.Bounds()
		for y := b.Y; y < b.Y+b.H; y++ {
			if strings.HasPrefix(strings.TrimLeft(s.Row(y)[b.X:], " │"), want) {
				return true
			}
		}
		return false
	}
	sym := func(d nodeData) string { return string(nodeIcon(d, config.IconStyleSymbols, false)) + " " }
	retroIcons := theme.MCRetro
	retroIcons.ShowGridItemIcons = true
	for _, c := range []struct {
		name  string
		setup func()
		want  []string
	}{
		{"Classic", func() { theme.SetPalette(theme.Classic); a.cfg.IconStyle = config.IconStyleSymbols },
			[]string{sym(objs[0]) + "Views", sym(objs[1]) + "v1", sym(objs[2]) + "t1"}},
		{"MCRetro", func() { theme.SetPalette(theme.MCRetro) }, []string{"/Views", "v1", "t1"}},
		{"palette with item icons", func() { theme.SetPalette(retroIcons) },
			[]string{sym(objs[0]) + "Views", sym(objs[1]) + "v1", sym(objs[2]) + "t1"}},
		{"icon style None", func() { a.cfg.IconStyle = config.IconStyleNone }, []string{"/Views", "v1", "t1"}},
	} {
		c.setup()
		pane.Draw(s)
		for _, want := range c.want {
			if !drawn(want) {
				t.Errorf("%s: no row starts %q\n%s", c.name, want, s.Snapshot())
			}
		}
		if pane.grid.Row(1)[0] != "v1" {
			t.Errorf("%s: the icon leaked into the raw row", c.name)
		}
	}

	// Emoji icons are two cells wide: the Name column grows to fit them.
	theme.SetPalette(theme.Classic)
	a.cfg.IconStyle = config.IconStyleEmoji
	pane.Draw(s)
	prefix := string(nodeIcon(objs[1], config.IconStyleEmoji, false)) + " "
	if w := pane.grid.ColumnWidth(0); w < core.DisplayWidth(prefix+"Views") {
		t.Errorf("Name column %d wide, narrower than an emoji-prefixed name", w)
	}

	// Rows standing for no object (a Property/Value record) get no icon.
	a.cfg.IconStyle = config.IconStyleSymbols
	pane.showRows(propertyValueColumns, [][]string{{"Name", "demo"}, {"Owner", "alice"}}, nil)
	pane.Draw(s)
	if !drawn("Name") {
		t.Errorf("property row drawn with an icon\n%s", s.Snapshot())
	}
}
