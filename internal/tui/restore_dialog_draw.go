package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/theme"
)

// Draw renders whichever mode the dialog is in.
func (d *RestoreDialog) Draw(s tcell.Screen) {
	if !d.Visible() {
		return
	}
	d.DrawBase(s)
	switch d.mode {
	case restoreModeInspect:
		d.drawInspect(s)
		return
	case restoreModeProgress:
		d.drawProgress(s)
		return
	}
	d.layoutForm()

	st := theme.StyleDialog()
	inner := d.InnerRect()
	lx := inner.X + 1
	core.DrawTextClipped(s, lx, d.serverRowY, inner.W-2, st, restoreLabel("Server:")+d.sc.Label())
	core.DrawText(s, lx, d.fileLabelY, st, "Backup file or folder (on this machine):")
	for _, w := range []interface{ Draw(tcell.Screen) }{
		d.fFile, d.btnBrowse, d.btnHistory, d.fTarget, d.cbCreate, d.cbClean, d.cbIfExists, d.cbSingleTx, d.fJobs,
		d.cbNoOwner, d.cbNoPriv,
	} {
		w.Draw(s)
	}

	d.drawStatus(s)
	d.DrawSeparator(s)
	active := -1
	if d.ring.OnButtons() {
		active = d.ring.BtnFocus
	}
	d.DrawButtons(s, restoreFormButtons, active)
}

// layoutForm positions the form's widgets. Show runs it so hit-testing works
// before the first frame; Draw every frame, after a Relayout may have moved
// the dialog.
func (d *RestoreDialog) layoutForm() {
	inner := d.InnerRect()
	lx := inner.X + 1
	row := inner.Y + 1
	d.serverRowY = row
	row += 2
	d.fileLabelY = row
	row++
	d.fFile.SetBounds(lx, row)
	d.btnBrowse.SetBounds(lx+d.fFile.Width()+3, row)
	d.btnHistory.SetBounds(lx+d.fFile.Width()+3+d.btnBrowse.Width()+1, row)
	row += 2
	d.fTarget.SetBounds(lx, row)
	row += 2
	d.cbCreate.SetBounds(lx, row)
	row++
	d.cbClean.SetBounds(lx, row)
	row++
	d.cbIfExists.SetBounds(lx+4, row) // under --clean, which it qualifies
	row++
	d.cbSingleTx.SetBounds(lx, row)
	cb := d.cbSingleTx.Bounds()
	d.fJobs.SetBounds(cb.X+cb.W+3, row)
	row++
	d.cbNoOwner.SetBounds(lx, row)
	row++
	d.cbNoPriv.SetBounds(lx, row)
	d.lastRowY = row
}

// drawStatus renders the status line, growing upward from the row above the
// separator into the rows the form leaves free: pg_restore's errors and
// Validate's command line both run to several lines.
func (d *RestoreDialog) drawStatus(s tcell.Screen) {
	st := theme.StyleDialog()
	if d.statusErr {
		st = theme.StyleDialogError()
	}
	inner := d.InnerRect()
	w := inner.W - 2
	lines := wrapMessage(d.status, w, d.ButtonRowY()-1-(d.lastRowY+2))
	y := d.ButtonRowY() - 1 - len(lines)
	for i, ln := range lines {
		core.DrawTextClipped(s, inner.X+1, y+i, w, st, ln)
	}
}

// restoreFormatNames are the inspect view's names of an archive's format.
var restoreFormatNames = map[dump.Format]string{
	dump.FormatCustom: "Custom", dump.FormatDirectory: "Directory", dump.FormatTar: "Tar",
}

// drawInspect renders the Backup Information view: the archive's header and
// how many entries of each kind it holds (pg_restore --list), most first.
func (d *RestoreDialog) drawInspect(s tcell.Screen) {
	st, dim := theme.StyleDialog(), theme.StyleDialogDim()
	inner := d.InnerRect()
	lx, w := inner.X+1, inner.W-2
	a := d.archive
	row := inner.Y + 1
	if a == nil {
		return
	}
	for _, ln := range []string{
		"File        : " + a.Path,
		"Database    : " + a.Database,
		"Format      : " + restoreFormatNames[a.Format] + ", compression " + a.Compression,
		"Created     : " + a.Created,
		"Dumped from : PostgreSQL " + a.ServerVersion,
		"Dumped by   : pg_dump " + a.DumpedBy,
		fmt.Sprintf("Entries     : %d", len(a.Entries)),
	} {
		core.DrawTextClipped(s, lx, row, w, st, ln)
		row++
	}
	if server := int(d.sc.Server.Version()) / 10000; a.ServerMajor > server {
		// pg_restore does not refuse it; the newer server's syntax may fail.
		core.DrawTextClipped(s, lx, row, w, theme.StyleDialogError(), fmt.Sprintf(
			"Dumped from PostgreSQL %d into this %d: what is newer than %d may fail.",
			a.ServerMajor, server, server))
	}
	row += 2
	row = dialogs.DrawSectionHeading(s, lx, row, w, "Contents")
	// Three columns of "  12 TABLE DATA", by rows.
	const cols = 3
	colW := w / cols
	kinds := a.Kinds()
	maxRows := d.ButtonRowY() - 1 - row
	for i, k := range kinds {
		r, c := i/cols, i%cols
		if r >= maxRows {
			break
		}
		if r == maxRows-1 && c == cols-1 && len(kinds) > maxRows*cols {
			core.DrawTextClipped(s, lx+c*colW, row+r, colW-1, dim,
				fmt.Sprintf("... %d more kinds", len(kinds)-i))
			break
		}
		core.DrawTextClipped(s, lx+c*colW, row+r, colW-1, st,
			fmt.Sprintf("%5d %s", k.Count, strings.ToLower(k.Kind)))
	}
	d.DrawSeparator(s)
	d.DrawButtons(s, restoreInspectButtons, d.btnFocus)
}

// drawProgress renders the progress view from the running or finished task.
func (d *RestoreDialog) drawProgress(s tcell.Screen) {
	dialogs.DrawTaskProgress(s, d.InnerRect(), d.ButtonRowY()-1, d.task, dialogs.TaskProgressView{
		Header: []string{
			"Database : " + d.taskTarget,
			"Source   : " + d.taskSource,
		},
		Message: taskProgressMessage("Restore", d.restoreDoneMessage),
	})
	if d.task == nil {
		return
	}
	d.DrawSeparator(s)
	labels := d.progressButtons()
	d.DrawButtons(s, labels, min(d.btnFocus, len(labels)-1))
}
