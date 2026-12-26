//go:build livedb

// Live check that a run held at read is read-only on the server: a write the
// classifier cannot see is refused there (docs/cli.md § Safety).
package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/cli/cmd"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
)

// livedb names a lab cluster by service (docs/verification.md § Credentials
// in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

func TestLiveReadOnlyRuns(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgmo.Connect(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := fmt.Sprintf("pgms_test_readonly_%d", time.Now().UnixNano())
	if _, err := admin.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name}); err != nil {
		t.Fatal(err)
	}
	service := o.Service
	o.Database = name
	srv, err := pgmo.Connect(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srv.Close()
		if err := admin.DatabaseRef(name).Drop(context.Background(), pgmo.DropDatabaseOptions{Force: true}); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	sess, _, err := query.Open(ctx, srv, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Close)
	exec := func(sql string) string {
		t.Helper()
		r := sess.Execute(ctx, sql)
		if r.HasErrors() {
			t.Fatalf("%s: %+v", sql, r.Messages)
		}
		if len(r.Sets) == 0 {
			return ""
		}
		return r.Sets[0].Rows[0][0]
	}
	// An operator and a view, each over a function that inserts.
	exec(`CREATE TABLE log (x int);
CREATE FUNCTION f(int, int) RETURNS int LANGUAGE sql VOLATILE AS 'INSERT INTO public.log VALUES ($1) RETURNING x';
CREATE OPERATOR public.+@+ (LEFTARG = int, RIGHTARG = int, FUNCTION = f);
CREATE VIEW v AS SELECT f(1, 2) AS x;
CREATE TABLE plain (x int);
INSERT INTO plain VALUES (1), (2)`)

	audit := filepath.Join(t.TempDir(), "audit.jsonl")
	tree := newCommandTree(cmd.Deps{
		LoadConfig: func() (*config.Config, error) { return &config.Config{}, nil },
		Connect:    db.Connect, OpenSession: cmd.OpenQuerySession,
	})
	cli := func(argv ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		argv = append(argv, "--service", service, "--database", name)
		exit := run(ctx, tree, argv, Env{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
			Getenv: func(string) string { return "" }, ReadFile: os.ReadFile, AuditPath: audit})
		return exit, stdout.String() + stderr.String()
	}
	out := filepath.Join(t.TempDir(), "out.csv")
	const op = "SELECT 1 OPERATOR(public.+@+) 2"
	rows := func() string { return exec("SELECT count(*) FROM log") }

	for _, argv := range [][]string{
		{"query", "run", "--sql", op},
		{"query", "run", "--sql", "RESET ALL; DISCARD ALL; " + op},
		{"query", "run", "--sql", op, "--transaction", "commit"},
		{"query", "run", "--sql", "TABLE v"},
		{"plan", "actual", "--sql", op},
		{"data", "export", "--sql", op, "--out-file", out},
		{"data", "export", "public.v", "--out-file", out},
		{"data", "top", "public.v"},
		{"data", "top", "public.plain", "--where", "x OPERATOR(public.+@+) 1 > 0"},
	} {
		if exit, text := cli(argv...); exit != 5 || !strings.Contains(text, "25006") || !strings.Contains(text, "read-only, and") && !strings.Contains(text, "classed read") {
			t.Errorf("%v: exit %d\n%s", argv, exit, text)
		}
	}
	if n := rows(); n != "0" {
		t.Errorf("read runs wrote %s rows", n)
	}

	// target_session_attrs tests the setting a read run turns on.
	t.Setenv("PGTARGETSESSIONATTRS", "read-write")
	for _, argv := range [][]string{
		{"query", "run", "--sql", "SELECT 1"},
		{"query", "run", "--sql", "BEGIN READ WRITE; " + op + "; COMMIT", "--allow", "write"},
		{"query", "run", "--sql", op, "--allow", "write"},
	} {
		if exit, text := cli(argv...); exit != 0 {
			t.Errorf("%v: exit %d\n%s", argv, exit, text)
		}
	}
	if n := rows(); n != "2" {
		t.Errorf("--allow write wrote %s rows, want 2", n)
	}

	// Reads a read-only transaction still takes.
	for _, sql := range []string{
		"EXPLAIN DELETE FROM plain", "EXPLAIN CREATE TABLE n AS SELECT 1", "PREPARE p AS SELECT * FROM plain; EXECUTE p",
		"DECLARE c CURSOR WITH HOLD FOR TABLE plain; FETCH c; CLOSE c", "LISTEN a; UNLISTEN a",
		"SELECT pg_advisory_lock(1), pg_advisory_unlock(1), txid_current(), setseed(0), random(), pg_export_snapshot()",
		"SELECT set_config('work_mem', '1MB', false); SET ROLE NONE; SET TRANSACTION READ ONLY",
		"SELECT pg_size_pretty(pg_database_size(current_database()))",
	} {
		if exit, text := cli("query", "run", "--sql", sql); exit != 0 {
			t.Errorf("%s: exit %d\n%s", sql, exit, text)
		}
	}
	for _, argv := range [][]string{
		{"data", "top", "public.plain"}, {"data", "sample", "public.plain"}, {"data", "count", "public.plain"},
		{"data", "profile", "public.plain"}, {"plan", "actual", "--sql", "SELECT * FROM plain"},
	} {
		if exit, text := cli(argv...); exit != 0 {
			t.Errorf("%v: exit %d\n%s", argv, exit, text)
		}
	}

	// An export's values read alike in a session with other settings.
	exec(`CREATE TABLE styled AS SELECT date '2026-02-01' AS d, interval '-1 day -02:03' AS i, float8 '0.1' + 0.2 AS f`)
	exec("ALTER DATABASE " + name + " SET datestyle = 'SQL, DMY'")
	exec("ALTER DATABASE " + name + " SET intervalstyle = 'sql_standard'")
	exec("ALTER DATABASE " + name + " SET extra_float_digits = 0")
	if exit, text := cli("data", "export", "public.styled", "--out-file", out, "--force"); exit != 0 {
		t.Fatalf("exit %d\n%s", exit, text)
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != "d,i,f\n2026-02-01,-1 days -02:03:00,0.30000000000000004\n" {
		t.Errorf("exported %q, %v", b, err)
	}
}
