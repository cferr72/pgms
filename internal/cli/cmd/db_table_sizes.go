package cmd

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// defaultTableTop is db table-sizes' --top default: the SSMS report's "Top
// Tables", as gossms's.
const defaultTableTop = 20

// tableSortKeys is --sort-by's enum; the first is the default.
var tableSortKeys = []string{"total", "rows", "data", "indexes"}

func dbTableSizesCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"db", "table-sizes"},
		Summary: "List a database's largest tables: estimated rows, total, data and index size",
		Description: "One row per table, partitions included, read inside the database in one round trip " +
			"(pgmo Database.TableSizes): total is pg_total_relation_size, data pg_table_size (the table's main " +
			"data, free space and visibility maps and its TOAST table), indexes pg_indexes_size (every index on " +
			"it, its TOAST table's included). A partitioned table's own sizes are 0: its rows are in its " +
			"partitions, each listed on its own. rows is the planner's estimate (reltuples) as of the last " +
			"VACUUM, ANALYZE or CREATE INDEX, NULL when none has run, not a count. The system catalogs and " +
			"information_schema are left out. Any role may read the sizes; the server stats each file on every " +
			"call. --sort-by orders largest first (default total), schema and table name breaking ties, a NULL " +
			"rows last; --top keeps that many rows (default 20, 0 for every table); --schema keeps the one " +
			"schema, its name folded as PostgreSQL folds an identifier (\"Sales\" quoted keeps its case). A " +
			"database the role cannot connect to fails: exit 9 for a missing CONNECT, 8 for a database nobody " +
			"can connect to.",
		Args: []spec.Arg{{Name: "name", Help: "Database name, exactly as stored", Required: true}},
		Options: append(ConnectOptions(),
			spec.Option{Name: optTop, Type: spec.TypeInt, Default: strconv.Itoa(defaultTableTop),
				Help: "Keep this many tables, the largest first; 0 for every table"},
			spec.Option{Name: optSchema, Type: spec.TypeString, Help: "Only tables in this schema (folded as an identifier)"},
			spec.Option{Name: optSortBy, Type: spec.TypeEnum, Enum: tableSortKeys, Default: tableSortKeys[0],
				Help: "Order the tables, largest first: total, rows, data or indexes"},
			unitOption(),
		),
		Class: spec.ClassRead,
		Run:   d.dbTableSizes,
		Examples: []string{
			"pgms db table-sizes -p dev appdb",
			"pgms db table-sizes -p dev appdb --top 10 --sort-by rows",
			"pgms db table-sizes -p dev appdb --schema sales --top 0 --unit kb -o json",
		},
	}
}

func (d Deps) dbTableSizes(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	top := inv.Values[optTop].(int)
	if top < 0 {
		return nil, usageError(fmt.Sprintf("--top: %d is negative", top),
			"Give the number of tables to keep, or --top 0 for every table.")
	}
	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	t, err := storageDatabase(ctx, sc.Server, inv.Args[0], res)
	if err == nil && t.Unreadable != "" {
		err = t.unreadableError()
	}
	if err != nil {
		return res, err
	}
	// The filter is pushed into the query; pgmo folds the typed schema.
	system := false
	f := pgmo.ObjectFilter{System: &system}
	if schema, _ := inv.Values[optSchema].(string); schema != "" {
		f.Schema = []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: schema}}
	}
	tables, err := t.DB.TableSizes(ctx, f)
	if err != nil {
		return res, readError(err)
	}
	sortTableSizes(tables, inv.Values[optSortBy].(string))
	if top > 0 && len(tables) > top {
		tables = tables[:top]
	}
	res.Sets = []output.Set{tableSizeSet(tables, unitOf(inv))}
	return res, nil
}

// sortTableSizes orders tables by --sort-by, largest first; by rows, a table
// never analyzed (-1) sorts last. Ties go by schema, then name.
func sortTableSizes(tables []*pgmo.TableSizeRow, by string) {
	figure := func(ts *pgmo.TableSizeRow) int64 {
		switch by {
		case "rows":
			return ts.RowEstimate
		case "data":
			return ts.Data
		case "indexes":
			return ts.Indexes
		}
		return ts.Total
	}
	slices.SortStableFunc(tables, func(a, b *pgmo.TableSizeRow) int {
		return cmp.Or(cmp.Compare(figure(b), figure(a)), cmp.Compare(a.Schema, b.Schema), cmp.Compare(a.Name, b.Name))
	})
}

// tableSizeSet is tables as db table-sizes' result set, sizes in u.
func tableSizeSet(tables []*pgmo.TableSizeRow, u sizeUnit) output.Set {
	set := output.Set{Columns: []output.Column{
		{Name: "schema", Type: "text"}, {Name: "table", Type: "text"}, {Name: "rows", Type: "int8", Nullable: true},
		u.column("total", false), u.column("data", false), u.column("indexes", false),
	}}
	for _, ts := range tables {
		var rows *string
		if ts.RowEstimate >= 0 {
			rows = ptr(strconv.FormatInt(ts.RowEstimate, 10))
		}
		set.Rows = append(set.Rows, []*string{ptr(ts.Schema), ptr(ts.Name), rows,
			u.cell(ts.Total), u.cell(ts.Data), u.cell(ts.Indexes)})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
