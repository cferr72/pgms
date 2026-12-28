//go:build livedb

package query

import (
	"context"
	"strings"
	"testing"
)

// TestLiveParamTypes resolves names as the session's search_path does and
// walks domains, arrays, ranges and composites for date, interval and money types.
func TestLiveParamTypes(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	r := s.Execute(ctx, `CREATE DOMAIN pg_temp.d_day AS date; CREATE TYPE pg_temp.pair AS (a int, b timestamptz);
		CREATE DOMAIN pg_temp.span AS interval`)
	if r.HasErrors() {
		t.Fatal(texts(r))
	}
	names := []string{"int4", "text", "nope", "pg_temp.d_day", "date[]", "daterange", "datemultirange",
		"pg_temp.pair", "money", "money[]", "timestamp with time zone", "pg_stat_activity",
		"interval", "interval[]", "pg_temp.span", "pg_stat_replication"}
	got, err := s.ParamTypes(ctx, names)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][3]bool{ // Dates, Money, Intervals
		"int4": {}, "text": {}, "nope": {}, "pg_temp.d_day": {true, false, false}, "date[]": {true, false, false},
		"daterange": {true, false, false}, "datemultirange": {true, false, false}, "pg_temp.pair": {true, false, false},
		"money": {false, true, false}, "money[]": {false, true, false}, "timestamp with time zone": {true, false, false},
		"pg_stat_activity": {true, false, false}, "interval": {false, false, true}, "interval[]": {false, false, true},
		"pg_temp.span": {false, false, true}, "pg_stat_replication": {true, false, true},
	}
	for i, n := range names {
		g := got[i]
		if (g.OID == 0) != (n == "nope") || [3]bool{g.Dates, g.Money, g.Intervals} != want[n] {
			t.Errorf("%s: %+v", n, g)
		}
	}
	if got[0].Name != "integer" {
		t.Errorf("int4's name %q", got[0].Name)
	}
	if _, err := s.ParamTypes(ctx, []string{"int("}); err == nil {
		t.Error("an unparsable name resolved")
	}
}

// TestLiveParams binds values by type: never pasted into the text, so a
// quote in one is data.
func TestLiveParams(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	types, err := s.ParamTypes(ctx, []string{"int4", "text", "date"})
	if err != nil {
		t.Fatal(err)
	}
	r := s.Execute(ctx, "SELECT $1 + 1, $2 || '!', $3 + 1", WithParams([]Param{
		{"41", types[0].OID}, {"O'Brien; DROP TABLE x", types[1].OID}, {"2026-01-31", types[2].OID},
	}))
	if r.HasErrors() || len(r.Sets) != 1 {
		t.Fatal(texts(r))
	}
	if row := r.Sets[0].Rows[0]; row[0] != "42" || row[1] != "O'Brien; DROP TABLE x!" || row[2] != "2026-02-01" {
		t.Errorf("row %q", row)
	}
	r = s.Execute(ctx, "SELECT $1; SELECT 2", WithParams([]Param{{"1", types[0].OID}}))
	if !r.HasErrors() || r.Statements != 0 || !strings.Contains(strings.Join(texts(r), "\n"), "one statement") {
		t.Errorf("two statements: %q, %d sent", texts(r), r.Statements)
	}
	r = s.Execute(ctx, "SELECT $1", WithParams([]Param{{"x", types[0].OID}}))
	if !r.HasErrors() || !strings.Contains(strings.Join(texts(r), "\n"), "invalid input syntax") {
		t.Errorf("bad int: %q", texts(r))
	}
}
