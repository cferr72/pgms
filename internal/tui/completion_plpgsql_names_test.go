package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// inRoutine puts a body in a CREATE FUNCTION with these arguments and result.
func inRoutine(args, returns, body string) string {
	return "SELECT 1;\nCREATE OR REPLACE FUNCTION app.f(" + args + ") RETURNS " + returns + " LANGUAGE plpgsql AS $f$\n" + body + "\n$f$;"
}

// checkNames is checkOffers for names with a '_' in them; '~' is a space.
func checkNames(t *testing.T, text, want, not string) {
	t.Helper()
	checkLabels(t, text, want, not, "~")
}

// The names in scope: what is declared above, by block and loop.
func TestCompletionPLpgSQLScope(t *testing.T) {
	const params = "p_in int, OUT p_out text, numeric(10,2), p_mode IN OUT int, VARIADIC p_rest text[] DEFAULT '{a,b}'"
	for _, tc := range []struct{ body, want, not string }{
		{"BEGIN IF p_|", "p_in p_out p_mode p_rest", "numeric"},
		{"BEGIN IF |", "p_in FOUND", "SQLERRM SQLSTATE NEW TG_OP"},
		{"DECLARE v_a int; v_b int := v_|; v_c int; BEGIN", "v_a", "v_b v_c"},
		{"DECLARE v_a int; v_b int := p_|", "p_in", ""},
		{"DECLARE v_a int; DECLARE v_b int; BEGIN RETURN v_|", "v_a v_b", "declare"},
		{"DECLARE v_a int; BEGIN DECLARE v_b int; BEGIN NULL; END; RETURN v_|", "v_a", "v_b"},
		{"DECLARE v_a int; BEGIN DECLARE v_b int; BEGIN RETURN v_|", "v_a v_b", ""},
		{"BEGIN DECLARE v_a int; DECLARE v_b int; BEGIN NULL; END; RETURN v_|", "", "v_a v_b"},
		{"DECLARE v_a int; BEGIN IF true THEN NULL; END IF; LOOP EXIT; END LOOP; RETURN v_|", "v_a", ""},
		{"DECLARE v_a int; BEGIN NULL; EXCEPTION WHEN OTHERS THEN RETURN v_|", "v_a", ""},
		{"BEGIN NULL; EXCEPTION WHEN OTHERS THEN RAISE NOTICE '%', sql|", "SQLERRM SQLSTATE", ""},
		{"BEGIN NULL; EXCEPTION WHEN OTHERS THEN DECLARE m text := sql|", "SQLERRM", ""},
		{"BEGIN BEGIN NULL; EXCEPTION WHEN OTHERS THEN NULL; END; RAISE NOTICE '%', sql|", "", "SQLERRM SQLSTATE"},
		{"BEGIN FOR v_i IN 1..10 LOOP PERFORM v_|", "v_i", ""},
		{"BEGIN FOR v_i IN REVERSE p_in..1 BY 2 LOOP PERFORM v_|", "v_i", ""},
		{"BEGIN FOR v_i IN 1..v_| LOOP", "", "v_i"},
		{"BEGIN FOR v_i IN 1..10 LOOP NULL; END LOOP; PERFORM v_|", "", "v_i"},
		// Over a query the variable must exist.
		{"BEGIN FOR v_r IN SELECT 1 LOOP PERFORM v_|", "", "v_r"},
		{"DECLARE c CURSOR (k int) FOR SELECT 1; BEGIN FOR v_r IN c(1) LOOP PERFORM v_|", "v_r", ""},
		{"DECLARE c refcursor; BEGIN FOR v_r IN c LOOP PERFORM v_|", "", "v_r"},
		{"DECLARE c CURSOR (v_k int) FOR SELECT * FROM orders WHERE v_|", "v_k", ""},
		{"DECLARE c CURSOR (v_k int) FOR SELECT 1; BEGIN PERFORM v_|", "", "v_k"},
		{"DECLARE \"V x\" int; BEGIN PERFORM v|", "V~x", ""},
	} {
		checkNames(t, inRoutine(params, "int", tc.body), tc.want, tc.not)
	}
	checkNames(t, inRoutine("", "TABLE (r_id int, r_name text)", "BEGIN r_|"), "r_id r_name", "")
	checkNames(t, inRoutine("", "trigger", "BEGIN RETURN |"), "NEW OLD TG_OP TG_ARGV", "TG_TAG")
	checkNames(t, inRoutine("", "event_trigger", "BEGIN RAISE NOTICE '%', |"), "TG_EVENT TG_TAG", "TG_OP NEW")
	// A body's names are its own.
	checkNames(t, "SELECT fou|", "", "FOUND")
	checkNames(t, "CREATE FUNCTION f(p_in int) RETURNS int LANGUAGE sql AS $$ SELECT p_| $$", "", "FOUND")
	checkNames(t, "DO $$ DECLARE v_a int; BEGIN v_|", "v_a", "")
}

