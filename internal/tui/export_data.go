package tui

import (
	"context"
	"errors"
	"fmt"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/dataload"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/loop"
)

// export_data.go is Export Data (Object Explorer, a table, view, materialized
// view or foreign table): every row streamed to a file as a Background Task,
// past the grid's Max fetch rows, in Export Results' formats.

// exportSink implements query.RowSink by writing one result set to a file as
// its rows arrive. The file is replaced only by commit.
type exportSink struct {
	st         *fileutil.Stream
	format     export.Format
	neutralize bool
	progress   func(rows int64)

	write func(cells []string, isNull []bool) error
	end   func() error
	rows  int64
}

func (s *exportSink) BeginSet(columns []string, oids []uint32) error {
	kinds := query.ExportKinds(oids)
	switch s.format {
	case export.FormatJSON:
		w := export.NewJSONWriter(s.st, columns, kinds)
		s.write, s.end = w.WriteRecord, w.Close
	case export.FormatXML:
		w := export.NewXMLWriter(s.st, columns)
		s.write, s.end = w.WriteRecord, w.Close
	default:
		sep := export.CSV
		if s.format == export.FormatTSV {
			sep = export.TSV
		}
		w := export.NewRecordWriter(s.st, rune(sep))
		w.NeutralizeFormulas = s.neutralize
		if err := w.BeginSet(columns); err != nil {
			return err
		}
		w.SetColumnKinds(kinds)
		s.write, s.end = w.WriteRecord, w.Flush
	}
	return nil
}

// exportProgressRows is how many rows pass between two progress reports.
const exportProgressRows = 5000

func (s *exportSink) Row(cells []string, isNull []bool) error {
	if s.rows++; s.rows%exportProgressRows == 0 {
		s.progress(s.rows)
	}
	return s.write(cells, isNull)
}

func (s *exportSink) EndSet(int) error { return s.end() }

// exportQuery writes the rows text, one SELECT, returns on a session of its
// own to path. A failed or cancelled export leaves path as it was. Off the UI
// goroutine.
func exportQuery(ctx context.Context, srv *pgmo.Server, database, text, path string, f export.Format,
	neutralize bool, progress func(rows int64)) (int64, error) {
	st, err := fileutil.CreateStream(path, 0o644)
	if err != nil {
		return 0, err
	}
	sess, _, err := query.Open(ctx, srv, database)
	if err != nil {
		st.Abort()
		return 0, err
	}
	defer sess.Close()
	if err := exportError(ctx, sess.Execute(ctx, dataload.ExportSettings)); err != nil {
		st.Abort()
		return 0, err
	}
	sink := &exportSink{st: st, format: f, neutralize: neutralize, progress: progress}
	if err := exportError(ctx, sess.ExecuteToSink(ctx, text, sink)); err != nil {
		st.Abort()
		return 0, err
	}
	return sink.rows, st.Commit()
}

// exportError is why an export's run failed, nil when it did not.
func exportError(ctx context.Context, res *query.Result) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, m := range res.Messages {
		if m.IsError {
			return errors.New(m.Text)
		}
	}
	return nil
}

// exportDataMenuItem is a relation's Export Data cascade, a format each.
// Ungated, as Select Top 1000 Rows: what the role cannot read, the server
// reports.
func (a *App) exportDataMenuItem(sc *db.ServerConn, d nodeData) controls.MenuItem {
	sub := make([]controls.MenuItem, len(resultsExportFormats))
	for i, f := range resultsExportFormats {
		sub[i] = controls.MenuItem{Label: f.label, Action: func() { a.exportData(sc, d, f.format, f.ext) }}
	}
	return controls.MenuItem{Label: "Export Data", Sub: sub}
}

// exportData asks where, then writes every row of the relation d there.
func (a *App) exportData(sc *db.ServerConn, d nodeData, f export.Format, ext string) {
	if !a.requireConn(sc) {
		return
	}
	name := pgsql.QualifiedName(d.Schema, d.Name)
	a.fileDialog().ShowSave("Export "+name, core.SafeFileName(d.Schema+"."+d.Name)+"."+ext, func(path string) {
		if !a.requireConn(sc) {
			return
		}
		neutralize := !a.cfg.ExportKeepFormulas
		task, ctx := a.tasks.Start(sc.Server.Context(), "Export "+name)
		task.Progress, task.Message = -1, "reading"
		a.setStatus(task.Label + " started — Tools > Background Tasks to follow or cancel it")
		a.safegoRepair("exporting a table", func() { a.tasks.Finish(task, loop.ErrTaskPanicked) }, func() {
			n, err := exportQuery(ctx, sc.Server, d.DBName, "SELECT * FROM "+name, path, f, neutralize, func(rows int64) {
				a.tasks.Progress(task, -1, core.FormatThousands(rows)+" rows")
			})
			a.postAndWake(func() {
				a.tasks.Finish(task, err)
				if err == nil {
					a.setStatus(fmt.Sprintf("Exported %s row(s) of %s to %s", core.FormatThousands(n), name, path))
				}
			})
		})
	})
}
