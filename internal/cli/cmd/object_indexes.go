package cmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// object indexes' --fragmentation, off unless given (gossms's D5): the read
// scans every index.
const optFragmentation = "fragmentation"

// pgStatScanTables is the predefined role pgstattuple's functions are
// granted to, which --fragmentation needs (or a superuser).
const pgStatScanTables = "pg_stat_scan_tables"

// relationArg is the object argument of the commands that read a table's or
// a materialized view's storage and statistics.
var relationArg = spec.Arg{Name: "object", Required: true, Format: "schema.name",
	Help: "The table or materialized view: schema.name, or a name alone when one schema has it"}

func (d Deps) objectIndexesCommand() *spec.Command {
	return &spec.Command{
		Path:    []string{"object", "indexes"},
		Summary: "List a table's or materialized view's indexes with their columns, size and usage",
		Description: "One row per index, by name: access method, uniqueness, the constraint it backs, key and " +
			"INCLUDE columns, a partial index's predicate, valid (false: a failed CREATE INDEX CONCURRENTLY, " +
			"unusable), size, and the scans the server has counted since its statistics were last reset " +
			"(pg_stat_all_indexes, any role may read them) — last_scan from PostgreSQL 16, NULL before. " +
			"tuples_read are the index entries the scans returned, tuples_fetched the table rows a plain index " +
			"scan fetched through them. With the track_counts setting off nothing is counted, so a zero is no " +
			"evidence an index is unused; the answer warns of it. A partitioned table's own indexes have no storage and no scans: their " +
			"partitions' indexes do. --fragmentation adds each B-tree's pgstatindex: leaf density, leaf " +
			"fragmentation, leaf and deleted pages — it reads every page, so it is off by default; it needs " +
			"the pgstattuple extension in the database and a superuser or " + pgStatScanTables + ". Other " +
			"access methods have those columns NULL.",
		Args: []spec.Arg{relationArg},
		Options: append(ConnectOptions(), unitOption(),
			spec.Option{Name: optFragmentation, Type: spec.TypeBool,
				Help: "Also measure each B-tree with pgstatindex, reading it whole"},
		),
		Class: spec.ClassRead,
		Run:   d.objectIndexes,
		Examples: []string{
			"pgms object indexes -p dev sales.orders",
			"pgms object indexes -p dev sales.orders --fragmentation -o json",
		},
	}
}

func (d Deps) objectStatsCommand() *spec.Command {
	return &spec.Command{
		Path:    []string{"object", "stats"},
		Summary: "Show a table's or materialized view's planner statistics and when they were gathered",
		Description: "A record — the object, rowEstimate (reltuples), when it was last analyzed by hand and by " +
			"autovacuum, how often, and the rows modified since (pg_stat_all_tables) — and two sets. columns, " +
			"one row per column (pg_stats): null_frac, avg_width, n_distinct (above zero a count, below zero " +
			"minus a fraction of the rows: -1 all distinct), correlation of physical to logical order, the " +
			"most-common-values and histogram-bounds counts, and the column's statistics target (-1: " +
			"default_statistics_target). inherited marks the statistics of a table with its inheritance " +
			"children or partitions; such a table may have both rows per column. statistics, one row per " +
			"extended statistics object (CREATE STATISTICS, pg_stats_ext): its kinds and columns, whether " +
			"ANALYZE built it, its ndistinct and dependencies as the server prints them (keyed by column " +
			"number), its most-common-values count. A column the role has no SELECT on, and an object on a " +
			"table whose owner's role it is not a member of, show no statistics, warned; so does one never " +
			"analyzed.",
		Args:    []spec.Arg{relationArg},
		Options: ConnectOptions(),
		Class:   spec.ClassRead,
		Run:     d.objectStats,
		Examples: []string{
			"pgms object stats -p dev sales.orders",
			"pgms object stats -p dev sales.orders -o json",
		},
	}
}

