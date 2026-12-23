package tui

import (
	"errors"
	"slices"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/controls/editor"
)

// joinInventory is orders and their items (a composite key, two keys to one
// table, a self-reference, names that need quotes), partitioned tables with
// keys on and to them, and a temporal key.
func joinInventory() *completionInventory {
	inv := &completionInventory{}
	rel := func(schema, name string, partitionOf string, cols ...string) pgmo.CatalogRelation {
		r := pgmo.CatalogRelation{Schema: schema, Name: name, Kind: "table"}
		if partitionOf != "" {
			r.PartitionOf = pgmo.ObjectName{Schema: schema, Name: partitionOf}
		}
		for _, c := range cols {
			r.Columns = append(r.Columns, pgmo.CatalogColumn{Name: c, Type: "integer"})
		}
		return r
	}
	key := func(schema, table string, cols []string, refSchema, ref string, refCols []string) pgmo.CatalogForeignKey {
		return pgmo.CatalogForeignKey{Table: pgmo.ObjectName{Schema: schema, Name: table}, Columns: cols,
			Referenced: pgmo.ObjectName{Schema: refSchema, Name: ref}, ReferencedColumns: refCols}
	}
	period := key("public", "stay", []string{"room", "at"}, "public", "rate", []string{"room", "valid"})
	period.Period = true
	inv.apply(&pgmo.Catalog{
		SearchPath: []string{"pg_catalog", "public"},
		Schemas:    []string{"app", "pg_catalog", "public"},
		Relations: []pgmo.CatalogRelation{
			rel("public", "orders", "", "id", "bill_to", "ship_to"),
			rel("app", "orders", "", "id"),
			rel("public", "items", "", "id", "order_id"),
			rel("public", "address", "", "id"),
			rel("public", "emp", "", "id", "boss"),
			rel("public", "Lot", "", "Lot No", "site"),
			rel("public", "stock", "", "site", "lot"),
			rel("public", "part", "", "id", "order_id"),
			rel("public", "part_1", "part", "order_id", "id"),
			rel("public", "part_1a", "part_1", "id", "order_id"),
			rel("public", "to_part", "", "part_id"),
			rel("public", "rate", "", "room", "valid"),
			rel("public", "stay", "", "room", "at"),
		},
		ForeignKeys: []pgmo.CatalogForeignKey{
			key("public", "items", []string{"order_id"}, "public", "orders", []string{"id"}),
			key("public", "orders", []string{"bill_to"}, "public", "address", []string{"id"}),
			key("public", "orders", []string{"ship_to"}, "public", "address", []string{"id"}),
			key("public", "emp", []string{"boss"}, "public", "emp", []string{"id"}),
			key("public", "stock", []string{"site", "lot"}, "public", "Lot", []string{"site", "Lot No"}),
			key("public", "part", []string{"order_id"}, "public", "orders", []string{"id"}),
			// A partition's own key saying what its parent's does.
			key("public", "part_1", []string{"order_id"}, "public", "orders", []string{"id"}),
			key("public", "to_part", []string{"part_id"}, "public", "part", []string{"id"}),
			period,
		},
	})
	return inv
}

func joinTexts(items []editor.CompletionItem) []string {
	var out []string
	for _, it := range items {
		if it.Detail == detailForeignKey {
			out = append(out, it.Text)
		}
	}
	return out
}

