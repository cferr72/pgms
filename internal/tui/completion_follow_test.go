package tui

import (
	"slices"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls/editor"
)

// followLabels is the labels offered at text's '|', which must all be keywords.
func followLabels(t *testing.T, text string) []string {
	t.Helper()
	items, _ := complete(t, text)
	var out []string
	for _, it := range items {
		if it.Detail != detailKeyword {
			t.Errorf("%q offers %q (%s), want keywords alone", text, it.Label, it.Detail)
		}
		out = append(out, it.Label)
	}
	return out
}

// The words after a keyword, offered with nothing typed and with no name beside
// them (gossms ec33388). Each list was run on pg15 and pg18.
func TestCompletionWordsThatFollowAKeyword(t *testing.T) {
	set := []string{"ALL", "DISTINCT", "SELECT", "VALUES", "TABLE"}
	query := []string{"SELECT", "VALUES", "TABLE"}
	main := []string{"SELECT", "INSERT INTO", "UPDATE", "DELETE FROM", "MERGE INTO", "VALUES", "TABLE"}
	explain := append(slices.Clone(main), "WITH", "EXECUTE", "DECLARE", "CREATE TABLE", "CREATE MATERIALIZED VIEW",
		"REFRESH MATERIALIZED VIEW")
	sort := []string{"ASC", "DESC", "NULLS FIRST", "NULLS LAST"}
	tail := []string{"LIMIT", "OFFSET", "FETCH FIRST", "FOR UPDATE"}
	for _, tt := range []struct {
		sql  string
		want []string
	}{
		{"SELECT id FROM orders UNION |", set},
		{"SELECT id FROM orders UNION ALL |", query},
		{"SELECT id FROM orders UNION DISTINCT |", query},
		{"SELECT id FROM orders EXCEPT |", set},
		{"SELECT id FROM orders EXCEPT s|", []string{"SELECT"}},
		{"SELECT id FROM orders INTERSECT ALL |", query},
		{"SELECT * FROM (SELECT 1 UNION |) q", set},
		{"CREATE VIEW v AS SELECT 1 UNION |", set},

		{"WITH a AS (SELECT 1) |", main},
		{"WITH a AS (SELECT 1), b (x) AS NOT MATERIALIZED (SELECT 2) |", main},
		{"WITH a AS (SELECT 1) d|", []string{"DELETE FROM"}},
		{"WITH d AS (WITH b AS (SELECT 1) |", main},
		{"SELECT * FROM (WITH a AS (SELECT 1) |", query},
		{"INSERT INTO orders WITH a AS (SELECT 1) |", query},
		{"CREATE VIEW v AS WITH a AS (SELECT 1) |", query},
		{"EXPLAIN WITH a AS (SELECT 1) |", main},

		{"INSERT |", []string{"INTO"}},
		{"DELETE |", []string{"FROM"}},
		{"MERGE |", []string{"INTO"}},
		{"WITH a AS (SELECT 1) DELETE |", []string{"FROM"}},
		{"WITH d AS (INSERT |", []string{"INTO"}},
		{"EXPLAIN (ANALYZE, BUFFERS) MERGE |", []string{"INTO"}},
		{"REFRESH |", []string{"MATERIALIZED VIEW"}},
		{"REFRESH MATERIALIZED |", []string{"VIEW"}},

		{"EXPLAIN |", append([]string{"ANALYZE", "VERBOSE"}, explain...)},
		{"EXPLAIN ANALYZE |", append([]string{"VERBOSE"}, explain...)},
		{"EXPLAIN VERBOSE |", explain},
		{"EXPLAIN (ANALYZE) |", explain},

		{"COMMIT |", []string{"AND CHAIN", "AND NO CHAIN", "PREPARED"}},
		{"COMMIT\nsel|", []string{"SELECT"}},
		{"COMMIT AND |", []string{"CHAIN", "NO CHAIN"}},
		{"ROLLBACK |", []string{"AND CHAIN", "AND NO CHAIN", "PREPARED", "TO SAVEPOINT"}},
		{"DO $$ BEGIN COMMIT |; END $$", []string{"AND CHAIN", "AND NO CHAIN"}},

		{"SELECT id FROM orders ORDER BY id |", slices.Concat(sort, tail)},
		{"SELECT id FROM orders ORDER BY id DESC |", slices.Concat(sort[2:], tail)},
		{"SELECT id FROM orders ORDER BY id NULLS |", []string{"FIRST", "LAST"}},
		{"SELECT id FROM orders ORDER BY id DESC NULLS LAST |", tail},
		{"SELECT id FROM orders ORDER BY customer DESC, lower(customer) |", slices.Concat(sort, tail)},
		{"SELECT id FROM orders ORDER BY CASE WHEN id = 1 THEN 0 END |", slices.Concat(sort, tail)},
		{"SELECT id FROM orders ORDER BY id de|", []string{"DESC"}},
		{"SELECT id FROM orders ORDER BY id an|", []string{"AND", "ANY"}},
		{"SELECT 1 UNION SELECT 2 ORDER BY 1 |", slices.Concat(sort, tail)},
		{"SELECT array_agg(id ORDER BY id |) FROM orders", sort},
		{"SELECT count(*) OVER (PARTITION BY id ORDER BY id DESC |) FROM orders", sort[2:]},
	} {
		if got := followLabels(t, tt.sql); !slices.Equal(got, tt.want) {
			t.Errorf("%q\n got %q\nwant %q", tt.sql, got, tt.want)
		}
	}
}

