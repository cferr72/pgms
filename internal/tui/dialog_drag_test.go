package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/propsheet"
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

// A text-selection drag that reaches the button row must not fire the button
// under it: the press that started the gesture belongs to the field.
func TestOptionsDialogDragOverTheButtonRowDoesNotPressIt(t *testing.T) {
	d, s := showOptions(t, 100, 40)
	d.SelectPage(optionsPageResults)
	d.fMaxCellLen.Edit("2000")
	d.Draw(s)
	before := d.app.cfg.MaxCellLength

	x, y, ok := s.Find("Max default cell length")
	if !ok {
		t.Fatal("the cell length row is not on screen")
	}
	d.HandleMouse(tcell.NewEventMouse(x+propsheet.LabelWidth+2, y, tcell.Button1, tcell.ModNone))
	if d.ClipboardTargetToken() != any(d.fMaxCellLen) {
		t.Fatal("the press did not focus the field — test premise is wrong")
	}
	r, by := d.Rect(), d.ButtonRowY()
	for mx := r.X; mx < r.X+r.W; mx++ {
		d.HandleMouse(tcell.NewEventMouse(mx, by, tcell.Button1, tcell.ModNone))
		if !d.Visible() {
			t.Fatalf("a button at x=%d fired during a text-selection drag", mx)
		}
	}
	if d.app.cfg.MaxCellLength != before {
		t.Errorf("MaxCellLength = %d, want %d — a button applied mid-drag", d.app.cfg.MaxCellLength, before)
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