func TestCompletionJoinConditions(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"SELECT * FROM orders o JOIN items i ON |", []string{"i.order_id = o.id"}},
		{"SELECT * FROM orders o JOIN items i ON (|", []string{"i.order_id = o.id"}},
		{"SELECT * FROM orders JOIN items ON |", []string{"items.order_id = orders.id"}},
		// The key on the other side; the joined relation still leads.
		{"SELECT * FROM items i JOIN orders o ON |", []string{"o.id = i.order_id"}},
		// What is typed picks the side that leads.
		{"SELECT * FROM orders o JOIN items i ON I|", []string{"i.order_id = o.id"}},
		{"SELECT * FROM orders o JOIN items i ON o|", []string{"o.id = i.order_id"}},
		{"SELECT * FROM orders o JOIN items i ON x|", nil},
		{"SELECT * FROM orders o JOIN address a ON |", []string{"a.id = o.bill_to", "a.id = o.ship_to"}},
		{"SELECT * FROM emp e JOIN emp b ON |", []string{"b.boss = e.id", "b.id = e.boss"}},
		{"SELECT * FROM stock s JOIN \"Lot\" ON |", []string{`"Lot".site = s.site AND "Lot"."Lot No" = s.lot`}},
		{"SELECT * FROM stay s JOIN rate r ON |", []string{"r.room = s.room AND r.valid && s.at"}},
		{"SELECT * FROM orders o JOIN items i(a, b) ON |", []string{"i.b = o.id"}},
		// The nearest relation first; one outside the join not at all.
		{"SELECT * FROM address a JOIN items i ON true JOIN orders o ON |",
			[]string{"o.id = i.order_id", "o.bill_to = a.id", "o.ship_to = a.id"}},
		{"SELECT * FROM address a, items i JOIN orders o ON |", []string{"o.id = i.order_id"}},
		// A partition has its parents' keys, both ways.
		{"SELECT * FROM orders o JOIN part_1a p ON |", []string{"p.order_id = o.id"}},
		{"SELECT * FROM to_part t JOIN part_1 p ON |", []string{"p.id = t.part_id"}},
		// app.orders is another table, a CTE hides the table, a derived one has
		// no keys, and one name for both sides reaches neither.
		{"SELECT * FROM app.orders o JOIN items i ON |", nil},
		{"WITH orders AS (SELECT 1 AS id) SELECT * FROM orders o JOIN items i ON |", nil},
		{"WITH orders AS (SELECT 1 AS id) SELECT * FROM public.orders o JOIN items i ON |", []string{"i.order_id = o.id"}},
		{"SELECT * FROM (SELECT * FROM orders) o JOIN items i ON |", nil},
		{"SELECT * FROM emp JOIN emp ON |", nil},
		// Only where the condition starts.
		{"SELECT * FROM orders o JOIN items i ON true AND |", nil},
		{"SELECT * FROM orders o JOIN items i ON i.|", nil},
		{"SELECT * FROM orders o JOIN items i ON true WHERE |", nil},
	} {
		items, _ := completeIn(t, joinInventory(), c.text)
		if got := joinTexts(items); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.text, got, c.want)
		}
	}
}

// The condition leads the popup, ahead of the keywords and names that share its
// start, and a typed '"' stays.
func TestCompletionJoinConditionLeads(t *testing.T) {
	items, _ := completeIn(t, joinInventory(), "SELECT * FROM orders o JOIN items i ON i|")
	if len(items) < 3 || items[0].Text != "i.order_id = o.id" || items[0].Soft || items[1].Detail != detailKeyword {
		t.Errorf("ON i = %q", itemRows(items))
	}
	items, from := completeIn(t, joinInventory(), `SELECT * FROM orders o JOIN items i ON "i|"`)
	if len(items) == 0 || items[0].Text != `"i"."order_id" = o.id` || items[0].ReplaceAfter != 1 || from != 39 {
		t.Errorf(`ON "i" = %+v from %d`, items, from)
	}
}

// Without its foreign keys a snapshot still answers the rest.
func TestCompletionWithoutForeignKeys(t *testing.T) {
	inv := joinInventory()
	cat := *inv.catalog
	cat.ForeignKeys, cat.ForeignKeysErr = nil, errors.New("refused")
	inv.apply(&cat)
	items, _ := completeIn(t, inv, "SELECT * FROM orders o JOIN items i ON |")
	if _, ok := hasLabel(items, "order_id"); !ok || len(joinTexts(items)) != 0 {
		t.Errorf("ON = %q", itemRows(items))
	}
}
