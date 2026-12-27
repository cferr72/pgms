package tui

import (
	"context"
	"errors"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// data_sheet.go is what Import Data and Copy Table share: the menu items, and
// the sheet, a New dialog's (new_object_dialog.go: one prefetch, every page
// built from it) whose OK runs one load instead of a CREATE and its later
// pages. The load is one transaction, so a failure or a Cancel leaves nothing
// behind and the sheet open to try again; its rows are counted beside the
// spinner.

// dataJob is what OK, Apply and Script Changes run, made by the sheet's
// preflight from its rows.
type dataJob struct {
	// confirm is asked before the run, "" for nothing to ask.
	confirm string
	// run does the work off the UI goroutine and says what it did.
	run func(ctx context.Context, progress func(rows int64)) (done string, err error)
	// script issues the work's statements under a pgmo.WithScript context, off
	// the UI goroutine too, and returns what follows them: a COPY's rows are not
	// SQL. The text opens on database of sc.
	script   func(ctx context.Context) (tail string, err error)
	sc       *db.ServerConn
	database string
	// after reloads what the run changed, on the UI goroutine.
	after func()
}

// dataSheet is a New dialog's shell running a dataJob. build sets preflight,
// which fills job.
type dataSheet[P any] struct {
	newObjectDialog[P]
	job dataJob
}

func (d *dataSheet[P]) initSheet(app *App, cfg newObjectConfig[P]) {
	d.init(app, cfg)
	d.OnApply = func() { d.runJob(false) }
	d.OnOK = func() { d.runJob(true) }
	d.OnScript = d.scriptJob
}

// runJob runs the load. hideOnSuccess is OK's.
func (d *dataSheet[P]) runJob(hideOnSuccess bool) {
	if d.created {
		if hideOnSuccess {
			d.Dismiss()
			return
		}
		d.SetMessage("The rows are already loaded — close this dialog and open it again to load more.", true)
		return
	}
	if !d.ready() {
		return
	}
	job := d.job
	if job.confirm == "" {
		d.startJob(job, hideOnSuccess)
		return
	}
	showing := d.ctx
	d.app.confirmDialog().ShowConfirmDefaultNo(d.title, job.confirm, func(yes bool) {
		if yes && d.Visible() && d.ctx == showing {
			d.startJob(job, hideOnSuccess)
		}
	})
}

func (d *dataSheet[P]) startJob(job dataJob, hideOnSuccess bool) {
	var done string
	d.pipeline(d.ctx, "loading rows", func(ctx context.Context) error {
		var err error
		done, err = job.run(ctx, func(rows int64) {
			d.app.postAndWake(func() { d.SetApplyingLabel(core.FormatThousands(rows) + " rows...") })
		})
		return err
	}, func() {
		d.created = true
		d.app.setStatus(done)
		d.SetMessage(done, false)
		job.after()
		if hideOnSuccess {
			d.Dismiss()
		}
	})
}

// scriptJob opens the load's statements in a query window, running nothing.
func (d *dataSheet[P]) scriptJob() {
	if !d.ready() {
		return
	}
	job := d.job
	ctx, script := pgmo.WithScript(d.ctx)
	var tail string
	d.pipeline(ctx, "scripting a load", func(ctx context.Context) error {
		var err error
		tail, err = job.script(ctx)
		return err
	}, func() { d.app.openQueryWithText(job.sc, job.database, script.String()+tail) })
}

// pipeline runs fn behind the sheet's spinner; landed runs once it succeeded.
func (d *dataSheet[P]) pipeline(ctx context.Context, work string, fn propApply, landed func()) {
	d.app.runApplyPipeline(applyHost{
		sheet:    d.PropertySheet,
		sc:       d.job.sc,
		run:      &d.run,
		spinner:  "animating the load dialog spinner",
		work:     work,
		panicked: d.applyPanicked,
	}, ctx, []propApply{fn}, func(ctx context.Context, _ applyProgress, err error, _ string) {
		switch {
		case err == nil:
			landed()
		case d.run.cancelled:
			d.SetMessage("Cancelled: nothing was changed.", false)
		case pgmo.Scripting(ctx):
			d.SetMessage(displayError(err).Error(), true)
		default:
			d.SetMessage("Nothing was loaded: "+displayError(err).Error(), true)
		}
	})
}

// errNoColumns refuses a load of nothing.
var errNoColumns = errors.New("no column is loaded: choose at least one")

// dataMenuItems is a node's data group: Import Data, Export Data and Copy
// Table on a table, Export Data on the other relations, Import File to New
// Table on the Tables folder or a schema group in it. Import is not gated: a
// role may hold INSERT on the columns it loads and not on the table, which the
// tree does not read; the server refuses what it must.
func (a *App) dataMenuItems(node *explorerNode) []controls.MenuItem {
	sc, d := resolveConn(node), node.data
	if !isConnected(sc) {
		return nil
	}
	switch d.Type {
	case NodeTables:
		return []controls.MenuItem{{Label: "Import File to New Table...", Action: func() { a.showImportNewTable(node) }}}
	case NodeSchemaGroup:
		if d.GroupOf != NodeTables {
			return nil
		}
		return []controls.MenuItem{{Label: "Import File to New Table...", Action: func() { a.showImportNewTable(node) }}}
	case NodeTable:
		load := controls.MenuItem{Label: "Import Data...", Action: func() { a.showImportData(node) }}
		if d.System {
			load.Enabled, load.Note = func() bool { return false }, "a system object"
		}
		return []controls.MenuItem{load, a.exportDataMenuItem(sc, d),
			{Label: "Copy Table To...", Action: func() { a.showCopyTable(node) }}}
	case NodeView, NodeMaterializedView, NodeForeignTable:
		return []controls.MenuItem{a.exportDataMenuItem(sc, d)}
	}
	return nil
}

// afterLoad reloads what a load into schema.table changed: the Tables folder
// for a table it made, what Details holds of one it filled.
func (a *App) afterLoad(sc *db.ServerConn, dbName, schema, table string, created bool) {
	if created {
		a.explorer.ReloadFolders(sc, folderOf(dbName, NodeTables))
		return
	}
	a.detailBrowser.InvalidateWhere(a, func(n *explorerNode) bool {
		return resolveConn(n) == sc && n.data.Type == NodeTable && n.data.DBName == dbName &&
			n.data.Schema == schema && n.data.Name == table
	})
}

// sameServer reports whether two connections reach one cluster, whatever
// address each used.
func sameServer(a, b *db.ServerConn) bool {
	if a == b {
		return true
	}
	x, y := a.Cluster(), b.Cluster()
	return x.Key == y.Key || x.SystemID != "" && x.SystemID == y.SystemID
}