// relation is what object indexes and stats read from: exactly one is set.
type relation struct {
	table *pgmo.Table
	mview *pgmo.MaterializedView
}

// oid is the relation's OID.
func (r relation) oid() pgmo.OID {
	if r.table != nil {
		return r.table.OID
	}
	return r.mview.OID
}

// lookupRelation is lookupObject for the commands that take a table or a
// materialized view: anything else is a usage error naming its kind. The
// caller closes the connection through the returned func.
func (d Deps) lookupRelation(ctx context.Context, inv *spec.Invocation, res *output.Result, what string) (*pgmo.Database, *pgmo.SearchResult, relation, func(), error) {
	dbase, o, done, err := d.lookupObject(ctx, inv, res)
	if err != nil {
		return nil, nil, relation{}, nil, err
	}
	var r relation
	switch kind := kindOf(o.Type); kind {
	case kindTable:
		r.table, err = dbase.TableByName(ctx, o.Schema, o.Name)
	case kindMaterializedView:
		r.mview, err = dbase.MaterializedViewByName(ctx, o.Schema, o.Name)
	default:
		done()
		return nil, nil, relation{}, nil, usageError(fmt.Sprintf("%s is a %s, which has no %s", o.Identity, kind, what),
			"Give a table or a materialized view; `pgms object describe` shows any object.")
	}
	if err != nil {
		done()
		return nil, nil, relation{}, nil, readError(err)
	}
	return dbase, o, r, done, nil
}

// timeCell is a timestamp cell as record fields show one (recordTime),
// NULL for the zero time: never happened, or not read.
func timeCell(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	return ptr(recordTime(t))
}

// timeField is timeCell as a record field.
func timeField(key string, t time.Time) output.Field {
	if t.IsZero() {
		return output.Field{Key: key, Null: true}
	}
	return output.Field{Key: key, Value: recordTime(t)}
}

// real4Cell is a float4 (real) cell, its shortest text at float4
// precision, as the server prints it.
func real4Cell(f float32) *string { return ptr(strconv.FormatFloat(float64(f), 'g', -1, 32)) }

// pct2 is a percentage with two decimals, NULL for NaN (pgstatindex's
// density of an index with no leaf page).
func pct2(f float64) *string {
	if f != f {
		return nil
	}
	return ptr(strconv.FormatFloat(f, 'f', 2, 64))
}

