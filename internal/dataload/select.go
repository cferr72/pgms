package dataload

import (
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo/pgsql"
)

// select.go composes the SELECT an export runs, for the command line's data
// commands and the TUI's Export Data alike.

// Fragments are a condition and an ORDER BY list as typed, "" for none. The
// caller checks that each closes what it opens (sqltext.OpenToken) and holds no
// ';' (sqltext.HasSemicolon).
type Fragments struct{ Where, OrderBy string }

// Clauses is the clauses after FROM: WHERE (<where>\n) and ORDER BY
// <order-by>, each on its own line. A clause after them starts a new line, so
// a trailing -- comment ends there and cannot swallow what follows.
func (f Fragments) Clauses() string {
	var b strings.Builder
	if f.Where != "" {
		b.WriteString("\nWHERE (")
		b.WriteString(f.Where)
		b.WriteString("\n)")
	}
	if f.OrderBy != "" {
		b.WriteString("\nORDER BY ")
		b.WriteString(f.OrderBy)
	}
	return b.String()
}

// SelectList is the SELECT list: every column (*), or the columns named, each
// quoted where it needs it.
func SelectList(columns []string) string {
	if len(columns) == 0 {
		return "*"
	}
	return strings.Join(slicex.Map(columns, pgsql.QuoteIdent), ", ")
}

// SelectStatement is an export's SELECT of object, a name as SQL writes it.
func SelectStatement(object string, columns []string, f Fragments) string {
	return "SELECT " + SelectList(columns) + "\nFROM " + object + f.Clauses()
}
