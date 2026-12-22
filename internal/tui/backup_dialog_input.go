package tui

import "github.com/gdamore/tcell/v3"

// HandleKey routes keyboard events: the form's to FormDialog, with syncForm
// after each (a pick can change the format's rules and the
// generated destination); the progress view's to its buttons, which swallow
// every key: one falling through would edit a form the user cannot see.
func (d *BackupDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeProgress {
		syncProgressButtons(&d.ModalDialog, d.task, backupCancelLabel, d.Hide)
		return d.ButtonGroup().HandleKey(ev)
	}
	handled := d.FormDialog.HandleKey(ev)
	d.syncForm()
	return handled
}

// HandleMouse routes mouse events as HandleKey does keys. A release in the
// progress view still reaches the form, which may hold the press that
// started the run.
func (d *BackupDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeForm {
		handled := d.FormDialog.HandleMouse(ev)
		d.syncForm()
		return handled
	}
	if ev.Buttons() == tcell.ButtonNone {
		d.FormDialog.HandleMouse(ev)
	}
	if !d.ConsumeOutsideClick(ev) {
		syncProgressButtons(&d.ModalDialog, d.task, backupCancelLabel, d.Hide)
		d.HandleButtonGroupMouse(ev)
	}
	return true
}