// Where the word before the cursor is not the one that takes them.
func TestCompletionFollowWordsStayInTheirPlace(t *testing.T) {
	for _, tt := range []struct {
		sql, label string
		want       bool
	}{
		{"SELECT id FROM orders ORDER BY |", "customer", true},
		{"SELECT id FROM orders ORDER BY id, |", "customer", true},
		{"SELECT id FROM orders ORDER BY id + |", "customer", true},
		{"SELECT id FROM orders ORDER BY id BETWEEN 1 |", "ASC", false},
		{"SELECT id FROM orders ORDER BY CASE WHEN id |", "ASC", false},
		{"SELECT id FROM orders ORDER BY id LIMIT 1 |", "ASC", false},
		{"SELECT id FROM orders GROUP BY id |", "ASC", false},
		{`SELECT id FROM orders "union" |`, "WHERE", true},
		{"SELECT 1 AS union |", "ALL", false},
		{"SELECT id FROM orders WINDOW w AS (ORDER BY id) |", "INSERT INTO", false},
		{"WITH a AS (SELECT 1) SELECT id FROM orders WINDOW w AS (ORDER BY id) |", "INSERT INTO", false},
		{"SELECT id::timestamp with time zone FROM orders WINDOW w AS (ORDER BY id) |", "SELECT", false},
		{"CREATE TRIGGER t AFTER INSERT |", "INTO", false},
		{"INSERT INTO orders (delete |", "FROM", false},
		{"MERGE INTO orders o USING items i ON true WHEN MATCHED THEN DELETE |", "FROM", false},
	} {
		items, _ := complete(t, tt.sql)
		if _, ok := hasLabel(items, tt.label); ok != tt.want {
			t.Errorf("%q offers %s: %v, want %v (%q)", tt.sql, tt.label, ok, tt.want, itemRows(items))
		}
	}
}

// Enter after a fully typed word that can end a statement breaks the line; any
// other keyword still commits (docs/decisions.md).
func TestCompletionEnterAfterAStatementsLastWord(t *testing.T) {
	inv := testInventory()
	for _, tt := range []struct{ before, typed, want string }{
		{"", "COMMIT", "COMMIT\n"},
		{"", "commi", "COMMIT "},
		{"COMMIT AND ", "CHAIN", "COMMIT AND CHAIN\n"},
		{"", "rollback", "rollback\n"},
		{"SELECT 1 ", "union", "SELECT 1 UNION "},
	} {
		ed := editor.NewEditor(nil)
		c := &sqlCompletion{app: newTestApp(), ed: ed}
		ed.SetCompletionProvider(func(req editor.CompletionRequest) ([]editor.CompletionItem, int) {
			pos, ok := c.positionAt(req)
			if !ok {
				return nil, req.Col
			}
			return finishItems(c.candidates(pos, inv), pos), pos.cur.ReplaceFrom
		})
		ed.SetText(tt.before)
		ed.HandleKey(tcell.NewEventKey(tcell.KeyEnd, "", tcell.ModCtrl))
		for _, r := range tt.typed {
			ed.HandleKey(tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone))
		}
		if !ed.OverlayActive() {
			t.Fatalf("%q: no popup, so this proves nothing", tt.before+tt.typed)
		}
		ed.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
		if got := ed.Text(); got != tt.want {
			t.Errorf("%q then Enter = %q, want %q", tt.before+tt.typed, got, tt.want)
		}
	}
}
