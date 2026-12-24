package tui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/dialogs"
)

// backupValidPrefix opens Validate's status line, the pg_dump command a
// Start Backup would run.
const backupValidPrefix = "Valid: "

// copyValidated is the Copy button of the client tool dialogs: it
// runs their Validate and copies the command line that shows, which can be
// longer than the status line, saying so there. A form that is not valid
// shows why and copies nothing.
func copyValidated(a *App, validate func(), status *string, isErr *bool) {
	validate()
	if cl, ok := strings.CutPrefix(*status, backupValidPrefix); ok && !*isErr {
		a.writeClipboard(cl)
		*status = backupValidPrefix + "copied to the clipboard: " + cl
	}
}

// backupCancelLabel is the progress view's button that stops the backup.
const backupCancelLabel = "Cancel Backup"

// browseDest opens the file dialog on this machine's filesystem — pg_dump
// writes where it runs, unlike SQL Server's BACKUP, which gossms browses the
// server for.
func (d *BackupDialog) browseDest() {
	start := strings.TrimSpace(d.fDest.Value())
	if start == "" {
		start = d.autoDest()
	}
	title := "Backup Destination"
	if d.format() == dump.FormatDirectory {
		title = "Backup Destination (a new or empty folder)"
	}
	d.app.fileDialog().ShowSave(title, start, func(path string) {
		d.fDest.SetValue(path)
		// The user's own choice now: a change of database or format no
		// longer regenerates it. An overwrite the file dialog asked about
		// is not asked again.
		d.lastAutoDest = ""
		d.confirmedDest = path
		d.refreshRestingStatus()
	})
}

// currentOptions assembles dump.DumpOptions from the form; an error names
// the field that cannot be read.
func (d *BackupDialog) currentOptions() (dump.DumpOptions, error) {
	o := dump.DumpOptions{
		Format:         d.format(),
		Path:           strings.TrimSpace(d.fDest.Value()),
		Contents:       d.contents(),
		Compression:    d.compression(),
		Schemas:        dump.SplitPatterns(d.fSchemas.Value()),
		ExcludeSchemas: dump.SplitPatterns(d.fExSchemas.Value()),
		Tables:         dump.SplitPatterns(d.fTables.Value()),
		ExcludeTables:  dump.SplitPatterns(d.fExTables.Value()),

		ExcludeTableData: dump.SplitPatterns(d.fExData.Value()),
		NoOwner:          d.cbNoOwner.Checked(),
		NoPrivileges:     d.cbNoPriv.Checked(),
		Create:           d.cbCreate.Checked(),
		Clean:            d.cbClean.Checked(),
		IfExists:         d.cbIfExists.Checked(),
	}
	if o.Format == dump.FormatDirectory {
		jobs := strings.TrimSpace(d.fJobs.Value())
		n, err := strconv.Atoi(jobs)
		switch {
		case jobs == "":
			n = 1
		case err != nil || n < 1 || n > 128:
			return o, errors.New("jobs is a number from 1 to 128")
		}
		o.Jobs = n
	}
	return o, nil
}

// commandLine checks the form and renders the pg_dump command it runs.
func (d *BackupDialog) commandLine() (dump.DumpOptions, string, error) {
	if d.ddDatabase.Value() == "" {
		return dump.DumpOptions{}, "", errors.New("select a database to back up")
	}
	if d.pgDump == nil {
		msg, _ := d.restingStatus()
		return dump.DumpOptions{}, "", errors.New(msg)
	}
	o, err := d.currentOptions()
	if err != nil {
		return o, "", err
	}
	co, err := d.sc.Options(db.RoleExplorer)
	if err != nil {
		return o, "", err
	}
	cl, err := d.pgDump.CommandLine(co, d.ddDatabase.Value(), o)
	return o, cl, err
}

// validate checks the form without running anything and shows the pg_dump
// command line — gossms's Validate, which shows the BACKUP statement. The
// password is not in it: the run hands it over in a file of its own.
func (d *BackupDialog) validate() {
	_, cl, err := d.commandLine()
	if err != nil {
		d.setStatusMsg(err.Error(), true)
		return
	}
	d.setStatusMsg(backupValidPrefix+cl, false)
}

// startBackup checks the form and the destination, asks before replacing a
// file, and runs the backup.
func (d *BackupDialog) startBackup() {
	o, _, err := d.commandLine()
	if err != nil {
		d.setStatusMsg(err.Error(), true)
		return
	}
	exists, err := dump.CheckDestination(o)
	if err != nil {
		d.setStatusMsg(err.Error(), true)
		return
	}
	if !exists || o.Format == dump.FormatDirectory || o.Path == d.confirmedDest {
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

// runBackup switches to the progress view and runs pg_dump as a Background
// Task, its --verbose lines the task's message; one that succeeds goes into
// the local backup history (recordBackup).
func (d *BackupDialog) runBackup(o dump.DumpOptions) {
	a, sc, c, run, dbName := d.app, d.sc, d.pgDump, d.runDump, d.ddDatabase.Value()
	if !a.requireConn(sc) {
		return
	}
	// Parented on the connection, so a disconnect cancels it.
	task, ctx := a.tasks.Start(sc.Server.Context(), "Backup "+dbName)
	task.Progress, task.Message = -1, "Starting "+c.String()+"..."
	d.lastDir = filepath.Dir(o.Path)
	var result *dump.DumpResult // read and set on the UI goroutine
	d.showProgress(task, dbName, backupFormatLabel(o.Format), o.Path,
		func() string { return dumpDoneMessage(result) })

	entry := config.BackupRecord{Server: sc.ClusterKey(), ServerLabel: sc.Address(), Database: dbName,
		User: sc.User(), Kind: config.BackupKindDatabase, Format: o.Format.String(),
		Contents: strings.ToLower(backupContentsLabel(o.Contents)), Path: o.Path, Client: c.String()}
	a.safegoRepair("the backup", a.backupRepair(task), func() {
		p := &throttledProgress{post: func(msg string) { a.tasks.Progress(task, -1, msg) }}
		tables := 0
		o.Progress = func(line string) {
			if strings.HasPrefix(line, "dumping contents of table ") {
				tables++
				line = fmt.Sprintf("%d tables: %s", tables, line)
			}
			p.report(line)
		}
		entry.Started = time.Now()
		res, err := run(ctx, c, sc, dbName, o)
		p.stop()
		if err == nil {
			entry.Finished = time.Now()
			if res != nil {
				entry.Bytes = res.Bytes
			}
			a.recordBackup(entry)
		}
		a.postAndWake(func() {
			result = res
			a.tasks.Finish(task, err)
		})
	})
}

// showProgress replaces the form with task's progress view until the dialog
// is hidden; done words its success.
func (d *BackupDialog) showProgress(task *Task, dbName, format, dest string, done func() string) {
	d.mode = backupModeProgress
	d.SetTitle("Back Up Database - Progress")
	d.ShowTaskProgress(dialogs.NewTaskProgress(task, dialogs.TaskProgressView{
		Header:  []string{"Database : " + dbName, "Format   : " + format, "Target   : " + dest},
		Message: taskProgressMessage("Backup", done),
	}, backupCancelLabel))
}
