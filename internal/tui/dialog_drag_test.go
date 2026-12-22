package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/tuikittest"
	"github.com/radix29/tuikit/widgets"
)

// A text-selection drag belongs to the field that claimed its press until
// the release, wherever the pointer goes. widgets.InputField honours this
// itself, but only if its host forwards the off-rect motion.
//
// The tests drive the fields' own coordinates rather than counting layout
// rows, so they don't have to be updated when a row moves.

// dragOutOf presses inside f at offset +1 into its box, then drags to
// (dragX, dragY) — which the caller must have chosen outside f — and reports
// what ended up selected. host is the dialog whose HandleMouse is under test.
func dragOutOf(t *testing.T, host interface {
	HandleMouse(*tcell.EventMouse) bool
}, f *widgets.InputField, dragX, dragY int) string {
	t.Helper()
	ix, y := f.InputX(), f.Bounds().Y
	if !host.HandleMouse(tcell.NewEventMouse(ix+1, y, tcell.Button1, tcell.ModNone)) {
		t.Fatal("the press inside the field was refused — test premise is wrong")
	}
	if f.HitTest(dragX, dragY) {
		t.Fatal("the drag point is still inside the field — test premise is wrong")
	}
	if !host.HandleMouse(tcell.NewEventMouse(dragX, dragY, tcell.Button1, tcell.ModNone)) {
		t.Fatal("the dialog refused motion the field owns the gesture for")
	}
	return f.SelectedText()
}

// newOptionsForDrag builds an Options dialog with fMaxCellLen laid out by
// Form.Draw, rows above the button row, so a drag
// from the field down onto the buttons is the gesture the user can actually
// make.
func newOptionsForDrag(t *testing.T) *OptionsDialog {
	t.Helper()
	a := newTestApp()
	a.setScreen(tuikittest.NewScreen(100, 40))
	d := withScreen(NewOptionsDialog(a), a.screen)
	d.Show()
	d.fMaxCellLen.SetValue("2000")
	d.Draw(a.screen)
	return d
}

// The Options dialog is the one dialog with a text field that never adopted
// dialogs.FieldGesture. Routing its press by an explicit HitTest rather than by
// InputField's own bounds check is what fixes the two failures below, and this
// is what that must not cost: the gesture still belongs to the field once the
// pointer leaves it.
func TestOptionsDialogDragOutOfTheFieldKeepsExtending(t *testing.T) {
	d := newOptionsForDrag(t)
	ix, y := d.fMaxCellLen.InputX(), d.fMaxCellLen.Bounds().Y
	// Two rows down, inside the fetch-rows box (the fields share one input
	// column), which would otherwise take the gesture out from under the drag.
	// The fields are right-aligned, so the press at ix+1 is in the blanks
	// (anchor 0) and the value ends at the box's last column: the drag goes to
	// the closing bracket, past it.
	if got := dragOutOf(t, d, d.fMaxCellLen, ix+d.fMaxCellLen.Width()+1, y+2); got != "2000" {
		t.Errorf("SelectedText() = %q, want %q — the drag stopped at the box edge", got, "2000")
	}
	if got := optionsFocusName(d); got != "cell" {
		t.Errorf("focus = %s, want cell — a widget below stole a gesture the field owned", got)
	}
}

// The half that cost more than a frozen selection: a drag that reached the
// button row fired the button under it. ButtonClicked keeps its own latch, but
// the press that started this gesture landed in the field and never set it, so
// the first Button1 event over a button read as a fresh click.
func TestOptionsDialogDragOverTheButtonRowDoesNotPressIt(t *testing.T) {
	d := newOptionsForDrag(t)
	before := d.app.cfg.MaxCellLength

	ix, y := d.fMaxCellLen.InputX(), d.fMaxCellLen.Bounds().Y
	if !d.HandleMouse(tcell.NewEventMouse(ix+1, y, tcell.Button1, tcell.ModNone)) {
		t.Fatal("the press inside the field was refused — test premise is wrong")
	}
	r, by := d.Rect(), d.ButtonRowY()
	if by <= y {
		t.Fatalf("button row at y=%d is not below the field at y=%d — test premise is wrong", by, y)
	}
	for mx := r.X; mx < r.X+r.W; mx++ {
		d.HandleMouse(tcell.NewEventMouse(mx, by, tcell.Button1, tcell.ModNone))
		if !d.Visible() {
			t.Fatalf("a button at x=%d fired during a text-selection drag", mx)
		}
	}
	if d.app.cfg.MaxCellLength != before {
		t.Errorf("MaxCellLength = %d, want %d — OK applied mid-drag", d.app.cfg.MaxCellLength, before)
	}
}

func TestOptionsDialogInertPressDoesNotActivateFieldDuringDrag(t *testing.T) {
	d := newOptionsForDrag(t)
	before := d.cbIntelliSense.Checked()
	r := d.Form.Bounds()
	x, y := d.cbIntelliSense.Bounds().X+1, d.cbIntelliSense.Bounds().Y
	d.HandleMouse(tcell.NewEventMouse(r.X+1, r.Y, tcell.Button1, tcell.ModNone))
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
	if d.cbIntelliSense.Checked() != before {
		t.Fatal("dragging from a section heading toggled the checkbox without a fresh press")
	}
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	if d.cbIntelliSense.Checked() == before {
		t.Fatal("the checkbox did not accept a fresh press after release")
	}
}

