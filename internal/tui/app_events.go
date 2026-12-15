package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
)

// handleKey processes keyboard events; returns true to quit.
func (a *App) handleKey(ev *tcell.EventKey) (quit bool) {
	// A key between two clicks on Details' /.. row makes them no
	// double-click (gossms 8032d32).
	if db := a.detailBrowser; db != nil {
		db.grid.ResetParentClickPair()
		if p := db.objectPane; p != nil && p.child != nil {
			p.child.grid.ResetParentClickPair()
		}
	}
	// Log every key while the diagnostics dialog is open, before anything
	// consumes it, including clipboard keys and whatever closes the dialog.
	if kd, ok := builtDialog[*dialogs.KeyDiagnosticsDialog](a); ok && kd.Visible() {
		kd.RecordKey(ev)
	}

	// Folded once here, not just inside tuikit's widgets: the app's own
	// dispatch below (Ctrl+C/X/V) matches the KeyCtrlA..Z form.
	ev = core.NormalizeKey(ev)

	// Below the minimum size only Escape (to a dialog, menu or context menu
	// nobody can see) and Ctrl+Q get through (gossms a048389).
	small := a.screenTooSmall()
	if small && ev.Key() != tcell.KeyEscape && ev.Key() != tcell.KeyCtrlQ {
		return false
	}

	// Clipboard shortcuts are handled centrally before dialogs or focus:
	// SetClipboard/GetClipboard are Screen methods, available only here.
	switch ev.Key() {
	case tcell.KeyCtrlC:
		a.copySelection()
		return false
	case tcell.KeyCtrlX:
		a.cutSelection()
		return false
	case tcell.KeyCtrlV:
		a.pasteFromClipboard()
		return false
	}

	// The context menu is above the dialogs: one opened from a dialog's field
	// must get its keys first.
	if a.contextMenu.OverlayActive() {
		a.contextMenu.HandleKey(ev)
		return false
	}
	if a.modals.HandleKey(ev) {
		return false
	}
	if a.menuBar.OverlayActive() {
		a.menuBar.HandleKey(ev)
		return false
	}

	if small {
		if ev.Key() == tcell.KeyCtrlQ {
			return a.requestQuit()
		}
		return false
	}

	if handled, quit := a.handleGlobalKey(ev); handled {
		return quit
	}

	// A panel's open popup owns the keyboard even while Object Explorer
	// keeps the underlying focus (gossms f47631a).
	if a.panels.OverlayActive() {
		a.panels.HandleKey(ev)
		return false
	}

	// Explorer splitter resize (Ctrl+Left/Right), only with explorer focus so
	// the editor keeps word jump.
	if a.focus == focusOnExplorer && a.explorerSplit.HandleKey(ev) {
		a.layoutAll()
		return false
	}

	if a.focus == focusOnExplorer {
		a.explorer.HandleKey(ev)
	} else {
		a.panels.HandleKey(ev)
	}
	return false
}

