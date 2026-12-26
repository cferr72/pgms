package dataload

import (
	"errors"
	"fmt"
	"io"
	"iter"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// plan.go is what a load does with a file: which column goes where, the rows
// it sends, and the file's line behind a failure.

// Column is one file column and what the load does with it.
type Column struct {
	File string
	Col  *pgmo.Column // the table's column it names
	Skip string       // why it is not loaded ("generated"); "" when it is
}

// Plan is the file's columns mapped onto the table's.
type Plan struct {
	Columns  []Column       // in file order
	Load     []int          // the file columns loaded, in load order
	Defaults []*pgmo.Column // the table's columns the file does not name
}

// Add appends the file's next column, loading col unless skip says why not. A
// column the server generates is skipped whatever skip is.
func (p *Plan) Add(file string, col *pgmo.Column, skip string) {
	if skip == "" && col.Generated != pgmo.GeneratedNone {
		skip = "generated"
	}
	if skip == "" {
		p.Load = append(p.Load, len(p.Columns))
	}
	p.Columns = append(p.Columns, Column{File: file, Col: col, Skip: skip})
}

// LoadColumns is the destination columns of the load, in load order.
func (p *Plan) LoadColumns() []string {
	return slicex.Map(p.Load, func(fi int) string { return p.Columns[fi].Col.Name })
}

// Identities are the identity columns taking the file's values, quoted.
func (p *Plan) Identities() []string {
	var out []string
	for _, c := range p.Columns {
		if c.Skip == "" && c.Col.Identity != pgmo.IdentityNone {
			out = append(out, pgsql.QuoteIdent(c.Col.Name))
		}
	}
	return out
}

// IdentityNote warns that the identity columns named take the file's values;
// "" for none.
func IdentityNote(identity []string) string {
	if len(identity) == 0 {
		return ""
	}
	return "Identity column " + strings.Join(identity, ", ") + " takes the file's values, and its sequence " +
		"is not advanced: a later insert can collide with a loaded value until the sequence is restarted past it."
}

// Rows is the load's rows as read: each file row's
// loaded cells. Count is the rows yielded so far, and EmptyCells the empty
// strings read (a one-column CSV cannot tell them from NULL). Lines maps a
// row's number back to its file line.
type Rows struct {
	Count, EmptyCells int64
	Lines             RowLines
}

// Read is file's rows, p's loaded columns alone.
func (r *Rows) Read(p *Plan, file File) iter.Seq2[[]any, error] {
	return func(yield func([]any, error) bool) {
		for {
			cells, isNull, line, err := file.Next()
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(nil, err)
				return
			}
			vals := make([]any, len(p.Load))
			for i, fi := range p.Load {
				if isNull[fi] {
					continue
				}
				if cells[fi] == "" {
					r.EmptyCells++
				}
				vals[i] = cells[fi]
			}
			r.Count++
			r.Lines.Add(r.Count, int64(line))
			if !yield(vals, nil) {
				return
			}
		}
	}
}

// OneColumnNote warns that a .csv or .tsv of one column writes a NULL as "",
// as it does an empty string: empty of them were read. "" for nothing to say.
func OneColumnNote(f Format, columns int, empty int64) string {
	if f == JSONL || columns != 1 || empty == 0 {
		return ""
	}
	return fmt.Sprintf("A one-column %s file writes a NULL as \"\", the same as "+
		"an empty string: its %d \"\" cells were read as empty strings, none as NULL. Export to .jsonl to keep NULLs.", f, empty)
}

// RowLines maps a row number to the file line it began on, keeping one entry
// for each place the difference between the two changes: a quoted value
// holding line breaks, or a blank line.
type RowLines []struct{ row, delta int64 }

// Add records that row began on line.
func (l *RowLines) Add(row, line int64) {
	if n := len(*l); n == 0 || (*l)[n-1].delta != line-row {
		*l = append(*l, struct{ row, delta int64 }{row, line - row})
	}
}

// Line is the file line row began on.
func (l RowLines) Line(row int64) int64 {
	i := sort.Search(len(l), func(i int) bool { return l[i].row > row })
	if i == 0 {
		return row
	}
	return row + l[i-1].delta
}

// JSONColumns marks the json and jsonb columns of cols, and those of a
// domain over one: the export writes their cells as JSON too.
func JSONColumns(cols []pgmo.CopyColumn) []bool {
	return slicex.Map(cols, func(c pgmo.CopyColumn) bool {
		return c.BaseTypeOID == pgtype.JSONOID || c.BaseTypeOID == pgtype.JSONBOID
	})
}

// copyContext is the server's CONTEXT for a value COPY could not take: the
// row and, when it is one value's fault, the column.
var copyContext = regexp.MustCompile(`(?m)^COPY .*, line (\d+)(?:, column ([^:\n]+))?`)

// dataException is SQLSTATE class 22: a value its column's type refuses.
const dataException = "22"

// Fault is where in the file a failed load failed: a *FileError of the
// reading, a value pgmo refused, or the row the server's CONTEXT names. ok is
// false when err names no place. value reports that the file is at fault — it
// does not read, or a value does not fit its column — rather than a rule of
// the table's (a constraint, a trigger).
func Fault(err error, lines RowLines) (at *FileError, value, ok bool) {
	if fe, ok := errors.AsType[*FileError](err); ok {
		return fe, true, true
	}
	if ve, ok := errors.AsType[*pgmo.CopyValueError](err); ok {
		return &FileError{Line: int(lines.Line(ve.Row)), Column: pgsql.QuoteIdent(ve.Column), Err: errors.New(ve.Reason)}, true, true
	}
	if pe, ok := pgmo.AsPgError(err); ok {
		if m := copyContext.FindStringSubmatch(pe.Where); m != nil {
			row, _ := strconv.ParseInt(m[1], 10, 64)
			return &FileError{Line: int(lines.Line(row)), Column: m[2], Err: errors.New(pe.Message)},
				strings.HasPrefix(pe.Code, dataException), true
		}
	}
	return nil, false, false
}
