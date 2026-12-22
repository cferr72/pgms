package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/tuikittest"
)

// The menu row is one native MenuBar hosting the Toolbar: App passes it the
// router's own press verdict, so held input never reads as a fresh press and
// hints stay under every overlay (gossms a2a8c80, app_mouse_latch_test.go and
// overlay_hover_test.go).

func TestMenuRowRoutesHeldInputToNativeToolbar(t *testing.T) {
	a := newFrameApp(100, 30)
	screen := screenOf(a)
	const firstTip, secondTip = "FIRST HELD TOOLBAR", "SECOND HELD TOOLBAR"
	var calls [2]int
	a.toolbar.SetButtons([]controls.ToolbarButton{
		{Icon: "X", Tooltip: firstTip, Action: func() { calls[0]++ }},
		{Icon: "Y", Tooltip: secondTip, Action: func() { calls[1]++ }},
	})
	a.menuBar.Draw(screen)
	firstX, firstY, firstFound := screen.Find("X")
	secondX, secondY, secondFound := screen.Find("Y")
	if !firstFound || !secondFound {
		t.Fatal("setup did not draw both native toolbar buttons")
	}
	mouse := func(x, y int, buttons tcell.ButtonMask) {
		a.handleMouse(tcell.NewEventMouse(x, y, buttons, tcell.ModNone))
		a.modals.Sync()
	}
	hasHint := func(tip string) bool {
		s := tuikittest.NewScreen(100, 30)
		a.menuBar.DrawOverlay(s)
		_, _, found := s.Find(tip)
		return found
	}
	mouse(firstX, firstY, tcell.Button1)
	if calls != [2]int{1, 0} || !hasHint(firstTip) {
		t.Fatal("toolbar press did not activate and show its real native hint")
	}
	mouse(secondX, secondY, tcell.Button1)
	if calls != [2]int{1, 0} || !hasHint(secondTip) || hasHint(firstTip) {
		t.Fatal("held motion within the toolbar failed to move its native hint or repeated an action")
	}
	a.handleKey(tcell.NewEventKey(tcell.KeyF10, "", 0))
	a.modals.Sync()
	if !a.menuBar.OverlayActive() || hasHint(firstTip) || hasHint(secondTip) {
		t.Fatal("keyboard menu did not replace the held toolbar hint")
	}
	mouse(secondX, secondY, tcell.Button1)
	a.handleKey(tcell.NewEventKey(tcell.KeyEscape, "", 0))
	a.modals.Sync()
	mouse(secondX, secondY, tcell.Button1)
	if calls != [2]int{1, 0} || hasHint(secondTip) {
		t.Fatal("keyboard overlay changes revived the retired toolbar gesture")
	}
	mouse(80, 10, tcell.Button1)
	if hasHint(firstTip) || hasHint(secondTip) {
		t.Fatal("held pointer leaving the menu row did not reach the native toolbar")
	}
	mouse(secondX, secondY, tcell.WheelDown)
	mouse(2, 0, tcell.Button1)
	if calls != [2]int{1, 0} || a.menuBar.OverlayActive() {
		t.Fatal("held toolbar input repeated its action or transferred into a menu")
	}
	mouse(80, 10, tcell.ButtonNone)
	a.testClickAt(secondX, secondY)
	if calls != [2]int{1, 1} {
		t.Fatal("the first fresh toolbar click after the held gesture was lost")
	}
}

func TestKeyboardMenuDoesNotTakeHeldWheelFromExplorer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		buttons tcell.ButtonMask
	}{
		{"wheel only", tcell.WheelDown},
		{"wheel with held button", tcell.Button1 | tcell.WheelDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFrameApp(100, 12)
			s := screenOf(a)
			const first = "EXTERNAL HELD FIRST"
			items := make([]controls.MenuItem, 24)
			for i := range items {
				items[i] = controls.MenuItem{Label: "Filler", Action: func() {}}
			}
			items[0].Label = first
			a.menuBar.OnBeforeOpen = nil
			a.menuBar.SetMenus([]controls.Menu{{Label: "Edit", Items: items}})
			a.handleMouse(tcell.NewEventMouse(2, 5, tcell.Button1, 0))
			if owner, held := a.gestureOwner.Owner(); !held || owner != ownerExplorer {
				t.Fatal("setup: the original press was not captured by Explorer")
			}
			a.handleKey(tcell.NewEventKey(tcell.KeyF10, "", 0))
			a.draw()
			x, y, found := s.Find(first)
			if !a.menuBar.OverlayActive() || !found {
				t.Fatal("setup: keyboard did not open a populated, scrollable menu")
			}
			a.handleMouse(tcell.NewEventMouse(x+1, y+1, tc.buttons, 0))
			a.draw()
			if _, _, found := s.Find(first); !found {
				t.Fatal("wheel from the old held gesture scrolled the new keyboard menu")
			}
			a.handleMouse(tcell.NewEventMouse(x+1, y+1, tcell.ButtonNone, 0))
			a.handleMouse(tcell.NewEventMouse(x+1, y+1, tcell.WheelDown, 0))
			a.draw()
			if _, _, found := s.Find(first); found {
				t.Fatal("first independent wheel after release did not scroll the menu")
			}
		})
	}
}