// handleGlobalKey runs the app-wide shortcuts that apply whatever has focus,
// once no overlay or dialog has taken the key. handled is false for a key that
// is not one, or a modifier variant that falls through to the focused half
// (Shift+F10, plain Ctrl+Left).
//
// gossms's bindings, kept to the ones whose action exists; each further one
// arrives with its action (docs/open-threads.md § P7.4).
func (a *App) handleGlobalKey(ev *tcell.EventKey) (handled, quit bool) {
	switch ev.Key() {
	case tcell.KeyF1:
		a.helpDialog().Show()
		return true, false
	case tcell.KeyF10:
		// Plain F10 opens the menu bar (the OverlayActive check above handles
		// closing). Shift+F10 is the context menu and falls through.
		if ev.Modifiers()&tcell.ModShift == 0 {
			if a.menuBar.Bounds().W > 0 {
				a.menuBar.Open()
			}
			return true, false
		}
	case tcell.KeyCtrlQ:
		// Returns true only if quitting went through; a prompt quits from its
		// callback.
		return true, a.requestQuit()
	case tcell.KeyCtrlW:
		a.closeActivePanel()
		return true, false
	case tcell.KeyF9:
		a.connectDialog().Show()
		return true, false
	case tcell.KeyCtrlN:
		a.newQueryPanel()
		return true, false
	case tcell.KeyF5:
		// A panel's open popup owns F5 even while Explorer keeps the
		// underlying focus. Explorer focused: refresh the selection.
		// Otherwise the active panel sees F5 (a query panel executes on it).
		if a.panels.OverlayActive() {
			a.panels.HandleKey(ev)
			return true, false
		}
		if a.focus == focusOnExplorer {
			a.refreshSelected()
			return true, false
		}
	case tcell.KeyCtrlO:
		// Ctrl+Shift+O arrives as KeyCtrlO+ModShift only via core.NormalizeKey
		// on modern-protocol terminals; elsewhere it's plain Ctrl+O (open
		// file). F9 works everywhere.
		if ev.Modifiers()&tcell.ModShift != 0 {
			a.connectDialog().Show()
		} else {
			a.openQueryFile()
		}
		return true, false
	case tcell.KeyCtrlS:
		a.saveQuery(false)
		return true, false
	case tcell.KeyTab, tcell.KeyBacktab:
		// A panel's open popup owns Tab even while Explorer keeps the
		// underlying focus.
		if a.panels.OverlayActive() {
			a.panels.HandleKey(ev)
			return true, false
		}
		// Some terminals send Shift+Tab as Backtab instead of KeyTab+ModShift.
		reverse := ev.Key() == tcell.KeyBacktab || ev.Modifiers()&tcell.ModShift != 0
		// tcell has no KeyCtrlTab: Ctrl(+Shift)+Tab arrive as KeyTab with ModCtrl (and
		// ModShift) on modern-protocol terminals. Elsewhere, including emulators that
		// reserve Ctrl+Tab, they look like plain Tab; Ctrl+Shift+Right/Left and
		// Ctrl+0..9 are the reliable alternatives.
		switch {
		case ev.Modifiers()&tcell.ModCtrl != 0 && reverse:
			a.cycleFocusReverse()
			return true, false
		case ev.Modifiers()&tcell.ModCtrl != 0:
			a.cycleFocus()
			return true, false
		case a.focus == focusOnExplorer:
			// Tab enters a panel with parts (Details) at its first, Shift+Tab
			// at its last (gossms a048389).
			a.focusPanels()
			if panel, ok := a.panels.ActivePanel().(interface{ focusTabEntry(bool) }); ok {
				panel.focusTabEntry(reverse)
			}
			return true, false
		}
		// Tab/Shift+Tab go to the focused panel first, so an editor's
		// indent/dedent wins; a refusing panel hands focus back to Explorer.
		if a.panels.HandleKey(ev) {
			return true, false
		}
		if !a.explorerHidden() {
			a.focusExplorer()
		}
		return true, false
	case tcell.KeyLeft:
		// Ctrl+Shift+Left: previous panel. Plain Ctrl+Left falls through
		// (explorer resize, word jump).
		if ev.Modifiers()&tcell.ModCtrl != 0 && ev.Modifiers()&tcell.ModShift != 0 {
			a.prevPanel()
			return true, false
		}
	case tcell.KeyRight:
		// Ctrl+Shift+Right switches to the next panel/tab.
		if ev.Modifiers()&tcell.ModCtrl != 0 && ev.Modifiers()&tcell.ModShift != 0 {
			a.nextPanel()
			return true, false
		}
	case tcell.KeyRune:
		// Alt+1..9 and Alt+0 (the tenth, as F10 follows F9) press the
		// numbered footer buttons; a panel's open menu takes them first.
		if ev.Modifiers() == tcell.ModAlt {
			if r := core.EvRune(ev); r >= '0' && r <= '9' {
				if a.panels.OverlayActive() {
					a.panels.HandleKey(ev)
				} else if a.statusMenu != nil {
					position := int(r - '0')
					if position == 0 {
						position = 10
					}
					a.statusMenu.RunPosition(position, a.contextMenu, a.statusMenuRect)
				}
				return true, false
			}
		}
		// Alt+G is View > Group by Schema, whatever has focus — SSMS has no
		// key for it; G for Group. Alt+Shift+G arrives as 'G' and counts
		// too; Ctrl+Alt+G (AltGr on many layouts) does not.
		if ev.Modifiers()&^tcell.ModShift == tcell.ModAlt {
			if r := core.EvRune(ev); r == 'g' || r == 'G' {
				a.toggleGroupBySchema()
				return true, false
			}
			// Alt+Shift+F is Edit > Format Document, as in VS Code; plain
			// Alt+F counts too. A no-op without a query panel.
			if r := core.EvRune(ev); r == 'f' || r == 'F' {
				if a.activeQueryPanel() != nil {
					a.formatActiveDocument()
				}
				return true, false
			}
		}
		// Ctrl+0..9 jumps to panel N from the left, only while a panel has
		// focus.
		if a.focus == focusOnPanels && ev.Modifiers()&tcell.ModCtrl != 0 {
			if r := core.EvRune(ev); r >= '0' && r <= '9' {
				a.jumpToPanel(int(r - '0'))
				return true, false
			}
		}
	}
	return false, false
}

