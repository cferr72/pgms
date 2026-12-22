package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/widgets"
)

// GlobalsDialog is Back Up Globals (Object Explorer, a server): the
// cluster's roles and tablespaces through pg_dumpall --globals-only (P13.5),
// which a database's dump leaves out. No gossms counterpart — SQL Server's
// logins live in master, which its Back Up Database covers — so it is Back
// Up Database's dialog (backup_dialog.go) cut to what pg_dumpall's globals
// take: the form, Validate, and the in-place progress view of a Background
// Task (Hide, Cancel Backup, Close). The output is always an SQL script,
// replayed with psql.
type GlobalsDialog struct {
	*propsheet.FormDialog
	app *App
	sc  *db.ServerConn

	mode int

	ddContents     *widgets.DropDown
	contentsChoice *widgets.DropDownBinding[dump.Globals]
	cbNoPasswd     *widgets.CheckBox
	cbNoPriv       *widgets.CheckBox
	fDest          *widgets.InputField
	btnBrowse      *widgets.Button
	status         string
	statusErr      bool

	// mustOmitPasswords is set when the connected role is known not to be
	// a superuser: pg_dumpall cannot read pg_authid for it, so the passwords
	// are left out and the box greyed.
	mustOmitPasswords bool

	// lastAutoDest, confirmedDest and lastDir are Back Up Database's: the
	// generated destination, one whose overwrite the file dialog confirmed,
	// the folder of the last backup started.
	lastAutoDest  string
	confirmedDest string
	lastDir       string

	toolRun   latest
	pgDumpAll *dump.Client
	toolErr   error

	// findPgDumpAll and runGlobals are the search and the run, fakes in
	// tests.
	findPgDumpAll func(ctx context.Context, dir string) (*dump.Client, error)
	runGlobals    func(ctx context.Context, c *dump.Client, sc *db.ServerConn, o dump.GlobalsOptions) (*dump.DumpResult, error)

	// now stamps the generated destination; nil is time.Now.
	now func() time.Time

	task         *Task
	taskContents string
	taskDest     string
	taskResult   *dump.DumpResult
}

// The dialog's geometry.
const (
	globalsDialogW = 76
	globalsDialogH = 21
)

// globalsContents are the Contents dropdown's choices, in the order listed.
var globalsContents = []dump.Globals{dump.GlobalsAll, dump.GlobalsRoles, dump.GlobalsTablespaces}

func globalsLabel(g dump.Globals) string {
	switch g {
	case dump.GlobalsRoles:
		return "Roles only"
	case dump.GlobalsTablespaces:
		return "Tablespaces only"
	default:
		return "Roles and tablespaces"
	}
}

// globalsNote is the line under the destination.
const globalsNote = "An SQL script for psql -f; with passwords it holds their hashes."

// globalsSuperuserNote replaces the passwords box's meaning when the role
// cannot read them.
const globalsSuperuserNote = "Only a superuser can read role passwords: they are left out."

// NewGlobalsDialog creates the dialog; its widgets are built per show.
func NewGlobalsDialog(app *App) *GlobalsDialog {
	d := &GlobalsDialog{app: app, findPgDumpAll: findPgDumpAll, runGlobals: runGlobals}
	d.FormDialog = propsheet.NewFormDialog("Back Up Globals", globalsDialogW, globalsDialogH, propsheet.NewForm(), nil)
	d.FooterRows = backupStatusRows
	d.OnCancel = d.Hide
	d.setFormButtons()
	return d
}

// setFormButtons is Back Up Database's.
func (d *GlobalsDialog) setFormButtons() {
	group := widgets.NewButtonGroup([]widgets.ButtonAction{
		{ID: "start", Label: "Start Backup", Run: d.startBackup},
		{ID: "validate", Label: "Validate", Run: d.validate},
		{ID: "cancel", Label: "Cancel", Run: d.Hide},
	})
	group.SetOptions(dialogs.ModalButtonOptions("start", d.Hide, d.FocusForm))
	d.SetButtonGroup(group)
}

// findPgDumpAll is the dialog's search for pg_dumpall.
func findPgDumpAll(ctx context.Context, dir string) (*dump.Client, error) {
	return dump.Find(ctx, dump.PgDumpAll, dir)
}

