package tui

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/dataload"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/propsheet"
)

// import_data_dialog.go is Import Data (a table) and Import File to New Table
// (the Tables folder): the file is chosen first, then the sheet shows what it
// holds — General (the file, where its rows go), Columns (what each file column
// loads into, or the new table's columns with their types guessed from the
// values), Preview (its first rows). internal/dataload reads and loads it, as
// the command line's data import. gossms has no counterpart.

// importSampleRows is how many rows are read to guess the types.
const importSampleRows = 100_000

// importPrefetch is the file's start and what is read of the destination: an
// existing table's columns, or what a new one's name is checked against.
type importPrefetch struct {
	inSchemaPrefetch
	sample *dataload.Sample
	cols   []*pgmo.Column
}

// importColumnItem is one file column on the Columns page.
type importColumnItem struct {
	file, first string // its name, and its first value for the grid

	// into is the table column it loads into, nil for none: an existing table.
	into *pgmo.Column

	// The column it makes, unless leave: a new table. name is as typed.
	leave, notNull, primaryKey bool
	name, dataType             string
}

// ImportDataDialog is the Import Data sheet.
type ImportDataDialog struct {
	dataSheet[importPrefetch]

	path   string
	format dataload.Format
	dbName string
	// table is the table loaded, zero for a new one, which starts at schema.
	table  pgmo.ObjectName
	schema string

	items []*importColumnItem
}

// The sheet's pages.
const (
	importGeneralPage = iota
	importColumnsPage
	importPreviewPage
)

// NewImportDataDialog creates the dialog and wires its callbacks.
func NewImportDataDialog(app *App) *ImportDataDialog {
	d := &ImportDataDialog{}
	d.initSheet(app, newObjectConfig[importPrefetch]{
		title: "Import Data",
		noun:  "Table",
		pages: []string{"General", "Columns", "Preview"},
		build: d.build,
	})
	return d
}

// showImportData opens Import Data on a table node, its file asked first.
func (a *App) showImportData(node *explorerNode) {
	a.chooseImportFile(node, "Import Data", func(path string, f dataload.Format) {
		a.importDataDialog().show(resolveConn(node), node.data.DBName,
			pgmo.ObjectName{Schema: node.data.Schema, Name: node.data.Name}, "", path, f)
	})
}

// showImportNewTable opens the sheet for a table made from a file, from the
// Tables folder or a schema group in it.
func (a *App) showImportNewTable(node *explorerNode) {
	a.chooseImportFile(node, "Import File to New Table", func(path string, f dataload.Format) {
		a.importDataDialog().show(resolveConn(node), node.data.DBName, pgmo.ObjectName{}, node.data.Schema, path, f)
	})
}

// chooseImportFile asks for a file of a format a load reads.
func (a *App) chooseImportFile(node *explorerNode, title string, then func(path string, f dataload.Format)) {
	if !a.requireConn(resolveConn(node)) {
		return
	}
	a.fileDialog().ShowOpen(title+" (.csv, .tsv, .jsonl)", "", func(path string) {
		f, ok := dataload.FormatOf(path)
		if !ok {
			a.setStatus(filepath.Base(path) + " was not imported: only .csv, .tsv and .jsonl (as pgms writes it) are read")
			return
		}
		if a.requireConn(resolveConn(node)) {
			then(path, f)
		}
	})
}

func (d *ImportDataDialog) show(sc *db.ServerConn, dbName string, table pgmo.ObjectName, schema, path string, f dataload.Format) {
	d.path, d.format, d.dbName, d.table, d.schema, d.items = path, f, dbName, table, schema, nil
	d.title = "Import Data"
	if table.Name == "" {
		d.title = "Import File to New Table"
	}
	d.SetTitle(d.title)
	d.fetch = func(ctx context.Context, sc *db.ServerConn, at fetchScope) (*importPrefetch, error) {
		return fetchImport(ctx, sc, at.database, table, path, f)
	}
	d.dataSheet.show(sc, dbName)
}

