//go:build livedb

package dump

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// verboseComment matches the comments --verbose adds to a plain dump that
// differ between two databases alike: the times, and the TOC entries'
// object OIDs and dump IDs (assigned in catalog order).
var verboseComment = regexp.MustCompile(`(?m)^-- (?:Started on|Completed on|TOC entry|Dependencies:) [^\n]*\n`)

// P13's exit: a fixture database (testdata/roundtrip.sql — extensions,
// every common column type and awkward values, identity, generated columns,
// sequences, constraints of each kind, partitions, views, a materialized
// view, functions, a procedure, an aggregate, triggers, an event trigger,
// a rule, row security, privileges, default privileges, comments, a
// publication, large objects) dumped in each pg_restore format and restored
// as the Restore dialog runs it, into a new database and with --create over
// the source's own name. Each copy is judged by pg_dump itself: its plain
// dump — schema and data — is the source's, byte for byte. -livedb names
// the cluster: run it on every lab cluster with the v18 client.
func TestLiveRoundTrip(t *testing.T) {
	if *livedb == "" {
		t.Skip("-livedb not set")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "roundtrip.sql"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	co := pgmo.ConnectionOptions{ConnString: *livedb}
	srv, err := pgmo.Connect(ctx, co)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	dumpC, err := Find(ctx, PgDump, "")
	if err != nil {
		t.Fatal(err)
	}
	restoreC, err := Find(ctx, PgRestore, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s and %s against server %d", dumpC, restoreC, srv.Version())

	suffix := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	src := "pgms_test_rt_" + suffix
	created := map[string]bool{}
	create := func(name string) {
		t.Helper()
		if _, err := srv.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name, Template: "template0"}); err != nil {
			t.Fatal(err)
		}
		created[name] = true
	}
	drop := func(name string) {
		t.Helper()
		srv.ReleaseDatabase(ctx, name)
		if err := srv.DatabaseRef(name).Drop(ctx, pgmo.DropDatabaseOptions{Force: true}); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		for name := range created {
			if db, err := srv.DatabaseByName(ctx, name); err == nil && db != nil {
				drop(name)
			}
		}
	}()
	create(src)
	if _, err := srv.DatabaseQuerier(src).Exec(ctx, string(fixture)); err != nil {
		t.Fatal(err)
	}
	// Set on the database itself: only --create carries them.
	if _, err := srv.Pool().Exec(ctx, "ALTER DATABASE "+pgsql.QuoteIdent(src)+" SET work_mem = '12MB'"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Pool().Exec(ctx, "COMMENT ON DATABASE "+pgsql.QuoteIdent(src)+" IS 'round trip'"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	plain := func(dbName string) string {
		t.Helper()
		path := filepath.Join(dir, dbName+"_"+strconv.FormatInt(time.Now().UnixNano(), 36)+".sql")
		if _, err := dumpC.Dump(ctx, co, srv.Version(), dbName, DumpOptions{Format: FormatPlain, Path: path}); err != nil {
			t.Fatalf("plain dump of %s: %v", dbName, err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return verboseComment.ReplaceAllString(StripRestrict(string(b)), "")
	}
	want := plain(src)
	for _, s := range []string{"COPY app.parent", "lo_create", "CREATE EVENT TRIGGER", "CREATE PUBLICATION",
		"CREATE POLICY", "ALTER DEFAULT PRIVILEGES", "ATTACH PARTITION", "CREATE EXTENSION IF NOT EXISTS citext"} {
		if !strings.Contains(want, s) {
			t.Fatalf("the source's dump has no %q", s)
		}
	}
	same := func(what, dbName string) {
		t.Helper()
		got := plain(dbName)
		if got == want {
			return
		}
		w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
		i := 0
		for i < len(w) && i < len(g) && w[i] == g[i] {
			i++
		}
		line := func(l []string) string {
			if i < len(l) {
				return l[i]
			}
			return "<end>"
		}
		t.Errorf("%s: the dump differs from line %d (of %d, %d):\nsource:   %s\nrestored: %s",
			what, i+1, len(w), len(g), line(w), line(g))
	}

	archives := map[Format]string{}
	for _, f := range []Format{FormatCustom, FormatDirectory, FormatTar} {
		path := filepath.Join(dir, "a"+f.Ext())
		o := DumpOptions{Format: f, Path: path}
		if f == FormatDirectory {
			o.Path, o.Jobs = filepath.Join(dir, "d"), 3
		}
		if _, err := dumpC.Dump(ctx, co, srv.Version(), src, o); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		archives[f] = o.Path
	}
	restore := func(dbName string, o RestoreOptions) {
		t.Helper()
		if _, err := restoreC.Restore(ctx, co, srv.Version(), dbName, o); err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
	}

	// Into a new database, as the dialog creates it: each format, the
	// custom and directory ones in parallel, tar in one transaction where
	// this pg_restore can (SingleTransactionError).
	oneTx := restoreC.SingleTransactionError(srv.Version()) == nil
	for i, o := range []RestoreOptions{
		{Path: archives[FormatCustom], Jobs: 4},
		{Path: filepath.Join(archives[FormatDirectory], "toc.dat"), Jobs: 3},
		{Path: archives[FormatTar], SingleTransaction: oneTx},
	} {
		tgt := src + "_" + strconv.Itoa(i)
		create(tgt)
		restore(tgt, o)
		same(filepath.Base(o.Path), tgt)
		// Over itself with --clean --if-exists: still the source.
		if i == 0 {
			restore(tgt, RestoreOptions{Path: archives[FormatTar], Clean: true, IfExists: true})
			same("--clean over itself", tgt)
		}
	}

	// --create over the source's own name once the source is gone, then
	// --create --clean over that: the database's settings and comment come
	// back with it.
	drop(src)
	restore("postgres", RestoreOptions{Path: archives[FormatCustom], Create: true})
	same("--create", src)
	srv.ReleaseDatabase(ctx, src)
	restore("postgres", RestoreOptions{Path: archives[FormatCustom], Create: true, Clean: true, IfExists: true, Jobs: 2})
	same("--create --clean", src)
	var config, comment string
	if err := srv.Pool().QueryRow(ctx, `
		SELECT coalesce((SELECT array_to_string(s.setconfig, ',') FROM pg_catalog.pg_db_role_setting s
				WHERE s.setdatabase = d.oid AND s.setrole = 0), ''),
			coalesce(pg_catalog.shobj_description(d.oid, 'pg_database'), '')
		FROM pg_catalog.pg_database d WHERE d.datname = $1`, src).Scan(&config, &comment); err != nil {
		t.Fatal(err)
	}
	if config != "work_mem=12MB" || comment != "round trip" {
		t.Errorf("--create: settings %q, comment %q", config, comment)
	}
}
