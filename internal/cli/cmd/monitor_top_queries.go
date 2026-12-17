package cmd

import (
	"context"
	"fmt"
	"strconv"

	"github.com/radix29/pgmo"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// The monitor top-queries options. --statement-database, not --database:
// that is the connection's -d (gossms's --plan-database). --top is db
// table-sizes' name.
const (
	optBy                 = "by"
	optStatementDatabase  = "statement-database"
	defaultTopQueries     = 20
	statStatementsExtName = "pg_stat_statements"
)

// topQueriesBy is --by's values, each pgmo's ranking, in the TUI's Top
// Queries Order selector's order; the first is the default.
var topQueriesBy = []struct {
	name  string
	order pgmo.StatementOrder
}{
	{"total-time", pgmo.StatementsByTotalTime},
	{"mean-time", pgmo.StatementsByMeanTime},
	{"calls", pgmo.StatementsByCalls},
	{"rows", pgmo.StatementsByRows},
	{"shared-blocks", pgmo.StatementsBySharedBlocks},
	{"blocks-read", pgmo.StatementsBySharedBlocksRead},
	{"temp-blocks", pgmo.StatementsByTempBlocks},
}

func topQueriesByNames() []string {
	out := make([]string, len(topQueriesBy))
	for i, b := range topQueriesBy {
		out[i] = b.name
	}
	return out
}

func monitorTopQueriesCommand(d Deps) *spec.Command {
	names := topQueriesByNames()
	return &spec.Command{
		Path:    []string{"monitor", "top-queries"},
		Summary: "Rank the server's statements by time, calls, rows or blocks (pg_stat_statements)",
		Description: "pg_stat_statements: one row per normalized statement per role, database and nesting level, " +
			"its totals since the entry began counting (stats_since, from the extension's 1.11; statsReset is " +
			"when every entry was last reset). The counters are cluster-wide, so they are read through the " +
			"connection's database (-d), which must have the extension (CREATE EXTENSION " + statStatementsExtName +
			") with the module in shared_preload_libraries: either missing is exit 11, the message naming " +
			"which. --by ranks, highest first: total-time (execution and planning, the default), mean-time " +
			"(execution per call), calls, rows, shared-blocks (hit and read), blocks-read (read from outside " +
			"shared buffers), temp-blocks (read and written). Set queries, --top rows (default 20): times in " +
			"milliseconds, three decimals; plan_ms counted only with pg_stat_statements.track_planning; " +
			"database and role are NULL for one dropped since; query is the statement with its constants as $1, $2, …; top_level false for one run inside a " +
			"function (counted with pg_stat_statements.track = all). --statement-database keeps the statements " +
			"run in that database (exact name; exit 8 when there is none). Without " + readAllStats + " " +
			"another role's statements show their counters but not their query or query_id, warned. " +
			"deallocations counts the entries evicted (pg_stat_statements.max) since the reset: some " +
			"statements' history is then lost, warned.",
		Options: append(ConnectOptions(),
			spec.Option{Name: optBy, Type: spec.TypeEnum, Enum: names, Default: names[0], Help: "The figure to rank by"},
			spec.Option{Name: optTop, Type: spec.TypeInt, Default: strconv.Itoa(defaultTopQueries),
				Help: "Keep this many statements, the highest first"},
			spec.Option{Name: optStatementDatabase, Type: spec.TypeString,
				Help: "Only statements run in this database (exact name); -d is the one the CLI connects to"},
		),
		Class: spec.ClassRead,
		Run:   d.monitorTopQueries,
		Examples: []string{
			"pgms monitor top-queries -p prod-ro",
			"pgms monitor top-queries --by mean-time --top 10 -p prod-ro -o json",
			"pgms monitor top-queries --statement-database sales --by temp-blocks -p prod-ro",
		},
	}
}

func (d Deps) monitorTopQueries(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	by := inv.Values[optBy].(string)
	var order pgmo.StatementOrder
	for _, b := range topQueriesBy {
		if b.name == by {
			order = b.order
		}
	}
	top := inv.Values[optTop].(int)
	if top < 1 {
		return nil, usageError(fmt.Sprintf("--top: %d is not a number of statements", top),
			"Give the number of statements to keep, 1 or more.")
	}
	database, _ := inv.Values[optStatementDatabase].(string)

	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	srv := sc.Server

	opts := pgmo.TopStatementsOptions{OrderBy: order, Limit: top}
	if database != "" {
		db, err := srv.DatabaseByName(ctx, database)
		if err != nil {
			return res, readError(err)
		}
		opts.DatabaseOID = db.OID
	}
	p, err := srv.DatabaseRef(srv.CurrentDatabase()).StatStatements(ctx)
	if err != nil {
		return res, readError(err)
	}
	if err := p.Available(); err != nil {
		e := readError(err)
		e.Hint = "The counters are cluster-wide: connect (-d) to a database that has the extension, or have it " +
			"created there (and " + statStatementsExtName + " added to shared_preload_libraries, which needs a restart)."
		return res, e
	}
	stats, err := p.Top(ctx, opts)
	if err != nil {
		return res, readError(err)
	}

	res.Fields = []output.Field{
		{Key: "rankedBy", Value: by},
		{Key: "extensionVersion", Value: p.Version},
		{Key: "track", Value: p.Track},
		{Key: "trackPlanning", Value: boolText(p.TrackPlanning)},
		{Key: "max", Value: strconv.Itoa(p.Max)},
		{Key: "deallocations", Value: strconv.FormatInt(p.Deallocations, 10)},
		timeField("statsReset", p.StatsReset),
	}
	hidden := 0
	for _, s := range stats {
		if s.DetailsHidden {
			hidden++
		}
	}
	if hidden > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d of the statements are other roles': the server withholds "+
			"their query and query_id from a role without %s or those roles' privileges.", hidden, readAllStats))
	}
	if p.Deallocations > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d entries were evicted since the reset "+
			"(pg_stat_statements.max %d): the evicted statements' counts are lost, and an entry made again "+
			"since counts from then.", p.Deallocations, p.Max))
	}
	res.Sets = []output.Set{topQueriesSet(stats)}
	return res, nil
}