// fetchImport reads the file's start and the destination.
func fetchImport(ctx context.Context, sc *db.ServerConn, dbName string, table pgmo.ObjectName, path string, f dataload.Format) (*importPrefetch, error) {
	pf := &importPrefetch{}
	var err error
	if pf.sample, err = dataload.ReadSample(path, f, importSampleRows); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if table.Name == "" {
		pf.inSchemaPrefetch, err = fetchInSchema(ctx, sc, dbName)
		return pf, err
	}
	t, err := sc.Server.DatabaseRef(dbName).TableByName(ctx, table.Schema, table.Name)
	if err != nil {
		return nil, err
	}
	pf.cols, err = t.Columns(ctx)
	return pf, err
}

func (d *ImportDataDialog) build(pf *importPrefetch) {
	d.items = importItems(pf.sample, pf.cols, d.table.Name == "")
	d.forms[importPreviewPage] = importPreviewForm(pf.sample)
	rows := []propsheet.Row{
		propsheet.Section("File"),
		propsheet.Static("File", d.path),
		propsheet.Static("Format", string(d.format)),
		propsheet.Static("Rows", sampleRowsText(pf.sample)),
	}
	if d.table.Name == "" {
		d.buildNewTable(pf, rows)
	} else {
		d.buildExisting(pf, rows)
	}
}

// sampleRowsText is the Rows line: exact when the whole file was read.
func sampleRowsText(s *dataload.Sample) string {
	if s.More {
		return "more than " + core.FormatThousands(int64(s.Count)) + " (types guessed from those)"
	}
	return core.FormatThousands(int64(s.Count))
}

// importItems are the file's columns: over an existing table each matched to
// the column of its name, else to the one that differs in case alone; for a new
// one each making a column of its own name and guessed type.
func importItems(s *dataload.Sample, cols []*pgmo.Column, create bool) []*importColumnItem {
	taken := map[*pgmo.Column]bool{}
	match := func(name string, same func(a, b string) bool) *pgmo.Column {
		for _, c := range cols {
			if c.Generated == pgmo.GeneratedNone && !taken[c] && same(c.Name, name) {
				taken[c] = true
				return c
			}
		}
		return nil
	}
	items := make([]*importColumnItem, len(s.Columns))
	for i, name := range s.Columns {
		it := &importColumnItem{file: name}
		for r := range s.Rows {
			if !s.Nulls[r][i] {
				it.first = s.Rows[r][i]
				break
			}
		}
		if create {
			it.name, it.dataType = pgsql.QuoteIdent(name), s.Types[i]
		} else {
			it.into = match(name, func(a, b string) bool { return a == b })
		}
		items[i] = it
	}
	if !create {
		// Exact names first, so one never loses its column to a look-alike.
		for _, it := range items {
			if it.into == nil && !slices.ContainsFunc(cols, func(c *pgmo.Column) bool { return c.Name == it.file }) {
				it.into = match(it.file, func(a, b string) bool { return sqltext.LowerASCII(a) == sqltext.LowerASCII(b) })
			}
		}
	}
	return items
}

// importPreviewForm shows the file's first rows.
func importPreviewForm(s *dataload.Sample) *propsheet.Form {
	set := query.ResultSet{Columns: s.Columns, Rows: make([][]string, len(s.Rows))}
	for r, cells := range s.Rows {
		set.Rows[r] = slices.Clone(cells)
		for c, null := range s.Nulls[r] {
			if null {
				set.Rows[r][c] = "NULL"
				set.MarkNull(r, c)
			}
		}
	}
	grid := controls.NewDataGrid()
	grid.SetSource(set.Columns, set)
	grid.SetCellCursor(true)
	return propsheet.NewForm(
		propsheet.Section(fmt.Sprintf("First %d rows", len(s.Rows))),
		propsheet.NewGridRow(grid, 18),
	)
}

