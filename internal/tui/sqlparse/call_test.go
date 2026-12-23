package sqlparse

import (
	"reflect"
	"strings"
	"testing"
)

// callAt is CallAt with the cursor at '|', nothing typed yet.
func callAt(text string) (Call, bool) {
	before, after, _ := strings.Cut(text, "|")
	b, a := []rune(before), []rune(after)
	return CallAt(Tokenize(b, 0, len(b)).Tokens, Tokenize(a, 0, len(a)).Tokens)
}

func TestCallAt(t *testing.T) {
	for _, c := range []struct {
		text string
		want Call
	}{
		{"SELECT f(|", Call{Name: "f", Last: true}},
		{`SELECT s."F"(|)`, Call{Schema: "s", Name: "F", Last: true}},
		{"CALL s.p(|)", Call{Schema: "s", Name: "p", Procedure: true, Last: true}},
		{"SELECT f(1, g(2, 3), ARRAY[4, 5], |)", Call{Name: "f", Positional: 3, Last: true}},
		{"SELECT f(g(1, |), a => 2)", Call{Name: "g", Positional: 1, Last: true}},
		{"SELECT f(1, a => 2, b := 3, |)", Call{Name: "f", Positional: 1, Named: []string{"a", "b"}, AfterNamed: true, Last: true}},
		{"SELECT f(|, b => 1)", Call{Name: "f", Named: []string{"b"}}},
		{"SELECT f(| b => 1)", Call{Name: "f", Named: []string{"b"}}},
		{"SELECT f(| => 1)", Call{Name: "f", HasArrow: true, Last: true}},
		{"SELECT f(| 1)", Call{Name: "f", Last: true}},
		{"SELECT f(a => 1, VARIADIC |)", Call{Name: "f", Named: []string{"a"}, AfterNamed: true, Variadic: true, Last: true}},
		{"SELECT f(right => 1, |)", Call{Name: "f", Named: []string{"right"}, AfterNamed: true, Last: true}},
		// Not closed: what follows is the query's, not the call's.
		{"SELECT f(|, b FROM t", Call{Name: "f", Last: true}},
		{"SELECT * FROM t, f(|)", Call{Name: "f", Last: true}},
		{"SELECT * FROM g() WITH ORDINALITY, f(|)", Call{Name: "f", Last: true}},
		{"WITH a AS (SELECT 1) SELECT 1, f(|)", Call{Name: "f", Last: true}},
		{"SELECT * FROM t JOIN u ON f(|)", Call{Name: "f", Last: true}},
		{"INSERT INTO t VALUES (1, f(|))", Call{Name: "f", Last: true}},
		{"CREATE TABLE t (a int DEFAULT f(|))", Call{Name: "f", Last: true}},
	} {
		if got, ok := callAt(c.text); !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v, want %+v", c.text, got, ok, c.want)
		}
	}
	for _, text := range []string{
		"f(|", "SELECT (|", "SELECT f(1 + |)", "SELECT f(1 |)", "SELECT f(a => |)", "SELECT f(ARRAY[|])", "SELECT f(1) |",
		"SELECT f(a <=> |)",
		// A syntax error: positional after named, anything after VARIADIC.
		"SELECT f(|, 1)", "SELECT f(a => 1, 2, |)", "SELECT f(VARIADIC b => 1, |)", "SELECT f(VARIADIC |, a => 1)",
		// The name is no call.
		"INSERT INTO f (|", "INSERT INTO s.f (|", "CREATE TABLE f (|", "CREATE TABLE IF NOT EXISTS f (|", "CREATE FUNCTION f(|",
		"DROP FUNCTION f(int), g(|", "GRANT EXECUTE ON FUNCTION f(int), g(|", "REVOKE EXECUTE ON FUNCTION f(int), g(|",
		"ALTER FUNCTION s.f(|", "CREATE INDEX ON f (|", "CREATE UNIQUE INDEX i ON f (|", "WITH f (|", "WITH RECURSIVE f(|",
		"WITH a AS (SELECT 1), f(|", "SELECT * FROM t f(|", "SELECT * FROM t AS f(|", "SELECT * FROM g() f(|", "SELECT x::f(|", "SELECT a[1] f(|",
		"CREATE TABLE t (a int REFERENCES f (|", "SELECT * FROM t JOIN u USING (|",
	} {
		if got, ok := callAt(text); ok {
			t.Errorf("%s: %+v, want no call", text, got)
		}
	}
}

func TestArrowToken(t *testing.T) {
	for text, want := range map[string]int{"a => 1": 1, "a=>-1": 1, "a := 1": 1, "a <=> b": 0, "a >= b": 0, "a = > b": 0, "a::=b": 0, "=>": 1} {
		n := 0
		for _, tok := range Tokenize([]rune(text), 0, len(text)).Tokens {
			if tok.Kind == TokenArrow {
				n++
			}
		}
		if n != want {
			t.Errorf("%q: %d arrows, want %d", text, n, want)
		}
	}
}
