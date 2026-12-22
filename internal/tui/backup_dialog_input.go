package tui

import "github.com/gdamore/tcell/v3"

// HandleKey routes keyboard events through FormDialog, the progress view's
// included, with syncForm after each: a pick can change the format's rules
// and the generated destination.
func (d *BackupDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}
	handled := d.FormDialog.HandleKey(ev)
	d.syncForm()
	return handled
}

// HandleMouse routes mouse events as HandleKey does keys.
func (d *BackupDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	handled := d.FormDialog.HandleMouse(ev)
	d.syncForm()
	return handled
}