// An inner name hides an outer one, and each says what it is.
func TestCompletionPLpgSQLNameRows(t *testing.T) {
	items, _ := complete(t, inRoutine("va numeric(10, 2) DEFAULT 1, vb text", "trigger",
		"DECLARE\n va CONSTANT app.orders.id%TYPE NOT NULL := 1; vc ALIAS FOR $2; \"vD\" timestamp with time zone;\nBEGIN RETURN v|"))
	items = slices.DeleteFunc(items, func(it editor.CompletionItem) bool {
		return !strings.HasPrefix(it.Detail, "variable") && !strings.HasPrefix(it.Detail, "parameter") || it.Partial
	})
	want := []string{"va|variable: app.orders.id%TYPE", "vb|parameter: text", "vc|parameter: text", "vD|variable: timestamp with time zone"}
	if got := itemRows(items); !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}
	if it, _ := hasLabel(items, "vD"); it.Text != `"vD"` {
		t.Errorf("vD inserts %q", it.Text)
	}
	// PL/pgSQL's own names are lower case inside quotes.
	for text, want := range map[string]string{"BEGIN RETURN ne|": "NEW", "BEGIN RETURN \"ne|": `"new"`} {
		items, _ := complete(t, inRoutine("", "trigger", text))
		if !slices.ContainsFunc(items, func(it editor.CompletionItem) bool { return it.Text == want }) {
			t.Errorf("%s: no %s in %q", text, want, itemRows(items))
		}
	}
}

// Where a name is written only what can be: no constant, no FOUND; where a
// cursor is named only cursors; none where a query names something else.
func TestCompletionPLpgSQLNamePlaces(t *testing.T) {
	const declare = "DECLARE v_n int; v_k CONSTANT int := 1; v_c CURSOR FOR SELECT 1; v_ref refcursor; BEGIN "
	for _, tc := range []struct{ text, want, not string }{
		{"v_|", "v_n", "v_k"},
		{"SELECT 1 INTO v_|", "v_n", "v_k"},
		{"SELECT 1 INTO v_n, |", "v_n p_in", "v_k FOUND"},
		{"FETCH v_c INTO |", "v_n", "v_k"},
		{"GET DIAGNOSTICS |", "v_n", "v_k"},
		{"GET STACKED DIAGNOSTICS v_n = MESSAGE_TEXT, |", "v_n", "v_k"},
		{"GET DIAGNOSTICS v_n = |", "", "*"},
		{"FOREACH |", "v_n", "v_k"},
		{"OPEN |", "v_c v_ref", "v_n"},
		{"CLOSE v_|", "v_c v_ref", "v_n"},
		{"FETCH |", "v_c", "v_n"},
		{"FETCH NEXT FROM |", "v_c", "v_n"},
		{"MOVE FORWARD 2 IN |", "v_c", "v_n"},
		{"FETCH v_c |", "", "*"},
		{"FOR r IN v_|", "v_c v_k", ""},
		{"SELECT v_| FROM orders", "v_n v_k", ""},
		{"SELECT | FROM orders", "v_n customer", ""},
		{"UPDATE orders SET total = v_|", "v_n", ""},
		{"UPDATE orders SET |", "total", "v_n"},
		{"INSERT INTO orders (|", "total", "v_n"},
		{"INSERT INTO orders VALUES (|", "v_n v_k", ""},
		{"INSERT INTO orders VALUES (1, 2), (lower(|", "v_n", ""},
		{"SELECT 1 FROM orders LIMIT |", "v_n", ""},
		{"CALL do_it(|", "v_n", ""},
		{"SELECT * FROM |", "orders", "v_n"},
		{"CREATE TABLE x AS SELECT v_|", "v_n", ""},
		{"CREATE VIEW x AS SELECT v_|", "", "v_n"},
		{"GRANT SELECT ON v_|", "", "v_n"},
		{"SELECT 1::|", "int4", "v_n"},
	} {
		checkNames(t, inRoutine("p_in int", "int", declare+tc.text+"\n"), tc.want, tc.not)
	}
	// A FOR's variable may be a new name: Enter must not take v_n for it.
	items, _ := complete(t, inRoutine("", "int", declare+"FOR v_|"))
	if it, ok := hasLabel(items, "v_n"); !ok || !it.Soft {
		t.Errorf("FOR v_: %+v", items)
	}
}

