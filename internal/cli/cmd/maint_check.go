package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/maintenance"
)

// maint checkdb and index-fragmentation: gossms's maint_checkdb.go and
// maint_index.go over amcheck and pgstattuple. PostgreSQL has no statement
// for either: each reads the database's relations (pgmo StorageRelations)
// and checks or measures them one by one, as pg_amcheck does. Both work in
// the connection's database (-d) and change nothing; checkdb is class admin
// all the same, as gossms's: it reads the whole database.

const (
	optNoIndex        = "no-index"
	optHeapAllIndexed = "heapallindexed"
	optParentCheck    = "parent-check"
	optRootDescend    = "rootdescend"
	optCheckUnique    = "checkunique"
	optSkip           = "skip"

	optMinPercent = "min-percent"
	optMinPages   = "min-pages"
)

// index-fragmentation's defaults: gossms's page count and row limit; the
// percentage is ReindexAdvice's for fragmentation, since a B-tree is built
// with a tenth of its leaves free and random inserts settle near a third.
const (
	defaultMinFragmentation = 30
	defaultMinPages         = 1000
	defaultFragmentationTop = 50
)

const (
	extAmcheck     = "amcheck"
	extPgstattuple = "pgstattuple"
)

// skipNone is --skip's default, pgmo.HeapCheckSkipNone.
const skipNone = "none"

func checkCommands(d Deps) []*spec.Command {
	return []*spec.Command{
		{
			Path:    []string{"maint", "checkdb"},
			Summary: "Check a database's tables and B-tree indexes for corruption (amcheck); never repairs",
			Description: "amcheck over the connection's database (-d), as pg_amcheck runs it: verify_heapam on every " +
				"table, materialized view and TOAST table, bt_index_check on every valid B-tree index, the system " +
				"catalogs' included. Other index methods, sequences and temporary tables are not checked. Needs " +
				"--allow admin, the amcheck extension in the database (exit 11 without) and a superuser or EXECUTE on " +
				"its functions (exit 9). It reads every page: hours on a large database, with heavy I/O; the checks " +
				"lock out no reads or writes unless --parent-check. The set errors has a row per problem; empty is a " +
				"clean database. Finding corruption is not a failure of the command: the status stays ok (exit 0), " +
				"corruptRelations and corruptionErrors count it, and a warning says so. A relation that could not be " +
				"checked is in the set unchecked, and the command then ends PARTIAL (exit 10). There is no repair: " +
				"an index is rebuilt with maint index-rebuild, a table restored from a backup. --dry-run lists the " +
				"relations it would check, in the set relations.",
			Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
				{Name: optNoIndex, Type: spec.TypeBool, Help: "Check the tables only"},
				{Name: optSkip, Type: spec.TypeEnum, Enum: []string{skipNone, string(pgmo.HeapCheckSkipAllVisible),
					string(pgmo.HeapCheckSkipAllFrozen)}, Default: skipNone,
					Help: "Table pages to skip, by the visibility map (faster)"},
				{Name: optHeapAllIndexed, Type: spec.TypeBool, Help: "Also check that every table row is in each index (slower)"},
				{Name: optParentCheck, Type: spec.TypeBool,
					Help: "Check the indexes' parent pages too; blocks writes to each table meanwhile, and not on a standby"},
				{Name: optRootDescend, Type: spec.TypeBool, Help: "Find each index entry again from the root (needs --parent-check)"},
				{Name: optCheckUnique, Type: spec.TypeBool, Help: "Check unique indexes for duplicates (amcheck 1.4: PostgreSQL 17)"},
			}),
			Class: spec.ClassAdmin,
			Run:   d.maintCheckDB,
			Examples: []string{
				"pgms maint checkdb -p dev -d sales --allow admin",
				"pgms maint checkdb -p dev -d sales --heapallindexed --allow admin --dry-run",
			},
		},
		{
			Path:    []string{"maint", "index-fragmentation"},
			Summary: "List the sparse and fragmented B-tree indexes of the connection's database, the worst first",
			Description: "pgstatindex on each valid B-tree index of the connection's database (-d), the system schemas' " +
				"left out: avg_leaf_density_pct is how full its leaf pages are (90 when just built), " +
				"leaf_fragmentation_pct the share of them out of physical order. Listed are the indexes with at least " +
				"--min-pages leaf pages (default 1000: a small index's percentages mean nothing) whose fragmentation, " +
				"or whose leaf pages' free space (100 less the density), is at least --min-percent (default 30), " +
				"ordered by the greater of the two. suggestion is advice only: rebuild below 50 % density or above " +
				"30 % fragmentation (maint index-rebuild does it), else none. --schema keeps one schema, --top the " +
				"worst rows (default 50, 0 for all). It reads every page of every index: slow on a large " +
				"database. Needs the pgstattuple extension in the database (exit 11 without) and a superuser or " +
				pgStatScanTables + " (exit 9).",
			Options: append(ConnectOptions(),
				spec.Option{Name: optMinPercent, Type: spec.TypeInt, Default: strconv.Itoa(defaultMinFragmentation),
					Help: "Only indexes at least this fragmented, or with this much free leaf space, in percent (0-100)"},
				spec.Option{Name: optMinPages, Type: spec.TypeInt, Default: strconv.Itoa(defaultMinPages),
					Help: "Only indexes with at least this many leaf pages"},
				spec.Option{Name: optSchema, Type: spec.TypeString, Help: "Only indexes in this schema (folded as an identifier)"},
				spec.Option{Name: optTop, Type: spec.TypeInt, Default: strconv.Itoa(defaultFragmentationTop),
					Help: "Keep this many indexes, the worst first; 0 for all"},
			),
			Class: spec.ClassRead,
			Run:   d.maintIndexFragmentation,
			Examples: []string{
				"pgms maint index-fragmentation -p prod-ro -d sales",
				"pgms maint index-fragmentation -p dev -d sales --schema app --min-pages 100 -o json",
			},
		},
	}
}

