package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/dialogs"
)

// HandleKey routes keyboard events: the form's through its focus ring, with
// syncForm after each (a tick can grey another choice); the inspect and
// progress views' to their buttons.
func (d *RestoreDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}
	switch d.mode {
	case restoreModeProgress:
		// Modal over the form: a key falling through would edit a page the
		// user cannot see, so ButtonsKey swallows every key.
		return dialogs.ButtonsKey(ev, &d.btnFocus, len(d.progressButtons()), nil, d.doProgressButton, d.Hide)
	case restoreModeInspect:
		// Escape goes back to the form, as gossms's inspect view.
		return dialogs.ButtonsKey(ev, &d.btnFocus, len(restoreInspectButtons), nil, d.doInspectButton, d.backToForm)
	}
	d.ring.Key(ev)
	d.syncForm()
	return true
}

// HandleMouse routes mouse events: the form's through its focus ring
// (dialogs.RingMouse: releases to every widget), the other views' to their
// buttons.
func (d *RestoreDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == restoreModeForm {
		handled := d.ring.Mouse(ev, &d.ModalDialog)
		d.syncForm()
		return handled
	}
	d.TrackPress(ev)
	if d.ConsumeOutsideClick(ev) {
		return true
	}
	labels, press := d.progressButtons(), d.doProgressButton
	if d.mode == restoreModeInspect {
		labels, press = restoreInspectButtons, d.doInspectButton
	}
	if i := d.ButtonClicked(ev, labels); i >= 0 {
		d.btnFocus = i
		press()
	}
	return true
}
