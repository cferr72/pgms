package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/dataload"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/tuikit/propsheet"
)

// export_data_dialog.go is Export Data's sheet, the cascade's Choose Rows and
// Columns: the command line's data export --where, --order-by and --columns. OK
// asks for the file and starts the export; Script Changes opens its SELECT.

// exportPrefetch is the relation's columns.
type exportPrefetch struct{ cols []*pgmo.Column }

// ExportDataDialog is the Export Data sheet.
type ExportDataDialog struct {
	newObjectDialog[exportPrefetch]

	source nodeData
	// format and text are what OK exports, set by preflight.
	format exportDataFormat
	text   string
}

// The sheet's pages.
const (
	exportGeneralPage = iota
	exportColumnsPage
)

// NewExportDataDialog creates the dialog and wires its callbacks.
func NewExportDataDialog(app *App) *ExportDataDialog {
	d := &ExportDataDialog{}
	d.init(app, newObjectConfig[exportPrefetch]{
		title: "Export Data",
		noun:  "Export",
		pages: []string{"General", "Columns"},
		fetch: func(ctx context.Context, sc *db.ServerConn, at fetchScope) (*exportPrefetch, error) {
			cols, err := relationColumns(ctx, sc.Server.DatabaseRef(at.database), at.relationType, at.relation)
			return &exportPrefetch{cols: cols}, err
		},
		build: d.build,
	})
	d.OnOK = func() { d.export(true) }
	d.OnApply = func() { d.export(false) }
	d.OnScript = func() {
		if d.ready() {
			d.app.openQueryWithText(d.sc, d.source.DBName, d.text+";\n")
		}
	}
	return d
}

// showExportData opens the sheet on the relation d of sc.
func (a *App) showExportData(sc *db.ServerConn, d nodeData) {
	if !a.requireConn(sc) {
		return
	}
	e := a.exportDataDialog()
	e.source = d
	e.relation, e.relationType = pgmo.ObjectName{Schema: d.Schema, Name: d.Name}, d.Type
	e.show(sc, d.DBName)
}

// relationColumns reads the columns of the relation name of type typ.
func relationColumns(ctx context.Context, d *pgmo.Database, typ NodeType, name pgmo.ObjectName) ([]*pgmo.Column, error) {
	var rel interface {
		Columns(context.Context) ([]*pgmo.Column, error)
	}
	var err error
	switch typ {
	case NodeView:
		rel, err = d.ViewByName(ctx, name.Schema, name.Name)
	case NodeMaterializedView:
		rel, err = d.MaterializedViewByName(ctx, name.Schema, name.Name)
	case NodeForeignTable:
		rel, err = d.ForeignTableByName(ctx, name.Schema, name.Name)
	default:
		rel, err = d.TableByName(ctx, name.Schema, name.Name)
	}
	if err != nil {
		return nil, err
	}
	return rel.Columns(ctx)
}

func (d *ExportDataDialog) build(pf *exportPrefetch) {
	name := pgsql.QualifiedName(d.source.Schema, d.source.Name)
	format := propsheet.Select("Format", slicex.Map(exportDataFormats, func(f exportDataFormat) string {
		return strings.TrimSuffix(strings.TrimPrefix(f.label, "To "), " File...")
	}), 0)
	where := propsheet.Text("WHERE", "", 60)
	orderBy := propsheet.Text("ORDER BY", "", 60)
	d.forms[exportGeneralPage] = propsheet.NewForm(
		propsheet.Section("Source"),
		propsheet.Static("Object", name),
		propsheet.Section("Rows"),
		where,
		orderBy,
		propsheet.Note("A condition and a sort list, as SQL writes them: created_at >= '2026-01-01', and id DESC. "+
			"Blank is every row, in no particular order."),
		propsheet.Section("File"),
		format,
		propsheet.Note("JSON Lines keeps the types and every NULL, and Import Data reads it back. "+
			"OK asks for the file and exports in the background."),
	)

	grid := propsheet.NewToggleGrid([]string{"Export", "Column", "Type"}, []int{0}, 16)
	ticked := make([][]bool, len(pf.cols))
	for i := range ticked {
		ticked[i] = []bool{true}
	}
	grid.SetRows(slicex.Map(pf.cols, func(c *pgmo.Column) []string { return []string{c.Name, c.Type} }), ticked)
	d.forms[exportColumnsPage] = propsheet.NewForm(propsheet.Section("Columns"), grid)

	d.objectName = func() string { return name }
	d.preflight = func() error {
		f := dataload.Fragments{Where: strings.TrimSpace(where.Value()), OrderBy: strings.TrimSpace(orderBy.Value())}
		if err := checkFragment("WHERE", f.Where); err != nil {
			return err
		}
		if err := checkFragment("ORDER BY", f.OrderBy); err != nil {
			return err
		}
		var columns []string
		for i, v := range grid.Values() {
			if v[0] {
				columns = append(columns, pf.cols[i].Name)
			}
		}
		switch len(columns) {
		case len(pf.cols):
			columns = nil // SELECT *
		case 0:
			return onPage(exportColumnsPage, errors.New("no column is exported: tick at least one"))
		}
		d.format, d.text = exportDataFormats[max(format.Selected(), 0)], dataload.SelectStatement(name, columns, f)
		return nil
	}
}

// checkFragment refuses text that would run into the rest of the SELECT or end
// it. label names its field.
func checkFragment(label, text string) error {
	if open := sqltext.OpenToken(text); open != "" {
		return errors.New(label + ": " + open + " is not closed")
	}
	if sqltext.HasSemicolon(text) {
		return errors.New(label + ": a ';' would end the SELECT")
	}
	return nil
}

// export asks for the file and starts the export; hideOnStart, OK's, closes the
// sheet once it runs.
func (d *ExportDataDialog) export(hideOnStart bool) {
	if !d.ready() {
		return
	}
	showing := d.ctx
	d.app.chooseExportFile(d.sc, d.source, d.format, func(path string) {
		// Read again: a desktop picker leaves the sheet usable, and what it shows
		// now is what the user expects exported.
		if d.ready() && d.app.startExport(d.sc, d.source, d.format, d.text, path) && hideOnStart {
			d.Dismiss()
		}
	}, func() bool { return d.Visible() && d.ctx == showing })
}
