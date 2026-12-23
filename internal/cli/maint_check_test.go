package cli

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo/pgmotest"
)

// storageRow is one row of pgmo's StorageRelations.
func storageRow(name, kind, table string, pages int) []any {
	return []any{uint32(1), "app", name, kind, table, int64(pages)}
}

// newCheckFake is a server whose database has amcheck and pgstattuple at
// version ("" for neither), and rels. answers maps a relation's qualified
// name to what a check or measure of it answers; one not named is sound.
func newCheckFake(version string, rels [][]any, answers map[string]pgmotest.Responder) *contextFake {
	c := newDBFake()
	c.extra = func(f *pgmotest.Fake) {
		d := f.Database(pgmotest.DefaultDatabase)
		if version == "" {
			d.On("FROM pg_catalog.pg_extension x", pgmotest.Rows())
		} else {
			// ExtensionByName's read, then installedExtension's.
			d.On("AND x.extname = $1::pg_catalog.text", func(q pgmotest.Query) pgmotest.Result {
				return pgmotest.Rows([]any{uint32(9), q.Arg(0), "radu", false, "", "public", version, true, version,
					nil, nil, nil, nil, ""})(q)
			})
			d.On("FROM pg_catalog.pg_extension x", pgmotest.Rows([]any{"public", version}))
		}
		d.On("indislive", pgmotest.Rows(rels...))
		answer := func(sound pgmotest.Responder) pgmotest.Responder {
			return func(q pgmotest.Query) pgmotest.Result {
				if r, ok := answers[fmt.Sprint(q.Arg(0))]; ok {
					return r(q)
				}
				return sound(q)
			}
		}
		d.On("verify_heapam(", answer(pgmotest.Rows()))
		d.On("bt_index_", answer(pgmotest.Rows([]any{true})))
		d.On("pgstatindex(", answer(btreeRow(90, 0, 2000)))
	}
	return c
}

func btreeRow(density, fragmentation float64, leaves int64) pgmotest.Responder {
	return pgmotest.Rows([]any{int32(4), int32(1), leaves * 8192, int64(3), int64(1), leaves, int64(0), int64(0), density, fragmentation})
}

func pgFail(code, message string) pgmotest.Responder {
	return pgmotest.Fail(&pgconn.PgError{Severity: "ERROR", Code: code, Message: message})
}

// errorLine is env's first error's code, message and hint.
func errorLine(env map[string]any) string {
	errs, _ := env["errors"].([]any)
	if len(errs) == 0 {
		return ""
	}
	e := errs[0].(map[string]any)
	return fmt.Sprint(e["code"], ": ", e["message"], " / ", e["hint"])
}

var checkRels = [][]any{storageRow("t", "r", "", 2), storageRow("t_pkey", "i", "t", 1), storageRow("pg_toast_1", "t", "", 1)}

func TestMaintCheckDB(t *testing.T) {
	const found = "[app t_pkey index t <nil> <nil> <nil> broken <nil>]"
	for _, c := range []struct {
		name    string
		version string
		answers map[string]pgmotest.Responder
		argv    []string
		exit    int
		err     string
		rows    []string // the first set's; nil when there is none to compare
		counts  string   // tables, indexes, corrupt relations, errors
	}{
		{"clean", "1.5", nil, nil, 0, "", nil, "2 1 0 0"},
		{"tables only", "1.5", map[string]pgmotest.Responder{"app.t_pkey": pgFail("XX002", "broken")}, []string{"--no-index"}, 0, "", nil, "2 0 0 0"},
		{"corrupt", "1.3", map[string]pgmotest.Responder{"app.t_pkey": pgFail("XX002", "broken"),
			"app.t": pgmotest.Rows([]any{int64(3), int32(7), int32(-1), "bad xmin"},
				[]any{int64(4), int32(1), int32(2), "bad toast"})}, nil, 0, "",
			[]string{"[app t table <nil> 3 7 <nil> bad xmin <nil>]", "[app t table <nil> 4 1 2 bad toast <nil>]", found}, "2 1 2 3"},
		// Dropped since the listing: neither checked nor a failure.
		{"dropped", "1.5", map[string]pgmotest.Responder{"app.t": pgFail("42P01", "gone")}, nil, 0, "", nil, "1 1 0 0"},
		// One that could not be checked does not stop the others.
		{"unchecked", "1.5", map[string]pgmotest.Responder{"app.t": pgFail("55P03", "lock timeout"),
			"app.t_pkey": pgFail("XX002", "broken")}, nil, 10, "PARTIAL: 1 of 3", []string{found}, "1 1 1 1"},
		// A privilege would be missing for every one: the run ends, what it
		// found kept.
		{"denied", "1.5", map[string]pgmotest.Responder{"app.t": pgmotest.Rows([]any{int64(3), int32(7), int32(-1), "bad xmin"}),
			"app.t_pkey": pgFail("42501", "permission denied for function bt_index_check")}, nil, 9, "EXECUTE granted on",
			[]string{"[app t table <nil> 3 7 <nil> bad xmin <nil>]"}, "1 0 1 1"},
		{"dry run", "1.5", map[string]pgmotest.Responder{"app.t": pgFail("42501", "sent")}, []string{"--dry-run"}, 0, "",
			[]string{"[app t table <nil> 2]", "[app t_pkey index t 1]", "[app pg_toast_1 toast_table <nil> 1]"}, ""},
		{"no extension", "", nil, nil, 11, "CREATE EXTENSION amcheck", nil, ""},
		{"checkunique before 1.4", "1.3", nil, []string{"--checkunique"}, 11, "--checkunique needs", nil, ""},
		{"rootdescend alone", "1.5", nil, []string{"--rootdescend"}, 2, "--parent-check", nil, ""},
		{"no-index with an index check", "1.5", nil, []string{"--no-index", "--heapallindexed"}, 2, "--no-index", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			argv := append([]string{"maint", "checkdb", "--server", "db1", "--allow", "admin"}, c.argv...)
			exit, env := runServer(t, newCheckFake(c.version, checkRels, c.answers), argv...)
			if exit != c.exit || !strings.Contains(errorLine(env), c.err) {
				t.Fatalf("exit %d, %s; want %d, %q", exit, errorLine(env), c.exit, c.err)
			}
			if c.rows != nil {
				if got := setRows(t, env); !slices.Equal(got, c.rows) {
					t.Errorf("rows %q, want %q", got, c.rows)
				}
			}
			if c.counts != "" {
				data := env["data"].(map[string]any)
				got := fmt.Sprint(data["tablesChecked"], " ", data["indexesChecked"], " ", data["corruptRelations"], " ", data["corruptionErrors"])
				if got != c.counts {
					t.Errorf("counts %s, want %s", got, c.counts)
				}
				if warned := len(warnings(env)) > 0; warned != !strings.HasSuffix(got, "0 0") {
					t.Errorf("warnings %q", warnings(env))
				}
			}
		})
	}
	if exit, env := runServer(t, newCheckFake("1.5", checkRels, nil), "maint", "checkdb", "--server", "db1", "--allow", "ddl"); exit != 7 {
		t.Errorf("--allow ddl: exit %d, %v", exit, env)
	}
}