// topQueriesSet is monitor top-queries' queries set.
func topQueriesSet(stats []*pgmo.StatementStats) output.Set {
	set := output.Set{Name: "queries", Columns: []output.Column{
		{Name: "n", Type: "int4"}, {Name: "database", Type: "text", Nullable: true},
		{Name: "role", Type: "text", Nullable: true}, {Name: "top_level", Type: "bool"},
		{Name: "query_id", Type: "int8", Nullable: true}, {Name: "calls", Type: "int8"},
		{Name: "total_ms", Type: "numeric"}, {Name: "mean_ms", Type: "numeric"},
		{Name: "min_ms", Type: "numeric"}, {Name: "max_ms", Type: "numeric"},
		{Name: "stddev_ms", Type: "numeric"}, {Name: "plans", Type: "int8"}, {Name: "plan_ms", Type: "numeric"},
		{Name: "rows", Type: "int8"}, {Name: "shared_blks_hit", Type: "int8"},
		{Name: "shared_blks_read", Type: "int8"}, {Name: "temp_blks_read", Type: "int8"},
		{Name: "temp_blks_written", Type: "int8"}, {Name: "wal_bytes", Type: "numeric"},
		{Name: "stats_since", Type: "timestamptz", Nullable: true}, {Name: "query", Type: "text", Nullable: true},
	}}
	for i, s := range stats {
		set.Rows = append(set.Rows, []*string{
			ptr(strconv.Itoa(i + 1)), orNull(s.Database), orNull(s.Role), boolCell(s.TopLevel),
			queryIDCell(s.QueryID), int64Cell(s.Calls),
			msCell(s.TotalExecTime + s.TotalPlanTime), msCell(s.MeanExecTime), msCell(s.MinExecTime),
			msCell(s.MaxExecTime), msCell(s.StddevExecTime), int64Cell(s.Plans), msCell(s.TotalPlanTime),
			int64Cell(s.Rows), int64Cell(s.SharedBlocksHit), int64Cell(s.SharedBlocksRead),
			int64Cell(s.TempBlocksRead), int64Cell(s.TempBlocksWritten), int64Cell(s.WALBytes),
			timeCell(s.StatsSince), orNull(s.Query),
		})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
