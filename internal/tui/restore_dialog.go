package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/widgets"
)

// RestoreDialog is Restore Database (Object Explorer, a database or the
// Databases folder): gossms's dialog (1613e24866d7, restore_dialog.go) — an
// option form, Analyze's view of the backup, then an in-place progress view
// of the restore run as a Background Task, whose Hide leaves it running —
// over the local pg_restore (internal/dump, P13.4) instead of a server-side
// RESTORE. What PostgreSQL changes: the backup is a pg_dump archive on this
// machine, read with pg_restore --list rather than from msdb's history; the
// target is a database pg_restore connects to (created first when it does
// not exist), or with --create the archive's own, created as dumped; there
// is no recovery state, file relocation or point in time — pg_restore's
// clean, single-transaction, jobs, owner and privilege choices instead.
type RestoreDialog struct {
	dialogs.ModalDialog
	app *App
	sc  *db.ServerConn

	mode int

	fFile      *widgets.InputField
	btnBrowse  *widgets.Button
	btnHistory *widgets.Button
	fTarget    *widgets.InputField
	cbCreate   *widgets.CheckBox
	cbClean    *widgets.CheckBox
	cbIfExists *widgets.CheckBox
	cbSingleTx *widgets.CheckBox
	fJobs      *widgets.InputField
	cbNoOwner  *widgets.CheckBox
	cbNoPriv   *widgets.CheckBox

	// ring is the form's focus ring over focusable and restoreFormButtons;
	// the inspect and progress views drive btnFocus instead.
	ring      dialogs.FieldRing
	focusable []focusable
	btnFocus  int

	status    string
	statusErr bool

	// fileLabelY, serverRowY and lastRowY are rows layoutForm computes for
	// Draw: lastRowY is the form's last, above which the status cannot grow.
	fileLabelY, serverRowY, lastRowY int

	// lastAutoTarget is the target name the dialog filled in itself (the
	// database it opened on, then an analyzed archive's), so it replaces only
	// an unedited field (gossms's rule). savedTarget is the field's value
	// while --create shows the archive's name in its place.
	lastAutoTarget string
	savedTarget    string

	// toolRun is the search for pg_restore; infoRun Analyze's listing;
	// checkRun Start's listing and database check. Each is superseded by the
	// next of its kind and abandoned by show and Hide.
	toolRun, infoRun, checkRun latest
	// pgRestore is the client found, nil while looking or when none can
	// restore into the server; toolErr says why not, nil while looking.
	pgRestore *dump.Client
	toolErr   error

	// archive is the archive Analyze read, for the inspect view and the
	// --create target's name, nil until then; it stands for the file field
	// while archive.Path is what the field names.
	archive *dump.Archive

	// findPgRestore, listArchive, runRestore and createDatabase are the
	// search, pg_restore --list, the run and CREATE DATABASE: fakes in tests.
	findPgRestore  func(ctx context.Context, dir string) (*dump.Client, error)
	listArchive    func(ctx context.Context, c *dump.Client, path string) (*dump.Archive, error)
	runRestore     func(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.RestoreOptions) (*dump.RestoreResult, error)
	createDatabase func(ctx context.Context, sc *db.ServerConn, name string) error

	// task is the running (or finished) restore the progress view renders,
	// its display strings frozen at start; taskResult is its result once it
	// succeeded.
	task       *Task
	taskTarget string
	taskSource string
	taskResult *dump.RestoreResult
}

// RestoreDialog modes: the option form, the archive view Analyze switches
// to, and the progress view once the restore is running.
const (
	restoreModeForm = iota
	restoreModeInspect
	restoreModeProgress
)

// The dialog's geometry: 24 rows fit an 80×24 terminal, as Backup's.
const (
	restoreDialogW = 76
	restoreDialogH = 24
	restoreLabelW  = 18 // "Target database: " and a space
)

// The button rows. Enter from a field presses Analyze, as in gossms.
var (
	restoreFormButtons    = []string{"Analyze", "Validate", "Start Restore", "Cancel"}
	restoreInspectButtons = []string{"Restore", "Back"}
)

// NewRestoreDialog creates the dialog; its widgets are built per show.
func NewRestoreDialog(app *App) *RestoreDialog {
	d := &RestoreDialog{app: app, findPgRestore: findPgRestore, listArchive: listArchive,
		runRestore: runRestore, createDatabase: createRestoreDatabase}
	d.InitModal("Restore Database", restoreDialogW, restoreDialogH)
	d.ring = dialogs.FieldRing{
		Fields:  func() []focusable { return d.focusable },
		Buttons: func() []string { return restoreFormButtons },
		Press:   func(btn int) { d.btnFocus = btn; d.doFormButton() },
		Dismiss: d.Hide,
	}
	return d
}

