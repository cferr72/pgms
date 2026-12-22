package tui

import (
	"slices"
	"strconv"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
	"github.com/radix29/tuikit/widgets"
)

// internal/config can't import tuikit, so it carries its own copy of the
// indent-width default and ceiling. This package imports both and is where
// they are held together.
func TestIndentWidthConstantsAgree(t *testing.T) {
	if config.DefaultIndentWidth != editor.DefaultIndentWidth {
		t.Errorf("config.DefaultIndentWidth = %d, editor.DefaultIndentWidth = %d — they must agree",
			config.DefaultIndentWidth, editor.DefaultIndentWidth)
	}
	if config.MaxIndentWidth != editor.MaxIndentWidth {
		t.Errorf("config.MaxIndentWidth = %d, editor.MaxIndentWidth = %d — they must agree",
			config.MaxIndentWidth, editor.MaxIndentWidth)
	}
}

// OK switches the palette at once, for each theme in the list's order.
func TestOptionsApplySwitchesColorTheme(t *testing.T) {
	saved := *theme.Active()
	defer theme.SetPalette(saved)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.Theme = config.ThemeLight
	d := NewOptionsDialog(a)
	d.Show()
	if got := d.ddTheme.Selected(); got != 1 {
		t.Fatalf("Show() selected theme %d, want 1 (Light)", got)
	}
	for i, tc := range []struct {
		theme   config.ColorTheme
		palette theme.Palette
	}{{config.ThemeDark, theme.Default}, {config.ThemeLight, theme.Light}, {config.ThemeClassic, theme.Classic},
		{config.ThemeMC, theme.MC}, {config.ThemeMCRetro, theme.MCRetro}, {config.ThemeNorton, theme.Norton}} {
		d.ddTheme.SetSelected(i)
		d.apply()
		if a.cfg.Theme != tc.theme || *theme.Active() != tc.palette {
			t.Errorf("apply(%d): Theme = %v, Background = %v", i, a.cfg.Theme, theme.Active().Background)
		}
	}
}

// The Tree style dropdown follows the selected theme: each theme shows its own
// style (lines for the mc themes, [+] otherwise, until changed), an edit sticks
// to the theme it was made on, and OK saves every theme's and redraws the tree.
func TestOptionsTreeStylePerTheme(t *testing.T) {
	saved := *theme.Active()
	defer theme.SetPalette(saved)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.Theme = config.ThemeDark
	d := NewOptionsDialog(a)
	d.Show()
	lines := slices.Index(config.AllTreeStyles(), config.TreeStyleLines)
	plus := slices.Index(config.AllTreeStyles(), config.TreeStylePlus)
	if got := d.ddTreeStyle.Selected(); got != plus {
		t.Fatalf("Dark shows tree style %d, want [+]", got)
	}
	// A pick as a key or a click makes it: the selection, then OnChange.
	pick := func(dd *widgets.DropDown, i int) {
		dd.SetSelected(i)
		dd.OnChange(i)
	}
	// Pick lines for Dark, then visit mc (its default, lines) and set it to [+].
	pick(d.ddTreeStyle, lines)
	pick(d.ddTheme, slices.Index(config.AllColorThemes(), config.ThemeLight))
	if got := d.ddTreeStyle.Selected(); got != plus {
		t.Fatalf("Light shows %d, want [+]", got)
	}
	pick(d.ddTheme, slices.Index(config.AllColorThemes(), config.ThemeMC))
	if got := d.ddTreeStyle.Selected(); got != lines {
		t.Fatalf("mc shows %d, want lines", got)
	}
	pick(d.ddTreeStyle, plus)
	pick(d.ddTheme, slices.Index(config.AllColorThemes(), config.ThemeDark))
	if got := d.ddTreeStyle.Selected(); got != lines {
		t.Fatalf("back on Dark shows %d, want the lines picked for it", got)
	}
	d.apply()
	savesInFlight.Wait()
	if a.cfg.TreeStyleFor(config.ThemeDark) != config.TreeStyleLines ||
		a.cfg.TreeStyleFor(config.ThemeMC) != config.TreeStylePlus ||
		a.cfg.TreeStyleFor(config.ThemeLight) != config.TreeStylePlus ||
		a.cfg.TreeStyleFor(config.ThemeMCRetro) != config.TreeStyleLines {
		t.Fatalf("saved tree styles = %v", a.cfg.TreeStyles)
	}
	if !a.explorer.connectedBranches() {
		t.Fatalf("Dark with lines: explorer not drawing connected branches")
	}
	a.cfg.Theme = config.ThemeMC
	if a.explorer.connectedBranches() {
		t.Fatalf("mc with [+]: explorer still drawing connected branches")
	}
}

