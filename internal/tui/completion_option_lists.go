package tui

import (
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_option_lists.go is the options inside parentheses: EXPLAIN's,
// VACUUM's and the like, COPY's, and the storage parameters of a WITH (...) or
// SET (...). sqlparse.OptionListAt reads the statement. Every entry was run on
// pg15, 16, 17, 18 and 19, those of a version on the one before it too. After
// gossms's completion_option_lists.go.

// sqlOption is one option.
type sqlOption struct {
	name   string
	detail string // its value's type, or its place in values
	values []string
	// since is the first version that has it, 0 for all.
	since pgmo.ServerVersion
	// newer are the values a later version added.
	newer map[string]pgmo.ServerVersion
}

const (
	optionBoolean    = "boolean"
	optionInteger    = "integer"
	optionReal       = "real"
	optionString     = "string"
	optionEnum       = "enum"
	optionColumns    = "columns"
	optionTablespace = "tablespace"
	optionFlag       = "option" // no value
)

func boolOption(name string, since ...pgmo.ServerVersion) sqlOption {
	return typedOption(name, optionBoolean, since...)
}

func typedOption(name, detail string, since ...pgmo.ServerVersion) sqlOption {
	o := sqlOption{name: name, detail: detail}
	if len(since) > 0 {
		o.since = since[0]
	}
	if detail == optionBoolean {
		o.values = []string{"on", "off"}
	}
	return o
}

func enumOption(name string, values ...string) sqlOption {
	return sqlOption{name: name, detail: optionEnum, values: values}
}

var (
	optVerbose     = boolOption("VERBOSE")
	optBufferUsage = typedOption("BUFFER_USAGE_LIMIT", optionString, pgmo.PostgreSQL16)
	optFillfactor  = typedOption("fillfactor", optionInteger)

	copyOptions = []sqlOption{
		typedOption("DELIMITER", optionString), typedOption("NULL", optionString), typedOption("QUOTE", optionString),
		typedOption("ESCAPE", optionString), typedOption("ENCODING", optionString),
		{name: "LOG_VERBOSITY", detail: optionEnum, since: pgmo.PostgreSQL17, values: []string{"'default'", "verbose", "silent"},
			newer: map[string]pgmo.ServerVersion{"silent": pgmo.PostgreSQL18}},
	}

	// vacuumParameters are a table's own and, with "toast." ahead, its TOAST
	// table's.
	vacuumParameters = []sqlOption{
		boolOption("autovacuum_enabled"),
		typedOption("autovacuum_vacuum_threshold", optionInteger),
		typedOption("autovacuum_vacuum_max_threshold", optionInteger, pgmo.PostgreSQL18),
		typedOption("autovacuum_vacuum_scale_factor", optionReal),
		typedOption("autovacuum_vacuum_insert_threshold", optionInteger),
		typedOption("autovacuum_vacuum_insert_scale_factor", optionReal),
		typedOption("autovacuum_vacuum_cost_delay", optionReal),
		typedOption("autovacuum_vacuum_cost_limit", optionInteger),
		typedOption("autovacuum_freeze_min_age", optionInteger),
		typedOption("autovacuum_freeze_max_age", optionInteger),
		typedOption("autovacuum_freeze_table_age", optionInteger),
		typedOption("autovacuum_multixact_freeze_min_age", optionInteger),
		typedOption("autovacuum_multixact_freeze_max_age", optionInteger),
		typedOption("autovacuum_multixact_freeze_table_age", optionInteger),
		typedOption("log_autovacuum_min_duration", optionInteger),
		enumOption("vacuum_index_cleanup", "auto", "on", "off"),
		boolOption("vacuum_truncate"),
		typedOption("vacuum_max_eager_freeze_failure_rate", optionReal, pgmo.PostgreSQL18),
	}
	tableParameters = slices.Concat([]sqlOption{
		optFillfactor,
		typedOption("toast_tuple_target", optionInteger),
		typedOption("parallel_workers", optionInteger),
		boolOption("user_catalog_table"),
		typedOption("autovacuum_analyze_threshold", optionInteger),
		typedOption("autovacuum_analyze_scale_factor", optionReal),
		typedOption("autovacuum_parallel_workers", optionInteger, pgmo.PostgreSQL19),
		typedOption("log_autoanalyze_min_duration", optionInteger, pgmo.PostgreSQL19),
	}, vacuumParameters, toastParameters(vacuumParameters))
)

func toastParameters(list []sqlOption) []sqlOption {
	list = slices.Clone(list)
	for i := range list {
		list[i].name = "toast." + list[i].name
	}
	return list
}

// optionLists are the options of each list but an index's (indexParameters).
var optionLists = [sqlparse.OptionOwners][]sqlOption{
	sqlparse.OptionsExplain: {
		boolOption("ANALYZE"), optVerbose, boolOption("COSTS"), boolOption("SETTINGS"), boolOption("GENERIC_PLAN", pgmo.PostgreSQL16),
		boolOption("BUFFERS"), {name: "SERIALIZE", detail: optionEnum, since: pgmo.PostgreSQL17, values: []string{"none", "text", "binary"}},
		boolOption("WAL"), boolOption("TIMING"), boolOption("SUMMARY"), boolOption("MEMORY", pgmo.PostgreSQL17),
		boolOption("IO", pgmo.PostgreSQL19), enumOption("FORMAT", "text", "xml", "json", "yaml"),
	},
	sqlparse.OptionsVacuum: {
		boolOption("FULL"), boolOption("FREEZE"), optVerbose, boolOption("ANALYZE"), boolOption("DISABLE_PAGE_SKIPPING"),
		boolOption("SKIP_LOCKED"), enumOption("INDEX_CLEANUP", "auto", "on", "off"), boolOption("PROCESS_MAIN", pgmo.PostgreSQL16),
		boolOption("PROCESS_TOAST"), boolOption("TRUNCATE"), typedOption("PARALLEL", optionInteger),
		boolOption("SKIP_DATABASE_STATS", pgmo.PostgreSQL16), boolOption("ONLY_DATABASE_STATS", pgmo.PostgreSQL16), optBufferUsage,
	},
	sqlparse.OptionsAnalyze: {optVerbose, boolOption("SKIP_LOCKED"), optBufferUsage},
	sqlparse.OptionsReindex: {boolOption("CONCURRENTLY"), typedOption("TABLESPACE", optionTablespace), optVerbose},
	sqlparse.OptionsCluster: {optVerbose},
	sqlparse.OptionsRepack:  {optVerbose, boolOption("ANALYZE"), boolOption("CONCURRENTLY")},
	sqlparse.OptionsCopyFrom: append([]sqlOption{
		enumOption("FORMAT", "text", "csv", "binary"), enumOption("HEADER", "on", "off", "match"), boolOption("FREEZE"),
		typedOption("DEFAULT", optionString, pgmo.PostgreSQL16), typedOption("FORCE_NOT_NULL", optionColumns), typedOption("FORCE_NULL", optionColumns),
		{name: "ON_ERROR", detail: optionEnum, since: pgmo.PostgreSQL17, values: []string{"stop", "ignore", "set_null"},
			newer: map[string]pgmo.ServerVersion{"set_null": pgmo.PostgreSQL19}},
		typedOption("REJECT_LIMIT", optionInteger, pgmo.PostgreSQL18),
	}, copyOptions...),
	sqlparse.OptionsCopyTo: append([]sqlOption{
		{name: "FORMAT", detail: optionEnum, values: []string{"text", "csv", "binary", "json"},
			newer: map[string]pgmo.ServerVersion{"json": pgmo.PostgreSQL19}},
		boolOption("HEADER"), typedOption("FORCE_QUOTE", optionColumns), boolOption("FORCE_ARRAY", pgmo.PostgreSQL19),
	}, copyOptions...),
	sqlparse.OptionsDropDatabase: {{name: "FORCE", detail: optionFlag}},
	sqlparse.OptionsHashBound:    {typedOption("MODULUS", optionInteger), typedOption("REMAINDER", optionInteger)},

	sqlparse.OptionsTable:  tableParameters,
	sqlparse.OptionsView:   {enumOption("check_option", "local", "cascaded"), boolOption("security_barrier"), boolOption("security_invoker")},
	sqlparse.OptionsColumn: {typedOption("n_distinct", optionReal), typedOption("n_distinct_inherited", optionReal)},
	sqlparse.OptionsTablespace: {typedOption("seq_page_cost", optionReal), typedOption("random_page_cost", optionReal),
		typedOption("effective_io_concurrency", optionInteger), typedOption("maintenance_io_concurrency", optionInteger)},
}

// indexParameters are an index's storage parameters by its access method. An
// extension's are not known.
var indexParameters = map[string][]sqlOption{
	"btree":  {optFillfactor, boolOption("deduplicate_items")},
	"hash":   {optFillfactor},
	"gist":   {optFillfactor, enumOption("buffering", "auto", "on", "off")},
	"spgist": {optFillfactor},
	"gin":    {boolOption("fastupdate"), typedOption("gin_pending_list_limit", optionInteger)},
	"brin":   {typedOption("pages_per_range", optionInteger), boolOption("autosummarize")},
}

// optionListItems answers inside the parentheses of an option list l: the
// options it takes on this server, or the values of the one typed.
func (c *sqlCompletion) optionListItems(pos *completionPosition, inv *completionInventory, l sqlparse.OptionList) []editor.CompletionItem {
	if l.Done || pos.inQuote {
		return nil
	}
	if l.Name != "" && !l.Value {
		return c.keywordItems([]string{"="}, pos.cur.Prefix, true)
	}
	options, ready := c.listOptions(inv, l)
	if !ready {
		return []editor.CompletionItem{loadingCompletionItem}
	}
	if l.Name != "" {
		i := slices.IndexFunc(options, func(o sqlOption) bool { return strings.EqualFold(o.name, l.Name) })
		if i < 0 || pos.cur.MemberAccess {
			return nil
		}
		return c.optionValueItems(pos, inv, options[i])
	}
	class := ""
	if pos.cur.MemberAccess {
		class = strings.Join(pos.cur.Chain, ".") + "."
	}
	used := append(sqlparse.OptionNames(pos.after), l.Used...)
	var items []editor.CompletionItem
	for _, o := range options {
		name, in := strings.CutPrefix(o.name, class)
		if !in || slices.ContainsFunc(used, func(u string) bool { return strings.EqualFold(u, o.name) }) {
			continue
		}
		ok, partial := nameMatch(name, strings.ToLower(pos.cur.Prefix))
		if !ok {
			continue
		}
		it := editor.CompletionItem{Text: name, Label: name, Detail: o.detail, Icon: c.icon(NodeSetting), Partial: partial}
		if l.Owner.Assigns() && !l.Reset && pos.next != '=' {
			it.Text += " ="
			it.AppendSpace = true
		}
		items = append(items, it)
	}
	return fullMatchesFirst(items)
}

// fullMatchesFirst puts the items the typed prefix starts ahead of those it is
// inside of, each in the list's own order.
func fullMatchesFirst(items []editor.CompletionItem) []editor.CompletionItem {
	slices.SortStableFunc(items, func(a, b editor.CompletionItem) int {
		switch {
		case a.Partial == b.Partial:
			return 0
		case b.Partial:
			return -1
		}
		return 1
	})
	return items
}

// listOptions is the options l's owner takes on inv's server. ready is false
// while what they depend on is being read.
func (c *sqlCompletion) listOptions(inv *completionInventory, l sqlparse.OptionList) (options []sqlOption, ready bool) {
	options = optionLists[l.Owner]
	switch {
	case l.Owner == sqlparse.OptionsIndex && l.Target == nil:
		options = indexParameters[l.Method]
	case l.Owner == sqlparse.OptionsIndex:
		names, read := c.names(inv, sqlparse.DDLIndex)
		if !read || !inv.ready() && inv.err == nil {
			return nil, false
		}
		options = nil
		if x := c.indexNamed(inv, names, l.Target); x != nil && !x.partitioned {
			options = indexParameters[x.method]
		}
	case l.Owner == sqlparse.OptionsTable && l.Target != nil && inv.ready():
		// The server takes none for a partitioned table.
		if r := inv.relation(c.searchPath(inv), l.Target.Schema, l.Target.Name); r != nil && r.Kind == "partitioned table" {
			return nil, true
		}
	}
	return slices.DeleteFunc(slices.Clone(options), func(o sqlOption) bool { return inv.lacks(o.since) }), true
}

// lacks reports a server older than since; one of unknown version lacks nothing.
func (inv *completionInventory) lacks(since pgmo.ServerVersion) bool {
	return inv.version != 0 && inv.version < since
}

// indexNamed finds the index ref names.
func (c *sqlCompletion) indexNamed(inv *completionInventory, names *completionNames, ref *sqlparse.FromRef) *completionName {
	path := c.searchPath(inv)
	if ref.Schema != "" {
		path = []string{ref.Schema}
	}
	for _, s := range path {
		if x := names.indexes[pgmo.ObjectName{Schema: s, Name: ref.Name}]; x != nil {
			return x
		}
	}
	return nil
}

// optionValueItems is the values of o, when they are a fixed few or the
// tablespaces.
func (c *sqlCompletion) optionValueItems(pos *completionPosition, inv *completionInventory, o sqlOption) []editor.CompletionItem {
	if o.detail == optionTablespace {
		items, ready := c.bareNameItems(pos, inv, sqlparse.DDL{Kinds: sqlparse.DDLTablespace, Use: sqlparse.DDLStored})
		if !ready {
			return []editor.CompletionItem{loadingCompletionItem}
		}
		return items
	}
	pl := strings.ToLower(pos.cur.Prefix)
	var items []editor.CompletionItem
	for _, v := range o.values {
		if inv.lacks(o.newer[v]) {
			continue
		}
		label := strings.Trim(v, "'")
		if ok, partial := nameMatch(label, pl); ok {
			items = append(items, editor.CompletionItem{Text: v, Label: label, Detail: detailValue, Partial: partial})
		}
	}
	return fullMatchesFirst(items)
}