// showRestoreDialog opens Restore Database on sc, its target dbName ("" from
// the Databases folder: the analyzed archive's, or typed).
func (a *App) showRestoreDialog(sc *db.ServerConn, dbName string) {
	if sc != nil && sc.IsEntra() {
		// pg_restore would need the Entra token as its password.
		a.setStatus(entraUnsupportedMessage)
		return
	}
	if !a.requireConn(sc) {
		return
	}
	a.restoreDialog().show(sc, dbName)
}

// show resets the dialog to a fresh form for sc and dbName and displays it.
// The pg_restore client arrives asynchronously.
func (d *RestoreDialog) show(sc *db.ServerConn, dbName string) {
	d.sc = sc
	d.mode = restoreModeForm
	d.btnFocus = 0
	d.task, d.taskResult = nil, nil
	d.pgRestore, d.toolErr = nil, nil
	d.archive = nil
	d.abandonLoads()
	d.SetTitle("Restore Database")

	d.btnBrowse = widgets.NewButton("Browse", d.browseFile)
	d.btnHistory = widgets.NewButton("History", d.pickFromHistory)
	d.fFile = widgets.NewInputField("", restoreDialogW-2-2-2-1-d.btnBrowse.Width()-1-d.btnHistory.Width(), false)
	d.fTarget = widgets.NewInputField(restoreLabel("Target database:"), 40, false)
	d.cbCreate = widgets.NewCheckBox("Create the database as dumped (--create)")
	d.cbClean = widgets.NewCheckBox("Drop objects before recreating them (--clean)")
	d.cbIfExists = widgets.NewCheckBox("Only those that exist (--if-exists)")
	d.cbSingleTx = widgets.NewCheckBox("Single transaction (--single-transaction)")
	d.fJobs = widgets.NewInputField("Jobs: ", backupJobsWidth, false)
	d.fJobs.SetInputKind(widgets.InputDigits)
	d.fJobs.SetValue("1")
	d.cbNoOwner = widgets.NewCheckBox("Skip ownership: objects owned by you (--no-owner)")
	d.cbNoPriv = widgets.NewCheckBox("Skip privileges (--no-privileges)")
	d.focusable = []focusable{
		d.fFile, d.btnBrowse, d.btnHistory, d.fTarget, d.cbCreate, d.cbClean, d.cbIfExists, d.cbSingleTx, d.fJobs,
		d.cbNoOwner, d.cbNoPriv,
	}
	d.lastAutoTarget, d.savedTarget = dbName, ""
	d.fTarget.SetValue(dbName)
	d.applyRules()
	d.setStatusMsg("Looking for pg_restore...", false)

	d.ring.Reset()
	d.ModalDialog.Show()
	d.layoutForm()
	d.loadClient()
}

// restoreLabel pads a control label to the shared label column.
func restoreLabel(s string) string {
	return s + strings.Repeat(" ", max(restoreLabelW-core.DisplayWidth(s), 0))
}

// Hide closes the dialog and abandons its loads. A running restore is a
// Task, not a load, and carries on.
func (d *RestoreDialog) Hide() {
	d.abandonLoads()
	d.ModalDialog.Hide()
}

func (d *RestoreDialog) abandonLoads() {
	for _, l := range []*latest{&d.toolRun, &d.infoRun, &d.checkRun} {
		l.Abandon()
	}
}

func (d *RestoreDialog) setStatusMsg(msg string, isErr bool) {
	d.status, d.statusErr = msg, isErr
}

// restingStatus is the status line when nothing has gone wrong: the client
// the restore will run, or why there is none.
func (d *RestoreDialog) restingStatus() (string, bool) {
	switch {
	case d.toolErr != nil:
		return d.toolErr.Error(), true
	case d.pgRestore == nil:
		return "Looking for pg_restore...", false
	}
	return "Ready: " + d.pgRestore.String() + " (" + d.pgRestore.Path + ")", false
}

// refreshRestingStatus re-renders the resting status after a change. An
// error or Validate's command line is left alone: the user asked for it.
func (d *RestoreDialog) refreshRestingStatus() {
	if !d.statusErr && !strings.HasPrefix(d.status, backupValidPrefix) {
		d.setStatusMsg(d.restingStatus())
	}
}

// analyzed is the archive Analyze read when it is still the file the form
// names, else nil.
func (d *RestoreDialog) analyzed() *dump.Archive {
	if d.archive != nil && d.archive.Path == dump.ArchivePath(d.fFile.Value()) {
		return d.archive
	}
	return nil
}

// autoFillTarget sets the target field to name unless the user has typed
// their own (gossms's autoFillTarget).
func (d *RestoreDialog) autoFillTarget(name string) {
	if d.cbCreate.Checked() {
		return
	}
	if strings.TrimSpace(d.fTarget.Value()) == "" || d.fTarget.Value() == d.lastAutoTarget {
		d.lastAutoTarget = name
		d.fTarget.SetValue(name)
	}
}

