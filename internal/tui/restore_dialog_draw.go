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
	if d.mode == restoreModeInspect {
		d.DrawBase(s)
		d.drawInspect(s)
		return
	}
	d.FormDialog.Draw(s)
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
	d.DrawButtonGroup(s)
}
