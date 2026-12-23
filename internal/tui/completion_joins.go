package tui

import (
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_joins.go offers a join's whole condition where its ON starts, from
// the foreign keys between its two sides: "i.order_id = o.id" after "orders o
// JOIN items i ON". Only relations have keys, so a CTE, a derived table, a
// function or a view offers none.

const detailForeignKey = "foreign key"

// joinSide is one relation of a join, as its condition names it.
type joinSide struct {
	name string // its alias, or the relation's name
	ref  sqlparse.FromRef
	rel  *pgmo.CatalogRelation
	// tables are those whose keys hold for rel: itself and, for a partition,
	// the tables it is a partition of.
	tables []pgmo.ObjectName
}

// joinItems is the conditions joining sides whose first name starts with
// prefix. Each is written with the joined side first, or the other way round
// when only that starts with what is typed. The nearest relation on the left
// comes first.
func (c *sqlCompletion) joinItems(r resolver, sides *sqlparse.JoinSides, prefix string) []editor.CompletionItem {
	left, right := r.joinSides(sides.Left), r.joinSides(sides.Right)
	uses := map[string]int{}
	for _, ref := range slices.Concat(sides.Left, sides.Right) {
		uses[ref.RefName()]++
	}
	pl := strings.ToLower(prefix)
	starts := func(name string) bool { return strings.HasPrefix(strings.ToLower(name), pl) }
	var items []editor.CompletionItem
	seen := map[string]bool{}
	add := func(a, b joinSide, aCols, bCols []string, period bool) {
		if !starts(a.name) {
			a, b, aCols, bCols = b, a, bCols, aCols
		}
		if !starts(a.name) {
			return
		}
		text := joinCondition(a, b, aCols, bCols, period)
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		items = append(items, editor.CompletionItem{Text: text, Label: text, Detail: detailForeignKey, Icon: c.icon(NodeColumn)})
	}
	for _, joined := range right {
		for _, other := range slices.Backward(left) {
			if uses[joined.name] > 1 || uses[other.name] > 1 {
				continue // the name reaches neither for certain
			}
			for _, k := range r.inv.keysBetween(joined.tables, other.tables) {
				add(joined, other, k.Columns, k.ReferencedColumns, k.Period)
			}
			for _, k := range r.inv.keysBetween(other.tables, joined.tables) {
				add(joined, other, k.ReferencedColumns, k.Columns, k.Period)
			}
		}
	}
	return items
}

// joinSides is the relations among refs.
func (r resolver) joinSides(refs []sqlparse.FromRef) []joinSide {
	var out []joinSide
	for _, ref := range refs {
		if ref.Derived != nil || ref.Call {
			continue
		}
		if _, ok := r.cte(ref.Name); ok && ref.Schema == "" {
			continue
		}
		rel := r.inv.relation(r.path, ref.Schema, ref.Name)
		if rel == nil {
			continue
		}
		s := joinSide{name: ref.RefName(), ref: ref, rel: rel}
		for t := rel; t != nil && len(s.tables) < maxRelationDepth; t = r.inv.relations[t.PartitionOf.Schema][t.PartitionOf.Name] {
			s.tables = append(s.tables, pgmo.ObjectName{Schema: t.Schema, Name: t.Name})
		}
		out = append(out, s)
	}
	return out
}

// column is how the condition names the relation's column name: qualified, and
// renamed by an alias's column list. "" when the relation has none so called.
func (s joinSide) column(name string) string {
	i := slices.IndexFunc(s.rel.Columns, func(col pgmo.CatalogColumn) bool { return col.Name == name })
	if i < 0 {
		return ""
	}
	if i < len(s.ref.ColumnAliases) {
		name = s.ref.ColumnAliases[i]
	}
	return pgsql.QuoteIdent(s.name) + "." + pgsql.QuoteIdent(name)
}

// joinCondition equates a's columns with b's, pair by pair. The last pair of a
// PERIOD key is ranges: a row's period is covered by the referenced rows
// together, so those it joins are the ones it overlaps.
func joinCondition(a, b joinSide, aCols, bCols []string, period bool) string {
	if len(aCols) == 0 || len(aCols) != len(bCols) {
		return ""
	}
	pairs := make([]string, len(aCols))
	for i := range aCols {
		l, r := a.column(aCols[i]), b.column(bCols[i])
		if l == "" || r == "" {
			return ""
		}
		op := " = "
		if period && i == len(aCols)-1 {
			op = " && "
		}
		pairs[i] = l + op + r
	}
	return strings.Join(pairs, " AND ")
}

// keysBetween is the foreign keys on one of from that reference one of to.
func (inv *completionInventory) keysBetween(from, to []pgmo.ObjectName) []*pgmo.CatalogForeignKey {
	var out []*pgmo.CatalogForeignKey
	for _, t := range from {
		for _, k := range inv.foreignKeys[t] {
			if slices.Contains(to, k.Referenced) {
				out = append(out, k)
			}
		}
	}
	return out
}
