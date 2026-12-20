package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/tuikittest"
)

// activePanel is a panel that records what PanelManager tells it.
type activePanel struct {
	fakeQueryPanel
	active bool
}

func (p *activePanel) SetActive(v bool) { p.active = v }

// addActivePanel adds a panel after the ones open (Object Explorer Details
// is always the first) and makes it the active one.
func addActivePanel(a *App, title string) *activePanel {
	p := &activePanel{fakeQueryPanel: fakeQueryPanel{title: title}}
	a.panels.SetActiveIndex(a.panels.AddPanel(p))
	return p
}

// Tab moves focus from Explorer to the panels; from a panel that refuses Tab
// it falls back to Explorer.
func TestTabTogglesExplorerAndPanels(t *testing.T) {
	a := newFrameApp(100, 30)
	p := addActivePanel(a, "Query 1")
	a.focusExplorer()

	a.handleKey(key(tcell.KeyTab))
	if !a.panels.Focused() || !p.active {
		t.Fatalf("Tab from Explorer: panels focused %v, panel active %v", a.panels.Focused(), p.active)
	}
	a.handleKey(key(tcell.KeyTab))
	if a.panels.Focused() || p.active {
		t.Fatalf("Tab from a refusing panel: panels focused %v, panel active %v", a.panels.Focused(), p.active)
	}
}

// Ctrl+Tab and Ctrl+Shift+Tab toggle Explorer and the panels (gossms's cycle
// without a query panel's middle stop).
func TestCycleFocusTwoWay(t *testing.T) {
	a := newFrameApp(100, 30)
	addActivePanel(a, "Query 1")
	for _, mod := range []tcell.ModMask{tcell.ModCtrl, tcell.ModCtrl | tcell.ModShift} {
		a.focusExplorer()
		a.handleKey(key(tcell.KeyTab, mod))
		if !a.panels.Focused() {
			t.Fatalf("mod %v: first step left panels focused %v", mod, a.panels.Focused())
		}
		a.handleKey(key(tcell.KeyTab, mod))
		if a.panels.Focused() {
			t.Fatalf("mod %v: second step left panels focused %v", mod, a.panels.Focused())
		}
	}
}

// The [x] hides the explorer and hands the panels the whole width; neither
// the focus cycle nor the Tab fallback reopens it, and View > Object
// Explorer does.
func TestHiddenExplorerStaysHiddenUntilAskedFor(t *testing.T) {
	a := newFrameApp(100, 30)
	a.hideExplorer()
	if !a.explorerHidden() || !a.panels.Focused() {
		t.Fatal("hideExplorer did not hide it and focus the panels")
	}
	if r := a.panels.Bounds(); r.X != 0 || r.W != 100 {
		t.Errorf("panels at %+v with the explorer hidden, want the full width", r)
	}
	a.handleKey(key(tcell.KeyTab))
	a.cycleFocus(false)
	a.cycleFocus(true)
	if !a.explorerHidden() || !a.panels.Focused() {
		t.Fatal("Tab or the focus cycle reopened the hidden explorer")
	}
	a.focusExplorer()
	if a.explorerHidden() || a.panels.Focused() {
		t.Fatal("View > Object Explorer did not show and focus it")
	}
}

// Next/Prev Panel while Explorer has focus must not show the new panel as
// focused; while a panel has focus, the new one is. Panel 0 is Object
// Explorer Details.
func TestNextPrevPanelSyncActiveFocus(t *testing.T) {
	a := newFrameApp(100, 30)
	p1, p2 := addActivePanel(a, "Query 1"), addActivePanel(a, "Query 2")
	a.jumpToPanel(1)

	a.focusExplorer()
	a.nextPanel()
	if a.panels.ActiveIndex() != 2 || p2.active || a.panels.Focused() {
		t.Fatalf("nextPanel from Explorer: index %d, p2.active %v, panels focused %v",
			a.panels.ActiveIndex(), p2.active, a.panels.Focused())
	}
	a.prevPanel()
	if a.panels.ActiveIndex() != 1 || p1.active {
		t.Fatalf("prevPanel from Explorer: index %d, p1.active %v", a.panels.ActiveIndex(), p1.active)
	}

	a.focusPanels()
	a.handleKey(key(tcell.KeyRight, tcell.ModCtrl|tcell.ModShift))
	if a.panels.ActiveIndex() != 2 || !p2.active {
		t.Fatalf("Ctrl+Shift+Right from the panels: index %d, p2.active %v", a.panels.ActiveIndex(), p2.active)
	}
}

