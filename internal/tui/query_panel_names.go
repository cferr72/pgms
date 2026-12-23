package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// ---------------------------------------------------------------------------
// Unknown table names, underlined (Tools > Options, off by default)
//
// The script's table names are found off the UI goroutine once typing pauses;
// whether each is known is asked on every Draw, against the IntelliSense
// inventory already loaded and the session's own temporary relations. Nothing
// here starts a load, and without a loaded inventory nothing is marked. A mark
// can still be wrong: the inventory is as old as its last load (Ctrl+R), and a
// name may be created by dynamic SQL.
//
// gossms's query_panel_names.go at 98864292b1a7. A bare name is looked up
// through the session's search_path, where gossms takes any schema's.
// ---------------------------------------------------------------------------

// nameScanDelay is how long the text must rest before its names are read.
const nameScanDelay = 400 * time.Millisecond

// nameMarks is one panel's table names as last read. UI goroutine only.
type nameMarks struct {
	run latest

	// asked says a read of doc at version was started; the names stay the
	// previous read's until it lands.
	asked   bool
	doc     *editor.Document
	version uint64

	byRow map[int][]nameMark
}

// nameMark is one table name on a line, with the text it was read from: a mark
// whose line has since changed under it is not drawn.
type nameMark struct {
	sqlparse.TableName
	start int // rune index on the line
	text  string
}

func (p *QueryPanel) marksUnknownTables() bool {
	return p.app.cfg.MarkUnknownTables && !p.app.cfg.IntelliSenseDisabled && p.lang == format.LangSQL
}

// scanTableNames reads the script's table names again if its text changed
// since the last read. Called from Draw, which every edit reaches.
func (p *QueryPanel) scanTableNames() {
	m := &p.nameMarks
	if !p.marksUnknownTables() || p.conn == nil {
		if m.asked {
			m.run.Abandon()
			m.asked, m.byRow = false, nil
		}
		return
	}
	doc := p.editor.Document()
	if m.asked && m.doc == doc && m.version == doc.Version() {
		return
	}
	m.asked, m.doc, m.version = true, doc, doc.Version()
	ctx, seq := m.run.Begin(context.Background())
	p.app.safego("reading the script's table names", func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(nameScanDelay):
		}
		// The text is copied only now, on the UI goroutine: not per keystroke.
		p.app.postAndWake(func() {
			if !m.run.Current(seq) {
				return
			}
			buf := sqlparse.FlattenLinesInto(nil, doc.Lines())
			p.app.safego("reading the script's table names", func() {
				byRow := tableNameMarks(buf)
				p.app.postAndWake(func() {
					if m.run.Done(seq) {
						m.byRow = byRow
					}
				})
			})
		})
	})
}

// tableNameMarks is buf's table names by line. One spread over lines is never
// drawn: its text is on no line.
func tableNameMarks(buf []rune) map[int][]nameMark {
	byRow := map[int][]nameMark{}
	row, rowStart, at := 0, 0, 0
	for _, n := range sqlparse.TableNames(buf) {
		if n.Start < at { // the names come in tree order, not text order
			row, rowStart, at = 0, 0, 0
		}
		for ; at < n.Start; at++ {
			if buf[at] == '\n' {
				row, rowStart = row+1, at+1
			}
		}
		byRow[row] = append(byRow[row], nameMark{TableName: n, start: n.Start - rowStart, text: string(buf[n.Start:n.End])})
	}
	return byRow
}

// unknownTableSpans is the query editor's editor.Underliner: the names on line
// row that name no relation. The name the caret touches is left alone, as it is
// probably still being typed.
func (p *QueryPanel) unknownTableSpans(doc *editor.Document, row int) []editor.LineSpan {
	m := &p.nameMarks
	if m.doc != doc || len(m.byRow[row]) == 0 || !p.marksUnknownTables() {
		return nil
	}
	line := doc.Line(row)
	curRow, curCol := p.editor.CursorPos()
	var spans []editor.LineSpan
	for _, n := range m.byRow[row] {
		size := n.End - n.Start
		end := n.start + size
		if end > len(line) || string(line[n.start:end]) != n.text ||
			p.editorHasFocus() && row == curRow && curCol >= n.start && curCol <= end ||
			!p.tableUnknown(n.TableName) {
			continue
		}
		spans = append(spans, editor.LineSpan{Start: n.start, Len: size})
	}
	return spans
}

// tableUnknown reports whether n is certainly missing from the panel's
// database, as the loaded inventory has it; false whenever that is not known.
func (p *QueryPanel) tableUnknown(n sqlparse.TableName) bool {
	path := p.sessionPath()
	inv := p.loadedInventory()
	if inv == nil || len(path) == 0 || n.Database != "" && n.Database != p.database {
		return false
	}
	if n.Schema != "" {
		// The catalog leaves out the temporary and TOAST schemas.
		return !strings.HasPrefix(n.Schema, "pg_temp") && !strings.HasPrefix(n.Schema, "pg_toast") && !inv.readable(n.Schema, n.Name)
	}
	return !slices.Contains(p.settings.TempRelations, n.Name) &&
		!slices.ContainsFunc(path, func(schema string) bool { return inv.readable(schema, n.Name) })
}

// readable reports whether a FROM can name schema.name without calling it.
func (inv *completionInventory) readable(schema, name string) bool {
	return inv.relations[schema][name] != nil || inv.sequences[pgmo.ObjectName{Schema: schema, Name: name}]
}

// loadedInventory is the inventory of the panel's database without
// completionInventoryFor's loads: nil unless it is ready to read and no older
// than the panel, which would have completion load it again.
func (p *QueryPanel) loadedInventory() *completionInventory {
	if !p.connected() {
		return nil
	}
	inv := p.app.completion[completionKey(p.conn, p.database)]
	if inv == nil || !inv.ready() || inv.loading || inv.err != nil || inv.loadedAt.Before(p.completion.since) {
		return nil
	}
	return inv
}
