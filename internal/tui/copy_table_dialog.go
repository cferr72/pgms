package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/dataload"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// copy_table_dialog.go is Copy Table To (a table): its rows into another table
// — of another schema, database or connected server — made like it or already
// there. internal/dataload streams them through this machine, COPY to COPY.
// gossms has no counterpart.

// copyPrefetch is the source server's databases.
type copyPrefetch struct{ databases []string }

// CopyTableDialog is the Copy Table sheet, a single page.
type CopyTableDialog struct {
	dataSheet[copyPrefetch]

	dbName string
	source pgmo.ObjectName
	// conns are the connections offered, the source's first; databasesOf is
	// the connection the Database row lists, nil while it is being read.
	conns       []*db.ServerConn
	databasesOf *db.ServerConn
	listRun     latest
}

// The Rows go into choices, in row order.
const (
	copyToNewTable = iota
	copyToExisting
)

// NewCopyTableDialog creates the dialog and wires its callbacks.
func NewCopyTableDialog(app *App) *CopyTableDialog {
	d := &CopyTableDialog{}
	d.initSheet(app, newObjectConfig[copyPrefetch]{
		title: "Copy Table",
		noun:  "Table",
		pages: []string{"General"},
		fetch: func(ctx context.Context, sc *db.ServerConn, _ fetchScope) (*copyPrefetch, error) {
			names, err := openDatabaseNames(ctx, sc)
			return &copyPrefetch{databases: names}, err
		},
		build: d.build,
	})
	return d
}

