package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/loop"
	"github.com/radix29/tuikit/widgets"
)

// BackupDialog is Back Up Database (Object Explorer, a database or the
// Databases folder): gossms's dialog (1613e24866d7, backup_dialog.go) — an
// option form, then an in-place progress view of the backup run as a
// Background Task, whose Hide leaves it running — over the local pg_dump
// (internal/dump, P13.3) instead of a server-side BACKUP. What PostgreSQL
// changes: the destination is on this machine, not the server; the backup
// type is pg_dump's format and contents; there is no verify, checksum or
// copy-only; and a dump can be limited to schemas and tables.
type BackupDialog struct {
	dialogs.ModalDialog
	app *App
	sc  *db.ServerConn

	mode int

	ddDatabase *widgets.DropDown
	ddFormat   *widgets.DropDown // dump.Format order
	fJobs      *widgets.InputField
	ddContents *widgets.DropDown // dump.Contents order
	ddCompress *widgets.DropDown // backupCompressions order
	fDest      *widgets.InputField
	btnBrowse  *widgets.Button
	fSchemas   *widgets.InputField
	fExSchemas *widgets.InputField
	fTables    *widgets.InputField
	fExTables  *widgets.InputField

	// ring is the form's focus ring over focusable and backupFormButtons; the
	// progress view, a mode of its own, drives btnFocus instead.
	ring      dialogs.FieldRing
	focusable []focusable
	btnFocus  int

	status    string
	statusErr bool

	// destLabelY, serverRowY and noteY are rows layoutForm computes for Draw.
	destLabelY, serverRowY, noteY int

	// lastAutoDest is the destination the dialog last generated; a change of
	// database, format or compression regenerates the field only while it
	// still holds that (the user has not typed or browsed one). prevDB,
	// prevFormat and prevCompress detect those changes.
	lastAutoDest string
	prevDB       string
	prevFormat   int
	prevCompress int
	// confirmedDest is a destination whose overwrite the file dialog has
	// already confirmed, so Start Backup does not ask twice.
	confirmedDest string
	// lastDir is the folder of the last backup started this session, where
	// the next generated destination goes (backupDir).
	lastDir string

	// dbListRun is the Database dropdown's fetch and toolRun the search for
	// pg_dump; both superseded by each showing and abandoned by Hide.
	dbListRun latest
	toolRun   latest
	// pgDump is the client found, nil while looking or when none can dump
	// the server; toolErr says why not, nil while looking.
	pgDump  *dump.Client
	toolErr error

	// findPgDump and runDump are the search and the run: findPgDump and
	// runDump, fakes in tests.
	findPgDump func(ctx context.Context, dir string) (*dump.Client, error)
	runDump    func(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.DumpOptions) (*dump.DumpResult, error)

	// now stamps the generated destination; nil is time.Now.
	now func() time.Time

	// task is the running (or finished) backup the progress view renders,
	// its display strings frozen at start; taskResult is its result once it
	// succeeded.
	task       *Task
	taskDB     string
	taskFormat string
	taskDest   string
	taskResult *dump.DumpResult
}

// BackupDialog modes: the option form, then the progress view once the
// backup is running.
const (
	backupModeForm = iota
	backupModeProgress
)

// The dialog's geometry: 24 rows fit an 80×24 terminal.
const (
	backupDialogW   = 76
	backupDialogH   = 24
	backupDDWidth   = 26
	backupLabelW    = 18 // "Exclude schemas: ", the longest label, and a space
	backupJobsWidth = 3
)

// backupFormButtons is the form's button row; Start Backup is Enter's from a
// field.
var backupFormButtons = []string{"Start Backup", "Validate", "Cancel"}

// The dropdowns' entries: backupFormats in dump.Format order, backupContents
// in dump.Contents order, backupCompressions' labels beside the dump.Compress
// value each passes.
var (
	backupFormats = []string{"Custom (pg_restore)", "Directory (pg_restore)", "Tar (pg_restore)",
		"Plain SQL (psql)"}
	backupContents     = []string{"Schema and data", "Schema only", "Data only"}
	backupCompressions = []struct{ label, value string }{
		{"Default", dump.CompressDefault},
		{"None", dump.CompressNone},
		{"gzip", dump.CompressGzip},
		{"lz4", dump.CompressLZ4},
		{"zstd", dump.CompressZstd},
	}
)