// OK reads every field back into the config, a value out of range or not a
// number falling back to its default, and the indent reaches new editors.
func TestOptionsApplyReadsEveryField(t *testing.T) {
	defer editor.SetDefaultIndentWidth(config.DefaultIndentWidth)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.MaxCellLength, a.cfg.MaxTextColumnLength, a.cfg.IndentWidth = 10, 100, 2
	d := NewOptionsDialog(a)
	d.Show()
	if got := d.fIndentWidth.Value(); got != "2" {
		t.Fatalf("Show() indent = %q, want the config's 2", got)
	}
	d.ddIconStyle.SetSelected(2)
	d.fMaxCellLen.SetValue("40")
	d.fMaxTextLen.SetValue("x")
	d.fIndentWidth.SetValue("7")
	d.fMaxFetchRows.SetValue("500")
	d.cbIntelliSense.SetChecked(false)
	d.cbNeutralize.SetChecked(false)
	d.fToolsDir.SetValue("  /usr/lib/postgresql/18/bin ")
	d.apply()

	c := a.cfg
	if c.IconStyle != config.IconStylePortable || c.MaxCellLength != 40 ||
		c.MaxTextColumnLength != config.DefaultMaxTextColumnLength || c.IndentWidth != 7 ||
		c.MaxFetchRows != 500 || !c.IntelliSenseDisabled || !c.ExportKeepFormulas ||
		c.ClientToolsDir != "/usr/lib/postgresql/18/bin" {
		t.Errorf("config after OK = %+v", *c)
	}
	if got := editor.NewEditor(nil).IndentWidth(); got != 7 {
		t.Errorf("a new editor's indent = %d, want 7", got)
	}
	d.fIndentWidth.SetValue(strconv.Itoa(config.MaxIndentWidth + 1))
	d.apply()
	if c.IndentWidth != config.DefaultIndentWidth {
		t.Errorf("indent %d out of range gave %d, want the default", config.MaxIndentWidth+1, c.IndentWidth)
	}
	waitForSaves(t, a)
	if disk := config.Load(); disk.MaxFetchRows != 500 || disk.ClientToolsDir != "/usr/lib/postgresql/18/bin" {
		t.Errorf("on disk MaxFetchRows = %d, ClientToolsDir = %q", disk.MaxFetchRows, disk.ClientToolsDir)
	}
}

// Show lays the controls out where Draw puts them, so a press focuses the
// control under it before the first frame: the dropdowns by their value box,
// not their padded label.
func TestOptionsDialogPressFocusesTheControlUnderIt(t *testing.T) {
	a := newTestApp()
	a.setScreen(tuikittest.NewScreen(100, 40))
	d := withScreen(NewOptionsDialog(a), a.screen)
	d.Show()
	for _, tc := range []struct {
		name string
		x, y int
		want focusable
	}{
		{"indent", d.fIndentWidth.InputX() + 1, d.fIndentWidth.Bounds().Y, d.fIndentWidth},
		{"text", d.fMaxTextLen.InputX() + 1, d.fMaxTextLen.Bounds().Y, d.fMaxTextLen},
		{"intellisense", d.cbIntelliSense.Bounds().X + 1, d.cbIntelliSense.Bounds().Y, d.cbIntelliSense},
		{"icons", d.ddIconStyle.Bounds().Right() - 3, d.ddIconStyle.Bounds().Y, d.ddIconStyle},
		{"cell", d.fMaxCellLen.InputX() + 1, d.fMaxCellLen.Bounds().Y, d.fMaxCellLen},
		{"tools", d.fToolsDir.InputX() + 1, d.fToolsDir.Bounds().Y, d.fToolsDir},
	} {
		d.HandleMouse(tcell.NewEventMouse(tc.x, tc.y, tcell.Button1, tcell.ModNone))
		d.HandleMouse(tcell.NewEventMouse(tc.x, tc.y, tcell.ButtonNone, tcell.ModNone))
		if d.ddIconStyle.OverlayActive() {
			d.ddIconStyle.Focus(false) // the press opened its list; close it for the next
		}
		if d.ring.Focused() != tc.want {
			t.Errorf("press on %s focused %T", tc.name, d.ring.Focused())
		}
	}
}

// The number fields take digits only and right-align them; a letter is
// swallowed.
func TestOptionsDialogNumberFieldsTakeDigitsOnly(t *testing.T) {
	a := newTestApp()
	d := NewOptionsDialog(a)
	d.Show()
	for _, f := range []*widgets.InputField{d.fIndentWidth, d.fMaxCellLen, d.fMaxTextLen, d.fMaxFetchRows} {
		if f.InputKind() != widgets.InputDigits || !f.RightAligned() {
			t.Errorf("%q: kind %v, right-aligned %v; want digits, right-aligned", f.Label(), f.InputKind(), f.RightAligned())
		}
		f.SetValue("")
		f.Focus(true)
		for _, r := range "1-a.2" {
			f.HandleKey(tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone))
		}
		if got := f.Value(); got != "12" {
			t.Errorf("%q after typing 1-a.2 = %q, want 12", f.Label(), got)
		}
		f.Focus(false)
	}
}