// openDatabaseNames are sc's databases that take connections, by name.
func openDatabaseNames(ctx context.Context, sc *db.ServerConn) ([]string, error) {
	dbs, err := sc.Server.Databases(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	var names []string
	for _, x := range dbs {
		if x.AllowConnections {
			names = append(names, x.Name)
		}
	}
	return names, nil
}

// showCopyTable opens Copy Table on a table node.
func (a *App) showCopyTable(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	d := a.copyTableDialog()
	d.dbName, d.source = node.data.DBName, pgmo.ObjectName{Schema: node.data.Schema, Name: node.data.Name}
	d.conns = []*db.ServerConn{sc}
	for _, c := range a.connections {
		if c != sc && isConnected(c) {
			d.conns = append(d.conns, c)
		}
	}
	d.listRun.Abandon()
	d.databasesOf = sc
	d.show(sc, d.dbName)
}

func (d *CopyTableDialog) build(pf *copyPrefetch) {
	server := propsheet.Select("Server", connLabels(d.conns), 0)
	server.SetFitItems(true)
	database := propsheet.Select("Database", pf.databases, max(slices.Index(pf.databases, d.dbName), 0))
	database.SetFitItems(true)
	schema := propsheet.Text("Schema", pgsql.QuoteIdent(d.source.Schema), 30)
	table := propsheet.Text("Table", pgsql.QuoteIdent(d.source.Name), 30)
	mode := propsheet.Radio("Rows go into", []string{"A new table", "An existing table"}, copyToNewTable)
	defaults := propsheet.Check("Copy column defaults", true)
	key := propsheet.Check("Copy the primary key", true)
	truncate := propsheet.Check("Truncate the table first", false)
	sync := func(m int) {
		defaults.SetEnabled(m == copyToNewTable)
		key.SetEnabled(m == copyToNewTable)
		truncate.SetEnabled(m == copyToExisting)
	}
	sync(copyToNewTable)
	mode.SetOnChange(sync)
	server.SetOnChange(func(string) { d.listDatabases(d.conns[max(server.Selected(), 0)], database) })

	d.forms[0] = propsheet.NewForm(
		propsheet.Section("Source"),
		propsheet.Static("Table", pgsql.QualifiedName(d.source.Schema, d.source.Name)),
		propsheet.Section("Destination"),
		server,
		database,
		schema,
		table,
		propsheet.Note(newNameNote+" The servers are those connected in Object Explorer; the schema must exist."),
		mode,
		defaults,
		key,
		propsheet.Note("A new table has the source's columns, types, NOT NULL, identities and generated columns. "+
			"Its indexes, other constraints, triggers and grants are not copied: Script Table as CREATE has them."),
		truncate,
		propsheet.Note("Rows go into an existing table by column name. The destination is one transaction: "+
			"a copy that fails leaves it as it was."),
	)

	d.objectName = func() string {
		return pgsql.QualifiedName(pgsql.FoldIdent(schema.Value()), typedName(table))
	}
	d.preflight = func() error {
		to := d.conns[max(server.Selected(), 0)]
		spec := dataload.CopySpec{Source: d.source,
			Target: pgmo.ObjectName{Schema: pgsql.FoldIdent(schema.Value()), Name: typedName(table)},
			Create: mode.Selected() == copyToNewTable}
		if err := checkNewName("schema", spec.Target.Schema, nil, ""); err != nil {
			return err
		}
		if err := checkNewName("table", spec.Target.Name, nil, ""); err != nil {
			return err
		}
		switch {
		case !isConnected(to):
			return errors.New("the destination server is no longer connected")
		case d.databasesOf != to || database.Value() == "":
			return errors.New("the destination server's databases are not read yet")
		case spec.Target == d.source && database.Value() == d.dbName && sameServer(d.sc, to):
			return errors.New("the source and the destination are the same table")
		}
		if spec.Create {
			spec.Defaults, spec.PrimaryKey = defaults.Checked(), key.Checked()
		} else {
			spec.Truncate = truncate.Checked()
		}
		d.setJob(to, database.Value(), spec)
		return nil
	}
}

// connLabels are the connections' labels, a repeated one numbered: a picker
// reports a change by its text, and two sessions of one server read alike.
func connLabels(conns []*db.ServerConn) []string {
	seen := map[string]int{}
	return slicex.Map(conns, func(sc *db.ServerConn) string {
		l := sc.Label()
		if seen[l]++; seen[l] > 1 {
			return fmt.Sprintf("%s [%d]", l, seen[l])
		}
		return l
	})
}

// listDatabases fills the Database row with to's databases, the one chosen
// kept where to has one of its name.
func (d *CopyTableDialog) listDatabases(to *db.ServerConn, row *propsheet.SelectRow) {
	if d.databasesOf == to {
		return
	}
	d.databasesOf = nil
	want := row.Value()
	d.SetMessage("Reading the databases of "+to.Label()+"...", false)
	ctx, token := d.listRun.BeginTimeout(d.ctx, childFetchTimeout)
	land := func(names []string, err error) {
		if !d.listRun.Done(token) {
			return
		}
		if err != nil {
			d.SetMessage("Could not read the databases: "+displayError(err).Error(), true)
			row.SetItems(nil)
			return
		}
		d.databasesOf = to
		row.SetItems(names)
		row.SetSelected(max(slices.Index(names, want), 0))
		d.SetMessage("", false)
	}
	d.app.safegoRepair("listing databases to copy to", func() { land(nil, errPageLoadPanicked) }, func() {
		names, err := openDatabaseNames(ctx, to)
		d.app.postAndWake(func() { land(names, err) })
	})
}

// setJob makes the copy into database of to what OK runs.
func (d *CopyTableDialog) setJob(to *db.ServerConn, database string, spec dataload.CopySpec) {
	sc, dbName := d.sc, d.dbName
	name := pgsql.QualifiedName(spec.Target.Schema, spec.Target.Name)
	where := name + " in database " + database
	if to != sc {
		where += " on " + to.Label()
	}
	confirm := ""
	if spec.Truncate {
		confirm = "Delete every row of " + where + ", then copy the rows?"
	}
	d.job = dataJob{
		confirm: confirm, sc: to, database: database,
		run: func(ctx context.Context, progress func(int64)) (string, error) {
			src, err := dataload.OpenSession(ctx, sc.Server, dbName, dataload.SourceSettings...)
			if err != nil {
				return "", err
			}
			defer src.Close()
			dst, err := dataload.OpenSession(ctx, to.Server, database, dataload.TargetSettings...)
			if err != nil {
				return "", fmt.Errorf("the destination: %w", err)
			}
			defer dst.Close()
			res, err := dataload.CopyTable(ctx, src, dst, spec, progress)
			if err != nil {
				return "", err
			}
			return loadedText(res.Rows, where, res.Warnings), nil
		},
		script: func(ctx context.Context) (string, error) {
			target := to.Server.DatabaseRef(database)
			if spec.Create {
				src, err := dataload.OpenSession(ctx, sc.Server, dbName, dataload.SourceSettings...)
				if err != nil {
					return "", err
				}
				defer src.Close()
				cols, cons, err := dataload.ReadSource(ctx, src, spec.Source)
				if err != nil {
					return "", err
				}
				req, _ := dataload.CreateLike(cols, cons, spec)
				if _, err := target.CreateTable(ctx, req); err != nil {
					return "", err
				}
			}
			if spec.Truncate {
				if err := target.TableRef(spec.Target.Schema, spec.Target.Name).Truncate(ctx, pgmo.TruncateOptions{}); err != nil {
					return "", err
				}
			}
			return copyTableNote(spec.Source, dbName, spec.Target), nil
		},
		after: func() { d.app.afterLoad(to, database, spec.Target.Schema, spec.Target.Name, spec.Create) },
	}
}

// copyTableNote is the copy's rows as a script can say them, in comments: they
// are not SQL.
func copyTableNote(source pgmo.ObjectName, database string, target pgmo.ObjectName) string {
	return "-- Then pgMS sends the rows of " + pgsql.CommentSafe(pgsql.QualifiedName(source.Schema, source.Name)+
		" in database "+pgsql.QuoteIdent(database)) +
		" to:\n-- COPY " + pgsql.CommentSafe(pgsql.QualifiedName(target.Schema, target.Name)) + " FROM STDIN\n"
}
