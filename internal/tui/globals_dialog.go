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
	dialogs.ModalDialog
	app *App
	sc  *db.ServerConn

	mode int

	ddContents  *widgets.DropDown // dump.Globals order
	cbNoPasswd  *widgets.CheckBox
	cbNoPriv    *widgets.CheckBox
	fDest       *widgets.InputField
	btnBrowse   *widgets.Button
	ring        dialogs.FieldRing
	focusable   []focusable
	btnFocus    int
	status      string
	statusErr   bool
	serverRowY  int
	destLabelY  int
	noteY       int
	passwdNoteY int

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

// globalsContents are the Contents dropdown's entries, in dump.Globals
// order.
var globalsContents = []string{"Roles and tablespaces", "Roles only", "Tablespaces only"}

// globalsNote is the line under the destination.
const globalsNote = "An SQL script for psql -f; with passwords it holds their hashes."

// globalsSuperuserNote replaces the passwords box's meaning when the role
// cannot read them.
const globalsSuperuserNote = "Only a superuser can read role passwords: they are left out."

// NewGlobalsDialog creates the dialog; its widgets are built per show.
func NewGlobalsDialog(app *App) *GlobalsDialog {
	d := &GlobalsDialog{app: app, findPgDumpAll: findPgDumpAll, runGlobals: runGlobals}
	d.InitModal("Back Up Globals", globalsDialogW, globalsDialogH)
	d.ring = dialogs.FieldRing{
		Fields:  func() []focusable { return d.focusable },
		Buttons: func() []string { return backupFormButtons },
		Press:   func(btn int) { d.btnFocus = btn; d.doFormButton() },
		Dismiss: d.Hide,
	}
	return d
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
	d.btnFocus = 0
	d.task, d.taskResult = nil, nil
	d.pgDumpAll, d.toolErr = nil, nil
	d.confirmedDest = ""
	d.SetTitle("Back Up Globals")

	d.ddContents = widgets.NewDropDown(backupLabel("Contents:"), globalsContents, backupDDWidth)
	d.cbNoPasswd = widgets.NewCheckBox("Without role passwords (--no-role-passwords)")
	d.cbNoPriv = widgets.NewCheckBox("Without privileges (--no-privileges)")
	d.btnBrowse = widgets.NewButton("Browse", d.browseDest)
	d.fDest = widgets.NewInputField("", globalsDialogW-2-2-2-1-d.btnBrowse.Width(), false)
	d.focusable = []focusable{d.ddContents, d.cbNoPasswd, d.cbNoPriv, d.fDest, d.btnBrowse}

	caps := sc.Capabilities()
	d.mustOmitPasswords = caps.Probed() && !caps.IsSuperuser()
	d.cbNoPasswd.SetChecked(d.mustOmitPasswords)
	d.lastAutoDest = d.autoDest()
	d.fDest.SetValue(d.lastAutoDest)
	d.applyRules()
	d.setStatusMsg("Looking for pg_dumpall...", false)

	d.ring.Reset()
	d.ModalDialog.Show()
	d.layoutForm()
	d.loadClient()
}

