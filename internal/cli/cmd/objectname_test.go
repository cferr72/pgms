package cmd

import (
	"errors"
	"reflect"
	"strings"
	"testing"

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