func (a *App) handleMouse(ev *tcell.EventMouse) {
	// As handleKey: log first, since what the terminal delivered is what this
	// dialog shows.
	if kd, ok := builtDialog[*dialogs.KeyDiagnosticsDialog](a); ok && kd.Visible() {
		kd.RecordMouse(ev)
	}
	mx, my := ev.Position()

	// freshPress is true only for the Button1 event starting a gesture, not
	// tcell's resends while held.
	if a.buttonPress.Release(ev) {
		a.gestureOwner.Release()
	}
	freshPress := a.buttonPress.Fresh(ev)
	// Another button, or a fresh press off Details' grid (or with a popup
	// over it), breaks a /.. double-click in two.
	if db := a.detailBrowser; db != nil {
		reset := func(pane *DetailBrowser) {
			interrupt := ev.Buttons() != tcell.ButtonNone && ev.Buttons() != tcell.Button1
			if freshPress {
				overGrid := a.panels.ActivePanel() == db && pane.grid.Bounds().Contains(mx, my)
				interrupt = interrupt || !overGrid || a.overlaySnapshot() != (overlayStack{})
			}
			if interrupt {
				pane.grid.ResetParentClickPair()
			}
		}
		reset(db)
		if p := db.objectPane; p != nil && p.child != nil {
			reset(p.child)
		}
	}

	// Below the minimum size nothing is drawn to click. A press held there
	// is swallowed to its release, even once the terminal grows again, so it
	// cannot land on what reappears under it (gossms a048389).
	if a.screenTooSmall() || a.discardMouseGesture {
		if ev.Buttons() == tcell.ButtonNone {
			a.discardMouseGesture = false
			a.drag.Release()
			a.routeRelease(core.ReleaseNowhere(ev))
		} else if ev.Buttons()&^wheelButtons != tcell.ButtonNone {
			a.discardMouseGesture = true
		}
		return
	}

	// An overlay that opened or closed mid-press must not get that button:
	// ModalDialog.ButtonClicked and ContextMenu.HandleMouse treat the first Button1
	// they see as a fresh press, so a resend could activate a button on a dialog a
	// menu action just opened. Releases still pass so latches reset.
	if a.gestureOverlay.Drop(ev, freshPress, a.overlaySnapshot) {
		return
	}

	// A release never takes the early returns below; see routeRelease.
	if ev.Buttons() == tcell.ButtonNone {
		a.routeRelease(ev)
		return
	}

	// An open context menu gets first refusal on every mouse event — ahead of the
	// dialogs too, since one can open over a dialog's field — and decides what
	// closes it: any press outside. A right-click that closed it falls through
	// (core.MouseHandler), so it opens the next menu where it landed.
	if core.RouteOverlay(a.contextMenu, ev) {
		return
	}
	// A fresh right-click on a dialog's text field opens its Cut/Copy/Paste menu
	// (openDialogClipboardMenu) ahead of the dialog's own routing, which mostly
	// answers Button1 alone. Only the press: a held right button resends Button2
	// on every motion, and the menu, once open, takes those above.
	if ev.Buttons() == tcell.Button2 && a.lastButtons != tcell.Button2 && a.openDialogClipboardMenu(mx, my) {
		return
	}
	if a.modals.HandleMouse(ev) {
		return
	}
	if core.RouteOverlay(a.menuBar, ev) {
		return
	}
	// Then the active panel's overlay, by the same rule (layout.OverlayPanel).
	if a.panels.Bounds().W > 0 && core.RouteOverlay(a.panels, ev) {
		return
	}

	// Object Explorer -> editor drag-and-drop: once armed, the drag takes every
	// event ahead of the menu row, status row and splitter, or a drag crossing
	// them pops a menu or Status History. Every Button1 event is swallowed so the
	// drag stays on its node; any other button disarms it. The drop happens on
	// release, in routeRelease.
	if a.drag.Route(ev) {
		return
	}

	// From the arming press to its release, events belong to the region that
	// claimed it, wherever the pointer goes. A mid-gesture wheel tick is swallowed
	// rather than routed to whatever the pointer is over.
	if a.gestureOwner.Route(ev, a.routeGesture) {
		return
	}

	if my == 0 {
		// The toolbar sits at the right end of MenuBar's row. MenuBar still
		// sees every event first, so its hover clears when moving onto the
		// toolbar.
		a.gestureOwner.Arm(ev, ownerMenuRow)
		a.menuBar.HandleMouse(ev)
		a.toolbar.HandleMouse(ev)
		return
	}

	if a.statusRect.Contains(mx, my) {
		// freshPress, so a drag drifting across the status line doesn't pop
		// the dialog.
		a.gestureOwner.Arm(ev, ownerStatusRow)
		if freshPress {
			a.statusHistoryDialog.Show()
		}
		return
	}
	if a.statusMenuRect.Contains(mx, my) {
		a.gestureOwner.Arm(ev, ownerStatusRow)
		if freshPress && a.statusMenu != nil {
			a.statusMenu.Press(a.statusMenuRect, mx, my, a.contextMenu, a.statusMenuRect)
		}
		return
	}

	// Explorer/panel splitter drag. A collapsed splitter (explorer hidden)
	// takes nothing, and its empty FirstRect fails the hit test below.
	if a.explorerSplit.HandleMouse(ev) {
		a.gestureOwner.Arm(ev, ownerSplitter)
		a.layoutAll()
		return
	}

	left := a.explorerSplit.FirstRect()
	if mx < left.Right() {
		a.gestureOwner.Arm(ev, ownerExplorer)
		if a.focus != focusOnExplorer {
			a.focusExplorer()
		}
		a.explorer.HandleMouse(ev)
		// Armed from what the press hit (NodeAt), only on a fresh press. Selected()
		// may be a node never touched (a press on the scrollbar, border or blank
		// space leaves the selection), and arming from it drags the wrong object
		// and kills the scrollbar drag.
		if freshPress {
			if n := a.explorer.NodeAt(mx, my); n != nil && isDraggableNode(n.data.Type) {
				a.drag.Arm(n, mx, my)
			}
		}
		return
	}
	a.gestureOwner.Arm(ev, ownerPanels)
	// A press on a /.. leading nowhere (a server root's) leaves the focus
	// where it was (gossms 8032d32).
	inertParent := false
	if db := a.detailBrowser; db != nil && a.panels.ActivePanel() == db && ev.Buttons() == tcell.Button1 {
		inertParent = db.inertParentAt(mx, my)
	}
	if a.focus != focusOnPanels && !inertParent {
		a.focusPanels()
	}
	a.panels.HandleMouse(ev)
}

