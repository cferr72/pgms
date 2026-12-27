package tui

import (
	"fmt"
	"strings"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls"
)

// query_panel_copy_as.go is Copy As (the results grid's cell menu): the
// selected rows on the clipboard as INSERT statements, an IN (...) list or a
// Markdown table. pgMS's own: gossms copies tab-separated text alone.

// copiedCells is the part of a result set a Copy As takes: rows and columns by
// their index in the set.
type copiedCells struct {
	set        query.ResultSet
	rows, cols []int
}

// copyAsMenuItem is the Copy As cascade.
func (p *QueryPanel) copyAsMenuItem() controls.MenuItem {
	return controls.MenuItem{Label: "Copy As", Sub: []controls.MenuItem{
		{Label: "INSERT Statements", Action: func() {
			if c, ok := p.selectedCells(true); ok {
				table, found := insertTarget(p.runText)
				p.app.copyWithStatus(insertStatements(c, table))
				note := ""
				if !found {
					note = "; replace " + table + " with the table's name"
				}
				p.app.setStatus(fmt.Sprintf("Copied %d row(s) as INSERT%s", len(c.rows), note))
			}
		}},
		{Label: "IN (...) List", Action: func() {
			if c, ok := p.selectedCells(false); ok {
				text, values, nulls := inList(c)
				if values == 0 {
					p.app.setStatus("Nothing to copy: every value is NULL, which IN never matches")
					return
				}
				p.app.copyWithStatus(text)
				note := ""
				if nulls > 0 {
					note = fmt.Sprintf("; %d NULL(s) left out, which IN never matches", nulls)
				}
				p.app.setStatus(fmt.Sprintf("Copied %d distinct value(s) of %s%s", values, c.set.Columns[c.cols[0]], note))
			}
		}},
		{Label: "Markdown Table", Action: func() {
			if c, ok := p.selectedCells(true); ok {
				p.app.copyWithStatus(markdownTable(c))
				p.app.setStatus(fmt.Sprintf("Copied %d row(s) as a Markdown table", len(c.rows)))
			}
		}},
	}}
}

// gridCellMenuItems is the results grid's cell menu below its Sort items.
func (p *QueryPanel) gridCellMenuItems() []controls.MenuItem {
	items := p.gridExportMenuItems()
	if len(items) == 0 {
		return nil
	}
	return append([]controls.MenuItem{p.copyAsMenuItem()}, items...)
}

// selectedCells is the grid's selection in the order shown. byRow takes whole
// rows, or a block's columns when it spans several: one cell or a run of one
// column stands for its rows. Otherwise the one column the cursor is in.
func (p *QueryPanel) selectedCells(byRow bool) (copiedCells, bool) {
	set, ok := p.activeResultSet()
	rows := p.results.SelectedRows()
	if !ok || len(rows) == 0 {
		p.app.setStatus("No rows selected")
		return copiedCells{}, false
	}
	c := copiedCells{set: set, rows: slicex.Map(rows, p.results.SourceRow)}
	_, c0, _, c1 := p.results.SelectionBounds()
	switch {
	case !byRow:
		_, col := p.results.SelectedCell()
		c0, c1 = col, col
	case c0 == c1:
		c0, c1 = 0, len(set.Columns)-1
	}
	for col := max(c0, 0); col <= min(c1, len(set.Columns)-1); col++ {
		c.cols = append(c.cols, col)
	}
	return c, len(c.cols) > 0
}

// insertTargetUnknown stands for the table of a result that is not one table's.
const insertTargetUnknown = "table_name"

// insertTarget is the table the script text reads, as SQL names it, when it
// names exactly one; ok is false otherwise.
func insertTarget(text string) (name string, ok bool) {
	for _, t := range sqlparse.TableNames([]rune(text)) {
		n := pgsql.QuoteIdent(t.Name)
		if t.Schema != "" {
			n = pgsql.QualifiedName(t.Schema, t.Name)
		}
		if name != "" && name != n {
			return insertTargetUnknown, false
		}
		name = n
	}
	if name == "" {
		return insertTargetUnknown, false
	}
	return name, true
}

// insertBatch is how many rows one INSERT holds.
const insertBatch = 1000