// runGlobals is the globals' run, on the connection's own options and its
// database.
func runGlobals(ctx context.Context, c *dump.Client, sc *db.ServerConn, o dump.GlobalsOptions) (*dump.DumpResult, error) {
	if sc.IsEntra() {
		return nil, errors.New(entraUnsupportedMessage)
	}
	co, err := db.ToOptions(sc.Opts, db.RoleExplorer)
	if err != nil {
		return nil, err
	}
	return c.DumpGlobals(ctx, co, sc.Server.Version(), o)
}

// showGlobalsDialog opens Back Up Globals on sc. Ungated, like Back Up
// Database: what the role cannot read, pg_dumpall reports — but a role known
// not to be a superuser has the passwords left out.
func (a *App) showGlobalsDialog(sc *db.ServerConn) {
	if sc != nil && sc.IsEntra() {
		a.setStatus(entraUnsupportedMessage)
		return
	}
	if !a.requireConn(sc) {
		return
	}
	a.globalsDialog().show(sc)
}

// show resets the dialog to a fresh form for sc and displays it; the
// pg_dumpall client arrives asynchronously.
func (d *GlobalsDialog) show(sc *db.ServerConn) {
	d.sc = sc
	d.mode = backupModeForm
	d.setFormButtons()
	d.task, d.taskResult = nil, nil
	d.pgDumpAll, d.toolErr = nil, nil
	d.confirmedDest = ""
	d.SetTitle("Back Up Globals")

	d.ddContents = widgets.NewDropDown(backupLabel("Contents:"), nil, backupDDWidth)
	d.contentsChoice = widgets.BindDropDown(d.ddContents, globalsContents, globalsLabel)
	d.cbNoPasswd = widgets.NewCheckBox("Without role passwords (--no-role-passwords)")
	d.cbNoPriv = widgets.NewCheckBox("Without privileges (--no-privileges)")
	d.btnBrowse = widgets.NewButton("Browse", d.browseDest)
	d.fDest = widgets.NewInputField("", globalsDialogW, false)

	caps := sc.Capabilities()
	d.mustOmitPasswords = caps.Probed() && !caps.IsSuperuser()
	d.cbNoPasswd.SetChecked(d.mustOmitPasswords)
	d.lastAutoDest = d.autoDest()
	d.fDest.SetValue(d.lastAutoDest)
	d.applyRules()
	d.setStatusMsg("Looking for pg_dumpall...", false)

	d.setFormRows()
	d.FormDialog.Show()
	d.loadClient()
}

func (d *GlobalsDialog) setFormRows() {
	rows := []propsheet.Row{
		serverRow(d.sc),
		propsheet.Note(""),
		propsheet.NewFieldRow(d.ddContents),
		propsheet.Note(""),
		propsheet.NewFieldRow(d.cbNoPasswd),
	}
	if d.mustOmitPasswords {
		rows = append(rows, &styledLinesRow{lines: [][]textSpan{{
			{x: 4, style: theme.StyleDialogDim, text: globalsSuperuserNote},
		}}})
	}
	d.Form.SetRows(append(rows,
		propsheet.NewFieldRow(d.cbNoPriv),
		propsheet.Note(""),
		propsheet.Note("Destination (on this machine):"),
		pathRow(d.fDest, d.btnBrowse),
		propsheet.Note(""),
		propsheet.Note(globalsNote),
	)...)
}

// globals is the Contents choice.
func (d *GlobalsDialog) globals() dump.Globals {
	g, _ := d.contentsChoice.Selected()
	return g
}

// Hide closes the dialog and abandons the search. A running backup is a
// Task and carries on.
func (d *GlobalsDialog) Hide() {
	d.toolRun.Abandon()
	d.FormDialog.Hide()
}

func (d *GlobalsDialog) setStatusMsg(msg string, isErr bool) {
	d.status, d.statusErr = msg, isErr
}

// restingStatus is the status line when nothing has gone wrong.
func (d *GlobalsDialog) restingStatus() (string, bool) {
	switch {
	case d.toolErr != nil:
		return d.toolErr.Error(), true
	case d.pgDumpAll == nil:
		return "Looking for pg_dumpall...", false
	}
	return "Ready: " + d.pgDumpAll.String() + " (" + d.pgDumpAll.Path + ")", false
}

// autoDest is the destination generated: "<server>_globals_<stamp>.sql" in
// the last globals backup's folder (backupDir).
func (d *GlobalsDialog) autoDest() string {
	now := time.Now
	if d.now != nil {
		now = d.now
	}
	name := core.SafeFileName(d.sc.Address()+"_globals_"+now().Format("20060102_150405")) + ".sql"
	return filepath.Join(backupDir(d.lastDir, config.BackupKindGlobals), name)
}

