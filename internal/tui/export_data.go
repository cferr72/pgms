package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/dataload"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/loop"
)

// export_data.go is Export Data (Object Explorer, a table, view, materialized
// view or foreign table): its rows streamed to a file as a Background Task,
// past the grid's Max fetch rows, in Export Results' formats or pgms's .jsonl.
// The cascade writes every row and column; export_data_dialog.go chooses.

// exportDataFormat is a file format Export Data writes.
type exportDataFormat struct {
	label, ext string
	format     export.Format
	// jsonl is the command line's .jsonl instead of format: typed rows, which
	// Import Data reads back.
	jsonl bool
}

// exportDataFormats are Export Data's formats, in menu order.
var exportDataFormats = func() []exportDataFormat {
	var out []exportDataFormat
	for _, f := range resultsExportFormats {
		out = append(out, exportDataFormat{label: f.label, ext: f.ext, format: f.format})
	}
	return append(out, exportDataFormat{label: "To JSON Lines File...", ext: "jsonl", jsonl: true})
}()

// exportFile is a sink writing one result set to a file, which finish replaces
// or, when the run failed, leaves as it was.
type exportFile interface {
	query.RowSink
	finish(failed bool) error
	written() int64
}

// newExportFile opens path as format f. database is what a .jsonl's last line
// names.
func newExportFile(path, database string, f exportDataFormat, neutralize bool, progress func(rows int64)) (exportFile, error) {
	if f.jsonl {
		out, err := output.NewFileSink(path, output.FormatJSONL)
		if err != nil {
			return nil, err
		}
		return &jsonlSink{out: out, database: database, start: time.Now(), progress: progress}, nil
	}
	st, err := fileutil.CreateStream(path, 0o644)
	if err != nil {
		return nil, err
	}
	return &exportSink{st: st, format: f.format, neutralize: neutralize, progress: progress}, nil
}

// jsonlSink is an exportFile writing the command line's .jsonl.
type jsonlSink struct {
	out      *output.Sink
	database string
	start    time.Time
	progress func(rows int64)
	rows     int64
}

func (s *jsonlSink) BeginSet(columns []string, oids []uint32) error {
	return s.out.BeginTypedSet(columns, slicex.Map(oids, query.BuiltinTypeName), nil)
}

func (s *jsonlSink) Row(cells []string, isNull []bool) error {
	if s.rows++; s.rows%exportProgressRows == 0 {
		s.progress(s.rows)
	}
	return s.out.Row(cells, isNull)
}

func (s *jsonlSink) EndSet(n int) error { return s.out.EndSet(n) }

func (s *jsonlSink) finish(failed bool) error {
	return s.out.Finish(&output.Result{Command: "data export", Database: s.database, Duration: time.Since(s.start)}, failed)
}

func (s *jsonlSink) written() int64 { return s.rows }

// exportSink is an exportFile writing gokit export's formats as the rows
// arrive.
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

func (s *exportSink) finish(failed bool) error {
	if failed {
		s.st.Abort()
		return nil
	}
	return s.st.Commit()
}

func (s *exportSink) written() int64 { return s.rows }

// exportQuery writes the rows text, one SELECT, returns on a session of its
// own to path. A failed or cancelled export leaves path as it was. Off the UI
// goroutine.
func exportQuery(ctx context.Context, srv *pgmo.Server, database, text, path string, f exportDataFormat,
	neutralize bool, progress func(rows int64)) (int64, error) {
	file, err := newExportFile(path, database, f, neutralize, progress)
	if err != nil {
		return 0, err
	}
	if err := runExport(ctx, srv, database, text, file); err != nil {
		_ = file.finish(true)
		return 0, err
	}
	return file.written(), file.finish(false)
}

func runExport(ctx context.Context, srv *pgmo.Server, database, text string, file exportFile) error {
	sess, _, err := query.Open(ctx, srv, database)
	if err != nil {
		return err
	}
	defer sess.Close()
	if err := exportError(ctx, sess.Execute(ctx, dataload.ExportSettings)); err != nil {
		return err
	}
	return exportError(ctx, sess.ExecuteToSink(ctx, text, file))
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

// exportDataMenuItem is a relation's Export Data cascade: every row in a format
// each, then the sheet that chooses rows and columns. Ungated, as Select Top
// 1000 Rows: what the role cannot read, the server reports.
func (a *App) exportDataMenuItem(sc *db.ServerConn, d nodeData) controls.MenuItem {
	name := pgsql.QualifiedName(d.Schema, d.Name)
	sub := make([]controls.MenuItem, 0, len(exportDataFormats)+1)
	for _, f := range exportDataFormats {
		sub = append(sub, controls.MenuItem{Label: f.label, Action: func() {
			a.exportData(sc, d, f, dataload.SelectStatement(name, nil, dataload.Fragments{}))
		}})
	}
	sub = append(sub, controls.MenuItem{Label: "Choose Rows and Columns...", Action: func() { a.showExportData(sc, d) }})
	return controls.MenuItem{Label: "Export Data", Sub: sub}
}

// exportData asks where, then writes the rows of text, a SELECT of the relation
// d, there.
func (a *App) exportData(sc *db.ServerConn, d nodeData, f exportDataFormat, text string) {
	a.chooseExportFile(sc, d, f, func(path string) { a.startExport(sc, d, f, text, path) }, nil)
}

// chooseExportFile asks where to export the relation d as f; wanted is
// chooseSaveFile's.
func (a *App) chooseExportFile(sc *db.ServerConn, d nodeData, f exportDataFormat, onChoose func(path string), wanted func() bool) {
	if a.requireConn(sc) {
		a.chooseSaveFile("Export "+pgsql.QualifiedName(d.Schema, d.Name), core.SafeFileName(d.Schema+"."+d.Name)+"."+f.ext, onChoose, wanted)
	}
}

// startExport writes the rows of text, a SELECT of the relation d, to path as a
// background task, and reports whether it began.
func (a *App) startExport(sc *db.ServerConn, d nodeData, f exportDataFormat, text, path string) bool {
	if !a.requireConn(sc) {
		return false
	}
	name := pgsql.QualifiedName(d.Schema, d.Name)
	neutralize := !a.cfg.ExportKeepFormulas
	task, ctx := a.tasks.Start(sc.Server.Context(), "Export "+name)
	task.Progress, task.Message = -1, "reading"
	a.setStatus(task.Label + " started — Tools > Background Tasks to follow or cancel it")
	a.safegoRepair("exporting a table", func() { a.tasks.Finish(task, loop.ErrTaskPanicked) }, func() {
		n, err := exportQuery(ctx, sc.Server, d.DBName, text, path, f, neutralize, func(rows int64) {
			a.tasks.Progress(task, -1, core.FormatThousands(rows)+" rows")
		})
		a.postAndWake(func() {
			a.tasks.Finish(task, err)
			if err == nil {
				a.setStatus(fmt.Sprintf("Exported %s row(s) of %s to %s", core.FormatThousands(n), name, path))
			}
		})
	})
	return true
}