// backupLabel pads a control label to the shared label column.
func backupLabel(s string) string {
	return s + strings.Repeat(" ", max(backupLabelW-core.DisplayWidth(s), 0))
}

// NewBackupDialog creates the dialog; its widgets are built per show.
func NewBackupDialog(app *App) *BackupDialog {
	d := &BackupDialog{app: app, findPgDump: findPgDump, runDump: runDump}
	d.InitModal("Back Up Database", backupDialogW, backupDialogH)
	d.ring = dialogs.FieldRing{
		Fields:  func() []focusable { return d.focusable },
		Buttons: func() []string { return backupFormButtons },
		Press:   func(btn int) { d.btnFocus = btn; d.doFormButton() },
		Dismiss: d.Hide,
	}
	return d
}

// showBackupDialog opens Back Up Database on sc, with dbName selected ("" from
// the Databases folder: the list's first).
func (a *App) showBackupDialog(sc *db.ServerConn, dbName string) {
	if sc != nil && sc.IsEntra() {
		// pg_dump would need the Entra token as its password.
		a.setStatus(entraUnsupportedMessage)
		return
	}
	if !a.requireConn(sc) {
		return
	}
	a.backupDialog().show(sc, dbName)
}

// show resets the dialog to a fresh form for sc and dbName and displays it.
// The database list and the pg_dump client arrive asynchronously.
func (d *BackupDialog) show(sc *db.ServerConn, dbName string) {
	d.sc = sc
	d.mode = backupModeForm
	d.btnFocus = 0
	d.task, d.taskResult = nil, nil
	d.pgDump, d.toolErr = nil, nil
	d.confirmedDest = ""
	d.SetTitle("Back Up Database")

	var items []string
	if dbName != "" {
		items = []string{dbName}
	}
	d.ddDatabase = widgets.NewDropDown(backupLabel("Database:"), items, 40)
	d.ddFormat = widgets.NewDropDown(backupLabel("Format:"), backupFormats, backupDDWidth)
	d.fJobs = widgets.NewInputField("Jobs: ", backupJobsWidth, false)
	d.fJobs.SetInputKind(widgets.InputDigits)
	d.fJobs.SetValue("1")
	d.ddContents = widgets.NewDropDown(backupLabel("Contents:"), backupContents, backupDDWidth)
	labels := make([]string, len(backupCompressions))
	for i, c := range backupCompressions {
		labels[i] = c.label
	}
	d.ddCompress = widgets.NewDropDown(backupLabel("Compression:"), labels, backupDDWidth)
	d.btnBrowse = widgets.NewButton("Browse", d.browseDest)
	d.fDest = widgets.NewInputField("", backupDialogW-2-2-2-1-d.btnBrowse.Width(), false)
	pattern := func(label string) *widgets.InputField {
		// border, margins, brackets: the field ends a column short of the border.
		return widgets.NewInputField(backupLabel(label), backupDialogW-2-2-2-1-backupLabelW, false)
	}
	d.fSchemas = pattern("Include schemas:")
	d.fExSchemas = pattern("Exclude schemas:")
	d.fTables = pattern("Include tables:")
	d.fExTables = pattern("Exclude tables:")
	d.focusable = []focusable{
		d.ddDatabase, d.ddFormat, d.fJobs, d.ddContents, d.ddCompress, d.fDest, d.btnBrowse,
		d.fSchemas, d.fExSchemas, d.fTables, d.fExTables,
	}

	d.prevDB, d.prevFormat, d.prevCompress = d.ddDatabase.Value(), 0, 0
	d.lastAutoDest = d.autoDest()
	d.fDest.SetValue(d.lastAutoDest)
	d.applyFormatRules()
	d.setStatusMsg("Looking for pg_dump...", false)

	d.ring.Reset()
	d.ModalDialog.Show()
	d.layoutForm()
	d.loadDatabases()
	d.loadClient()
}