// Ctrl+0..9 jumps to that index from the left, only while a panel has focus;
// out of range is a no-op. Ctrl+0 is Object Explorer Details.
func TestJumpToPanelByDigit(t *testing.T) {
	a := newFrameApp(100, 30)
	addActivePanel(a, "Query 1")
	p2 := addActivePanel(a, "Query 2")
	a.jumpToPanel(0)

	a.focusExplorer()
	a.handleKey(tuikittest.Rune('2', tcell.ModCtrl))
	if a.panels.ActiveIndex() != 0 {
		t.Fatal("Ctrl+2 switched panels while Explorer had focus")
	}
	a.focusPanels()
	a.handleKey(tuikittest.Rune('2', tcell.ModCtrl))
	if a.panels.ActiveIndex() != 2 || !p2.active {
		t.Fatalf("Ctrl+2: index %d, p2.active %v", a.panels.ActiveIndex(), p2.active)
	}
	a.handleKey(tuikittest.Rune('9', tcell.ModCtrl))
	if a.panels.ActiveIndex() != 2 {
		t.Fatalf("Ctrl+9 with three panels moved to %d", a.panels.ActiveIndex())
	}
	a.handleKey(tuikittest.Rune('0', tcell.ModCtrl))
	if a.panels.ActivePanel() != a.detailBrowser || !a.detailBrowser.active {
		t.Fatalf("Ctrl+0: active %v, want Object Explorer Details shown focused", a.panels.ActivePanel())
	}
}

// Ctrl+W closes the active panel; one that reports itself not Closable
// stays, Object Explorer Details among them.
func TestCtrlWClosesTheActivePanel(t *testing.T) {
	a := newFrameApp(100, 30)
	addActivePanel(a, "Query 1")
	a.panels.AddPanel(&pinnedPanel{fakeQueryPanel{title: "Pinned"}})
	a.focusPanels()

	for _, i := range []int{2, 0} {
		a.jumpToPanel(i)
		a.handleKey(key(tcell.KeyCtrlW))
		if a.panels.Count() != 3 {
			t.Fatalf("Ctrl+W closed panel %d, not closable: %d left", i, a.panels.Count())
		}
	}
	a.jumpToPanel(1)
	a.handleKey(key(tcell.KeyCtrlW))
	if a.panels.Count() != 2 || a.panels.PanelAt(1).Title() != "Pinned" {
		t.Fatalf("Ctrl+W on Query 1: %d left", a.panels.Count())
	}
}

type pinnedPanel struct{ fakeQueryPanel }

func (*pinnedPanel) Closable() bool { return false }

// entryPanel is a panel with parts that records where Tab entered it.
type entryPanel struct {
	activePanel
	entries []bool
}

func (p *entryPanel) FocusEntry(reverse bool) { p.entries = append(p.entries, reverse) }

// Tab from Explorer enters a panel with parts at its first, Shift+Tab (as
// KeyTab+ModShift or Backtab) at its last (gossms a048389).
func TestTabFromExplorerEntersAtTheBoundary(t *testing.T) {
	a := newFrameApp(100, 30)
	p := &entryPanel{activePanel: activePanel{fakeQueryPanel: fakeQueryPanel{title: "Details"}}}
	a.panels.SetActiveIndex(a.panels.AddPanel(p))
	for _, ev := range []*tcell.EventKey{key(tcell.KeyTab), key(tcell.KeyTab, tcell.ModShift), key(tcell.KeyBacktab)} {
		a.focusExplorer()
		a.handleKey(ev)
		if !a.panels.Focused() || !p.active {
			t.Fatalf("%v from Explorer: panels focused %v, panel active %v", ev.Name(), a.panels.Focused(), p.active)
		}
	}
	if want := []bool{false, true, true}; !slices.Equal(p.entries, want) {
		t.Errorf("entries %v, want %v", p.entries, want)
	}
	// A panel refusing Shift+Tab hands the focus back to Explorer.
	a.handleKey(key(tcell.KeyBacktab))
	if a.panels.Focused() {
		t.Errorf("Shift+Tab from a refusing panel left panels focused %v", a.panels.Focused())
	}
}