// newImportList is the Columns page over the file's columns: a list editor
// with nothing to add or remove.
func (d *ImportDataDialog) newImportList(headers []string, cells func(*importColumnItem) []string,
	show, commit func(*importColumnItem), detail []propsheet.Row, note string) *propsheet.Form {
	loaded := slicex.Map(d.items, func(it *importColumnItem) importColumnItem { return *it })
	l := propsheet.NewListEditor(propsheet.ListEditorSpec[*importColumnItem]{
		Noun:       "column",
		Headers:    headers,
		GridHeight: 10,
		Items:      func() []*importColumnItem { return d.items },
		Cells:      cells,
		Show: func(it *importColumnItem) {
			if it != nil {
				show(it)
			}
		},
		Commit: commit,
		Dirty: func() bool {
			return !slices.EqualFunc(d.items, loaded, func(a *importColumnItem, b importColumnItem) bool { return *a == b })
		},
		Revert: func() {
			for i, it := range d.items {
				*it = loaded[i]
			}
		},
	})
	onDetailEdit(detail, func() {
		l.Commit()
		l.Redraw()
	})
	rows := append([]propsheet.Row{propsheet.Section("File columns"), l.GridRow(), propsheet.Section("Selected column")}, detail...)
	return l.NewForm(append(rows, propsheet.Note(note))...)
}

// notLoaded is the picker's and the grid's word for a file column left out.
const notLoaded = "(not loaded)"

// buildExisting builds General and Columns for a load into an existing table.
func (d *ImportDataDialog) buildExisting(pf *importPrefetch, rows []propsheet.Row) {
	name := d.table
	qualified := pgsql.QualifiedName(name.Schema, name.Name)
	truncate := propsheet.Check("Truncate the table first", false)
	d.forms[importGeneralPage] = propsheet.NewForm(append(rows,
		propsheet.Section("Destination"),
		propsheet.Static("Table", qualified),
		truncate,
		propsheet.Note("The rows go in through COPY, in one transaction: all of them, or none, and a truncated "+
			"table's old rows come back when the load fails. Constraints are checked and triggers fire. "+
			"An unquoted empty field is NULL, \"\" an empty string."),
	)...)

	targets := slices.DeleteFunc(slices.Clone(pf.cols), func(c *pgmo.Column) bool { return c.Generated != pgmo.GeneratedNone })
	into := propsheet.Select("Loads into", append([]string{notLoaded},
		slicex.Map(targets, func(c *pgmo.Column) string { return pgsql.QuoteIdent(c.Name) })...), 0)
	d.forms[importColumnsPage] = d.newImportList(
		[]string{"File column", "Table column", "Type", "First value"},
		func(it *importColumnItem) []string {
			if it.into == nil {
				return []string{it.file, notLoaded, "", it.first}
			}
			return []string{it.file, it.into.Name, it.into.Type, it.first}
		},
		func(it *importColumnItem) { into.SetSelected(slices.Index(targets, it.into) + 1) },
		func(it *importColumnItem) {
			it.into = nil
			if i := into.Selected(); i > 0 {
				it.into = targets[i-1]
			}
		},
		[]propsheet.Row{into},
		"A table column nothing loads into takes its default. Generated columns are the server's and are not listed. "+
			"An identity column takes the file's values, and its sequence is not advanced.")

	d.objectName = func() string { return qualified }
	d.preflight = func() error {
		plan, err := existingPlan(d.items)
		if err != nil {
			return onPage(importColumnsPage, err)
		}
		spec := dataload.LoadSpec{Path: d.path, Format: d.format, Plan: plan, Schema: name.Schema, Table: name.Name,
			Truncate: truncate.Checked()}
		confirm := ""
		if spec.Truncate {
			confirm = "Delete every row of " + qualified + " in database " + d.dbName + ", then load the file?"
		}
		d.setJob(spec, confirm)
		return nil
	}
}

