package tui

import (
	"slices"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/controls/editor"
)

// callInventory is overloads across the path, a VARIADIC, an unnamed
// parameter, an aggregate, and procedures with OUT and INOUT arguments.
func callInventory() *completionInventory {
	inv := &completionInventory{}
	arg := func(mode pgmo.ArgumentMode, name, typ string) pgmo.CatalogArgument {
		return pgmo.CatalogArgument{Name: name, Type: typ, Mode: mode}
	}
	def := func(a pgmo.CatalogArgument) pgmo.CatalogArgument { a.HasDefault = true; return a }
	const in, out, inOut, variadic = pgmo.ArgumentIn, pgmo.ArgumentOut, pgmo.ArgumentInOut, pgmo.ArgumentVariadic
	fn := func(schema, name, kind string, args ...pgmo.CatalogArgument) pgmo.CatalogRoutine {
		r := pgmo.CatalogRoutine{Schema: schema, Name: name, Kind: kind, Arguments: args}
		if kind != "procedure" {
			r.Returns = "integer"
		}
		return r
	}
	inv.apply(&pgmo.Catalog{
		SearchPath: []string{"pg_catalog", "public", "app"},
		Schemas:    []string{"app", "off", "pg_catalog", "public"},
		Relations: []pgmo.CatalogRelation{{Schema: "public", Name: "t", Kind: "table",
			Columns: []pgmo.CatalogColumn{{Name: "id", Type: "integer"}, {Name: "code", Type: "text"}}}},
		Routines: []pgmo.CatalogRoutine{
			fn("public", "f", "function", arg(in, "id", "integer"), def(arg(in, "Note", "text")), arg(out, "o", "integer")),
			fn("app", "f", "function", arg(in, "id", "bigint"), arg(in, "code", "text")),
			fn("off", "f", "function", arg(in, "elsewhere", "text")),
			fn("public", "v", "function", arg(in, "a", "integer"), arg(variadic, "rest", "integer[]")),
			fn("public", "u", "function", arg(in, "", "integer"), arg(in, "z", "integer")),
			fn("public", "g", "function", def(arg(in, "k", "integer"))),
			fn("app", "g", "function", arg(in, "k", "integer")),
			fn("public", "ag", "aggregate", arg(in, "x", "integer")),
			fn("public", "do_it", "procedure", arg(in, "a", "integer"), arg(out, "b", "integer"), def(arg(inOut, "c", "integer"))),
			fn("app", "user", "procedure"),
			fn("off", "do_that", "procedure"),
			fn("public", "do_calc", "function", arg(in, "q", "integer")),
		},
	})
	return inv
}

// argumentRows is what the popup inserts and says for the parameters in items.
func argumentRows(items []editor.CompletionItem) []string {
	var out []string
	for _, it := range items {
		if n := len(it.Label); n > 3 && it.Label[n-3:] == " =>" {
			out = append(out, it.Text+"|"+it.Detail)
		}
	}
	return out
}

