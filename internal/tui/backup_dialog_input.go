package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/dialogs"
)

// HandleKey routes keyboard events: the form's through its focus ring, with
// syncForm after each (a pick can change the format's rules and the
// generated destination); the progress view's to its buttons.
func (d *BackupDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeProgress {
		// Modal over the form: a key falling through would edit a page the
		// user cannot see, so ButtonsKey swallows every key.
		return dialogs.ButtonsKey(ev, &d.btnFocus, len(d.progressButtons()), nil, d.doProgressButton, d.Hide)
	}
	d.ring.Key(ev)
	d.syncForm()
	return true
}

// HandleMouse routes mouse events: the form's through its focus ring
// (dialogs.RingMouse: an open list first, releases to every widget), the
// progress view's to its buttons.
func (d *BackupDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeForm {
		handled := d.ring.Mouse(ev, &d.ModalDialog)
		d.syncForm()
		return handled
	}
	d.TrackPress(ev)
	if d.ConsumeOutsideClick(ev) {
		return true
	}
	if i := d.ButtonClicked(ev, d.progressButtons()); i >= 0 {
		d.btnFocus = i
		d.doProgressButton()
	}
	return true
}