// needExtension refuses (UNSUPPORTED) when dbase does not have extension
// name installed, naming what to run.
func needExtension(ctx context.Context, dbase *pgmo.Database, name, command string) (*pgmo.Extension, error) {
	x, err := dbase.ExtensionByName(ctx, name)
	if errors.Is(err, pgmo.ErrNotFound) {
		return nil, output.NewError(output.CodeUnsupported,
			fmt.Sprintf("the extension %s is not installed in database %s", name, pgsql.QuoteIdent(dbase.Name)),
			fmt.Sprintf("%s reads through it: CREATE EXTENSION %s in this database (a superuser).", command, name))
	}
	if err != nil {
		return nil, readError(err)
	}
	return x, nil
}

// versionAtLeast reports an extension version, major.minor, of at least the
// one given; one that does not read so is taken as newer, for the server to
// answer.
func versionAtLeast(version string, major, minor int) bool {
	var a, b int
	if n, _ := fmt.Sscanf(version, "%d.%d", &a, &b); n != 2 {
		return true
	}
	return a > major || a == major && b >= minor
}

// stopsScan reports an error that would meet every relation after this one
// too — the call cancelled, the connection gone, a privilege, a version —
// as against one the server raised about this relation.
func stopsScan(ctx context.Context, err error) bool {
	if ctx.Err() != nil || pgmo.IsPermissionDenied(err) {
		return true
	}
	pe, ok := pgmo.AsPgError(err)
	return !ok || pe.Severity == "FATAL" || pe.Severity == "PANIC"
}

// checkCounts is what checkdb's record says of a run.
type checkCounts struct{ tables, indexes, corrupt, problems int }

