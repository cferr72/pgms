package cmd

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/query"
)

// maxProfileColumns is the columns one profile statement aggregates. Up to
// seven expressions each keeps a statement far below PostgreSQL's 1664
// entries in a target list; a wider object is profiled in several.
const maxProfileColumns = 100

func dataProfileCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"data", "profile"},
		Summary: "Profile a table's or view's columns: nulls, distinct values, ranges, lengths",
		Description: "One aggregate SELECT over the object (several for more than " + strconv.Itoa(maxProfileColumns) +
			" columns), with --where when given, answered as set columns: column, type, rows, nulls, null_pct, " +
			"distinct, min, max, min_len, max_len. It reads every row --where keeps, and count(DISTINCT) sorts each " +
			"column: on a large table, narrow it with --columns or --where. What a column gets is what the server " +
			"accepts for its type, asked first by preparing (never running) each aggregate: distinct where the " +
			"type sorts, min/max where min() takes it (a boolean's are bool_and/bool_or), min_len/max_len in " +
			"characters for text (char_length) or else in bytes (octet_length: bytea, bit strings); what a column " +
			"does not get is NULL. So json, point, xml get rows and nulls alone, uuid distinct but no min/max, and " +
			"bytea min/max from PostgreSQL 18. --top-values n adds set top_values (column, value, count): each " +
			"column's n most frequent values, NULL among them, most frequent first, one SELECT … GROUP BY per " +
			"column that has distinct. A record — object, type, sql (the aggregate SELECTs) — then the sets.",
		Args: []spec.Arg{dataObjectArg},
		Options: append(ConnectOptions(),
			columnsOption(`The columns to profile, comma-separated, in that order: a,"Order Date"; default every column`),
			whereOption(),
			spec.Option{Name: optTopValues, Type: spec.TypeInt, Default: "0",
				Help: "Add each column's n most frequent values (set top_values); 0 adds none"},
			timeoutOption(),
		),
		Class: spec.ClassRead,
		Run:   d.dataProfile,
		Examples: []string{
			"pgms data profile -p dev sales.customer",
			"pgms data profile -p dev sales.orders --columns status,order_date --top-values 5 -o json",
		},
	}
}

// profileAgg is what a column's type lets the profile compute beyond rows
// and nulls.
type profileAgg struct {
	distinct bool   // count(DISTINCT c), and --top-values's GROUP BY c
	min, max string // the aggregates answering min and max: min/max, bool_and/bool_or; "" for none
	length   string // the length function: char_length (characters), octet_length (bytes); "" for none
}

// profiledColumn is a column with the aggregates its type gets.
type profiledColumn struct {
	col *pgmo.Column
	agg profileAgg
}

// aggregateProbe is one expression the profile asks the server about, %s
// the column, and what accepting it gives the column. A probe with a
// fallback is asked only when the probe before it was refused.
type aggregateProbe struct {
	expr     string
	fallback bool
	set      func(*profileAgg)
}

// aggregateProbes are the profile's questions, in order. PostgreSQL's
// aggregates differ by type and version (min(bytea) and min(record) are
// 18's; uuid has none; boolean's are bool_and/bool_or), and an extension's
// type brings its own, so the server answers rather than a type list. min and
// max are asked with the sort they need: preparing min() over an array or a row
// of a type that does not sort (point[]) succeeds, and running it over two
// values fails.
var aggregateProbes = []aggregateProbe{
	{"count(DISTINCT %s)", false, func(a *profileAgg) { a.distinct = true }},
	{"count(DISTINCT %[1]s), min(%[1]s), max(%[1]s)", false, func(a *profileAgg) { a.min, a.max = "min", "max" }},
	{"bool_and(%[1]s), bool_or(%[1]s)", true, func(a *profileAgg) { a.min, a.max = "bool_and", "bool_or" }},
	{"char_length(%s)", false, func(a *profileAgg) { a.length = "char_length" }},
	{"octet_length(%s)", true, func(a *profileAgg) { a.length = "octet_length" }},
}

// The SQLSTATEs of an aggregate or function the type does not take.
const (
	// undefinedFunction: "function min(uuid) does not exist", "could not
	// identify an equality operator for type json" (on 15 through 18).
	undefinedFunction = "42883"
	// ambiguousFunction: "function min(geometry) is not unique". The type
	// casts implicitly to two types that take it: PostGIS's geometry to
	// text and to bytea, which has a min from 18.
	ambiguousFunction = "42725"
)

