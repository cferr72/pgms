package cmd

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/cli/output"
)

func TestParseObjectName(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want ObjectName
	}{
		{"orders", ObjectName{Name: "orders"}},
		{"Sales.Orders", ObjectName{Schema: "sales", Name: "orders"}},
		{`sales."Order.Detail"`, ObjectName{Schema: "sales", Name: "Order.Detail"}},
		{`"My ""Q"""`, ObjectName{Name: `My "Q"`}},
		{"appdb.sales.orders", ObjectName{Schema: "sales", Name: "orders"}},
		{" sales . orders ", ObjectName{Schema: "sales", Name: "orders"}},
		// Folded in ASCII only, as the server folds an identifier.
		{"ÄBC", ObjectName{Name: "Äbc"}},
		{"f()", ObjectName{Name: "f", Args: []string{}, HasArgs: true}},
		{"S.F(int, character varying)", ObjectName{Schema: "s", Name: "f", Args: []string{"int", "character varying"}, HasArgs: true}},
		{"f(numeric(10, 2), text[])", ObjectName{Name: "f", Args: []string{"numeric(10, 2)", "text[]"}, HasArgs: true}},
		{`f("my,type", int) `, ObjectName{Name: "f", Args: []string{`"my,type"`, "int"}, HasArgs: true}},
		{`"f(x)"`, ObjectName{Name: "f(x)"}},
		{"Audit ON Sales.Orders", ObjectName{Schema: "sales", Name: "audit", Table: "orders"}},
		{`audit on "T on t"`, ObjectName{Name: "audit", Table: "T on t"}},
		{"audit\ton\tappdb.s.t", ObjectName{Schema: "s", Name: "audit", Table: "t"}},
		{`"a on b"`, ObjectName{Name: "a on b"}},
		{"ontario", ObjectName{Name: "ontario"}},
	} {
		got, err := parseObjectName(tc.in, "appdb")
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseObjectName(%q) = %+v, %v; want %+v", tc.in, got, err, tc.want)
		}
	}
}

func TestParseObjectNameRefuses(t *testing.T) {
	for in, want := range map[string]string{
		"":                 "it is empty",
		"  ":               "it is empty",
		"a..b":             "empty name",
		"a.":               "empty name",
		`"open`:            "unterminated",
		`a"b"`:             "beside a quoted name",
		"a.b.c.d":          "4 parts",
		"other.s.t":        "names database other",
		"f(int":            "not closed",
		"f(int) x":         "not closed",
		"f(int,)":          "empty argument type",
		"f(int))":          "unmatched )",
		"f(numeric(10, 2)": "unclosed",
		"s.trg ON t":       "not schema-qualified",
		"trg ON ":          "empty name",
	} {
		_, err := parseObjectName(in, "appdb")
		e, ok := errors.AsType[*output.Error](err)
		if !ok || e.Code != output.CodeUsageError || !strings.Contains(e.Message, want) {
			t.Errorf("parseObjectName(%q) = %v; want a usage error saying %q", in, err, want)
		}
	}
}

func TestObjectNameString(t *testing.T) {
	for _, tc := range []struct {
		n    ObjectName
		want string
	}{
		{ObjectName{Name: "orders"}, "orders"},
		{ObjectName{Schema: "Sales", Name: "Order Detail"}, `"Sales"."Order Detail"`},
		{ObjectName{Schema: "s", Name: "f", Args: []string{"int", "text"}, HasArgs: true}, "s.f(int, text)"},
		{ObjectName{Name: "f", Args: []string{}, HasArgs: true}, "f()"},
		{ObjectName{Schema: "s", Name: "Audit", Table: "t"}, `"Audit" ON s.t`},
		{ObjectName{Name: "audit", Table: "t"}, "audit ON t"},
	} {
		if got := tc.n.String(); got != tc.want {
			t.Errorf("%+v.String() = %q, want %q", tc.n, got, tc.want)
		}
	}
}

// f() is the overload without arguments: picked beside others, and not found
// when the one routine of the name takes some.
func TestResolveNoArguments(t *testing.T) {
	text, array := uint32(pgtype.TextOID), uint32(pgtype.TextArrayOID)
	routine := func(oid uint32, args []uint32, names []string) []any {
		return []any{oid, "app", "tick", "f", args, names, nil, strings.Join(names, ", ")}
	}
	none, one := routine(20, []uint32{}, []string{}), routine(21, []uint32{pgtype.Int4OID}, []string{"integer"})
	for _, c := range []struct {
		name  string
		found [][]any
		want  pgmo.OID // 0 for NOT_FOUND
	}{
		{"alone", [][]any{none}, 20},
		{"beside f(integer)", [][]any{none, one}, 20},
		{"only f(integer)", [][]any{one}, 0},
	} {
		f := pgmotest.New(t)
		d := f.Database(pgmotest.DefaultDatabase)
		d.On(") AS o(cls, catalog, oid, type, schema, name, tbl, member)", func(q pgmotest.Query) pgmotest.Result {
			r := pgmotest.Result{Types: []uint32{text, pgtype.OIDOID, text, text, text, text, text, pgtype.BoolOID, text}}
			for _, p := range c.found {
				r.Rows = append(r.Rows, []any{"pg_proc", p[0], "function", "app", "tick", "", "app.tick(" + p[7].(string) + ")", false, ""})
			}
			return r
		})
		d.On("WHERE n.nspname = $1 AND p.proname = $2", func(pgmotest.Query) pgmotest.Result {
			return pgmotest.Result{Types: []uint32{pgtype.OIDOID, text, text, text, pgtype.OIDArrayOID, array, array, text}, Rows: c.found}
		})
		dbase := f.Server().DatabaseRef(pgmotest.DefaultDatabase)
		o, err := resolveObject(t.Context(), dbase, ObjectName{Schema: "app", Name: "tick", Args: []string{}, HasArgs: true}, "")
		if c.want == 0 {
			if e, ok := errors.AsType[*output.Error](err); !ok || e.Code != output.CodeNotFound {
				t.Errorf("%s: %v, %v; want NOT_FOUND", c.name, o, err)
			}
			continue
		}
		if err != nil || o.OID != c.want {
			t.Errorf("%s: %v, %v; want OID %d", c.name, o, err, c.want)
		}
	}
}