// appGestureOwner names the region owning the in-progress gesture; see
// App.gestureOwner.
type appGestureOwner int

const (
	ownerMenuRow appGestureOwner = iota // menu bar / toolbar (row 0)
	ownerStatusRow
	ownerSplitter
	ownerExplorer
	ownerPanels
)

// routeRelease handles a Button1 release. Unlike other events it can't stop at the
// first taker: it resets per-widget mouseDragging latches, and the latch holder
// often isn't where the release would route.
//
// Dialogs open on the press, so they're on the stack when the release arrives.
// Returning early there would leave MenuBar's and Toolbar's latches armed, so the
// next click reads as a resend. It's ModalDialog's "a latch must not survive into
// the next showing" rule one layer up.
//
// So the top overlay gets the release first, then every latch owner regardless.
// Off-bounds, each only resets.
func (a *App) routeRelease(ev *tcell.EventMouse) {
	// Every open dialog gets the release, bottom to top, not only the front one
	// (dialogs.Stack.HandleMouse): a dialog that opened a nested one from a button
	// press never saw its release while the child was up.
	//
	// An open context menu is above the dialogs and takes the event first; the
	// dialogs then get a release nowhere (core.ReleaseNowhere), which resets
	// their latches without lighting hover under the menu.
	modalEv := ev
	if a.contextMenu.OverlayActive() {
		a.contextMenu.HandleMouse(ev)
		modalEv = core.ReleaseNowhere(ev)
	}
	a.modals.HandleMouse(modalEv)

	// Complete a pending Object Explorer drop only if the drag started (moved
	// past the threshold) and nothing modal opened mid-drag. Release disarms it
	// either way; armed, it swallows all later mouse events.
	if n, started := a.drag.Release(); started && a.modals.Top() == nil {
		mx, my := ev.Position()
		a.dropExplorerNode(n, mx, my)
	}

	// Under a dialog or context menu the layer beneath only resets its latches.
	// Pointer motion arrives as ButtonNone too, so the real position would light
	// up the menu bar, toolbar and panels behind the overlay as the pointer
	// crosses them; core.ReleaseNowhere resets the latches and clears any hover.
	base := ev
	if a.modals.Top() != nil || a.contextMenu.OverlayActive() {
		base = core.ReleaseNowhere(ev)
	}
	a.menuBar.HandleMouse(base)
	a.toolbar.HandleMouse(base)
	a.explorerSplit.HandleMouse(base)
	a.explorer.HandleMouse(base)
	// Panels never laid out (a start below the minimum size) take no
	// position.
	if a.panels.Bounds().W <= 0 {
		base = core.ReleaseNowhere(base)
	}
	a.panels.HandleMouse(base)
}

