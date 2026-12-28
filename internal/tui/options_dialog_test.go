package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	d.cbUnknown.SetChecked(true)
	d.cbNeutralize.SetChecked(false)
	d.fToolsDir.SetValue("  /usr/lib/postgresql/18/bin ")
	d.apply()

	c := a.cfg
	if c.IconStyle != config.IconStylePortable || c.MaxCellLength != 40 ||
		c.MaxTextColumnLength != config.DefaultMaxTextColumnLength || c.IndentWidth != 7 ||
		c.MaxFetchRows != 500 || !c.IntelliSenseDisabled || !c.MarkUnknownTables || !c.ExportKeepFormulas ||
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

// The SQL script folder: Cancel keeps the setting, a folder that does not exist
// is refused with the dialog left open, and Browse fills the field in.
func TestOptionsSQLScriptFolder(t *testing.T) {
	scratchConfigHome(t)
	a, s := newStatusTestApp(t, 80, 24)
	d := withScreen(NewOptionsDialog(a), s)
	root := t.TempDir()
	for _, tc := range []struct {
		value, want string
		button      int
		refused     bool
	}{
		{root, "", 1, false},
		{filepath.Join(root, "missing"), "", 0, true},
		{root, root, 0, false},
		{"", "", 0, false},
	} {
		d.Show()
		if got := d.fScriptFolder.Value(); got != a.cfg.SQLScriptFolder {
			t.Fatalf("Options opened with %q, want %q", got, a.cfg.SQLScriptFolder)
		}
		d.fScriptFolder.SetValue(tc.value)
		d.doButton(tc.button)
		waitForSaves(t, a)
		if d.Visible() != tc.refused || a.alertDialog().Visible() != tc.refused || a.cfg.SQLScriptFolder != tc.want {
			t.Fatalf("input %q: visible=%v, configured=%q", tc.value, d.Visible(), a.cfg.SQLScriptFolder)
		}
		a.alertDialog().Hide()
		if saved := config.Load().SQLScriptFolder; saved != tc.want {
			t.Fatalf("saved folder = %q, want %q", saved, tc.want)
		}
	}
	// A saved folder deleted since is kept, not a reason to refuse OK.
	gone := filepath.Join(root, "gone")
	a.cfg.SQLScriptFolder = gone
	d.Show()
	d.doButton(0)
	waitForSaves(t, a)
	if d.Visible() || a.cfg.SQLScriptFolder != gone {
		t.Fatalf("unchanged missing folder: visible=%v, configured=%q", d.Visible(), a.cfg.SQLScriptFolder)
	}

	d.Show()
	d.fScriptFolder.SetValue(root)
	d.browseScriptFolder()
	if !a.fileDialog().Visible() {
		t.Fatal("Browse did not open the folder chooser")
	}
	d.fScriptFolder.SetValue("")
	a.handleEvent(tuikittest.Key(tcell.KeyTab))
	for range 10 {
		if !a.fileDialog().Visible() {
			break
		}
		a.handleEvent(tuikittest.Key(tcell.KeyTab))
		a.handleEvent(tuikittest.Key(tcell.KeyEnter))
	}
	if got := d.fScriptFolder.Value(); got != root {
		t.Errorf("Browse put %q in the field, want %q", got, root)
	}
}

// optionsFocusName names what has keyboard focus on the Options dialog.
func optionsFocusName(d *OptionsDialog) string {
	if i := d.FocusedButton(); i >= 0 {
		return fmt.Sprintf("button%d", i)
	}
	switch d.Form.FocusedField() {
	case d.ddTheme:
		return "theme"
	case d.ddTreeStyle:
		return "tree"
	case d.ddIconStyle:
		return "icons"
	case d.fMaxCellLen:
		return "cell"
	case d.fMaxTextLen:
		return "text"
	case d.fIndentWidth:
		return "indent"
	case d.fMaxFetchRows:
		return "fetchrows"
	case d.cbIntelliSense:
		return "intellisense"
	case d.cbUnknown:
		return "unknown"
	case d.fScriptFolder:
		return "folder"
	case d.btnFolder:
		return "browse"
	case d.cbNeutralize:
		return "neutralize"
	case d.fToolsDir:
		return "tools"
	}
	return "?"
}