// existingPlan is items as a load into an existing table.
func existingPlan(items []*importColumnItem) (*dataload.Plan, error) {
	plan := &dataload.Plan{}
	from := map[*pgmo.Column]string{}
	for _, it := range items {
		if it.into == nil {
			plan.Add(it.file, &pgmo.Column{}, "not loaded")
			continue
		}
		if other, ok := from[it.into]; ok {
			return nil, fmt.Errorf("file columns %s and %s both load into %s", other, it.file, pgsql.QuoteIdent(it.into.Name))
		}
		from[it.into] = it.file
		plan.Add(it.file, it.into, "")
	}
	if len(plan.Load) == 0 {
		return nil, errNoColumns
	}
	return plan, nil
}

// buildNewTable builds General and Columns for a table made from the file.
func (d *ImportDataDialog) buildNewTable(pf *importPrefetch, rows []propsheet.Row) {
	r := newInSchemaRows(pf.schemas, d.schema)
	r.name.SetValue(tableNameFor(d.path))
	d.forms[importGeneralPage] = propsheet.NewForm(append(rows,
		propsheet.Section("New table"),
		r.name,
		r.schema,
		propsheet.Static("Database", d.dbName),
		propsheet.Note(newNameNote),
		propsheet.Note("The table is made and loaded in one transaction: a load that fails leaves no table. "+
			"An unquoted empty field is NULL, \"\" an empty string."),
	)...)

	load := propsheet.Check("Load", true)
	name := propsheet.Text("Name", "", 40)
	dataType := propsheet.Text("Data type", "", 30)
	notNull := propsheet.Check("Not null", false)
	pk := propsheet.Check("Primary key", false)
	d.forms[importColumnsPage] = d.newImportList(
		[]string{"File column", "Table column", "Type", "Not null", "Key", "First value"},
		func(it *importColumnItem) []string {
			if it.leave {
				return []string{it.file, notLoaded, "", "", "", it.first}
			}
			return []string{it.file, it.name, it.dataType, yesBlank(it.notNull || it.primaryKey), yesBlank(it.primaryKey), it.first}
		},
		func(it *importColumnItem) {
			load.SetChecked(!it.leave)
			name.SetValue(it.name)
			dataType.SetValue(it.dataType)
			notNull.SetChecked(it.notNull)
			pk.SetChecked(it.primaryKey)
		},
		func(it *importColumnItem) {
			it.leave, it.name, it.dataType = !load.Checked(), name.Value(), dataType.Value()
			it.notNull, it.primaryKey = notNull.Checked(), pk.Checked()
		},
		[]propsheet.Row{load, name, dataType, notNull, pk},
		"The types are the narrowest the values read fit; text where none does, a number with a leading zero included. "+
			"Primary key ticks make one key over the ticked columns, in the file's order.")

	d.objectName = r.qualified
	d.preflight = func() error {
		schema, table, err := r.check(d.sc, "table", pf.schemas, pf.used.relationTaken)
		if err != nil {
			return err
		}
		plan, req, err := newTablePlan(d.items)
		if err != nil {
			return onPage(importColumnsPage, err)
		}
		req.Schema, req.Name = schema, table
		d.setJob(dataload.LoadSpec{Path: d.path, Format: d.format, Plan: plan, Schema: schema, Table: table, Create: req}, "")
		return nil
	}
}