func (d Deps) maintCheckDB(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	on := func(opt string) bool { return inv.Values[opt].(bool) }
	idx := pgmo.IndexCheckOptions{Parent: on(optParentCheck), HeapAllIndexed: on(optHeapAllIndexed),
		RootDescend: on(optRootDescend), CheckUnique: on(optCheckUnique)}
	noIndex := on(optNoIndex)
	switch {
	case noIndex && idx != (pgmo.IndexCheckOptions{}):
		return nil, usageError("--"+optNoIndex+" leaves out the indexes the other options check",
			"Leave --"+optNoIndex+" out, or --"+strings.Join([]string{optHeapAllIndexed, optParentCheck, optRootDescend, optCheckUnique}, ", --")+".")
	case idx.RootDescend && !idx.Parent:
		return nil, usageError("--"+optRootDescend+" needs --"+optParentCheck, "Add --"+optParentCheck+", which blocks writes to each table meanwhile.")
	}
	skip := inv.Values[optSkip].(string)
	heap := pgmo.HeapCheckOptions{CheckToast: true}
	if skip != skipNone {
		heap.Skip = pgmo.HeapCheckSkip(skip)
	}

	res := &output.Result{}
	sc, err := d.connectGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	dbase := sc.Server.DatabaseRef(sc.Server.CurrentDatabase())
	x, err := needExtension(ctx, dbase, extAmcheck, "maint checkdb")
	if err != nil {
		return res, err
	}
	if idx.CheckUnique && !versionAtLeast(x.Version, 1, 4) {
		// Before the first check: pgmo refuses it at the first index.
		return res, output.NewError(output.CodeUnsupported,
			fmt.Sprintf("--%s needs amcheck 1.4 (PostgreSQL 17); this database has %s", optCheckUnique, x.Version),
			"Leave it out, or on PostgreSQL 17 and later run ALTER EXTENSION amcheck UPDATE.")
	}
	if idx.Parent {
		info, err := sc.Server.Info(ctx)
		if err != nil {
			return res, readError(err)
		}
		if info.InRecovery {
			return res, output.NewError(output.CodeUnsupported, "--"+optParentCheck+" cannot run on a standby: it takes a SHARE lock",
				"Leave it out, or check the primary.")
		}
	}
	rels, err := dbase.StorageRelations(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return res, readError(err)
	}
	if noIndex {
		rels = slices.DeleteFunc(rels, func(r *pgmo.StorageRelation) bool { return r.Kind == pgmo.RelationIndex })
	}
	res.Fields = []output.Field{
		{Key: "database", Value: dbase.Name},
		{Key: "amcheckVersion", Value: x.Version},
		{Key: "noIndex", Value: boolText(noIndex)},
		{Key: "skip", Value: skip},
		{Key: "heapallindexed", Value: boolText(idx.HeapAllIndexed)},
		{Key: "parentCheck", Value: boolText(idx.Parent)},
		{Key: "rootdescend", Value: boolText(idx.RootDescend)},
		{Key: "checkunique", Value: boolText(idx.CheckUnique)},
		{Key: "dryRun", Value: boolText(dryRun(inv))},
	}
	if dryRun(inv) {
		res.Sets = []output.Set{storageSet(rels)}
		return res, nil
	}
	return res, runChecks(ctx, dbase, rels, idx, heap, res)
}