func TestCompletionNamedArguments(t *testing.T) {
	const id, note, code = "id => |integer | bigint", `"Note" => |text, DEFAULT`, "code => |text"
	for _, c := range []struct {
		text string
		want []string
	}{
		{"SELECT f(|)", []string{id, note, code}},
		{"SELECT f(|", []string{id, note, code}},
		{"SELECT public.f(|)", []string{"id => |integer", note}},
		{"SELECT f(o|)", []string{note, code}}, // Partial; "o" is OUT
		{"SELECT f(1, |)", []string{note, code}},
		{"SELECT f(id => 1, |)", []string{note, code}},
		{`SELECT f("Note" => 'x', |)`, []string{"id => |integer"}},
		{"SELECT f(|, code => 'x')", []string{"id => |bigint"}},
		{"SELECT f(1, 2, |)", nil},
		{"SELECT f(|, 1)", nil},
		{"SELECT f(id => |)", nil},
		{"SELECT f(i| => 1)", []string{"id|integer | bigint"}},
		{`SELECT f("i|" => 1)`, []string{`"id"|integer | bigint`}},
		{"SELECT * FROM t WHERE id = f(c|", []string{code}},
		{"SELECT * FROM f(c|", []string{code}},
		{"INSERT INTO t VALUES (f(c|))", []string{code}},
		// VARIADIC comes with its keyword, and last.
		{"SELECT v(1, |)", []string{"VARIADIC rest => |integer[], VARIADIC"}},
		{"SELECT v(1, VARIADIC r|)", []string{"rest => |integer[], VARIADIC"}},
		{"SELECT v(|, VARIADIC rest => '{}')", []string{"a => |integer"}},
		{`SELECT v(1, "r|)`, nil},
		{"SELECT v(1, 2, 3, |)", nil},
		{"SELECT v(|, a => 1)", nil},
		{"SELECT v(VARIADIC |)", []string{"rest => |integer[], VARIADIC"}},
		// DEFAULT only where every overload has one.
		{"SELECT g(|)", []string{"k => |integer"}},
		// An unnamed parameter is given by position, first.
		{"SELECT u(|)", nil},
		{"SELECT u(1, |)", []string{"z => |integer"}},
		{"SELECT ag(|)", nil},
		{"SELECT do_it(|)", nil},
		// A procedure's OUT argument is passed.
		{"CALL do_it(|)", []string{"a => |integer", "b => |integer, OUT", "c => |integer, DEFAULT"}},
		{"CALL do_it(1, |)", []string{"b => |integer, OUT", "c => |integer, DEFAULT"}},
		{"CALL f(|)", nil},
		{"CREATE FUNCTION f(|", nil},
	} {
		items, _ := completeIn(t, callInventory(), c.text)
		if got := argumentRows(items); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.text, got, c.want)
		}
	}
	// Ahead of the columns, which stay; after a named argument nothing else can
	// follow.
	items, _ := completeIn(t, callInventory(), "SELECT f(co|) FROM t")
	if got := itemRows(items); len(got) < 2 || got[0] != "code =>|text" || !slices.Contains(got, "code|text") {
		t.Errorf("f(co = %q", got)
	}
	// A match past the name's start stays behind every full one.
	items, _ = completeIn(t, callInventory(), "SELECT f(d|) FROM t")
	if got := itemRows(items); len(got) < 3 || !slices.Contains(got, "do_calc|integer") ||
		slices.Index(got, "id =>|integer | bigint") < slices.Index(got, "do_calc|integer") ||
		slices.Index(got, "id =>|integer | bigint") > slices.Index(got, "id|integer") {
		t.Errorf("f(d = %q", got)
	}
	items, _ = completeIn(t, callInventory(), "SELECT f(id => 1, |) FROM t")
	if got := itemRows(items); !slices.Equal(got, []string{"Note =>|text, DEFAULT", "code =>|text"}) {
		t.Errorf("after a named argument = %q", got)
	}
	// An unknown function leaves the usual names.
	items, _ = completeIn(t, callInventory(), "SELECT nope(a => 1, |) FROM t")
	if _, ok := hasLabel(items, "code"); !ok {
		t.Errorf("unknown function = %q", itemRows(items))
	}
}

func TestCompletionCall(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"CALL do|", []string{"do_it|procedure"}},
		{"CALL public.do|", []string{"do_it|procedure"}},
		{"CALL off.|", []string{"do_that|procedure"}},
		{"CALL |", []string{"do_it|procedure", "user|procedure", "app|schema", "off|schema", "pg_catalog|schema", "public|schema"}},
		{"CALL do_it(1) o|", nil},
		{"CALL do_it o|", nil},
	} {
		items, _ := completeIn(t, callInventory(), c.text)
		if got := itemRows(items); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.text, got, c.want)
		}
	}
	items, _ := completeIn(t, callInventory(), "CALL us|")
	if len(items) != 1 || items[0].Text != `"user"()` || items[0].CursorOffset != -1 {
		t.Errorf("CALL us = %+v", items)
	}
	// Its arguments are expressions.
	items, _ = completeIn(t, callInventory(), "CALL do_it(1 + do_c|)")
	if _, ok := hasLabel(items, "do_calc"); !ok {
		t.Errorf("CALL do_it(1 + do_c = %q", itemRows(items))
	}
}

// A parameter typed in full may be a column: Enter breaks the line, Tab names
// the argument.
func TestCompletionArgumentTypedInFull(t *testing.T) {
	items, _ := completeIn(t, callInventory(), "SELECT f(id|) FROM t")
	if len(items) == 0 || items[0].Text != "id => " || !items[0].Soft {
		t.Errorf("f(id = %+v", items)
	}
	ed := completionEditor(t, "SELECT order_totals(|)")
	inv := callInventory()
	c := &sqlCompletion{app: newTestApp()}
	ed.SetCompletionProvider(func(req editor.CompletionRequest) ([]editor.CompletionItem, int) {
		pos, ok := c.positionAt(req)
		if !ok {
			return nil, req.Col
		}
		return finishItems(c.candidates(pos, inv), pos), pos.cur.ReplaceFrom
	})
	ed.SetText("SELECT f(1, )")
	ed.SelectRange(0, 12, 0, 12)
	ed.ClearSelection()
	ed.HandleKey(tcell.NewEventKey(tcell.KeyRune, "c", tcell.ModNone))
	ed.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	if got, want := ed.Text(), "SELECT f(1, code => )"; got != want {
		t.Errorf("Text() = %q, want %q", got, want)
	}
}