// The keyboard walk through the Options dialog: after each key, what has
// focus, whether the dialog consumed the key, and whether Copy/Paste has a
// target. Tab and Backtab wrap through the button row as one stop,
// Right/Left walk the row, Up/Down leave it as Backtab/Tab do, and leaving it
// resets OK; the focused control gets Up/Down first (an open dropdown moves
// in its list) and Up/Down move focus when it declines, Escape on an open
// list closes the list only, and every key is consumed.
func TestOptionsDialogKeyboardWalk(t *testing.T) {
	a := newTestApp()
	a.setScreen(tuikittest.NewScreen(100, 40))
	d := withScreen(NewOptionsDialog(a), a.screen)
	d.Show()
	d.Draw(a.screen)
	type key struct {
		n string
		k tcell.Key
	}
	tab, backtab := key{"Tab", tcell.KeyTab}, key{"Backtab", tcell.KeyBacktab}
	up, down := key{"Up", tcell.KeyUp}, key{"Down", tcell.KeyDown}
	left, right := key{"Left", tcell.KeyLeft}, key{"Right", tcell.KeyRight}
	enter, esc, f5 := key{"Enter", tcell.KeyEnter}, key{"Esc", tcell.KeyEscape}, key{"F5", tcell.KeyF5}
	keys := []key{
		tab,                                                                  // from the default OK button to the first field
		tab, tab, tab, tab, tab, tab, tab, tab, tab, tab, tab, tab, tab, tab, // every stop, round to theme
		backtab, right, left, left, tab, backtab, // the row: Tab off resets OK
		up, up, down, down, f5, // Up/Down leave the row as Backtab/Tab; it swallows the rest
		backtab, up, up, down, // fields: Up/Down move focus
		tab, tab, tab, // round to the first dropdown
		enter, down, esc, // an open list takes Down; Escape closes it only
		down, up, // a closed dropdown declines Up/Down
	}
	var b strings.Builder
	b.WriteString(optionsFocusName(d))
	for _, k := range keys {
		ok := d.HandleKey(tcell.NewEventKey(k.k, "", tcell.ModNone))
		fmt.Fprintf(&b, " %s>%s(%v,%v)", k.n, optionsFocusName(d), ok, d.FocusedClipboardTarget() != nil)
		if k == enter && !d.Form.OverlayActive() {
			t.Fatalf("Enter on a dropdown left its list closed")
		}
	}
	if !d.Visible() {
		t.Fatalf("Escape on an open list closed the dialog")
	}
	const want = "button0 Tab>theme(true,false) Tab>tree(true,false) Tab>icons(true,false) Tab>indent(true,true) " +
		"Tab>intellisense(true,false) Tab>unknown(true,false) Tab>folder(true,true) Tab>browse(true,false) Tab>cell(true,true) Tab>text(true,true) Tab>fetchrows(true,true) " +
		"Tab>neutralize(true,false) Tab>tools(true,true) " +
		"Tab>button0(true,false) Tab>theme(true,false) Backtab>button0(true,false) Right>button1(true,false) " +
		"Left>button0(true,false) Left>button0(true,false) Tab>theme(true,false) Backtab>button0(true,false) " +
		"Up>tools(true,true) Up>neutralize(true,false) Down>tools(true,true) Down>button0(true,false) " +
		"F5>button0(true,false) Backtab>tools(true,true) Up>neutralize(true,false) Up>fetchrows(true,true) " +
		"Down>neutralize(true,false) Tab>tools(true,true) Tab>button0(true,false) Tab>theme(true,false) " +
		"Enter>theme(true,false) Down>theme(true,false) Esc>theme(true,false) Down>tree(true,false) " +
		"Up>theme(true,false)"
	if got := b.String(); got != want {
		t.Errorf("keyboard walk:\n got %s\nwant %s", got, want)
	}
}