// applyRules greys what the choices rule out, pg_restore's own refusals:
// --if-exists without --clean; one transaction with --create, with parallel
// jobs, or where this pg_restore cannot (dump.Client.SingleTransactionError);
// jobs inside one transaction. --create's target is the archive's own
// database, so the field shows its name, greyed, and gets the typed one
// back after.
func (d *RestoreDialog) applyRules() {
	clean, create := d.cbClean.Checked(), d.cbCreate.Checked()
	if !clean {
		d.cbIfExists.SetChecked(false)
	}
	d.cbIfExists.SetEnabled(clean)

	txOK := !create
	if d.pgRestore != nil && d.pgRestore.SingleTransactionError(d.sc.Server.Version()) != nil {
		txOK = false
	}
	if !txOK {
		d.cbSingleTx.SetChecked(false)
	}
	d.cbSingleTx.SetEnabled(txOK)
	if d.cbSingleTx.Checked() {
		d.fJobs.SetValue("1")
	}
	d.fJobs.SetEnabled(!d.cbSingleTx.Checked())

	switch {
	case create && d.fTarget.Enabled():
		d.savedTarget = d.fTarget.Value()
		d.fTarget.SetEnabled(false)
	case !create && !d.fTarget.Enabled():
		d.fTarget.SetValue(d.savedTarget)
		d.fTarget.SetEnabled(true)
	}
	if create {
		name := ""
		if a := d.analyzed(); a != nil {
			name = a.Database
		}
		d.fTarget.SetValue(name)
	}
}

// syncForm follows every input: the rules, and the resting status.
func (d *RestoreDialog) syncForm() {
	if d.mode != restoreModeForm {
		return
	}
	d.applyRules()
	d.refreshRestingStatus()
}

// loadClient looks for pg_restore off the UI goroutine (Options' client
// tools directory, else PATH and the usual install directories) and checks
// it can restore into the server.
func (d *RestoreDialog) loadClient() {
	app, find, server, dir := d.app, d.findPgRestore, d.sc.Server.Version(), d.app.cfg.ClientToolsDir
	ctx, tok := d.toolRun.BeginTimeout(context.Background(), genScriptsProbeTimeout)
	app.safego("looking for pg_restore", func() {
		c, err := find(ctx, dir)
		if err == nil {
			err = c.CheckServer(server)
		}
		app.postAndWake(func() {
			if !d.toolRun.Done(tok) || !d.Visible() {
				return
			}
			if err != nil {
				d.pgRestore, d.toolErr = nil, err
			} else {
				d.pgRestore, d.toolErr = c, nil
			}
			d.applyRules()
			if !d.statusErr && d.status == "Looking for pg_restore..." {
				d.setStatusMsg(d.restingStatus())
			}
		})
	})
}

// findPgRestore is the dialog's search: dump.Find for pg_restore.
func findPgRestore(ctx context.Context, dir string) (*dump.Client, error) {
	return dump.Find(ctx, dump.PgRestore, dir)
}

// listArchive is Analyze's and Start's read of the archive.
func listArchive(ctx context.Context, c *dump.Client, path string) (*dump.Archive, error) {
	return c.List(ctx, path)
}

// runRestore is the restore's run, on the connection's own options.
func runRestore(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.RestoreOptions) (*dump.RestoreResult, error) {
	if sc.IsEntra() {
		return nil, errors.New(entraUnsupportedMessage)
	}
	co, err := db.ToOptions(sc.Opts, db.RoleExplorer)
	if err != nil {
		return nil, err
	}
	return c.Restore(ctx, co, sc.Server.Version(), dbName, o)
}

// createRestoreDatabase creates the missing target from template0, as
// pg_restore's documentation has it: template1's own additions would
// collide with the archive's objects. Encoding and locale are the server's
// defaults; --create is what keeps the dumped database's.
func createRestoreDatabase(ctx context.Context, sc *db.ServerConn, name string) error {
	_, err := sc.Server.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name, Template: "template0"})
	return err
}

// FocusClipboardTargetAt implements core.ClipboardFocuser: a right-click on
// one of the form's text fields focuses it. The other views have none.
func (d *RestoreDialog) FocusClipboardTargetAt(x, y int) bool {
	if d.mode != restoreModeForm {
		return false
	}
	return d.ring.FocusClipboardTargetAt(x, y)
}

// FocusedClipboardTarget implements core.ClipboardHost: the focused text
// field of the form; nil in the other views.
func (d *RestoreDialog) FocusedClipboardTarget() core.ClipboardTarget {
	if d.mode != restoreModeForm {
		return nil
	}
	return d.ring.FocusedClipboardTarget()
}