func TestMaintIndexFragmentation(t *testing.T) {
	rels := [][]any{storageRow("t", "r", "", 9000), storageRow("small", "i", "t", 900), storageRow("fresh", "i", "t", 2010),
		storageRow("sparse", "i", "t", 2010), storageRow("disordered", "i", "t", 2010), storageRow("few_leaves", "i", "t", 1001),
		storageRow("locked", "i", "t", 2010)}
	answers := map[string]pgmotest.Responder{
		"app.small":      btreeRow(10, 90, 890),
		"app.sparse":     btreeRow(60, 5, 2000),
		"app.disordered": btreeRow(85, 45, 2000),
		"app.few_leaves": btreeRow(10, 90, 990),
		"app.locked":     pgFail("55P03", "lock timeout"),
	}
	run := func(version string, argv ...string) (int, map[string]any) {
		return runServer(t, newCheckFake(version, rels, answers), append([]string{"maint", "index-fragmentation", "--server", "db1"}, argv...)...)
	}
	const (
		disordered = "[app t disordered 85.00 45.00 2000 0 1.6384e+07 rebuild]"
		sparse     = "[app t sparse 60.00 5.00 2000 0 1.6384e+07 none]"
	)
	for _, c := range []struct {
		argv []string
		want []string
	}{
		{nil, []string{disordered, sparse}},
		{[]string{"--min-percent", "41"}, []string{disordered}},
		{[]string{"--top", "1"}, []string{disordered}},
		{[]string{"--min-percent", "0"}, []string{disordered, sparse, "[app t fresh 90.00 0.00 2000 0 1.6384e+07 none]"}},
	} {
		exit, env := run("1.5", c.argv...)
		if got := setRows(t, env); exit != 0 || !slices.Equal(got, c.want) {
			t.Errorf("%q: exit %d, %q; want %q", c.argv, exit, got, c.want)
		}
		if w := warnings(env); len(w) != 1 || !strings.Contains(w[0], "app.locked was not measured") {
			t.Errorf("%q: warnings %q", c.argv, w)
		}
	}
	for _, c := range []struct {
		version string
		argv    []string
		exit    int
	}{{"", nil, 11}, {"1.5", []string{"--min-percent", "101"}, 2}, {"1.5", []string{"--min-pages", "-1"}, 2}, {"1.5", []string{"--top", "-1"}, 2}} {
		if exit, env := run(c.version, c.argv...); exit != c.exit {
			t.Errorf("%q: exit %d, want %d: %v", c.argv, exit, c.exit, env)
		}
	}

	// An index with no leaf page measures NaN: NULL, listed only when asked
	// for every index.
	rels = [][]any{storageRow("empty", "i", "t", 1)}
	answers = map[string]pgmotest.Responder{"app.empty": btreeRow(math.NaN(), math.NaN(), 0)}
	if _, env := run("1.5", "--min-pages", "0", "--min-percent", "0"); !slices.Equal(setRows(t, env), []string{"[app t empty <nil> <nil> 0 0 0 none]"}) {
		t.Errorf("empty index: %q", setRows(t, env))
	}
	answers["app.empty"] = pgFail("42501", "permission denied for function pgstatindex")
	if exit, env := run("1.5", "--min-pages", "0"); exit != 9 || !strings.Contains(errorLine(env), "pg_stat_scan_tables") {
		t.Errorf("denied: exit %d, %s", exit, errorLine(env))
	}
}