// Show focuses OK, however the last showing left the focus, so Enter accepts
// the dialog as it stands.
func TestOptionsDialogShowFocusesOK(t *testing.T) {
	scratchConfigHome(t)
	saved := *theme.Active()
	t.Cleanup(func() {
		theme.SetPalette(saved)
		editor.SetDefaultIndentWidth(editor.DefaultIndentWidth)
	})
	for _, tc := range []struct {
		name     string
		keys     []tcell.Key
		disabled bool
	}{
		{"initial", nil, false},
		{"initial-disabled", nil, true},
		{"after-field", []tcell.Key{tcell.KeyTab}, false},
		{"after-cancel", []tcell.Key{tcell.KeyRight}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp()
			a.cfg.MaxCellLength = 128
			a.cfg.IntelliSenseDisabled = tc.disabled
			a.cfg.MarkUnknownTables = tc.disabled
			d := withScreen(NewOptionsDialog(a), a.screen)
			d.Show()
			if len(tc.keys) > 0 {
				for _, key := range tc.keys {
					d.HandleKey(tcell.NewEventKey(key, "", tcell.ModNone))
				}
				d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
				d.Show()
			}
			if got := optionsFocusName(d); got != "button0" {
				t.Fatalf("Show() focused %s, want OK", got)
			}
			d.fMaxCellLen.SetValue("512")
			d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
			if d.Visible() {
				t.Error("Enter on the default OK button did not close the dialog")
			}
			if got := a.cfg.MaxCellLength; got != 512 {
				t.Errorf("Enter did not apply MaxCellLength: got %d, want 512", got)
			}
			if a.cfg.IntelliSenseDisabled != tc.disabled {
				t.Error("accepting the dialog changed the IntelliSense setting")
			}
			if a.cfg.MarkUnknownTables != tc.disabled {
				t.Error("accepting the dialog changed the unknown-tables setting")
			}
		})
	}
}

// A press focuses the control under it: each input field, the checkbox, and
// a dropdown by its value box, not its padded label.
func TestOptionsDialogPressFocusesTheControlUnderIt(t *testing.T) {
	a := newTestApp()
	a.setScreen(tuikittest.NewScreen(100, 40))
	d := withScreen(NewOptionsDialog(a), a.screen)
	d.Show()
	d.Draw(a.screen)
	for _, tc := range []struct {
		name string
		x, y int
	}{
		{"indent", d.fIndentWidth.InputX() + 1, d.fIndentWidth.Bounds().Y},
		{"text", d.fMaxTextLen.InputX() + 1, d.fMaxTextLen.Bounds().Y},
		{"intellisense", d.cbIntelliSense.Bounds().X + 1, d.cbIntelliSense.Bounds().Y},
		{"icons", d.ddIconStyle.Bounds().Right() - 3, d.ddIconStyle.Bounds().Y},
		{"cell", d.fMaxCellLen.InputX() + 1, d.fMaxCellLen.Bounds().Y},
		{"tools", d.fToolsDir.InputX() + 1, d.fToolsDir.Bounds().Y},
	} {
		d.HandleMouse(tcell.NewEventMouse(tc.x, tc.y, tcell.Button1, tcell.ModNone))
		d.HandleMouse(tcell.NewEventMouse(tc.x, tc.y, tcell.ButtonNone, tcell.ModNone))
		if d.ddIconStyle.OverlayActive() {
			d.ddIconStyle.Focus(false) // the press opened its list; close it for the next
		}
		if got := optionsFocusName(d); got != tc.name {
			t.Errorf("a press on %s focused %s", tc.name, got)
		}
	}
}

// A screen too short for the form scrolls it: the last field comes into view
// above the buttons when focused, Tab round from the buttons reveals the
// first, and reopening resets the scroll and focuses OK.
func TestOptionsDialogShortViewportKeepsFieldsReachable(t *testing.T) {
	a := newTestApp()
	s := tuikittest.NewScreen(100, 16)
	a.setScreen(s)
	d := withScreen(NewOptionsDialog(a), s)
	d.Show()
	d.Draw(s)
	const last = "Directory (empty = PATH):"
	if s.RowOf(last) >= 0 {
		t.Fatal("the last field is already visible; the fixture does not need scrolling")
	}

	key := func(k tcell.Key) {
		t.Helper()
		if !d.HandleKey(tcell.NewEventKey(k, "", tcell.ModNone)) {
			t.Fatalf("key %v was not consumed", k)
		}
		d.Draw(s)
	}
	key(tcell.KeyUp)
	y := s.RowOf(last)
	if y < d.InnerRect().Y || y >= d.ButtonRowY()-1 {
		t.Fatalf("last field at row %d is not visible above the buttons:\n%s", y, s.Snapshot())
	}
	if d.FocusedClipboardTarget() != d.fToolsDir {
		t.Fatal("the visible last field is not the clipboard target")
	}
	if !d.FocusClipboardTargetAt(d.fToolsDir.InputX()+1, y) {
		t.Fatal("the scrolled last field cannot be focused for the clipboard")
	}

	key(tcell.KeyTab)
	if d.FocusedClipboardTarget() != nil {
		t.Fatal("the button row exposes the previous field as its clipboard target")
	}
	key(tcell.KeyTab)
	if s.RowOf("Color theme:") < d.InnerRect().Y || optionsFocusName(d) != "theme" {
		t.Fatalf("wrapping from the buttons did not reveal the first field:\n%s", s.Snapshot())
	}

	key(tcell.KeyBacktab)
	key(tcell.KeyBacktab)
	d.Hide()
	d.Show()
	d.Draw(s)
	if optionsFocusName(d) != "button0" || s.RowOf("Appearance") < d.InnerRect().Y {
		t.Fatalf("reopening did not reset the form and focus OK:\n%s", s.Snapshot())
	}
}