func (d Deps) objectIndexes(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	dbase, o, rel, done, err := d.lookupRelation(ctx, inv, res, "indexes")
	if err != nil {
		return res, err
	}
	defer done()

	var (
		idx   []*pgmo.Index
		sizes []*pgmo.IndexSize
	)
	if rel.table != nil {
		if idx, err = rel.table.Indexes(ctx); err == nil {
			sizes, err = rel.table.IndexSizes(ctx)
		}
	} else {
		if idx, err = rel.mview.Indexes(ctx); err == nil {
			sizes, err = rel.mview.IndexSizes(ctx)
		}
	}
	var usage []*pgmo.IndexStats
	if err == nil {
		usage, err = dbase.IndexStats(ctx, pgmo.ObjectFilter{
			Schema: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(o.Schema)}}})
	}
	if err != nil {
		return res, readError(err)
	}
	sizeByOID := map[pgmo.OID]int64{}
	for _, s := range sizes {
		sizeByOID[s.OID] = s.Size
	}
	usageByOID := map[pgmo.OID]*pgmo.IndexStats{}
	for _, u := range usage {
		if u.TableOID == rel.oid() {
			usageByOID[u.OID] = u
		}
	}

	measure := inv.Values[optFragmentation].(bool)
	frag := map[pgmo.OID]*pgmo.BTreeIndexStats{}
	if measure {
		for _, i := range idx {
			// A partitioned table's own index has no pages to read.
			if i.Method != "btree" || sizeByOID[i.OID] == 0 {
				continue
			}
			bs, err := dbase.BTreeIndexStats(ctx, o.Schema, i.Name)
			if err != nil {
				return res, fragmentationError(err)
			}
			frag[i.OID] = bs
		}
	}

	u := unitOf(inv)
	cols := []output.Column{
		{Name: "name", Type: "text"}, {Name: "method", Type: "text"}, {Name: "unique", Type: "bool"},
		{Name: "primary_key", Type: "bool"}, {Name: "constraint", Type: "text", Nullable: true},
		{Name: "key_columns", Type: "text"}, {Name: "included_columns", Type: "text", Nullable: true},
		{Name: "predicate", Type: "text", Nullable: true}, {Name: "valid", Type: "bool"},
		u.column("size", false),
		{Name: "scans", Type: "int8", Nullable: true}, {Name: "last_scan", Type: "timestamptz", Nullable: true},
		{Name: "tuples_read", Type: "int8", Nullable: true}, {Name: "tuples_fetched", Type: "int8", Nullable: true},
	}
	if measure {
		cols = append(cols,
			output.Column{Name: "avg_leaf_density_pct", Type: "numeric", Nullable: true},
			output.Column{Name: "leaf_fragmentation_pct", Type: "numeric", Nullable: true},
			output.Column{Name: "leaf_pages", Type: "int8", Nullable: true},
			output.Column{Name: "deleted_pages", Type: "int8", Nullable: true})
	}
	set := output.Set{Name: "indexes", Columns: cols}
	for _, i := range idx {
		row := []*string{ptr(i.Name), ptr(i.Method), boolCell(i.Unique), boolCell(i.Primary), nonEmpty(i.Constraint),
			ptr(strings.Join(i.KeyColumns, ", ")), nonEmpty(strings.Join(i.IncludedColumns, ", ")),
			nonEmpty(i.Predicate), boolCell(i.Valid), u.cell(sizeByOID[i.OID])}
		if s := usageByOID[i.OID]; s != nil {
			row = append(row, int64Cell(s.Scans), timeCell(s.LastScan), int64Cell(s.TuplesRead), int64Cell(s.TuplesFetched))
		} else {
			// No row: a partitioned table's own index has none.
			row = append(row, make([]*string, 4)...)
		}
		if measure {
			if f := frag[i.OID]; f != nil {
				row = append(row, pct2(f.AvgLeafDensity), pct2(f.LeafFragmentation),
					int64Cell(f.LeafPages), int64Cell(f.DeletedPages))
			} else {
				row = append(row, make([]*string, 4)...)
			}
		}
		set.Rows = append(set.Rows, row)
	}
	set.TotalRowCount = len(set.Rows)
	res.Fields = objectFields(o)
	res.Sets = []output.Set{set}
	if len(set.Rows) > 0 {
		track, err := dbase.Server().SettingByName(ctx, "track_counts")
		if err != nil {
			return res, readError(err)
		}
		if track.Value == "off" {
			res.Warnings = append(res.Warnings, trackCountsWarning)
		}
	}
	return res, nil
}

// trackCountsWarning is object indexes' when track_counts is off for this
// connection — by the server, the database or the role: a scan by such a
// session is not counted (checked on pg15 and pg18).
const trackCountsWarning = "track_counts is off here, so scans, last_scan, tuples_read and tuples_fetched " +
	"are not being counted: a zero or an old value does not mean the index is unused."

// fragmentationError is a failed pgstatindex read, hinted with what it
// needs.
func fragmentationError(err error) *output.Error {
	e := readError(err)
	switch {
	case errors.Is(err, pgmo.ErrUnsupported):
		e.Hint = "--fragmentation reads pgstatindex, from the pgstattuple extension: CREATE EXTENSION pgstattuple " +
			"in this database (a superuser, or the database owner where it is trusted), or leave --fragmentation out."
	case e.Code == output.CodePermissionDenied:
		e.Hint = "pgstatindex needs a superuser or membership in " + pgStatScanTables + " (GRANT " + pgStatScanTables +
			" TO the role); pg_monitor includes it."
	}
	return e
}