// probeAggregates pairs each column with the aggregates its type takes,
// asking the server: each probe is prepared (Session.Parse), never run, so
// it reads no row. A refusal other than 42883 and 42725 — the role may not
// read the object — fails the profile with it.
func probeAggregates(ctx context.Context, sess Session, cols []*pgmo.Column, object string) ([]profiledColumn, error) {
	out := make([]profiledColumn, len(cols))
	for i, c := range cols {
		out[i].col = c
		q := pgsql.QuoteIdent(c.Name)
		took := false
		for _, p := range aggregateProbes {
			if p.fallback && took {
				continue
			}
			qr := sess.Parse(ctx, "SELECT "+fmt.Sprintf(p.expr, q)+"\nFROM "+object)
			if took = !qr.HasErrors(); took {
				p.set(&out[i].agg)
				continue
			}
			for _, m := range qr.Messages {
				switch {
				case m.Err != nil && (m.Err.Code == undefinedFunction || m.Err.Code == ambiguousFunction):
				case m.Err != nil:
					e := sqlError(m)
					if e.Code == output.CodePermissionDenied {
						e.Hint = "Reading " + object + " needs SELECT on it (or on the columns profiled) and USAGE on its schema."
					}
					return nil, e
				case m.IsError:
					return nil, output.NewError(output.CodeGeneralError, m.Text, "")
				}
			}
		}
	}
	return out, nil
}

// The aliases of a profile statement's aggregates for its i-th column.
func nullsAlias(i int) string    { return "nulls_" + strconv.Itoa(i) }
func distinctAlias(i int) string { return "distinct_" + strconv.Itoa(i) }
func minAlias(i int) string      { return "min_" + strconv.Itoa(i) }
func maxAlias(i int) string      { return "max_" + strconv.Itoa(i) }
func minLenAlias(i int) string   { return "min_len_" + strconv.Itoa(i) }
func maxLenAlias(i int) string   { return "max_len_" + strconv.Itoa(i) }

// profileStatement is one aggregate SELECT over cols: count(*) as rows,
// then each column's aggregates, aliased by its index in cols. Nulls are
// count(*) - count(c): count(c) counts the values that are not NULL
// whatever the type, where c IS NULL is also true of a composite value
// whose fields are all NULL.
func profileStatement(cols []profiledColumn, object string, f fragments) string {
	var b strings.Builder
	b.WriteString("SELECT count(*) AS rows")
	agg := func(expr, alias string) {
		b.WriteString(",\n    ")
		b.WriteString(expr)
		b.WriteString(" AS ")
		b.WriteString(alias)
	}
	for i, pc := range cols {
		c := pgsql.QuoteIdent(pc.col.Name)
		agg("count(*) - count("+c+")", nullsAlias(i))
		if pc.agg.distinct {
			agg("count(DISTINCT "+c+")", distinctAlias(i))
		}
		if pc.agg.min != "" {
			agg(pc.agg.min+"("+c+")", minAlias(i))
			agg(pc.agg.max+"("+c+")", maxAlias(i))
		}
		if pc.agg.length != "" {
			agg("min("+pc.agg.length+"("+c+"))", minLenAlias(i))
			agg("max("+pc.agg.length+"("+c+"))", maxLenAlias(i))
		}
	}
	return b.String() + "\nFROM " + object + f.Clauses()
}

// topValuesStatement is --top-values's SELECT for one column: its n most
// frequent values, ties in value order. The value is ordered by position: a
// name in ORDER BY is an output column's first, so for a column named count it
// would be the count again.
func topValuesStatement(c *pgmo.Column, n int, object string, f fragments) string {
	q := pgsql.QuoteIdent(c.Name)
	return "SELECT " + q + " AS value, count(*) AS count\nFROM " + object + f.Clauses() +
		"\nGROUP BY " + q + "\nORDER BY count(*) DESC, 1\nLIMIT " + strconv.Itoa(n)
}

// profileStatements splits cols into statements of maxProfileColumns each.
func profileStatements(cols []profiledColumn, object string, f fragments) []string {
	if len(cols) == 0 {
		return []string{profileStatement(nil, object, f)}
	}
	var out []string
	for chunk := range slices.Chunk(cols, maxProfileColumns) {
		out = append(out, profileStatement(chunk, object, f))
	}
	return out
}

