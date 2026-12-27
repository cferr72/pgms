//go:build livedb

package dataload

import (
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// liveDatabases are two throwaway databases of the cluster, a Server on the
// connection's own.
func liveDatabases(t *testing.T) (ctx context.Context, srv *pgmo.Server, one, two string) {
	t.Helper()
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	if srv, err = pgmo.Connect(ctx, o); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	base := fmt.Sprintf("pgms_test_%08x", rand.Uint32())
	for _, name := range []string{base + "_a", base + "_b"} {
		if _, err := srv.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := srv.Querier().Exec(context.Background(), "DROP DATABASE "+pgsql.QuoteIdent(name)+" WITH (FORCE)"); err != nil {
				t.Error(err)
			}
		})
	}
	return ctx, srv, base + "_a", base + "_b"
}

func session(t *testing.T, ctx context.Context, srv *pgmo.Server, database string, settings ...string) *pgmo.Server {
	t.Helper()
	s, err := OpenSession(ctx, srv, database, settings...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func run(t *testing.T, ctx context.Context, s *pgmo.Server, sql string) {
	t.Helper()
	for _, stmt := range strings.Split(sql, ";;") {
		if _, err := s.Querier().Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func scalar(t *testing.T, ctx context.Context, s *pgmo.Server, sql string) string {
	t.Helper()
	var v string
	if err := s.Querier().QueryRow(ctx, "SELECT ("+sql+")::text").Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func TestLiveLoad(t *testing.T) {
	ctx, srv, one, _ := liveDatabases(t)
	s := session(t, ctx, srv, one)
	dir := t.TempDir()
	file := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// A table made from the file, a column left out and one renamed.
	path := file("new.csv", "Id,note,skip,at\n1,\"a\nb\",x,2026-01-02\n2,,y,\n3,\"\",z,2026-01-03\n")
	sample, err := ReadSample(path, CSV, Options{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	spec := LoadSpec{Path: path, Format: CSV, Schema: "public", Table: "New", Plan: &Plan{},
		Create: &pgmo.CreateTableRequest{Schema: "public", Name: "New"}}
	for i, name := range sample.Columns {
		skip := ""
		if name == "skip" {
			skip = "left out"
		} else {
			spec.Create.Columns = append(spec.Create.Columns, pgmo.ColumnSpec{Name: strings.ToLower(name), Type: sample.Types[i]})
		}
		spec.Plan.Add(name, &pgmo.Column{Name: strings.ToLower(name)}, skip)
	}
	res, err := Load(ctx, s, spec, nil)
	if err != nil || res.Rows != 3 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := scalar(t, ctx, s, `SELECT string_agg(concat_ws('|', id, coalesce(note, 'NULL'), at), ',' ORDER BY id) FROM "New"`); got != "1|a\nb|2026-01-02,2|NULL,3||2026-01-03" {
		t.Errorf("loaded %q", got)
	}

	// A value the server refuses names the file's line, keeps the truncated
	// rows, and makes no table.
	bad := file("bad.csv", "id\n1\n\"2\"\nx\n")
	existing := LoadSpec{Path: bad, Format: CSV, Schema: "public", Table: "New", Plan: &Plan{}, Truncate: true}
	existing.Plan.Add("id", &pgmo.Column{Name: "id"}, "")
	if _, err := Load(ctx, s, existing, nil); err == nil || !strings.HasPrefix(err.Error(), "line 4, column id: ") {
		t.Errorf("a refused value: %v", err)
	}
	if got := scalar(t, ctx, s, `SELECT count(*) FROM "New"`); got != "3" {
		t.Errorf("after a failed load over TRUNCATE: %s rows", got)
	}
	existing.Truncate, existing.Table = false, "never"
	existing.Create = &pgmo.CreateTableRequest{Schema: "public", Name: "never", Columns: []pgmo.ColumnSpec{{Name: "id", Type: "integer"}}}
	if _, err := Load(ctx, s, existing, nil); err == nil {
		t.Error("no error")
	}
	if got := scalar(t, ctx, s, `SELECT to_regclass('public.never') IS NULL`); got != "true" {
		t.Error("a failed load left its table behind")
	}

	// A row whose own data reads as a place names its own line.
	run(t, ctx, s, `CREATE TABLE "a, line 7" (id int CHECK (id > 0), addr text, "a:b" date)`)
	for _, c := range []struct{ row, want string }{
		{`3,x,"Main St, line 1"`, "line 4, column a:b: "},
		{"3,x,\"q\nCOPY a, line 7, line 1: \"\"x\"\"\"", "line 4, column a:b: "},
		{`-3,"Main St, line 1",2024-01-01`, "(line 4 of the file)"},
	} {
		place := LoadSpec{Path: file("place.csv", "id,addr,a:b\n1,x,2024-01-01\n2,x,2024-01-01\n"+c.row+"\n"), Format: CSV,
			Schema: "public", Table: "a, line 7", Plan: &Plan{}}
		for _, n := range []string{"id", "addr", "a:b"} {
			place.Plan.Add(n, &pgmo.Column{Name: n}, "")
		}
		if _, err := Load(ctx, s, place, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.row, err, c.want)
		}
	}

	// jsonl: a json column keeps its cells' JSON, a skipped object is no fault.
	run(t, ctx, s, "CREATE TABLE j (t text, d jsonb)")
	jl := LoadSpec{Path: file("j.jsonl", `{"_resultSet":{"columns":[{"name":"t","key":"t"},{"name":"d","key":"d"},{"name":"o","key":"o"}]}}
{"t":"x","d":"str","o":{"a":1}}
{"_summary":{"status":"ok"}}
`), Format: JSONL, Schema: "public", Table: "j", Plan: &Plan{}}
	for _, n := range []string{"t", "d", "o"} {
		skip := ""
		if n == "o" {
			skip = "left out"
		}
		jl.Plan.Add(n, &pgmo.Column{Name: n}, skip)
	}
	if res, err := Load(ctx, s, jl, nil); err != nil || res.Rows != 1 || len(res.Warnings) != 0 {
		t.Errorf("%+v, %v", res, err)
	}
	if got := scalar(t, ctx, s, `SELECT t || d FROM j`); got != `x"str"` {
		t.Errorf("jsonl loaded %q", got)
	}
}

// A column of the guessed type gives back the file's numbers, and takes every
// value the guess let through.
func TestLiveLoadKeepsNumbers(t *testing.T) {
	ctx, srv, one, _ := liveDatabases(t)
	s := session(t, ctx, srv, one)
	for i, cells := range [][]string{
		{"9007199254740993", "1e3"},
		{"12345678901234567890", "1e5"},
		{"0.12345678901234567890", "1e-7", "NaN", "-Infinity"},
		{"1e-400"},
		{"9e131071", "0.1e131072", "1e-16383", "0e9999"},
		{"1.5", "1e300", "5e-324", "0.30000000000000004", "NaN"},
	} {
		path := filepath.Join(t.TempDir(), "n.csv")
		// want is the number's text, after a = that keeps the column text.
		var text strings.Builder
		text.WriteString("v,want\n")
		for _, c := range cells {
			text.WriteString(c + ",=" + c + "\n")
		}
		if err := os.WriteFile(path, []byte(text.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		sample, err := ReadSample(path, CSV, Options{}, 100)
		if err != nil {
			t.Fatal(err)
		}
		table := fmt.Sprintf("n%d", i)
		spec := LoadSpec{Path: path, Format: CSV, Schema: "public", Table: table, Plan: &Plan{},
			Create: &pgmo.CreateTableRequest{Schema: "public", Name: table}}
		for i, name := range sample.Columns {
			spec.Create.Columns = append(spec.Create.Columns, pgmo.ColumnSpec{Name: name, Type: sample.Types[i]})
			spec.Plan.Add(name, &pgmo.Column{Name: name}, "")
		}
		if _, err := Load(ctx, s, spec, nil); err != nil {
			t.Errorf("%q as %s: %v", cells, sample.Types[0], err)
			continue
		}
		if got := scalar(t, ctx, s, "SELECT count(*) FROM "+table+" WHERE v::text::numeric = substr(want, 2)::numeric"); got != fmt.Sprint(len(cells)) {
			t.Errorf("%q as %s: %s values kept", cells, sample.Types[0], got)
		}
	}
}

func TestLiveCopyTable(t *testing.T) {
	ctx, srv, one, two := liveDatabases(t)
	setup := session(t, ctx, srv, one)
	run(t, ctx, setup, `CREATE SCHEMA "S";;
		CREATE FUNCTION public.f() RETURNS int LANGUAGE sql AS 'SELECT 7';;
		CREATE TABLE "S"."T" ("Id" int GENERATED ALWAYS AS IDENTITY PRIMARY KEY, n numeric(9,3), at timestamptz DEFAULT now(),
			b bytea, f float8, txt text COLLATE "C" NOT NULL, arr text[], j jsonb, i interval, twice int GENERATED ALWAYS AS ("Id" * 2) STORED,
			s serial);;
		INSERT INTO "S"."T" (n, b, f, txt, arr, j, i) SELECT g / 7.0, '\x00ff', g / 3.0, E'a\tb\n\\' || g, ARRAY['x', NULL, 'y"'],
			'{"k": 1}', '1 mon -2 days' FROM generate_series(1, 5000) g;;
		INSERT INTO "S"."T" (txt) VALUES ('')`)
	run(t, ctx, setup, `ALTER DATABASE `+pgsql.QuoteIdent(one)+` SET datestyle = 'German';; ALTER DATABASE `+pgsql.QuoteIdent(two)+` SET datestyle = 'SQL, MDY'`)
	src, dst := session(t, ctx, srv, one, SourceSettings...), session(t, ctx, srv, two, TargetSettings...)
	spec := CopySpec{Source: pgmo.ObjectName{Schema: "S", Name: "T"}, Target: pgmo.ObjectName{Schema: "public", Name: "T"},
		Create: true, Defaults: true, PrimaryKey: true}
	res, err := CopyTable(ctx, src, dst, spec, nil)
	if err != nil || res.Rows != 5001 || len(res.Warnings) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	sum := func(s *pgmo.Server, table string) string {
		return scalar(t, ctx, s, `SELECT md5(string_agg(md5(x::text), '' ORDER BY x."Id")) FROM `+table+` x`)
	}
	run(t, ctx, src, "SET datestyle = 'ISO, YMD'")
	if a, b := sum(src, `"S"."T"`), sum(dst, `public."T"`); a != b {
		t.Error("the copy's rows differ from the source's")
	}
	if got := scalar(t, ctx, dst, `SELECT nextval(pg_get_serial_sequence('"T"', 'Id'))`); got != "5002" {
		t.Errorf("the identity's next value is %s, want 5002", got)
	}

	// Into the table just made: a duplicate key leaves the rows, TRUNCATE
	// first replaces them.
	spec.Create = false
	if _, err := CopyTable(ctx, src, dst, spec, nil); err == nil || !strings.Contains(err.Error(), "duplicate key") {
		t.Errorf("a second copy: %v", err)
	}
	src = session(t, ctx, srv, one, SourceSettings...) // the failed copy ended its session
	spec.Truncate = true
	if res, err = CopyTable(ctx, src, dst, spec, nil); err != nil || res.Rows != 5001 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := scalar(t, ctx, dst, `SELECT count(*) FROM "T"`); got != "5001" {
		t.Errorf("%s rows", got)
	}

	// An identity whose values its sequence cannot reach, and one whose
	// sequence starts past its MINVALUE.
	run(t, ctx, setup, `CREATE TABLE zero (id int GENERATED BY DEFAULT AS IDENTITY, v int);; INSERT INTO zero VALUES (0, 1), (-3, 2);;
		CREATE TABLE low (id bigint GENERATED BY DEFAULT AS IDENTITY (MINVALUE -5 START 1), v int)`)
	src, dst = session(t, ctx, srv, one, SourceSettings...), session(t, ctx, srv, two, TargetSettings...)
	for _, name := range []string{"zero", "low"} {
		at := pgmo.ObjectName{Schema: "public", Name: name}
		if _, err := CopyTable(ctx, src, dst, CopySpec{Source: at, Target: at, Create: true}, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := scalar(t, ctx, dst, `SELECT nextval(pg_get_serial_sequence('`+name+`', 'id'))`); got != "1" {
			t.Errorf("%s: the identity's next value is %s, want 1", name, got)
		}
	}

	// A copy cancelled, or whose source fails midway, leaves no table.
	run(t, ctx, setup, `CREATE TABLE late AS SELECT g AS a, repeat('x', 500) AS b FROM generate_series(1, 200000) g`)
	fail := CopySpec{Source: pgmo.ObjectName{Schema: "public", Name: "late"}, Target: pgmo.ObjectName{Schema: "public", Name: "late"}, Create: true}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if _, err := CopyTable(cctx, src, dst, fail, func(int64) { cancel() }); err == nil {
		t.Error("a cancelled copy succeeded")
	}
	dst = session(t, ctx, srv, two)
	if got := scalar(t, ctx, dst, `SELECT to_regclass('public.late') IS NULL`); got != "true" {
		t.Error("a cancelled copy left its table behind")
	}
	src = session(t, ctx, srv, one, append(slices.Clone(SourceSettings), "statement_timeout = '30ms'")...)
	if _, err := CopyTable(ctx, src, dst, fail, nil); err == nil || !strings.Contains(err.Error(), "statement timeout") {
		t.Errorf("a source that failed: %v", err)
	}
	if got := scalar(t, ctx, dst, `SELECT to_regclass('public.late') IS NULL`); got != "true" {
		t.Error("a failed copy left its table behind")
	}
}

// A money value is copied as the amount it is between databases that write
// one differently: 12.50 is "12,50 €" in Italy, which Ireland reads as 1250.
func TestLiveCopyTableMoney(t *testing.T) {
	ctx, srv, one, two := liveDatabases(t)
	setup := session(t, ctx, srv, one)
	for db, locale := range map[string]string{one: "it_IT.UTF-8", two: "en_IE.UTF-8"} {
		if _, err := setup.Querier().Exec(ctx, `ALTER DATABASE `+pgsql.QuoteIdent(db)+` SET lc_monetary = '`+locale+`'`); err != nil {
			t.Skipf("the server's machine lacks the locale %s: %v", locale, err)
		}
	}
	setup = session(t, ctx, srv, one)
	run(t, ctx, setup, `CREATE TABLE pay (m money DEFAULT '3,25'::money);;
		INSERT INTO pay SELECT v::money FROM unnest(ARRAY[12.50, -1234.56, 0.05]::numeric[]) v`)
	src, dst := session(t, ctx, srv, one, SourceSettings...), session(t, ctx, srv, two, TargetSettings...)
	at := pgmo.ObjectName{Schema: "public", Name: "pay"}
	if _, err := CopyTable(ctx, src, dst, CopySpec{Source: at, Target: at, Create: true, Defaults: true}, nil); err != nil {
		t.Fatal(err)
	}
	dst = session(t, ctx, srv, two)
	run(t, ctx, dst, `INSERT INTO pay DEFAULT VALUES`)
	if got, want := scalar(t, ctx, dst, `SELECT string_agg(m::numeric::text, ' ' ORDER BY m) FROM pay`), "-1234.56 0.05 3.25 12.50"; got != want {
		t.Errorf("the copy holds %s, want %s", got, want)
	}
}

// Money leaves in a file, and comes back from one, in C's form, whatever the
// databases' own; a cell in another form is refused, and the session keeps its
// own setting.
func TestLiveLoadMoney(t *testing.T) {
	ctx, srv, one, two := liveDatabases(t)
	setup := session(t, ctx, srv, one)
	databases := []string{one, two}
	for db, locale := range map[string]string{one: "it_IT.UTF-8", two: "en_IE.UTF-8"} {
		if _, err := setup.Querier().Exec(ctx, `ALTER DATABASE `+pgsql.QuoteIdent(db)+` SET lc_monetary = '`+locale+`'`); err != nil {
			// The forms and the setting are still worth loading.
			t.Logf("the server's machine lacks the locale %s, so neither database has its own: %v", locale, err)
		}
	}
	dir := t.TempDir()
	const amounts = "-1234.56 0.05 12.50 1234567.00"
	for _, db := range databases {
		s := session(t, ctx, srv, db)
		run(t, ctx, s, `CREATE DOMAIN amount AS money;; CREATE TABLE pay (m money, d amount, a money[]);; CREATE TABLE back (LIKE pay);;
			INSERT INTO pay SELECT v::money, v::money, ARRAY[v::money] FROM unnest(ARRAY[12.50, -1234.56, 0.05, 1234567]::numeric[]) v`)
	}
	src := session(t, ctx, srv, one)
	run(t, ctx, src, strings.ReplaceAll(ExportSettings, ";", ";;"))
	rows := strings.Split(scalar(t, ctx, src, `SELECT string_agg(concat_ws('|', m, d, a), ' ' ORDER BY m) FROM pay`), " ")
	csv, jsonl := "m,d,a\n", `{"_resultSet":{"columns":[{"name":"m","key":"m"},{"name":"d","key":"d"},{"name":"a","key":"a"}]}}`+"\n"
	for _, r := range rows {
		c := strings.Split(r, "|")
		csv += fmt.Sprintf("\"%s\",\"%s\",\"%s\"\n", c[0], c[1], strings.ReplaceAll(c[2], `"`, `""`))
		jsonl += fmt.Sprintf("{\"m\":%q,\"d\":%q,\"a\":%q}\n", c[0], c[1], c[2])
	}
	jsonl += `{"_summary":{"status":"ok"}}` + "\n"
	load := func(s *pgmo.Server, f Format, text string) error {
		path := filepath.Join(dir, "pay."+string(f))
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		spec := LoadSpec{Path: path, Format: f, Schema: "public", Table: "back", Plan: &Plan{}, Truncate: true}
		for _, n := range []string{"m", "d", "a"} {
			spec.Plan.Add(n, &pgmo.Column{Name: n}, "")
		}
		_, err := Load(ctx, s, spec, nil)
		return err
	}
	for _, db := range databases {
		s := session(t, ctx, srv, db)
		before := scalar(t, ctx, s, `current_setting('lc_monetary')`)
		for f, text := range map[Format]string{CSV: csv, JSONL: jsonl} {
			if err := load(s, f, text); err != nil {
				t.Errorf("%s into %s: %v", f, before, err)
				continue
			}
			for _, col := range []string{"m", "d", "a[1]"} {
				if got := scalar(t, ctx, s, `SELECT string_agg(`+col+`::money::numeric::text, ' ' ORDER BY m) FROM back`); got != amounts {
					t.Errorf("%s into %s: %s holds %s, want %s", f, before, col, got, amounts)
				}
			}
		}
		for col, text := range map[string]string{"m": "m,d,a\n\"12,50\",1,\n", "d": "m,d,a\n1,\"12,50 \u20ac\",\n"} {
			if err := load(s, CSV, text); err == nil || !strings.HasPrefix(err.Error(), "line 2, column "+col+": ") {
				t.Errorf("another form in %s: %v", col, err)
			}
		}
		if got := scalar(t, ctx, s, `SELECT count(*) FROM back`); got != "4" {
			t.Errorf("a refused file left %s rows, want 4", got)
		}
		if after := scalar(t, ctx, s, `current_setting('lc_monetary')`); after != before {
			t.Errorf("the session's lc_monetary became %s, was %s", after, before)
		}
	}
}