// The icon style list drops over the Query Editor rows below it; a click on
// one of its items picks the item rather than focusing the row underneath.
func TestOptionsDialogOpenIconListTakesTheClick(t *testing.T) {
	a := newTestApp()
	s := tuikittest.NewScreen(100, 40)
	a.setScreen(s)
	d := withScreen(NewOptionsDialog(a), a.screen)
	d.Show()
	d.ddIconStyle.SetSelected(0)
	d.Draw(s)                                                          // positions the controls
	x, y := d.ddIconStyle.Bounds().Right()-6, d.ddIconStyle.Bounds().Y // the value box, not the label
	click := func(x, y int) {
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	}
	click(x, y)
	if !d.ddIconStyle.OverlayActive() {
		t.Fatal("a click on the icon style dropdown did not open it")
	}
	d.Draw(s)
	click(x+1, y+2) // the second item, over the Query Editor heading
	if d.ddIconStyle.OverlayActive() || d.ddIconStyle.Selected() != 1 || optionsFocusName(d) != "icons" {
		t.Errorf("after clicking item 2: open %v, selected %d, focus %s; want closed, 1, icons",
			d.ddIconStyle.OverlayActive(), d.ddIconStyle.Selected(), optionsFocusName(d))
	}
}

// A right-click on an open list's item focuses nothing under it.
func TestOptionsDialogRightClickDoesNotFocusThroughOpenList(t *testing.T) {
	a := newTestApp()
	s := tuikittest.NewScreen(100, 40)
	a.setScreen(s)
	d := withScreen(NewOptionsDialog(a), s)
	d.Show()
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	d.Draw(s)
	if !d.ddTheme.OverlayActive() {
		t.Fatal("the theme list did not open")
	}
	x, y := d.ddTheme.Bounds().Right()-3, d.ddTheme.Bounds().Y+1
	if d.FocusClipboardTargetAt(x, y) {
		t.Fatal("the open list exposed a covered clipboard target")
	}
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button2, tcell.ModNone))
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	if !d.ddTheme.OverlayActive() || optionsFocusName(d) != "theme" {
		t.Fatalf("right-click through the list: open=%v, focus=%s",
			d.ddTheme.OverlayActive(), optionsFocusName(d))
	}
}

// A dialog dismissed mid-press reopens with the borrowed controls' latches
// cleared: the first fresh click on the checkbox or dropdown takes effect.
func TestOptionsDialogReopenClearsBorrowedPressLatches(t *testing.T) {
	for _, control := range []string{"checkbox", "dropdown"} {
		t.Run(control, func(t *testing.T) {
			d := newOptionsForDrag(t)
			var x, y int
			if control == "checkbox" {
				x, y = d.cbIntelliSense.Bounds().X+1, d.cbIntelliSense.Bounds().Y
				d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
			} else {
				x, y = d.ddTheme.Bounds().Right()-3, d.ddTheme.Bounds().Y
				d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
				d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
				d.Draw(d.app.screen)
				if !d.ddTheme.OverlayActive() {
					t.Fatal("the theme list did not open")
				}
				d.HandleMouse(tcell.NewEventMouse(x, y+1, tcell.Button1, tcell.ModNone))
				if d.ddTheme.OverlayActive() {
					t.Fatal("the theme list did not close after picking an item")
				}
			}
			d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
			if d.Visible() {
				t.Fatal("Escape did not dismiss Options mid-press")
			}
			d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
			d.Show()
			d.Draw(d.app.screen)
			d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
			before := d.cbIntelliSense.Checked()
			d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
			d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
			if control == "checkbox" && d.cbIntelliSense.Checked() == before {
				t.Fatal("the first fresh checkbox click after reopening was ignored")
			}
			if control == "dropdown" && !d.ddTheme.OverlayActive() {
				t.Fatal("the first fresh dropdown click after reopening was ignored")
			}
		})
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