func (d Deps) objectStats(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	dbase, o, rel, done, err := d.lookupRelation(ctx, inv, res, "statistics")
	if err != nil {
		return res, err
	}
	defer done()

	var (
		cols    []*pgmo.ColumnStatistics
		objects []*pgmo.StatisticsObject
		ext     []*pgmo.ExtendedStatistics
		rows    int64
	)
	if rel.table != nil {
		rows = rel.table.RowEstimate
		if cols, err = rel.table.ColumnStatistics(ctx); err == nil {
			if objects, err = rel.table.StatisticsObjects(ctx); err == nil {
				ext, err = rel.table.ExtendedStatistics(ctx)
			}
		}
	} else {
		rows = rel.mview.RowEstimate
		if cols, err = rel.mview.ColumnStatistics(ctx); err == nil {
			if objects, err = rel.mview.StatisticsObjects(ctx); err == nil {
				ext, err = rel.mview.ExtendedStatistics(ctx)
			}
		}
	}
	var counters []*pgmo.TableStats
	if err == nil {
		counters, err = dbase.TableStats(ctx, pgmo.ObjectFilter{
			Schema: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(o.Schema)}},
			Name:   []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(o.Name)}}})
	}
	if err != nil {
		return res, readError(err)
	}

	res.Fields = append(objectFields(o), rowEstimateField(rows))
	var ts *pgmo.TableStats
	for _, t := range counters {
		if t.OID == rel.oid() {
			ts = t
		}
	}
	if ts == nil {
		// Before 16 a partitioned table has no pg_stat_all_tables row.
		res.Fields = append(res.Fields, output.Field{Key: "lastAnalyze", Null: true},
			output.Field{Key: "lastAutoanalyze", Null: true}, output.Field{Key: "analyzeCount", Null: true},
			output.Field{Key: "autoanalyzeCount", Null: true}, output.Field{Key: "modifiedSinceAnalyze", Null: true})
	} else {
		res.Fields = append(res.Fields, timeField("lastAnalyze", ts.LastAnalyze),
			timeField("lastAutoanalyze", ts.LastAutoanalyze),
			output.Field{Key: "analyzeCount", Value: strconv.FormatInt(ts.AnalyzeCount, 10)},
			output.Field{Key: "autoanalyzeCount", Value: strconv.FormatInt(ts.AutoanalyzeCount, 10)},
			output.Field{Key: "modifiedSinceAnalyze", Value: strconv.FormatInt(ts.ModifiedSinceAnalyze, 10)})
	}

	sets, warnings := statisticsSets(o.Identity, cols, objects, ext)
	res.Sets, res.Warnings = sets, append(res.Warnings, warnings...)
	return res, nil
}

