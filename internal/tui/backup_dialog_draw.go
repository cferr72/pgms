package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/theme"
)

// backupPatternNote is the line under the schema and table fields.
const backupPatternNote = `Comma-separated pg_dump patterns: * and ? match, "Quoted" keeps case.`

// Draw renders whichever mode the dialog is in.
func (d *BackupDialog) Draw(s tcell.Screen) {
	if !d.Visible() {
		return
	}
	d.DrawBase(s)
	if d.mode == backupModeProgress {
		d.drawProgress(s)
		return
	}
	d.layoutForm()

	st := theme.StyleDialog()
	inner := d.InnerRect()
	lx := inner.X + 1
	core.DrawTextClipped(s, lx, d.serverRowY, inner.W-2, st, backupLabel("Server:")+d.sc.Label())
	core.DrawText(s, lx, d.destLabelY, st, "Destination (on this machine):")
	core.DrawTextClipped(s, lx, d.noteY, inner.W-2, theme.StyleDialogDim(), backupPatternNote)
	for _, w := range []interface{ Draw(tcell.Screen) }{
		d.ddDatabase, d.ddFormat, d.fJobs, d.ddContents, d.ddCompress, d.fDest, d.btnBrowse,
		d.fSchemas, d.fExSchemas, d.fTables, d.fExTables,
	} {
		w.Draw(s)
	}

	d.drawStatus(s)
	d.DrawSeparator(s)
	active := -1
	if d.ring.OnButtons() {
		active = d.ring.BtnFocus
	}
	d.DrawButtons(s, backupFormButtons, active)

	// Drawn last so an open list is not painted over by what lies below it.
	if dd := d.openDropDown(); dd != nil {
		dd.DrawOverlay(s)
	}
}

// layoutForm positions the form's widgets. Show runs it so hit-testing works
// before the first frame; Draw every frame, after a Relayout may have moved
// the dialog.
func (d *BackupDialog) layoutForm() {
	inner := d.InnerRect()
	lx := inner.X + 1
	row := inner.Y + 1
	d.serverRowY = row
	row++
	d.ddDatabase.SetBounds(lx, row)
	row += 2
	d.ddFormat.SetBounds(lx, row)
	fb := d.ddFormat.Bounds()
	d.fJobs.SetBounds(fb.X+fb.W+2, row)
	row++
	d.ddContents.SetBounds(lx, row)
	row++
	d.ddCompress.SetBounds(lx, row)
	row += 2
	d.destLabelY = row
	row++
	d.fDest.SetBounds(lx, row)
	d.btnBrowse.SetBounds(lx+d.fDest.Width()+3, row)
	row += 2
	for _, f := range []interface{ SetBounds(x, y int) }{d.fSchemas, d.fExSchemas, d.fTables, d.fExTables} {
		f.SetBounds(lx, row)
		row++
	}
	d.noteY = row
}

// drawStatus renders the status line, growing upward from the row above the
// separator into the rows the pattern note leaves free: pg_dump's errors and
// Validate's command line both run to several lines.
func (d *BackupDialog) drawStatus(s tcell.Screen) {
	st := theme.StyleDialog()
	if d.statusErr {
		st = theme.StyleDialogError()
	}
	inner := d.InnerRect()
	w := inner.W - 2
	lines := wrapMessage(d.status, w, d.ButtonRowY()-1-(d.noteY+1))
	y := d.ButtonRowY() - 1 - len(lines)
	for i, ln := range lines {
		core.DrawTextClipped(s, inner.X+1, y+i, w, st, ln)
	}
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
	labels := d.progressButtons()
	d.DrawButtons(s, labels, min(d.btnFocus, len(labels)-1))
}