// newTablePlan is items as a table to make and the load into it.
func newTablePlan(items []*importColumnItem) (*dataload.Plan, *pgmo.CreateTableRequest, error) {
	plan, req := &dataload.Plan{}, &pgmo.CreateTableRequest{}
	names := map[string]bool{}
	var key []string
	for _, it := range items {
		if it.leave {
			plan.Add(it.file, &pgmo.Column{}, "not loaded")
			continue
		}
		name := pgsql.FoldIdent(it.name)
		if err := checkNewName("column", name, func(n string) bool { return names[n] }, "in the table"); err != nil {
			return nil, nil, fmt.Errorf("file column %s: %w", it.file, err)
		}
		names[name] = true
		dataType := strings.TrimSpace(it.dataType)
		if dataType == "" {
			return nil, nil, fmt.Errorf("column %s has no data type", pgsql.QuoteIdent(name))
		}
		req.Columns = append(req.Columns, pgmo.ColumnSpec{Name: name, Type: dataType, NotNull: it.notNull})
		if it.primaryKey {
			key = append(key, name)
		}
		plan.Add(it.file, &pgmo.Column{Name: name, Type: dataType}, "")
	}
	if len(plan.Load) == 0 {
		return nil, nil, errNoColumns
	}
	if len(key) > 0 {
		req.Constraints = []pgmo.ConstraintSpec{{Kind: pgmo.ConstraintPrimaryKey, Columns: key}}
	}
	return plan, req, nil
}

// tableNameFor suggests a table name for the file at path: its base name in
// lower case, a run of anything but ASCII letters and digits one underscore.
func tableNameFor(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	words := strings.FieldsFunc(sqltext.LowerASCII(base), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	return pgsql.QuoteIdent(cmp.Or(strings.Join(words, "_"), "imported"))
}

// setJob makes spec what OK runs.
func (d *ImportDataDialog) setJob(spec dataload.LoadSpec, confirm string) {
	sc, dbName := d.sc, d.dbName
	name := pgsql.QualifiedName(spec.Schema, spec.Table)
	d.job = dataJob{
		confirm: confirm, sc: sc, database: dbName,
		run: func(ctx context.Context, progress func(int64)) (string, error) {
			s, err := dataload.OpenSession(ctx, sc.Server, dbName)
			if err != nil {
				return "", err
			}
			defer s.Close()
			res, err := dataload.Load(ctx, s, spec, progress)
			if err != nil {
				return "", err
			}
			return loadedText(res.Rows, name, res.Warnings), nil
		},
		script: func(ctx context.Context) (string, error) {
			target := sc.Server.DatabaseRef(dbName)
			switch {
			case spec.Create != nil:
				if _, err := target.CreateTable(ctx, *spec.Create); err != nil {
					return "", err
				}
			case spec.Truncate:
				if err := target.TableRef(spec.Schema, spec.Table).Truncate(ctx, pgmo.TruncateOptions{}); err != nil {
					return "", err
				}
			}
			return copyCommand(spec), nil
		},
		after: func() { d.app.afterLoad(sc, dbName, spec.Schema, spec.Table, spec.Create != nil) },
	}
}

// loadedText reports a finished load, its warnings after it.
func loadedText(rows int64, name string, warnings []string) string {
	return strings.Join(append([]string{fmt.Sprintf("%s row(s) loaded into %s.", core.FormatThousands(rows), name)}, warnings...), " ")
}

// copyCommand is the load as a script can say it: psql's \copy where it reads
// the file as pgMS does — a .csv or .tsv loaded whole — else what is sent. As
// comments: the rows are not SQL, and no query window takes \copy.
func copyCommand(spec dataload.LoadSpec) string {
	into := pgsql.QualifiedName(spec.Schema, spec.Table) + " (" +
		strings.Join(slicex.Map(spec.Plan.LoadColumns(), pgsql.QuoteIdent), ", ") + ")"
	if spec.Format == dataload.JSONL || len(spec.Plan.Load) < len(spec.Plan.Columns) {
		return "-- Then pgMS sends the file's rows to:\n-- COPY " + into + " FROM STDIN\n"
	}
	options := "FORMAT csv, HEADER true"
	if spec.Format == dataload.TSV {
		options += `, DELIMITER E'\t'`
	}
	return "-- Then the file's rows, in psql:\n-- \\copy " + into + " FROM '" + strings.ReplaceAll(spec.Path, "'", "''") +
		"' WITH (" + options + ")\n"
}