// runChecks checks rels one by one into res: the counts, the set errors and,
// when some could not be checked, the set unchecked and PARTIAL. What was
// found before an error that ends the run is kept.
func runChecks(ctx context.Context, dbase *pgmo.Database, rels []*pgmo.StorageRelation,
	idx pgmo.IndexCheckOptions, heap pgmo.HeapCheckOptions, res *output.Result) error {
	var n checkCounts
	found := output.Set{Name: "errors", Columns: append(relationColumns(),
		output.Column{Name: "block", Type: "int8", Nullable: true}, output.Column{Name: "offset", Type: "int4", Nullable: true},
		output.Column{Name: "attribute", Type: "int4", Nullable: true}, output.Column{Name: "message", Type: "text"},
		output.Column{Name: "detail", Type: "text", Nullable: true})}
	unchecked := output.Set{Name: "unchecked", Columns: append(relationColumns(),
		output.Column{Name: "sqlstate", Type: "text"}, output.Column{Name: "message", Type: "text"})}

	var stop error
	for _, r := range rels {
		var (
			bad []pgmo.Corruption
			err error
		)
		if r.Kind == pgmo.RelationIndex {
			bad, err = dbase.CheckIndex(ctx, r.Schema, r.Name, idx)
		} else {
			bad, err = dbase.CheckHeap(ctx, r.Schema, r.Name, heap)
		}
		switch {
		case err == nil:
		case pgmo.IsUndefinedObject(err) && ctx.Err() == nil:
			// Dropped since the relations were read.
			continue
		case stopsScan(ctx, err):
			stop = checkError(err)
		default:
			pe, _ := pgmo.AsPgError(err)
			unchecked.Rows = append(unchecked.Rows, append(relationCells(r), ptr(pe.Code), ptr(pe.Message)))
			continue
		}
		if stop != nil {
			break
		}
		if r.Kind == pgmo.RelationIndex {
			n.indexes++
		} else {
			n.tables++
		}
		if len(bad) > 0 {
			n.corrupt++
			n.problems += len(bad)
		}
		for _, c := range bad {
			found.Rows = append(found.Rows, append(relationCells(r), placeCell(c.Block), placeCell(int64(c.Offset)),
				placeCell(int64(c.Attribute)), ptr(c.Message), nonEmpty(c.Detail)))
		}
	}
	found.TotalRowCount, unchecked.TotalRowCount = len(found.Rows), len(unchecked.Rows)
	res.Fields = append(res.Fields,
		output.Field{Key: "tablesChecked", Value: strconv.Itoa(n.tables)},
		output.Field{Key: "indexesChecked", Value: strconv.Itoa(n.indexes)},
		output.Field{Key: "corruptRelations", Value: strconv.Itoa(n.corrupt)},
		output.Field{Key: "corruptionErrors", Value: strconv.Itoa(n.problems)})
	res.Sets = []output.Set{found}
	if n.corrupt > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("amcheck found %d problems in %d relations. A corrupt index is "+
			"rebuilt from its table (maint index-rebuild); a corrupt table is restored from a backup taken before the "+
			"damage. Look for the cause first: storage, memory, or a changed collation for an index on text.", n.problems, n.corrupt))
	}
	if len(unchecked.Rows) > 0 {
		res.Sets = append(res.Sets, unchecked)
	}
	switch {
	case stop != nil:
		return stop
	case len(unchecked.Rows) > 0:
		return output.NewError(output.CodePartial, fmt.Sprintf("%d of %d relations could not be checked", len(unchecked.Rows), len(rels)),
			"The set unchecked has the server's reason for each.")
	}
	return nil
}

// checkError is an amcheck read's failure, hinted with what it needs.
func checkError(err error) *output.Error {
	e := readError(err)
	if e.Code == output.CodePermissionDenied {
		e.Hint = "amcheck's functions need a superuser, or EXECUTE granted on verify_heapam, bt_index_check and " +
			"(--" + optParentCheck + ") bt_index_parent_check."
	}
	return e
}

// relationColumns are the columns naming a relation in checkdb's sets;
// relationCells fills them. table is an index's.
func relationColumns() []output.Column {
	return []output.Column{{Name: "schema", Type: "text"}, {Name: "name", Type: "text"}, {Name: "type", Type: "text"},
		{Name: "table", Type: "text", Nullable: true}}
}

func relationCells(r *pgmo.StorageRelation) []*string {
	return []*string{ptr(r.Schema), ptr(r.Name), ptr(strings.ToLower(kindOf(r.Kind.String()))), nonEmpty(r.Table)}
}

// placeCell is a Corruption's block, offset or attribute: NULL for -1, none.
func placeCell(n int64) *string {
	if n < 0 {
		return nil
	}
	return int64Cell(n)
}

