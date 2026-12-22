package tui

import "github.com/gdamore/tcell/v3"

// HandleKey routes keyboard events: the form's to FormDialog, with syncForm
// after each (a tick can grey another choice); the other views' to their
// buttons, which swallow every key: one falling through would edit a form the
// user cannot see.
func (d *RestoreDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}
	if d.mode != restoreModeForm {
		d.syncViewButtons()
		return d.ButtonGroup().HandleKey(ev)
	}
	handled := d.FormDialog.HandleKey(ev)
	d.syncForm()
	return handled
}

// HandleMouse routes mouse events as HandleKey does keys. A release in
// another view still reaches the form, which may hold the press that led
// there.
func (d *RestoreDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == restoreModeForm {
		handled := d.FormDialog.HandleMouse(ev)
		d.syncForm()
		return handled
	}
	if ev.Buttons() == tcell.ButtonNone {
		d.FormDialog.HandleMouse(ev)
	}
	if !d.ConsumeOutsideClick(ev) {
		d.syncViewButtons()
		d.HandleButtonGroupMouse(ev)
	}
	return true
}

// syncViewButtons drops the progress view's Cancel once the restore is done.
func (d *RestoreDialog) syncViewButtons() {
	if d.mode == restoreModeProgress {
		syncProgressButtons(&d.ModalDialog, d.task, restoreCancelLabel, d.Hide)
	}
}