// Hide closes the dialog and abandons its loads. A running backup is a Task,
// not a load, and carries on.
func (d *BackupDialog) Hide() {
	d.dbListRun.Abandon()
	d.toolRun.Abandon()
	d.ModalDialog.Hide()
}

func (d *BackupDialog) setStatusMsg(msg string, isErr bool) {
	d.status, d.statusErr = msg, isErr
}

// restingStatus is the status line when nothing has gone wrong: the client
// the backup will run, or why there is none.
func (d *BackupDialog) restingStatus() (string, bool) {
	switch {
	case d.toolErr != nil:
		return d.toolErr.Error(), true
	case d.pgDump == nil:
		return "Looking for pg_dump...", false
	}
	return "Ready: " + d.pgDump.String() + " (" + d.pgDump.Path + ")", false
}

// refreshRestingStatus re-renders the resting status after a change. An
// error or Validate's command line is left alone: the user asked for it.
func (d *BackupDialog) refreshRestingStatus() {
	if !d.statusErr && !strings.HasPrefix(d.status, backupValidPrefix) {
		d.setStatusMsg(d.restingStatus())
	}
}

// autoDest is the destination generated for the current choices:
// "<db>_<yyyymmdd_hhmmss>" in the last backup's folder (backupDir: this
// session's, the history's, else the home directory), with the format's extension — and, for a compressed plain
// script, the compression's.
func (d *BackupDialog) autoDest() string {
	dbName := d.ddDatabase.Value()
	if dbName == "" {
		return ""
	}
	now := time.Now
	if d.now != nil {
		now = d.now
	}
	format := dump.Format(d.ddFormat.Selected())
	name := core.SafeFileName(dbName) + "_" + now().Format("20060102_150405") + format.Ext()
	if format == dump.FormatPlain {
		switch backupCompressions[d.ddCompress.Selected()].value {
		case dump.CompressGzip:
			name += ".gz"
		case dump.CompressLZ4:
			name += ".lz4"
		case dump.CompressZstd:
			name += ".zst"
		}
	}
	return filepath.Join(backupDir(d.lastDir, config.BackupKindDatabase), name)
}

// applyFormatRules greys what the format cannot take: Jobs outside the
// directory format (pg_dump runs in parallel there alone), Compression for
// tar (never compressed; the selection falls back to Default).
func (d *BackupDialog) applyFormatRules() {
	format := dump.Format(d.ddFormat.Selected())
	d.fJobs.SetEnabled(format == dump.FormatDirectory)
	tar := format == dump.FormatTar
	if tar {
		d.ddCompress.SetSelected(0)
	}
	d.ddCompress.SetEnabled(!tar)
}

// syncForm follows every input: the format's rules, then the destination
// regenerated after a change of database, format or compression unless the
// user has set it themselves.
func (d *BackupDialog) syncForm() {
	if d.mode != backupModeForm {
		return
	}
	d.applyFormatRules()
	db, format, comp := d.ddDatabase.Value(), d.ddFormat.Selected(), d.ddCompress.Selected()
	if db != d.prevDB || format != d.prevFormat || comp != d.prevCompress {
		d.prevDB, d.prevFormat, d.prevCompress = db, format, comp
		if strings.TrimSpace(d.fDest.Value()) == "" || d.fDest.Value() == d.lastAutoDest {
			d.lastAutoDest = d.autoDest()
			d.fDest.SetValue(d.lastAutoDest)
		}
		d.refreshRestingStatus()
	}
}

// backupDatabases is the Database dropdown's list: every database a session
// can be opened on — not template0, nor one closed to connections, nor one a
// failed DROP DATABASE left invalid (IsInvalid), which pg_dump cannot
// reach.
func backupDatabases(dbs []*pgmo.Database) []string {
	var names []string
	for _, x := range dbs {
		if x.AllowConnections && !x.IsInvalid() {
			names = append(names, x.Name)
		}
	}
	return names
}