// applyRules greys the passwords box for tablespaces alone, which have
// none, and for a role that cannot read them.
func (d *GlobalsDialog) applyRules() {
	if d.mustOmitPasswords {
		d.cbNoPasswd.SetChecked(true)
	}
	d.cbNoPasswd.SetEnabled(!d.mustOmitPasswords && d.globals() != dump.GlobalsTablespaces)
}

// loadClient looks for pg_dumpall off the UI goroutine and checks it can
// dump the server.
func (d *GlobalsDialog) loadClient() {
	app, find, server, dir := d.app, d.findPgDumpAll, d.sc.Server.Version(), d.app.cfg.ClientToolsDir
	ctx, tok := d.toolRun.BeginTimeout(context.Background(), genScriptsProbeTimeout)
	app.safego("looking for pg_dumpall", func() {
		c, err := find(ctx, dir)
		if err == nil {
			err = c.CheckServer(server)
		}
		app.postAndWake(func() {
			if !d.toolRun.Done(tok) || !d.Visible() || d.mode != backupModeForm {
				return
			}
			if err != nil {
				d.pgDumpAll, d.toolErr = nil, err
			} else {
				d.pgDumpAll, d.toolErr = c, nil
			}
			if !d.statusErr && d.status == "Looking for pg_dumpall..." {
				d.setStatusMsg(d.restingStatus())
			}
		})
	})
}

// browseDest opens the file dialog on this machine's filesystem.
func (d *GlobalsDialog) browseDest() {
	start := strings.TrimSpace(d.fDest.Value())
	if start == "" {
		start = d.autoDest()
	}
	d.app.fileDialog().ShowSave("Globals Destination", start, func(path string) {
		d.fDest.SetValue(path)
		d.lastAutoDest = ""
		d.confirmedDest = path
		if !d.statusErr && !strings.HasPrefix(d.status, backupValidPrefix) {
			d.setStatusMsg(d.restingStatus())
		}
	})
}

// currentOptions is the form's dump.GlobalsOptions.
func (d *GlobalsDialog) currentOptions() dump.GlobalsOptions {
	g := d.globals()
	return dump.GlobalsOptions{
		Path:            strings.TrimSpace(d.fDest.Value()),
		Globals:         g,
		NoRolePasswords: d.cbNoPasswd.Checked() && g != dump.GlobalsTablespaces,
		NoPrivileges:    d.cbNoPriv.Checked(),
	}
}

// commandLine checks the form and renders the pg_dumpall command it runs.
func (d *GlobalsDialog) commandLine() (dump.GlobalsOptions, string, error) {
	o := d.currentOptions()
	if d.pgDumpAll == nil {
		msg, _ := d.restingStatus()
		return o, "", errors.New(msg)
	}
	co, err := db.ToOptions(d.sc.Opts, db.RoleExplorer)
	if err != nil {
		return o, "", err
	}
	cl, err := d.pgDumpAll.GlobalsCommandLine(co, o)
	return o, cl, err
}

// validate shows the pg_dumpall command line, without the password.
func (d *GlobalsDialog) validate() {
	_, cl, err := d.commandLine()
	if err != nil {
		d.setStatusMsg(err.Error(), true)
		return
	}
	d.setStatusMsg(backupValidPrefix+cl, false)
}

// startBackup checks the form and the destination, asks before replacing a
// file, and runs pg_dumpall.
func (d *GlobalsDialog) startBackup() {
	o, _, err := d.commandLine()
	if err != nil {
		d.setStatusMsg(err.Error(), true)
		return
	}
	exists, err := dump.CheckDestination(dump.DumpOptions{Format: dump.FormatPlain, Path: o.Path})
	if err != nil {
		d.setStatusMsg(err.Error(), true)
		return
	}
	if !exists || o.Path == d.confirmedDest {
		d.runBackup(o)
		return
	}
	d.app.confirmDialog().ShowConfirmDefaultNo("Overwrite Backup File",
		o.Path+" already exists. Overwrite it once the backup has succeeded?",
		func(yes bool) {
			if yes && d.Visible() && d.mode == backupModeForm {
				d.runBackup(o)
			}
		})
}