func (d Deps) dataProfile(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	names, err := readColumnNames(inv)
	if err != nil {
		return nil, err
	}
	frag, err := readFragments(inv)
	if err != nil {
		return nil, err
	}
	topValues := inv.Values[optTopValues].(int)
	if topValues < 0 {
		return nil, usageError(fmt.Sprintf("--top-values: %d is negative", topValues), "Give the values to list per column, or 0 for none.")
	}
	timeout, err := readTimeout(inv)
	if err != nil {
		return nil, err
	}
	// Checked before connecting: a refused fragment never reaches the server.
	if res, err := checkOneRead(profileStatement(nil, placeholderObject, frag)); err != nil {
		return res, err
	}

	res := &output.Result{}
	s, err := d.openDataSource(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer s.close()
	all, err := s.columns(ctx)
	if err != nil {
		return res, err
	}
	if names != nil {
		if all, err = matchColumns(names, all, s.name()); err != nil {
			return res, err
		}
	}
	sess, err := d.session(ctx, s)
	if err != nil {
		return res, err
	}
	pctx, cancel := withTimeout(ctx, timeout)
	cols, err := probeAggregates(pctx, sess, all, s.name())
	cancel()
	if err != nil {
		return res, err
	}

	stmts := profileStatements(cols, s.name(), frag)
	sends := slices.Clone(stmts)
	if topValues > 0 {
		for _, pc := range cols {
			if pc.agg.distinct {
				sends = append(sends, topValuesStatement(pc.col, topValues, s.name(), frag))
			}
		}
	}
	for _, stmt := range sends {
		if r, err := checkOneRead(stmt); err != nil {
			return r, err
		}
	}
	res.Fields = append(s.fields(), output.Field{Key: "sql", Value: strings.Join(stmts, ";\n\n") + ";", Verbatim: true})

	answers := make([]*query.Result, 0, len(sends))
	err = d.runDataSelect(ctx, s, res, timeout, func(ctx context.Context, sess Session) *query.Result {
		merged := &query.Result{}
		for _, stmt := range sends {
			qr := sess.Execute(ctx, stmt)
			dropSelectTags(qr)
			merged.Messages = append(merged.Messages, qr.Messages...)
			merged.Statements += qr.Statements
			merged.SessionLost = merged.SessionLost || qr.SessionLost
			if qr.HasErrors() || qr.SessionLost || ctx.Err() != nil {
				break
			}
			answers = append(answers, qr)
		}
		return merged
	})
	if err != nil || len(res.Errors) > 0 || len(answers) < len(sends) {
		return res, err
	}
	set, err := profileSet(cols, answers[:len(stmts)])
	if err != nil {
		return res, err
	}
	res.Sets = append(res.Sets, set)
	if topValues > 0 {
		res.Sets = append(res.Sets, topValuesSet(cols, answers[len(stmts):]))
	}
	return res, nil
}

// profileSet is set columns: one row per column, from the aggregate
// statements' one-row answers, cols chunked as profileStatements did.
func profileSet(cols []profiledColumn, answers []*query.Result) (output.Set, error) {
	set := output.Set{Name: "columns", Columns: []output.Column{
		{Name: "column", Type: "text"}, {Name: "type", Type: "text"}, {Name: "rows", Type: "int8"},
		{Name: "nulls", Type: "int8"}, {Name: "null_pct", Type: "numeric", Nullable: true},
		{Name: "distinct", Type: "int8", Nullable: true}, {Name: "min", Type: "text", Nullable: true},
		{Name: "max", Type: "text", Nullable: true},
		{Name: "min_len", Type: "int4", Nullable: true}, {Name: "max_len", Type: "int4", Nullable: true},
	}}
	k := 0
	for chunk := range slices.Chunk(cols, maxProfileColumns) {
		qr := answers[k]
		k++
		if len(qr.Sets) != 1 || qr.Sets[0].Len() != 1 {
			return set, output.NewError(output.CodeGeneralError, "the profile's aggregate SELECT returned no row", "")
		}
		rs := qr.Sets[0]
		cell := func(alias string) *string {
			i := slices.Index(rs.Columns, alias)
			if i < 0 || rs.IsNull(0, i) {
				return nil
			}
			return ptr(rs.Rows[0][i])
		}
		rows := cell("rows")
		for i, pc := range chunk {
			nulls := cell(nullsAlias(i))
			set.Rows = append(set.Rows, []*string{
				ptr(pc.col.Name), ptr(pc.col.Type), rows, nulls, nullPct(nulls, rows),
				cell(distinctAlias(i)), cell(minAlias(i)), cell(maxAlias(i)), cell(minLenAlias(i)), cell(maxLenAlias(i)),
			})
		}
	}
	set.TotalRowCount = len(set.Rows)
	return set, nil
}

// nullPct is nulls as a percentage of rows, two decimals; NULL with no rows.
func nullPct(nulls, rows *string) *string {
	if nulls == nil || rows == nil {
		return nil
	}
	n, err1 := strconv.ParseInt(*nulls, 10, 64)
	r, err2 := strconv.ParseInt(*rows, 10, 64)
	if err1 != nil || err2 != nil || r == 0 {
		return nil
	}
	return ptr(strconv.FormatFloat(float64(n)*100/float64(r), 'f', 2, 64))
}

// topValuesSet is set top_values: each column with distinct, its answer's
// rows in order.
func topValuesSet(cols []profiledColumn, answers []*query.Result) output.Set {
	set := output.Set{Name: "top_values", Columns: []output.Column{
		{Name: "column", Type: "text"}, {Name: "value", Type: "text", Nullable: true}, {Name: "count", Type: "int8"},
	}}
	k := 0
	for _, pc := range cols {
		if !pc.agg.distinct {
			continue
		}
		qr := answers[k]
		k++
		if len(qr.Sets) != 1 {
			continue
		}
		rs := qr.Sets[0]
		for r := range rs.Len() {
			var value *string
			if !rs.IsNull(r, 0) {
				value = ptr(rs.Rows[r][0])
			}
			set.Rows = append(set.Rows, []*string{ptr(pc.col.Name), value, ptr(rs.Rows[r][1])})
		}
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