// loadDatabases fetches the database list in the background and swaps it into
// the Database dropdown, keeping the selection — at the front when the list
// lacks it, rather than silently retargeting the dialog (gossms's rule).
func (d *BackupDialog) loadDatabases() {
	app, sc := d.app, d.sc
	ctx, seq := d.dbListRun.BeginTimeout(sc.Server.Context(), childFetchTimeout)
	app.safego("loading the backup database list", func() {
		dbs, err := sc.Server.Databases(ctx, pgmo.ObjectFilter{})
		app.postAndWake(func() {
			if !d.dbListRun.Done(seq) || !d.Visible() || d.mode != backupModeForm {
				return
			}
			if err != nil {
				d.setStatusMsg(fmt.Sprintf("Load databases: %v", err), true)
				return
			}
			d.setDatabaseItems(backupDatabases(dbs))
		})
	})
}

// setDatabaseItems replaces the Database dropdown's entries, keeping the
// selection.
func (d *BackupDialog) setDatabaseItems(names []string) {
	cur := d.ddDatabase.Value()
	if cur != "" && !slices.Contains(names, cur) {
		names = append([]string{cur}, names...)
	}
	d.ddDatabase.SetItems(names)
	d.ddDatabase.SetSelected(max(slices.Index(names, cur), 0))
	d.syncForm()
}

// loadClient looks for pg_dump off the UI goroutine (Options' client tools
// directory, else PATH and the usual install directories) and checks it can
// dump the server.
func (d *BackupDialog) loadClient() {
	app, find, server, dir := d.app, d.findPgDump, d.sc.Server.Version(), d.app.cfg.ClientToolsDir
	ctx, tok := d.toolRun.BeginTimeout(context.Background(), genScriptsProbeTimeout)
	app.safego("looking for pg_dump", func() {
		c, err := find(ctx, dir)
		if err == nil {
			err = c.CheckServer(server)
		}
		app.postAndWake(func() {
			if !d.toolRun.Done(tok) || !d.Visible() || d.mode != backupModeForm {
				return
			}
			if err != nil {
				d.pgDump, d.toolErr = nil, err
			} else {
				d.pgDump, d.toolErr = c, nil
			}
			if d.isLookingStatus() {
				d.setStatusMsg(d.restingStatus())
			}
		})
	})
}

// isLookingStatus reports whether the status line still says the search is
// on, which its result replaces.
func (d *BackupDialog) isLookingStatus() bool {
	return !d.statusErr && d.status == "Looking for pg_dump..."
}

// runDump is the backup's run, on the connection's own options.
func runDump(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.DumpOptions) (*dump.DumpResult, error) {
	if sc.IsEntra() {
		return nil, errors.New(entraUnsupportedMessage)
	}
	co, err := db.ToOptions(sc.Opts, db.RoleExplorer)
	if err != nil {
		return nil, err
	}
	return c.Dump(ctx, co, sc.Server.Version(), dbName, o)
}

// openDropDown is whichever dropdown has its list open, or nil.
func (d *BackupDialog) openDropDown() *widgets.DropDown {
	dd, _ := core.OpenOverlay(d.ddDatabase, d.ddFormat, d.ddContents, d.ddCompress)
	return dd
}

// FocusClipboardTargetAt implements core.ClipboardFocuser: a right-click on
// one of the form's text fields focuses it. The progress view has none.
func (d *BackupDialog) FocusClipboardTargetAt(x, y int) bool {
	if d.mode != backupModeForm {
		return false
	}
	return d.ring.FocusClipboardTargetAt(x, y)
}

// FocusedClipboardTarget implements core.ClipboardHost: the focused text
// field of the form; nil in the progress view.
func (d *BackupDialog) FocusedClipboardTarget() core.ClipboardTarget {
	if d.mode != backupModeForm {
		return nil
	}
	return d.ring.FocusedClipboardTarget()
}

// backupRepair finishes a task whose run panicked (safegoRepair): only
// tasks.Finish ends it, and one left running is counted for the session.
func (a *App) backupRepair(task *Task) func() {
	return func() { a.tasks.Finish(task, loop.ErrTaskPanicked) }
}
