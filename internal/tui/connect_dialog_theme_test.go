package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// The Theme dropdown on Connect switches the app's theme as Options does:
// opening the dialog changes nothing, and each pick sets and saves the theme
// and repaints, Object Explorer's tree style included.
func TestConnectThemePickAppliesAndSavesTheTheme(t *testing.T) {
	scratchConfigHome(t)
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })

	a := newSelectionTree(t).a
	a.cfg.Theme = config.ThemeLight
	applyColorTheme(a.screen, a.cfg.Theme)
	a.explorer.rebuild()
	s := tuikittest.NewScreen(40, 30)
	a.explorer.SetBounds(0, 0, 40, 30)
	tree := func() string { a.explorer.Draw(s); return s.Snapshot() }

	ds := tuikittest.NewScreen(120, 30)
	d := withScreen(NewConnectDialog(a), ds)
	d.Show()
	if d.ddTheme.Value() != config.ColorThemeName(config.ThemeLight) || a.cfg.Theme != config.ThemeLight {
		t.Fatalf("Show: dropdown %q, theme %v", d.ddTheme.Value(), a.cfg.Theme)
	}

	press := func(k tcell.Key) { d.HandleKey(key(k)) }
	d.focusWidget(d.ddTheme)
	press(tcell.KeyEnter)
	press(tcell.KeyUp) // Light -> Dark: palette and tree style
	if a.cfg.Theme != config.ThemeDark || *theme.Active() != theme.Default || !strings.Contains(tree(), "[-]") {
		t.Fatalf("Up: theme %v, Dark palette active %v, tree\n%s", a.cfg.Theme, *theme.Active() == theme.Default, tree())
	}
	for range 3 {
		press(tcell.KeyDown) // Light, Classic, MC
	}
	press(tcell.KeyEnter)
	if a.cfg.Theme != config.ThemeMC || !strings.Contains(tree(), "├") {
		t.Fatalf("MC: theme %v, tree\n%s", a.cfg.Theme, tree())
	}

	// Below Custom Properties the open list spills past the button row: a
	// click on a drawn item picks it rather than pressing what is beneath.
	click := func(x, y int) {
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	}
	b := d.ddTheme.Bounds()
	click(b.Right()-2, b.Y)
	d.Draw(ds)
	x := b.Right() - d.ddTheme.Width() - 1
	row := -1
	for y := range 30 {
		if y != b.Y && strings.TrimSpace(screenRow(ds, y, x, x+d.ddTheme.Width())) == config.ColorThemeName(config.ThemeLight) {
			row = y
		}
	}
	if !d.ddTheme.OverlayActive() || row < 0 {
		t.Fatalf("a click did not open the list (open %v, Light on row %d)", d.ddTheme.OverlayActive(), row)
	}
	click(x+1, row)
	if a.cfg.Theme != config.ThemeLight || d.ddTheme.OverlayActive() || !d.Visible() {
		t.Fatalf("click on Light: theme %v, open %v, visible %v", a.cfg.Theme, d.ddTheme.OverlayActive(), d.Visible())
	}

	// An open list takes right-clicks from the form's clipboard route: on a
	// short terminal it opens upward over the fields.
	press(tcell.KeyEnter)
	if !d.ddTheme.OverlayActive() || d.FocusClipboardTargetAt(d.fHost.InputX()+1, d.fHost.Bounds().Y) {
		t.Fatalf("open list %v: a right-click focused the field beneath it", d.ddTheme.OverlayActive())
	}
	press(tcell.KeyEscape)

	waitForSaves(t, a)
	if got := config.Load().Theme; got != config.ThemeLight {
		t.Fatalf("saved theme %v, want Light", got)
	}
}

// Theme stays in the ring under Microsoft Entra, which has no Custom
// Properties.
func TestConnectThemeReachableUnderEntra(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	d.setAuthentication(config.AuthEntraMFA)
	d.focusWidget(d.fRootCert)
	a.modals.Sync()
	a.modals.HandleKey(key(tcell.KeyTab))
	if d.focusedWidget() != focusable(d.ddTheme) {
		t.Fatalf("Tab from the last Entra field reached %T, want Theme", d.focusedWidget())
	}
}

// A right-click on an item of the open Theme list does not reach the
// Connection String editor it is drawn over.
func TestConnectThemeOverlayBlocksConnStrMenu(t *testing.T) {
	a, d := newConnectApp(t)
	s := screenOf(a)
	s.SetSize(80, 14)
	d.Show()
	a.modals.Sync()
	d.setTab(connectTabString)
	d.focusWidget(d.ddTheme)
	a.modals.HandleKey(key(tcell.KeyF4))
	a.modals.Draw(s)

	under, field := d.fConnStr.Bounds(), d.ddTheme.Bounds()
	x, row := field.Right()-d.ddTheme.Width()-1, -1
	for y := under.Y; y < d.extraPropsLabelY; y++ {
		if strings.Contains(screenRow(s, y, x, x+d.ddTheme.Width()), "Classic") {
			row = y
			break
		}
	}
	if !d.ddTheme.OverlayActive() || row < 0 || !under.Contains(x+1, row) {
		t.Fatalf("fixture: Theme list open %v, item row %d, editor %+v", d.ddTheme.OverlayActive(), row, under)
	}
	rightClick := func() {
		a.handleMouse(tcell.NewEventMouse(x+1, row, tcell.Button2, tcell.ModNone))
		a.handleMouse(tcell.NewEventMouse(x+1, row, tcell.ButtonNone, tcell.ModNone))
	}
	rightClick()
	if a.contextMenu.OverlayActive() || !d.ddTheme.OverlayActive() {
		t.Fatal("a right-click on a Theme item reached the editor underneath")
	}
	a.modals.HandleKey(key(tcell.KeyEscape))
	rightClick()
	if !a.contextMenu.OverlayActive() {
		t.Fatal("a right-click did not open the editor's menu once the list closed")
	}
}
