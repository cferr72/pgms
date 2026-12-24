package tui

import (
	"os"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
)

// BackupHistoryDialog is Backup History (P13.6): the backups pgMS ran, from
// the local history beside config.json (config.Backups) — PostgreSQL keeps
// none of pg_dump's runs, where SQL Server keeps msdb's backupset, which
// gossms's View Backup History (1613e24866d7, app_show_properties.go) opens
// a query on and its Restore dialog's Backup History source lists. One list
// serves both here: a database's menu's View Backup History, whose Restore...
// opens Restore Database on the archive, and the Restore dialog's History,
// whose Restore... puts the archive in its form.
type BackupHistoryDialog struct {
	*dialogs.ListDialog

	// rows is the snapshot the list shows, newest first; missing marks a
	// row whose file or folder is gone, read once at Show.
	rows    []config.BackupRecord
	missing []bool
	// here is the cluster listed: a row taken at another address says which.
	here config.Cluster
	// cols is what a row shows after its size.
	cols historyCols
	// pick takes the row Restore... was pressed on.
	pick func(config.BackupRecord)
}

// historyCols is what a Backup History row shows after its size: what
// tells its rows apart.
type historyCols int

const (
	// historyPath is the path alone: one database's list.
	historyPath historyCols = iota
	// historyDBPath is the database ("(globals)" for pg_dumpall's) and the
	// path: one cluster's list.
	historyDBPath
	// historyDBServer is the database and its cluster, no path: the Restore
	// dialog's list spans every cluster, and the path is the form's once
	// picked.
	historyDBServer
)

// historyOriginW is the column historyPath's rows taken at another address
// name it in.
const historyOriginW = 18

// historyDBW is the database column of historyDBPath.
const historyDBW = 18

// backupHistoryDialogW fits an 80-column terminal.
const backupHistoryDialogW = 78

// NewBackupHistoryDialog creates the dialog; Show fills it.
func NewBackupHistoryDialog(*App) *BackupHistoryDialog {
	d := new(BackupHistoryDialog)
	d.ListDialog = dialogs.NewListDialog(dialogs.ListDialogSpec{
		Title: "Backup History", W: backupHistoryDialogW, H: 18,
		Buttons: []string{"Restore...", "Close"},
		Empty:   "(no backups run by pgMS on this machine)",
		Count:   func() int { return len(d.rows) },
		Item:    d.item,
		OnButton: func(_, sel int) bool {
			if sel < 0 || sel >= len(d.rows) || d.pick == nil {
				return false
			}
			r, pick := d.rows[sel], d.pick
			d.Hide()
			pick(r)
			return false
		},
	})
	return d
}

// show lists rows, here's backups, under title; Restore... hands the selected one to pick.
func (d *BackupHistoryDialog) show(title string, rows []config.BackupRecord, here config.Cluster, cols historyCols, pick func(config.BackupRecord)) {
	d.rows, d.here, d.cols, d.pick = rows, here, cols, pick
	d.missing = make([]bool, len(rows))
	for i, r := range rows {
		_, err := os.Stat(r.Path)
		d.missing[i] = err != nil
	}
	d.SetTitle(title)
	d.ListDialog.Show()
}

// item is row i: when it finished, the format, the size — "missing" for a
// file since moved or deleted — then what cols names, a path with its head
// clipped. A backup taken at another address than here's names it: before the
// path, or in its place where the database is shown too.
func (d *BackupHistoryDialog) item(i int) string {
	r := d.rows[i]
	size := core.FormatBytes(r.Bytes)
	if d.missing[i] {
		size = "missing"
	}
	s := r.Finished.Local().Format("2006-01-02 15:04") + "  " + core.PadRight(r.Format, 9) + " " +
		core.PadRight(size, 9) + " "
	origin := r.Origin(d.here)
	switch d.cols {
	case historyPath:
		if origin != "" {
			s += core.PadRight(core.Truncate("@ "+origin, historyOriginW), historyOriginW) + " "
		}
	case historyDBServer:
		return s + core.Truncate(r.Database+" @ "+r.ServerLabel, backupHistoryTextW-core.DisplayWidth(s))
	case historyDBPath:
		name := r.Database
		if r.Kind == config.BackupKindGlobals {
			name = "(globals)"
		}
		if origin != "" {
			return s + core.Truncate(name+" @ "+origin, backupHistoryTextW-core.DisplayWidth(s))
		}
		s += core.PadRight(core.Truncate(name, historyDBW), historyDBW) + " "
	}
	// Clipped from the left: the file's name is what tells two apart.
	return s + core.TruncateLeft(r.Path, max(backupHistoryTextW-core.DisplayWidth(s), 8))
}

// backupHistoryTextW is the columns a row's text gets: the dialog's width
// less its border and the list's margins.
const backupHistoryTextW = backupHistoryDialogW - 4

// showBackupHistoryFor is a database's View Backup History: its backups on
// this cluster, Restore... opening Restore Database on one, into dbName.
func (a *App) showBackupHistoryFor(sc *db.ServerConn, dbName string) {
	cluster := sc.Cluster()
	rows := config.Backups().For(cluster, config.BackupKindDatabase, dbName)
	a.backupHistoryDialog().show("Backup History - "+dbName, rows, cluster, historyPath, a.restoreFromHistory(sc))
}

// showServerBackupHistory is a server's View Backup History: every backup on
// the cluster, its globals' included, which no database lists.
func (a *App) showServerBackupHistory(sc *db.ServerConn) {
	cluster := sc.Cluster()
	var rows []config.BackupRecord
	for _, r := range config.Backups().All() {
		if r.Of(cluster) {
			rows = append(rows, r)
		}
	}
	a.backupHistoryDialog().show("Backup History - "+sc.Address(), rows, cluster, historyDBPath, a.restoreFromHistory(sc))
}

// restoreFromHistory is View Backup History's Restore...: Restore Database
// on sc with the archive, into the database dumped. A plain script or
// globals is refused there, with where to run it.
func (a *App) restoreFromHistory(sc *db.ServerConn) func(config.BackupRecord) {
	return func(r config.BackupRecord) {
		a.showRestoreDialog(sc, r.Database)
		if d := a.restoreDialog(); d.Visible() {
			d.useArchive(r.Path, "")
		}
	}
}

// restorableBackups is the Restore dialog's History: every archive pgMS
// wrote that pg_restore reads, on any cluster — a dump is often restored
// somewhere other than where it was taken.
func restorableBackups() []config.BackupRecord {
	var out []config.BackupRecord
	for _, r := range config.Backups().All() {
		if r.Restorable() {
			out = append(out, r)
		}
	}
	return out
}