// Invariant 4, in the shape this dialog gets it wrong: it routes a press to
// fMaxCellLen by the field's own bounds check, and InputField skips that check
// while it is latched. A dialog dismissed mid-drag — Escape with the button
// still down, so no release ever arrives — therefore reopened consuming a
// press anywhere on screen.
func TestOptionsDialogShowClearsTheDragLatch(t *testing.T) {
	d := newOptionsForDrag(t)
	ix, y := d.fMaxCellLen.InputX(), d.fMaxCellLen.Bounds().Y
	d.HandleMouse(tcell.NewEventMouse(ix+1, y, tcell.Button1, tcell.ModNone))
	if d.FocusedClipboardTarget() != d.fMaxCellLen {
		t.Fatal("the press did not focus the native field")
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	d.Show()
	if d.FocusedButton() != 0 || d.FocusedClipboardTarget() != nil {
		t.Error("Show did not restore the initial button focus")
	}
	// And the widget's own latch is no longer consulted: a press well clear of
	// the field must land on whatever is actually there.
	if d.HandleMouse(tcell.NewEventMouse(ix+40, y+2, tcell.Button1, tcell.ModNone)); d.FocusedClipboardTarget() == d.fMaxCellLen {
		t.Error("a press outside the field was routed to it by a latch from the previous showing")
	}
}

func TestOptionsDialogReleaseOutsideClearsTheFieldLatch(t *testing.T) {
	a := newTestApp()
	a.setScreen(tuikittest.NewScreen(100, 40))
	d := withScreen(NewOptionsDialog(a), a.screen)
	d.Show()
	d.Draw(a.screen)

	ix, y := d.fMaxCellLen.InputX(), d.fMaxCellLen.Bounds().Y
	if !d.HandleMouse(tcell.NewEventMouse(ix+1, y, tcell.Button1, tcell.ModNone)) {
		t.Fatal("the press inside the field was refused — test premise is wrong")
	}
	d.HandleMouse(tcell.NewEventMouse(0, 0, tcell.ButtonNone, tcell.ModNone))

	if d.fMaxCellLen.HandleMouse(tcell.NewEventMouse(ix+6, y+9, tcell.Button1, tcell.ModNone)) {
		t.Error("the field is still latched — its next off-rect press was accepted")
	}
}

func TestConnectDialogDragOutOfAFieldKeepsExtending(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	defer d.Hide()
	d.focusWidget(d.fHost)
	d.fHost.SetValue("abcdefgh")

	// Two rows below the host field: over the Database field, which would
	// otherwise take the focus out from under the drag.
	d.Draw(a.screen)
	ix, y := d.fHost.InputX(), d.fHost.Bounds().Y
	if got := dragOutOf(t, d, d.fHost, ix+6, y+2); got != "abcde" {
		t.Errorf("SelectedText() = %q, want %q — the drag stopped at the box edge", got, "abcde")
	}
	if d.focusedWidget() != focusable(d.fHost) {
		t.Errorf("focus = %T — a widget below stole a gesture fHost owned", d.focusedWidget())
	}

	// The release ends it wherever it lands, including outside the dialog,
	// where ConsumeOutsideClick would otherwise swallow it and strand the
	// latch into the next press.
	d.HandleMouse(tcell.NewEventMouse(0, 0, tcell.ButtonNone, tcell.ModNone))
	if d.tabs.MouseCaptured() {
		t.Fatal("a release outside the dialog left the gesture latched")
	}
	if d.fHost.HandleMouse(tcell.NewEventMouse(ix+6, y+2, tcell.Button1, tcell.ModNone)) {
		t.Error("the field is still latched — its next off-rect press was accepted")
	}
}

// A latch must not survive into the next showing: a dialog dismissed
// mid-drag would reopen routing every click to that field. Connect builds its
// fields once and keeps them across showings, so the field's own latch must
// go too, not just the gesture.
func TestConnectDialogShowClearsTheFieldLatchTooNotJustTheGesture(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	d.Draw(a.screen)
	d.fHost.SetValue("abcdefgh")

	ix, y := d.fHost.InputX(), d.fHost.Bounds().Y
	// Pressed and never released: the dialog goes away with the button down.
	d.HandleMouse(tcell.NewEventMouse(ix+1, y, tcell.Button1, tcell.ModNone))
	if !d.tabs.MouseCaptured() {
		t.Fatal("the press did not arm a latch — test premise is wrong")
	}
	d.Hide()

	d.Show()
	defer d.Hide()
	d.layoutFields()
	if d.tabs.MouseCaptured() {
		t.Fatal("Show left the gesture armed from the previous showing")
	}
	if d.fHost.HandleMouse(tcell.NewEventMouse(ix+6, y+2, tcell.Button1, tcell.ModNone)) {
		t.Error("the field is still latched after the reopen — its next off-rect press " +
			"was accepted as a continued drag")
	}
}

func TestFilterDialogDragOutOfAValueFieldKeepsExtending(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 100, 40)
	f := d.rows[0].value
	f.SetValue("abcdefgh")

	// Two rows down, over another row's operator dropdown — a widget that
	// answers a press and would swallow the motion.
	ix, y := f.InputX(), f.Bounds().Y
	if got := dragOutOf(t, d, f, ix+6, y+2); got != "abcde" {
		t.Errorf("SelectedText() = %q, want %q — the drag stopped at the box edge", got, "abcde")
	}
	if filterFocusStop(d) != 1 {
		t.Errorf("focus stop = %d, want 1 (row 0's value field) — a widget below stole the gesture", filterFocusStop(d))
	}

	d.HandleMouse(tcell.NewEventMouse(0, 0, tcell.ButtonNone, tcell.ModNone))
	if f.HandleMouse(tcell.NewEventMouse(ix+6, y+2, tcell.Button1, tcell.ModNone)) {
		t.Error("the field is still latched — its next off-rect press was accepted")
	}
}