// statisticsSets is object stats' columns and statistics sets, and the
// warnings for what they leave NULL: hidden from the role, or never
// analyzed. identity is the relation's, for the ANALYZE hint.
func statisticsSets(identity string, cols []*pgmo.ColumnStatistics, objects []*pgmo.StatisticsObject,
	ext []*pgmo.ExtendedStatistics) (sets []output.Set, warnings []string) {
	colSet := output.Set{Name: "columns", Columns: []output.Column{
		{Name: "number", Type: "int2"}, {Name: "column", Type: "text"}, {Name: "inherited", Type: "bool", Nullable: true},
		{Name: "null_frac", Type: "float4", Nullable: true}, {Name: "avg_width", Type: "int4", Nullable: true},
		{Name: "n_distinct", Type: "float4", Nullable: true}, {Name: "correlation", Type: "float4", Nullable: true},
		{Name: "common_values", Type: "int4", Nullable: true}, {Name: "histogram_bounds", Type: "int4", Nullable: true},
		{Name: "statistics_target", Type: "int4"},
	}}
	hidden, unanalyzed := 0, 0
	columns := map[int]bool{} // a column has two rows where inherited too
	for _, c := range cols {
		columns[c.Number] = true
		row := []*string{ptr(strconv.Itoa(c.Number)), ptr(c.Column)}
		switch {
		case c.Analyzed:
			var corr *string
			if c.HasCorrelation {
				corr = real4Cell(c.Correlation)
			}
			row = append(row, boolCell(c.Inherited), real4Cell(c.NullFraction), ptr(strconv.Itoa(c.AvgWidth)),
				real4Cell(c.DistinctValues), corr, ptr(strconv.Itoa(c.CommonValues)),
				ptr(strconv.Itoa(c.HistogramBounds)))
		case !c.Visible:
			hidden++
			row = append(row, make([]*string, 7)...)
		default:
			unanalyzed++
			row = append(row, make([]*string, 7)...)
		}
		colSet.Rows = append(colSet.Rows, append(row, ptr(strconv.Itoa(c.StatisticsTarget))))
	}
	colSet.TotalRowCount = len(colSet.Rows)

	objByOID := map[pgmo.OID]*pgmo.StatisticsObject{}
	for _, s := range objects {
		objByOID[s.OID] = s
	}
	extSet := output.Set{Name: "statistics", Columns: []output.Column{
		{Name: "schema", Type: "text"}, {Name: "name", Type: "text"}, {Name: "kinds", Type: "text"},
		{Name: "columns", Type: "text"}, {Name: "statistics_target", Type: "int4"},
		{Name: "built", Type: "bool"}, {Name: "inherited", Type: "bool", Nullable: true},
		{Name: "ndistinct", Type: "text", Nullable: true}, {Name: "dependencies", Type: "text", Nullable: true},
		{Name: "common_values", Type: "int4", Nullable: true},
	}}
	hiddenExt, unbuilt := 0, 0
	for _, e := range ext {
		var kinds, targets []string
		target := -1
		if s := objByOID[e.OID]; s != nil {
			for _, k := range s.Kinds {
				kinds = append(kinds, k.String())
			}
			for _, c := range s.Columns {
				targets = append(targets, pgsql.QuoteIdent(c))
			}
			targets = append(targets, s.Expressions...)
			target = s.StatisticsTarget
		}
		row := []*string{ptr(e.Schema), ptr(e.Name), ptr(strings.Join(kinds, ", ")), ptr(strings.Join(targets, ", ")),
			ptr(strconv.Itoa(target)), boolCell(e.Built)}
		switch {
		case e.Built:
			row = append(row, boolCell(e.Inherited), nonEmpty(e.NDistinct), nonEmpty(e.Dependencies),
				ptr(strconv.Itoa(e.CommonValues)))
		case !e.Visible:
			hiddenExt++
			row = append(row, make([]*string, 4)...)
		default:
			unbuilt++
			row = append(row, make([]*string, 4)...)
		}
		extSet.Rows = append(extSet.Rows, row)
	}
	extSet.TotalRowCount = len(extSet.Rows)

	if hidden > 0 {
		warnings = append(warnings, fmt.Sprintf("%d of %d columns show no statistics because the role may "+
			"not read them: pg_stats needs SELECT on the column, and shows nothing of a table whose row security "+
			"applies to the role.", hidden, len(columns)))
	}
	if hiddenExt > 0 {
		warnings = append(warnings, fmt.Sprintf("%d statistics object(s) show no statistics because the "+
			"role may not read them: pg_stats_ext shows only tables whose owner's role it is a member of.", hiddenExt))
	}
	if unanalyzed > 0 || unbuilt > 0 {
		warnings = append(warnings, fmt.Sprintf("%d column(s) and %d statistics object(s) have no "+
			"statistics: never analyzed (ANALYZE %s gathers them).", unanalyzed, unbuilt, identity))
	}
	return []output.Set{colSet, extSet}, warnings
}