// routeGesture delivers a held-Button1 event to the arming region. ownerMenuRow
// and ownerStatusRow swallow it: MenuBar and Toolbar acted on the press and
// latch against repeats, and the status row acts only on fresh presses.
func (a *App) routeGesture(ev *tcell.EventMouse, region appGestureOwner) {
	switch region {
	case ownerSplitter:
		if a.explorerSplit.HandleMouse(ev) {
			a.layoutAll()
		}
	case ownerExplorer:
		// Still routed after the [x] hid the explorer mid-gesture: its
		// bounds are empty, and the release clears its own press latch.
		a.explorer.HandleMouse(ev)
	case ownerPanels:
		a.panels.HandleMouse(ev)
	}
}

// overlayStack is the modal layers open at one instant: top dialog (or nil),
// context menu, menu-bar dropdown and the active panel's overlay — the
// snapshot App.gestureOverlay compares by value to detect a change
// mid-gesture.
type overlayStack struct {
	dialog      Dialog
	contextMenu bool
	menuBar     bool
	panels      bool
}

func (a *App) overlaySnapshot() overlayStack {
	return overlayStack{
		dialog:      a.modals.Top(),
		contextMenu: a.contextMenu.OverlayActive(),
		menuBar:     a.menuBar.OverlayActive(),
		panels:      a.panels.OverlayActive(),
	}
}