func TestKeyboardMenuDoesNotTakeOutsideRightHeldWheel(t *testing.T) {
	a := newFrameApp(100, 12)
	s := screenOf(a)
	const first = "RIGHT EXTERNAL FIRST"
	calls := 0
	items := make([]controls.MenuItem, 24)
	for i := range items {
		items[i] = controls.MenuItem{Label: "Filler", Action: func() { calls++ }}
	}
	items[0].Label = first
	a.menuBar.OnBeforeOpen = nil
	a.menuBar.SetMenus([]controls.Menu{{Label: "Edit", Items: items}})
	a.handleMouse(tcell.NewEventMouse(2, 5, tcell.Button2, 0))
	if a.contextMenu.OverlayActive() || a.menuBar.OverlayActive() {
		t.Fatal("setup: outside right press unexpectedly opened a menu")
	}
	a.handleKey(tcell.NewEventKey(tcell.KeyF10, "", 0))
	a.draw()
	x, y, found := s.Find(first)
	if !a.menuBar.OverlayActive() || !found {
		t.Fatal("setup: F10 did not open a populated, scrollable menu")
	}
	a.handleMouse(tcell.NewEventMouse(x+1, y+1, tcell.WheelDown, 0))
	a.draw()
	if _, _, found := s.Find(first); !found || !a.menuBar.OverlayActive() || calls != 0 {
		t.Fatal("wheel from the old outside right press changed the keyboard menu")
	}
	a.handleMouse(tcell.NewEventMouse(x+1, y+1, tcell.ButtonNone, 0))
	a.handleMouse(tcell.NewEventMouse(x+1, y+1, tcell.WheelDown, 0))
	a.draw()
	if _, _, found := s.Find(first); found {
		t.Fatal("first independent wheel after release did not scroll")
	}
	a.handleMouse(tcell.NewEventMouse(x+1, y+1, tcell.WheelUp, 0))
	a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	if calls != 1 || a.menuBar.OverlayActive() {
		t.Fatal("first fresh action after right release did not work")
	}
}

func TestClosedMenuRowKeepsPanelOverlayPriority(t *testing.T) {
	a := newFrameApp(100, 30)
	s := screenOf(a)
	a.menuBar.OnBeforeOpen = nil
	a.menuBar.SetMenus([]controls.Menu{{Label: "File", Items: []controls.MenuItem{{Label: "Action"}}}})
	a.detailBrowser.showRows([]string{"Value"}, [][]string{{"Original popup value"}}, nil)
	a.focusPanels()
	a.layoutAll()
	a.draw()
	a.detailBrowser.grid.ShowValue()
	a.draw()
	x, y, found := s.Find("File")
	if !found || y != 0 || !a.panels.OverlayActive() {
		t.Fatal("setup: real grid viewer or menu-row target is missing")
	}
	a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	if a.menuBar.OverlayActive() {
		t.Fatal("closed menu row stole the click from the active native panel overlay")
	}
	a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
}

func TestDeferredContextMenuUsesRouterPressVerdict(t *testing.T) {
	for _, tc := range []struct {
		name    string
		buttons tcell.ButtonMask
	}{
		{"held button", tcell.Button1},
		{"held wheel", tcell.WheelDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFrameApp(100, 14)
			s := screenOf(a)
			oldCalls, newCalls := 0, 0
			items := make([]controls.MenuItem, 24)
			for i := range items {
				items[i] = controls.MenuItem{Label: "Deferred filler", Action: func() { newCalls++ }}
			}
			items[0].Label = "DEFERRED FIRST"
			a.contextMenu.Show(10, 2, []controls.MenuItem{{
				Label: "QUEUE REPLACEMENT", Action: func() {
					oldCalls++
					a.wake.Queue(func() { a.contextMenu.Show(50, 2, items) })
				},
			}})
			a.draw()
			x, y, found := s.Find("QUEUE REPLACEMENT")
			if !found {
				t.Fatal("setup: original menu action is not drawn")
			}
			a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
			if oldCalls != 1 || a.contextMenu.OverlayActive() || !a.buttonPress.Held() {
				t.Fatal("setup: original action did not close with a held router press")
			}
			drainUntil(t, a, a.contextMenu.OverlayActive, "deferred replacement menu")
			a.draw()
			x, y, found = s.Find("DEFERRED FIRST")
			if !found {
				t.Fatal("setup: queued callback did not draw the replacement source")
			}
			a.handleMouse(tcell.NewEventMouse(x, y, tc.buttons, 0))
			a.draw()
			if _, _, found := s.Find("DEFERRED FIRST"); !found || !a.contextMenu.OverlayActive() || newCalls != 0 {
				t.Fatal("held router input activated or scrolled the deferred replacement")
			}
			a.handleKey(tcell.NewEventKey(tcell.KeyEnter, "", 0))
			if newCalls != 0 || !a.contextMenu.OverlayActive() {
				t.Fatal("held router input selected a deferred replacement action")
			}
			a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
			if tc.buttons == tcell.WheelDown {
				a.handleMouse(tcell.NewEventMouse(x, y, tcell.WheelDown, 0))
				a.draw()
				if _, _, found := s.Find("DEFERRED FIRST"); found {
					t.Fatal("first independent wheel after release did not scroll")
				}
				a.handleMouse(tcell.NewEventMouse(x, y, tcell.WheelUp, 0))
			}
			a.testClickAt(x, y)
			if newCalls != 1 || oldCalls != 1 || a.contextMenu.OverlayActive() {
				t.Fatal("first fresh deferred replacement click did not work")
			}
		})
	}
}