// A variable of a relation's row has its columns; a record and NEW do not.
func TestCompletionPLpgSQLFields(t *testing.T) {
	const declare = "DECLARE r orders%ROWTYPE; q app.items; x record; n int4; BEGIN "
	for _, tc := range []struct{ text, want, not string }{
		{"r.|", "customer total", "app_only"},
		{"r.cu|", "customer", "total"},
		{"IF r.|", "customer", ""},
		{"q.s|", "sku", ""},
		{"SELECT 1 INTO r.|", "customer", ""},
		{"RETURN q.|", "sku", ""},
		{"RETURN p.|", "Source", ""},
		{"INSERT INTO orders VALUES (r.|", "customer", ""},
		{"SELECT r.| FROM items", "customer", "sku"},
		{"SELECT r.| FROM app.items r", "sku", "customer"}, // the query's own r first
		{"x.|", "", "*"},
		{"RETURN x.|", "", "*"},
		{"RETURN n.|", "", "*"},
		{"RETURN NEW.|", "", "*"},
		{"DECLARE r record; BEGIN RETURN r.|", "", "*"},
		{"SELECT * FROM r.|", "", "*"},
	} {
		checkNames(t, inRoutine("p sales.leads", "trigger", declare+tc.text+"\n"), tc.want, tc.not)
	}
}

// A type hides a table of its name, but for a %ROWTYPE; record is no table's.
func TestCompletionPLpgSQLFieldsOfATypesName(t *testing.T) {
	inv := testInventory()
	inv.relations["public"]["int4"] = inv.relations["public"]["orders"]
	inv.relations["public"]["record"] = inv.relations["public"]["orders"]
	for typ, want := range map[string]int{"int4": 0, "record": 0, "int4%ROWTYPE": 3, "public.int4": 3} {
		items, _ := completeIn(t, inv, inBody("DECLARE v "+typ+"; BEGIN RETURN v.|"))
		if len(items) != want {
			t.Errorf("v %s: %q, want %d fields", typ, itemRows(items), want)
		}
	}
}

// New Function's body has the names its Arguments page and Returns give, the
// data type still in the detail row included.
func TestCompletionBodyEditorReadsTheArguments(t *testing.T) {
	args, form := argumentsPage(true)
	addItem(t, form, "New argument", "p_row")
	text(t, form, "Data type", "orders")
	c := &sqlCompletion{app: newTestApp(), language: func() string { return "plpgsql" },
		routine: func() sqlparse.PLRoutine { return bodyRoutine(args, func() string { return "trigger" }) }}
	for body, want := range map[string]string{"BEGIN RETURN p_": "p_row", "BEGIN RETURN p_row.cu": "customer", "BEGIN RETURN tg_o": "TG_OP"} {
		pos, ok := c.positionAt(editor.CompletionRequest{Lines: [][]rune{[]rune(body)}, Col: len(body)})
		if !ok {
			t.Fatalf("%s: no position", body)
		}
		items := c.candidates(pos, testInventory())
		if _, ok := hasLabel(items, want); !ok {
			t.Errorf("%s: no %s in %q", body, want, itemRows(items))
		}
	}
}