// runBackup switches to the progress view and runs pg_dumpall as a
// Background Task, what it is dumping the task's message.
func (d *GlobalsDialog) runBackup(o dump.GlobalsOptions) {
	a, sc, c, run := d.app, d.sc, d.pgDumpAll, d.runGlobals
	if !a.requireConn(sc) {
		return
	}
	task, ctx := a.tasks.Start(sc.Server.Context(), "Backup globals of "+sc.Address())
	task.Progress, task.Message = -1, "Starting "+c.String()+"..."
	d.task, d.taskResult = task, nil
	d.taskContents = globalsLabel(o.Globals)
	d.taskDest = o.Path
	d.lastDir = filepath.Dir(o.Path)
	d.mode = backupModeProgress
	d.CancelMouseDrag()
	d.Form.Focus(false)
	d.SetButtonGroup(progressButtonGroup(task, backupCancelLabel, d.Hide))
	d.SetTitle("Back Up Globals - Progress")

	entry := config.BackupRecord{Server: sc.ClusterKey(), ServerLabel: sc.Address(), User: sc.User(),
		Kind: config.BackupKindGlobals, Format: dump.FormatPlain.String(),
		Contents: strings.ToLower(globalsLabel(o.Globals)), Path: o.Path, Client: c.String()}
	a.safegoRepair("the globals backup", a.backupRepair(task), func() {
		o.Progress = func(step string) { a.tasks.Progress(task, -1, "Dumping "+step+"...") }
		entry.Started = time.Now()
		res, err := run(ctx, c, sc, o)
		if err == nil {
			entry.Finished = time.Now()
			if res != nil {
				entry.Bytes = res.Bytes
			}
			a.recordBackup(entry)
		}
		a.postAndWake(func() {
			if d.task == task && err == nil {
				d.taskResult = res
			}
			a.tasks.Finish(task, err)
		})
	})
}

// doneMessage is the progress view's success line: the size written, and
// pg_dumpall's warnings when it gave any.
func (d *GlobalsDialog) doneMessage(t *Task) string {
	msg := "Backup completed successfully."
	if r := d.taskResult; r != nil && t == d.task {
		msg = fmt.Sprintf("Backup completed successfully: %s written.", core.FormatBytes(r.Bytes))
		if n := len(r.Warnings); n > 0 {
			msg += fmt.Sprintf(" %d warning(s): %s", n, strings.Join(r.Warnings, " "))
		}
	}
	return msg
}

// Draw renders whichever mode the dialog is in.
func (d *GlobalsDialog) Draw(s tcell.Screen) {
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
func (d *GlobalsDialog) drawProgress(s tcell.Screen) {
	dialogs.DrawTaskProgress(s, d.InnerRect(), d.ButtonRowY()-1, d.task, dialogs.TaskProgressView{
		Header: []string{
			"Server   : " + d.sc.Address(),
			"Contents : " + d.taskContents,
			"Target   : " + d.taskDest,
		},
		Message: taskProgressMessage("Backup", d.doneMessage),
	})
	if d.task == nil {
		return
	}
	d.DrawSeparator(s)
	syncProgressButtons(&d.ModalDialog, d.task, backupCancelLabel, d.Hide)
	d.DrawButtonGroup(s)
}

// HandleKey routes keyboard events: the form's to FormDialog, with applyRules
// after each (tablespaces alone have no passwords); the progress view's to its buttons, which swallow
// every key: one falling through would edit a form the user cannot see.
func (d *GlobalsDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeProgress {
		syncProgressButtons(&d.ModalDialog, d.task, backupCancelLabel, d.Hide)
		return d.ButtonGroup().HandleKey(ev)
	}
	handled := d.FormDialog.HandleKey(ev)
	d.applyRules()
	return handled
}

// HandleMouse routes mouse events as HandleKey does keys. A release in the
// progress view still reaches the form, which may hold the press that
// started the run.
func (d *GlobalsDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeForm {
		handled := d.FormDialog.HandleMouse(ev)
		d.applyRules()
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

// FocusClipboardTargetAt implements core.ClipboardFocuser for the form.
func (d *GlobalsDialog) FocusClipboardTargetAt(x, y int) bool {
	return d.mode == backupModeForm && d.FormDialog.FocusClipboardTargetAt(x, y)
}

// FocusedClipboardTarget implements core.ClipboardHost: the form's focused
// text field; nil in the progress view.
func (d *GlobalsDialog) FocusedClipboardTarget() core.ClipboardTarget {
	if d.mode != backupModeForm {
		return nil
	}
	return d.FormDialog.FocusedClipboardTarget()
}