func TestKeyboardOverlaySuppressesExistingHints(t *testing.T) {
	for _, owner := range []string{"main menu", "dialog"} {
		t.Run(owner, func(t *testing.T) {
			a := newFrameApp(120, 50)
			s := screenOf(a)
			tip := "Group by Schema (Alt+G)"
			key := tcell.KeyF10
			if owner == "dialog" {
				tip = "PREEXISTING TOOLBAR HINT"
				a.toolbar.SetButtons([]controls.ToolbarButton{{Icon: "X", Tooltip: tip}})
				a.modals.Register(a.connectDialog())
				key = tcell.KeyF9
			}
			a.draw()
			x, y, found := s.Find("⋮")
			if owner == "dialog" {
				x, y, found = a.toolbar.Bounds().X+1, 0, true
			}
			if !found {
				t.Fatal("setup: Explorer title button is not visible")
			}
			a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
			a.draw()
			if _, _, found := s.Find(tip); !found {
				t.Fatal("setup: native hint is not actually drawn")
			}
			a.handleKey(tcell.NewEventKey(key, "", 0))
			a.modals.Sync()
			if owner == "main menu" && !a.menuBar.OverlayActive() ||
				owner == "dialog" && a.modals.Top() == nil {
				t.Fatal("setup: keyboard input did not open the requested overlay")
			}
			a.draw()
			if _, _, found := s.Find(tip); found {
				t.Fatal("a keyboard-opened overlay left the lower native hint visible")
			}
		})
	}
}

// A dialog opened by a result, not a key or the pointer, hides the toolbar's
// hint too: nothing has cleared the hover under it.
func TestAsynchronousDialogHidesTheToolbarHint(t *testing.T) {
	a := newFrameApp(120, 50)
	const tip = "PREEXISTING TOOLBAR HINT"
	a.toolbar.SetButtons([]controls.ToolbarButton{{Icon: "X", Tooltip: tip}})
	a.draw()
	x, y, found := screenOf(a).Find("X")
	if !found || y != 0 {
		t.Fatal("setup: the toolbar button is not drawn")
	}
	a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
	a.draw()
	if _, _, found := screenOf(a).Find(tip); !found {
		t.Fatal("setup: the hint is not drawn")
	}
	a.statusHistoryDialog.Show()
	a.modals.Sync()
	a.draw()
	if _, _, found := screenOf(a).Find(tip); found {
		t.Fatal("the hint is still drawn with a dialog open")
	}
}

// A wheel tick during the press that opened a dialog belongs to that press,
// though the terminal reports it without Button1: it must not scroll the
// dialog. The first tick after the release does.
func TestHeldWheelDoesNotScrollADialogThePressOpened(t *testing.T) {
	a := newFrameApp(100, 30)
	a.toolbar.SetButtons([]controls.ToolbarButton{
		{Icon: "X", Tooltip: "Help", Action: func() { a.helpDialog().Show() }},
	})
	a.handleMouse(tcell.NewEventMouse(98, 0, tcell.Button1, 0))
	a.modals.Sync()
	if !a.helpDialog().Visible() {
		t.Fatal("setup: the press did not open Help")
	}
	a.draw()
	before := screenOf(a).Snapshot()
	a.handleMouse(tcell.NewEventMouse(50, 15, tcell.WheelDown, 0))
	a.draw()
	if screenOf(a).Snapshot() != before {
		t.Fatal("a wheel tick of the opening press scrolled the dialog")
	}
	a.handleMouse(tcell.NewEventMouse(50, 15, tcell.ButtonNone, 0))
	a.handleMouse(tcell.NewEventMouse(50, 15, tcell.WheelDown, 0))
	a.draw()
	if screenOf(a).Snapshot() == before {
		t.Fatal("the first wheel tick after the release did not scroll")
	}
}