func insertStatements(c copiedCells, table string) string {
	head := "INSERT INTO " + table + " (" +
		strings.Join(slicex.Map(c.cols, func(col int) string { return pgsql.QuoteIdent(c.set.Columns[col]) }), ", ") + ") VALUES\n"
	var b strings.Builder
	for i, row := range c.rows {
		if i%insertBatch == 0 {
			b.WriteString(head)
		}
		b.WriteString("  (")
		b.WriteString(strings.Join(slicex.Map(c.cols, func(col int) string { return c.literal(row, col) }), ", "))
		b.WriteString(")")
		if i == len(c.rows)-1 || i%insertBatch == insertBatch-1 {
			b.WriteString(";\n")
		} else {
			b.WriteString(",\n")
		}
	}
	return b.String()
}

// inList is the first column's distinct values, in order, NULLs left out and
// counted.
func inList(c copiedCells) (text string, values, nulls int) {
	// regclass and its kin compare as oid, which 'pg_class' is not.
	// A real is compared with a bare 0.1 as double precision, which it does
	// not equal; quoted, the number is read as a real.
	cast, real := "", false
	if col := c.cols[0]; col < len(c.set.ColumnOIDs) {
		typ := query.BuiltinTypeName(c.set.ColumnOIDs[col])
		if strings.HasPrefix(typ, "reg") {
			cast = "::" + typ
		}
		real = typ == "float4"
	}
	seen := map[string]bool{}
	var list []string
	for _, row := range c.rows {
		if c.set.IsNull(row, c.cols[0]) {
			nulls++
			continue
		}
		v := c.literal(row, c.cols[0])
		if real && !strings.HasPrefix(v, "'") {
			v = "'" + v + "'"
		}
		if !seen[v] {
			seen[v] = true
			list = append(list, v+cast)
		}
	}
	return "IN (" + strings.Join(list, ", ") + ")", len(list), nulls
}

// literal is a cell as SQL writes its value: a number and a boolean bare,
// anything else quoted, which the server reads as its column's type.
func (c copiedCells) literal(row, col int) string {
	if c.set.IsNull(row, col) {
		return "NULL"
	}
	cell := c.set.Rows[row][col]
	switch c.kind(col) {
	case query.KindNumber, query.KindDecimal:
		// NaN, Infinity and money's $1.00 are quoted; so are xid and its kin,
		// which no integer converts to.
		if export.IsJSONNumber(cell) && !c.isTransactionID(col) {
			return cell
		}
	case query.KindBool:
		switch cell {
		case "t":
			return "true"
		case "f":
			return "false"
		}
	}
	return pgsql.QuoteLiteral(cell)
}

func (c copiedCells) kind(col int) query.ColumnKind {
	if col >= len(c.set.ColumnOIDs) {
		return query.KindText
	}
	return query.KindOf(c.set.ColumnOIDs[col])
}

func (c copiedCells) isTransactionID(col int) bool {
	if col < len(c.set.ColumnTypes) {
		switch c.set.ColumnTypes[col] {
		case "xid", "xid8", "cid":
			return true
		}
	}
	return false
}

// markdownEscaper keeps a cell in its cell: a | and a line break would end it,
// and < would start HTML.
var markdownEscaper = strings.NewReplacer(`\`, `\\`, "|", `\|`, "&", "&amp;", "<", "&lt;", ">", "&gt;",
	"\r\n", "<br>", "\n", "<br>", "\r", "<br>")

func markdownTable(c copiedCells) string {
	line := func(cells []string) string { return "| " + strings.Join(cells, " | ") + " |\n" }
	var b strings.Builder
	b.WriteString(line(slicex.Map(c.cols, func(col int) string { return markdownEscaper.Replace(c.set.Columns[col]) })))
	b.WriteString(line(slicex.Map(c.cols, func(col int) string {
		if c.kind(col).RightAligned() {
			return "---:"
		}
		return "---"
	})))
	for _, row := range c.rows {
		b.WriteString(line(slicex.Map(c.cols, func(col int) string { return markdownEscaper.Replace(c.set.Rows[row][col]) })))
	}
	return b.String()
}
