package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/dialogs"
)

// Draw renders whichever mode the dialog is in.
func (d *BackupDialog) Draw(s tcell.Screen) {
	if !d.Visible() {
		return
	}
	if d.mode == backupModeProgress {
		d.DrawBase(s)
		d.drawProgress(s)
		return
	}
	d.DrawContent(s)
	drawFormStatus(s, d.FormDialog, d.status, d.statusErr)
	d.DrawOverlay(s)
}

// drawProgress renders the progress view from the running or finished task.
func (d *BackupDialog) drawProgress(s tcell.Screen) {
	dialogs.DrawTaskProgress(s, d.InnerRect(), d.ButtonRowY()-1, d.task, dialogs.TaskProgressView{
		Header: []string{
			"Database : " + d.taskDB,
			"Format   : " + d.taskFormat,
			"Target   : " + d.taskDest,
		},
		Message: taskProgressMessage("Backup", d.backupDoneMessage),
	})
	if d.task == nil {
		return
	}
	d.DrawSeparator(s)
	syncProgressButtons(&d.ModalDialog, d.task, backupCancelLabel, d.Hide)
	d.DrawButtonGroup(s)
}
