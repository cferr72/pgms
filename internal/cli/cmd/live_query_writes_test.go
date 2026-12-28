//go:build livedb

// Live check of --max-rows-affected's server-side target check against the
// tables, triggers, rules, partitions and foreign keys a real catalog holds.
package cmd

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/cli/safety"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/query"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

func liveServer(t *testing.T, ctx context.Context, database string) *pgmo.Server {
	t.Helper()
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	if database != "" {
		o.Database = database
	}
	srv, err := pgmo.Connect(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestLiveCheckWriteTargets(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	admin := liveServer(t, ctx, "")
	t.Cleanup(admin.Close)
	name := fmt.Sprintf("pgms_test_writes_%d", time.Now().UnixNano())
	if _, err := admin.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name}); err != nil {
		t.Fatal(err)
	}
	srv := liveServer(t, ctx, name)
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
	if res := sess.Execute(ctx, `
CREATE FUNCTION f() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN COALESCE(NEW, OLD); END';
CREATE TABLE plain (id int PRIMARY KEY, x int);
CREATE TABLE restricted (id int REFERENCES plain ON DELETE RESTRICT);
CREATE TABLE trig (x int);
CREATE TRIGGER g AFTER DELETE ON trig FOR EACH STATEMENT EXECUTE FUNCTION f();
CREATE TRIGGER off BEFORE INSERT ON trig FOR EACH ROW EXECUTE FUNCTION f();
ALTER TABLE trig DISABLE TRIGGER off;
CREATE TABLE ruled (x int);
CREATE RULE r AS ON UPDATE TO ruled DO ALSO DELETE FROM plain;
CREATE TABLE parent (id int PRIMARY KEY);
CREATE TABLE child (id int CONSTRAINT child_fk REFERENCES parent ON DELETE CASCADE);
CREATE TABLE upd (id int CONSTRAINT upd_fk REFERENCES parent ON UPDATE SET NULL);
CREATE VIEW v AS SELECT * FROM plain;
CREATE EXTENSION postgres_fdw;
CREATE SERVER far FOREIGN DATA WRAPPER postgres_fdw;
CREATE FOREIGN TABLE ft (x int) SERVER far;
CREATE SCHEMA other;
CREATE TABLE other.twin (x int);
CREATE TABLE public.twin (x int);
CREATE TRIGGER t BEFORE DELETE ON other.twin FOR EACH ROW EXECUTE FUNCTION f();
CREATE TABLE "Odd ""N" (x int);
CREATE TABLE pt (id int PRIMARY KEY) PARTITION BY RANGE (id);
CREATE TABLE pt1 PARTITION OF pt FOR VALUES FROM (0) TO (10);
CREATE TABLE pt2 PARTITION OF pt FOR VALUES FROM (10) TO (20);
CREATE TRIGGER leaf BEFORE INSERT ON pt1 FOR EACH ROW EXECUTE FUNCTION f();
CREATE TRIGGER stmt BEFORE DELETE ON pt1 FOR EACH STATEMENT EXECUTE FUNCTION f();
CREATE TABLE pk (id int CONSTRAINT pk_fk REFERENCES pt2 ON DELETE CASCADE);
CREATE TABLE root (id int PRIMARY KEY) PARTITION BY RANGE (id);
CREATE TABLE root1 PARTITION OF root FOR VALUES FROM (0) TO (10);
CREATE TABLE root2 PARTITION OF root FOR VALUES FROM (10) TO (20);
CREATE TRIGGER all_rows AFTER INSERT ON root FOR EACH ROW EXECUTE FUNCTION f();
CREATE TABLE rootk (id int CONSTRAINT rootk_fk REFERENCES root ON DELETE SET NULL);
CREATE TABLE base (x int);
CREATE TABLE kid () INHERITS (base);
CREATE TRIGGER k AFTER UPDATE ON kid FOR EACH ROW EXECUTE FUNCTION f();
CREATE FOREIGN TABLE fkid () INHERITS (base) SERVER far;
CREATE FUNCTION writes() RETURNS int LANGUAGE plpgsql AS 'BEGIN DELETE FROM plain; RETURN 1; END';
CREATE FUNCTION writes_ok(int) RETURNS bool LANGUAGE plpgsql AS 'BEGIN DELETE FROM plain; RETURN true; END';
CREATE FUNCTION reads_ok(int) RETURNS bool LANGUAGE plpgsql STABLE AS 'BEGIN RETURN true; END';
CREATE TABLE def (id serial, x int DEFAULT writes(), at timestamptz DEFAULT clock_timestamp());
CREATE TABLE chk (x int CONSTRAINT chk_x CHECK (writes_ok(x)));
CREATE DOMAIN dom AS int CHECK (writes_ok(VALUE));
CREATE TABLE dommed (x dom);
CREATE TABLE harmless (id serial, x int DEFAULT random()::int CHECK (reads_ok(x)));`); res.HasErrors() {
		for _, m := range res.Messages {
			t.Log(m.Text)
		}
		t.Fatal("fixture")
	}

	const none = "no table by that name"
	for _, tc := range []struct {
		script string
		want   []string // substrings of the refusal, whose "; " count they are; nil: passes
	}{
		{"UPDATE plain SET x = 1; DELETE FROM Public.PLAIN; INSERT INTO plain VALUES (1)", nil},
		{"DELETE FROM trig", []string{"DELETE trig (line 1): public.trig has trigger g"}},
		{"INSERT INTO trig VALUES (1); UPDATE trig SET x = 1", nil},
		{"MERGE INTO trig USING plain p ON p.x = trig.x WHEN MATCHED THEN DELETE", []string{"has trigger g"}},
		{"UPDATE ruled SET x = 1", []string{"public.ruled has rule r"}},
		{"DELETE FROM ruled", nil},
		{"DELETE FROM parent", []string{"foreign key child_fk on public.child is ON DELETE CASCADE"}},
		{"UPDATE parent SET id = 1", []string{"foreign key upd_fk on public.upd is ON UPDATE SET NULL"}},
		{"INSERT INTO parent VALUES (1)", nil},
		{"INSERT INTO parent VALUES (1) ON CONFLICT (id) DO UPDATE SET id = 2", []string{"upd_fk"}},
		{"DELETE FROM v", []string{"public.v is a view"}},
		{"DELETE FROM ft", []string{"public.ft is a foreign table"}},
		{"DELETE FROM nope", []string{none}},
		{"DELETE FROM pg_class", []string{none}},
		{`DELETE FROM "PLAIN"`, []string{none}},
		{`DELETE FROM "Odd ""N"`, nil},
		// Without a schema, any schema's.
		{"DELETE FROM twin", []string{"other.twin has trigger t"}},
		{"DELETE FROM public.twin", nil},
		// The script's own table; one that shadows a real one is checked.
		{"CREATE TEMP TABLE w (x int); INSERT INTO w VALUES (1)", nil},
		{"CREATE TEMP TABLE trig (x int); DELETE FROM trig", []string{"has trigger g"}},
		// Partitions: row triggers fire, statement ones do not; an UPDATE may
		// move a row, which inserts it; a key to one partition acts.
		{"INSERT INTO pt VALUES (1)", []string{"public.pt1, which holds rows of public.pt, has trigger leaf"}},
		{"UPDATE pt SET id = 2", []string{"has trigger leaf"}},
		{"DELETE FROM pt", []string{"foreign key pk_fk on public.pk is ON DELETE CASCADE"}},
		{"DELETE FROM ONLY pt", nil},
		{"DELETE FROM pt1", []string{"public.pt1 has trigger stmt"}},
		// A root's row trigger and key are copied to each partition: one line.
		{"INSERT INTO root VALUES (1)", []string{"public.root has trigger all_rows"}},
		{"UPDATE root SET id = 12", []string{"has trigger all_rows"}},
		{"DELETE FROM root", []string{"rootk_fk on public.rootk is ON DELETE SET NULL"}},
		{"DELETE FROM root1", []string{"on public.rootk is ON DELETE SET NULL"}},
		{"UPDATE base SET x = 1", []string{"public.fkid, which holds rows of public.base, is a foreign table", "public.kid, which holds rows of public.base, has trigger k"}},
		{"UPDATE ONLY base SET x = 1", nil},
		// A function the write runs for a default, a CHECK or a domain.
		{"INSERT INTO def (x) VALUES (1)", []string{"public.def calls function public.writes() in default value for public.def.x"}},
		{"COPY def (id) FROM STDIN", []string{"calls function public.writes()"}},
		{"UPDATE def SET id = 1; DELETE FROM def", nil},
		{"INSERT INTO chk VALUES (1)", []string{"public.chk calls function public.writes_ok(integer) in table constraint chk_x on public.chk"}},
		{"UPDATE chk SET x = 1", []string{"calls function public.writes_ok(integer)"}},
		{"DELETE FROM chk", nil},
		{"INSERT INTO dommed VALUES (1)", []string{"public.dommed calls function public.writes_ok(integer) in type public.dom"}},
		{"INSERT INTO harmless VALUES (1); UPDATE harmless SET x = 2", nil},
	} {
		sc := safety.Classify(tc.script)
		p := safety.Policy{Allow: spec.ClassDDL, Transaction: true, MaxRowsAffected: true}
		if b := safety.Check(sc, p); b != nil {
			t.Errorf("%s: refused offline: %s", tc.script, b.Message)
			continue
		}
		b, err := checkWriteTargets(ctx, srv, sc, p)
		if err != nil {
			t.Errorf("%s: %v", tc.script, err)
			continue
		}
		if b == nil {
			if tc.want != nil {
				t.Errorf("%s: passed, want %q", tc.script, tc.want)
			}
			continue
		}
		got := b.Describe()
		ok := len(tc.want) > 0 && strings.Count(got, "; ") == len(tc.want)-1
		for _, w := range tc.want {
			ok = ok && strings.Contains(got, w)
		}
		if !ok {
			t.Errorf("%s:\n got %s\nwant %q", tc.script, got, tc.want)
		}
	}
}