// storageSet is what a dry checkdb would check.
func storageSet(rels []*pgmo.StorageRelation) output.Set {
	set := output.Set{Name: "relations", Columns: append(relationColumns(), output.Column{Name: "estimated_pages", Type: "int8"})}
	for _, r := range rels {
		set.Rows = append(set.Rows, append(relationCells(r), int64Cell(r.Pages)))
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// measuredIndex is one index index-fragmentation lists.
type measuredIndex struct {
	rel   *pgmo.StorageRelation
	stats *pgmo.BTreeIndexStats
}

// worst is the figure --min-percent and the order go by: the leaf
// fragmentation, or the leaf pages' free share when that is greater. An
// index with no leaf page (NaN) is 0.
func (m measuredIndex) worst() float64 {
	if m.stats.LeafPages == 0 {
		return 0
	}
	return max(m.stats.LeafFragmentation, 100-m.stats.AvgLeafDensity)
}

func (d Deps) maintIndexFragmentation(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	minPct, minPages, top := inv.Values[optMinPercent].(int), inv.Values[optMinPages].(int), inv.Values[optTop].(int)
	switch {
	case minPct < 0 || minPct > 100:
		return nil, usageError(fmt.Sprintf("--min-percent: %d is not a percentage", minPct), "Give 0 to 100.")
	case minPages < 0:
		return nil, usageError(fmt.Sprintf("--min-pages: %d is negative", minPages), "Give 0 for every index, whatever its size.")
	case top < 0:
		return nil, usageError(fmt.Sprintf("--top: %d is negative", top), "Give the number of indexes to keep, or --top 0 for all.")
	}
	res := &output.Result{}
	dbase, done, err := d.connectDatabase(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()
	if _, err := needExtension(ctx, dbase, extPgstattuple, "maint index-fragmentation"); err != nil {
		return res, err
	}
	system := false
	f := pgmo.ObjectFilter{System: &system}
	if schema, _ := inv.Values[optSchema].(string); schema != "" {
		f.Schema = []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: schema}}
	}
	rels, err := dbase.StorageRelations(ctx, f)
	if err != nil {
		return res, readError(err)
	}

	var listed []measuredIndex
	measured := 0
	for _, r := range rels {
		// Small ones are measured too: r.Pages is an estimate, 0 for one
		// grown since it was made.
		if r.Kind != pgmo.RelationIndex {
			continue
		}
		s, err := dbase.BTreeIndexStats(ctx, r.Schema, r.Name)
		switch {
		case err == nil:
		case pgmo.IsUndefinedObject(err) && ctx.Err() == nil:
			continue
		case stopsScan(ctx, err):
			e := readError(err)
			if e.Code == output.CodePermissionDenied {
				e.Hint = fragmentationError(err).Hint
			}
			return res, e
		default:
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s was not measured: %s",
				pgsql.QualifiedName(r.Schema, r.Name), readError(err).Message))
			continue
		}
		measured++
		if m := (measuredIndex{r, s}); s.LeafPages >= int64(minPages) && m.worst() >= float64(minPct) {
			listed = append(listed, m)
		}
	}
	slices.SortStableFunc(listed, func(a, b measuredIndex) int { return cmp.Compare(b.worst(), a.worst()) })
	set := fragmentationSet(listed)
	if top > 0 && len(set.Rows) > top {
		set.Rows, set.Truncated = set.Rows[:top], true
	}
	res.Fields = []output.Field{
		{Key: "database", Value: dbase.Name},
		{Key: "minPercent", Value: strconv.Itoa(minPct)},
		{Key: "minPages", Value: strconv.Itoa(minPages)},
		{Key: "indexesMeasured", Value: strconv.Itoa(measured)},
	}
	res.Sets = []output.Set{set}
	return res, nil
}

// fragmentationSet is index-fragmentation's set, in listed's order.
func fragmentationSet(listed []measuredIndex) output.Set {
	set := output.Set{Name: "indexes", Columns: []output.Column{
		{Name: "schema", Type: "text"}, {Name: "table", Type: "text"}, {Name: "index", Type: "text"},
		{Name: "avg_leaf_density_pct", Type: "numeric", Nullable: true},
		{Name: "leaf_fragmentation_pct", Type: "numeric", Nullable: true},
		{Name: "leaf_pages", Type: "int8"}, {Name: "deleted_pages", Type: "int8"}, {Name: "size_bytes", Type: "int8"},
		{Name: "suggestion", Type: "text"},
	}}
	for _, m := range listed {
		suggestion := "none"
		if reindex, _ := maintenance.ReindexAdvice(m.stats); reindex {
			suggestion = "rebuild"
		}
		set.Rows = append(set.Rows, []*string{ptr(m.rel.Schema), ptr(m.rel.Table), ptr(m.rel.Name),
			pct2(m.stats.AvgLeafDensity), pct2(m.stats.LeafFragmentation), int64Cell(m.stats.LeafPages),
			int64Cell(m.stats.DeletedPages), int64Cell(m.stats.IndexBytes), ptr(suggestion)})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