// Below 20x5 the frame is only the resize hint; keys other than Escape and
// Ctrl+Q do nothing, and an open dialog is announced and closed by Escape
// (gossms a048389).
func TestUndersizeShowsTheHintAndBlocksInput(t *testing.T) {
	for _, size := range [][2]int{{10, 4}, {19, 30}, {100, 4}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			a := newFrameApp(100, 30)
			scr := screenOf(a)
			n := a.panels.Count()
			scr.SetSize(size[0], size[1])
			a.handleEvent(tcell.NewEventResize(size[0], size[1]))
			for _, ev := range []*tcell.EventKey{key(tcell.KeyTab), key(tcell.KeyF10), key(tcell.KeyCtrlN), key(tcell.KeyF1)} {
				a.handleKey(ev)
			}
			a.modals.Sync()
			if a.panels.Focused() || a.menuBar.OverlayActive() || a.panels.Count() != n ||
				a.modals.Top() != nil || a.activeClipboardTarget() != nil {
				t.Fatal("an undersize App acted on input it does not show")
			}
			a.draw()
			if !strings.HasPrefix(scr.Row(0), "Resize") || strings.Contains(screenText(scr, size[1]), "Esc") {
				t.Fatalf("undersize frame:\n%s", screenText(scr, size[1]))
			}

			scr.SetSize(100, 30)
			a.handleEvent(tcell.NewEventResize(100, 30))
			a.handleKey(key(tcell.KeyF1))
			a.modals.Sync()
			if a.modals.Top() == nil {
				t.Fatal("F1 did not open Help once the terminal grew")
			}
			scr.SetSize(size[0], size[1])
			a.handleEvent(tcell.NewEventResize(size[0], size[1]))
			a.draw()
			if size[0] >= 19 && !strings.Contains(screenText(scr, size[1]), "Esc") {
				t.Fatalf("the hint does not say a dialog is waiting:\n%s", screenText(scr, size[1]))
			}
			a.handleKey(key(tcell.KeyEscape))
			a.modals.Sync()
			if a.modals.Top() != nil {
				t.Fatal("Escape did not close the dialog nobody can see")
			}
			if !a.handleKey(key(tcell.KeyCtrlQ)) {
				t.Fatal("Ctrl+Q did not quit an undersize App")
			}
		})
	}
}

// A press held while the terminal is too small is swallowed to its release,
// even once the terminal grows under it; the next fresh press works.
func TestUndersizeMouseNeedsAFreshPress(t *testing.T) {
	a := newFrameApp(100, 30)
	scr := screenOf(a)
	scr.SetSize(10, 4)
	a.handleEvent(tcell.NewEventResize(10, 4))
	a.handleEvent(tcell.NewEventMouse(1, 0, tcell.Button1, 0))
	scr.SetSize(100, 30)
	a.handleEvent(tcell.NewEventResize(100, 30))
	a.handleEvent(tcell.NewEventMouse(1, 0, tcell.Button1, 0))
	a.modals.Sync()
	if a.menuBar.OverlayActive() {
		t.Fatal("a press held across the resize opened the menu that reappeared under it")
	}
	a.handleEvent(tcell.NewEventMouse(1, 0, tcell.ButtonNone, 0))
	a.handleEvent(tcell.NewEventMouse(1, 0, tcell.Button1, 0))
	a.handleEvent(tcell.NewEventMouse(1, 0, tcell.ButtonNone, 0))
	if !a.menuBar.OverlayActive() {
		t.Fatal("a fresh press on the menu bar did nothing after the gesture ended")
	}
}

// screenText joins the first h rows of s.
func screenText(s interface{ Row(int) string }, h int) string {
	rows := make([]string, h)
	for y := range h {
		rows[y] = s.Row(y)
	}
	return strings.Join(rows, "\n")
}