// Hide closes the dialog and abandons the search. A running backup is a
// Task and carries on.
func (d *GlobalsDialog) Hide() {
	d.toolRun.Abandon()
	d.ModalDialog.Hide()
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
	d.cbNoPasswd.SetEnabled(!d.mustOmitPasswords && dump.Globals(d.ddContents.Selected()) != dump.GlobalsTablespaces)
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
	g := dump.Globals(d.ddContents.Selected())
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
	d.taskContents = globalsContents[o.Globals]
	d.taskDest = o.Path
	d.lastDir = filepath.Dir(o.Path)
	d.mode = backupModeProgress
	d.btnFocus = 0
	d.SetTitle("Back Up Globals - Progress")

	entry := config.BackupRecord{Server: sc.ClusterKey(), ServerLabel: sc.Address(), User: sc.User(),
		Kind: config.BackupKindGlobals, Format: dump.FormatPlain.String(),
		Contents: strings.ToLower(globalsContents[o.Globals]), Path: o.Path, Client: c.String()}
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

// progressButtons is Back Up Database's.
func (d *GlobalsDialog) progressButtons() []string {
	if d.task != nil && d.task.Done {
		return []string{"Close"}
	}
	return []string{"Hide", "Cancel Backup"}
}

func (d *GlobalsDialog) doFormButton() {
	switch d.btnFocus {
	case 0:
		d.startBackup()
	case 1:
		d.validate()
	case 2:
		d.Hide()
	}
}

func (d *GlobalsDialog) doProgressButton() {
	runProgressButton(d.task, d.btnFocus, d.Hide)
}

// Draw renders whichever mode the dialog is in.
func (d *GlobalsDialog) Draw(s tcell.Screen) {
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
	lx, w := inner.X+1, inner.W-2
	core.DrawTextClipped(s, lx, d.serverRowY, w, st, backupLabel("Server:")+d.sc.Label())
	if d.mustOmitPasswords {
		core.DrawTextClipped(s, lx+4, d.passwdNoteY, w-4, theme.StyleDialogDim(), globalsSuperuserNote)
	}
	core.DrawText(s, lx, d.destLabelY, st, "Destination (on this machine):")
	core.DrawTextClipped(s, lx, d.noteY, w, theme.StyleDialogDim(), globalsNote)
	for _, wd := range []interface{ Draw(tcell.Screen) }{d.ddContents, d.cbNoPasswd, d.cbNoPriv, d.fDest, d.btnBrowse} {
		wd.Draw(s)
	}

	stStatus := st
	if d.statusErr {
		stStatus = theme.StyleDialogError()
	}
	lines := wrapMessage(d.status, w, d.ButtonRowY()-1-(d.noteY+1))
	y := d.ButtonRowY() - 1 - len(lines)
	for i, ln := range lines {
		core.DrawTextClipped(s, lx, y+i, w, stStatus, ln)
	}
	d.DrawSeparator(s)
	active := -1
	if d.ring.OnButtons() {
		active = d.ring.BtnFocus
	}
	d.DrawButtons(s, backupFormButtons, active)
	if dd, _ := core.OpenOverlay(d.ddContents); dd != nil {
		dd.DrawOverlay(s)
	}
}

// layoutForm positions the form's widgets (Back Up Database's rule: Show
// runs it for hit-testing before the first frame, Draw every frame).
func (d *GlobalsDialog) layoutForm() {
	inner := d.InnerRect()
	lx := inner.X + 1
	row := inner.Y + 1
	d.serverRowY = row
	row += 2
	d.ddContents.SetBounds(lx, row)
	row += 2
	d.cbNoPasswd.SetBounds(lx, row)
	row++
	d.passwdNoteY = row
	if d.mustOmitPasswords {
		row++
	}
	d.cbNoPriv.SetBounds(lx, row)
	row += 2
	d.destLabelY = row
	row++
	d.fDest.SetBounds(lx, row)
	d.btnBrowse.SetBounds(lx+d.fDest.Width()+3, row)
	row += 2
	d.noteY = row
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
	labels := d.progressButtons()
	d.DrawButtons(s, labels, min(d.btnFocus, len(labels)-1))
}

// HandleKey routes keyboard events: the form's through its focus ring, its
// rules after each; the progress view's to its buttons.
func (d *GlobalsDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeProgress {
		return dialogs.ButtonsKey(ev, &d.btnFocus, len(d.progressButtons()), nil, d.doProgressButton, d.Hide)
	}
	d.ring.Key(ev)
	d.applyRules()
	return true
}

// HandleMouse routes mouse events as Back Up Database does.
func (d *GlobalsDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	if d.mode == backupModeForm {
		handled := d.ring.Mouse(ev, &d.ModalDialog)
		d.applyRules()
		return handled
	}
	d.TrackPress(ev)
	if d.ConsumeOutsideClick(ev) {
		return true
	}
	if i := d.ButtonClicked(ev, d.progressButtons()); i >= 0 {
		d.btnFocus = i
		d.doProgressButton()
	}
	return true
}

// FocusClipboardTargetAt implements core.ClipboardFocuser for the form.
func (d *GlobalsDialog) FocusClipboardTargetAt(x, y int) bool {
	return d.mode == backupModeForm && d.ring.FocusClipboardTargetAt(x, y)
}

// FocusedClipboardTarget implements core.ClipboardHost: the form's focused
// text field; nil in the progress view.
func (d *GlobalsDialog) FocusedClipboardTarget() core.ClipboardTarget {
	if d.mode != backupModeForm {
		return nil
	}
	return d.ring.FocusedClipboardTarget()
}
