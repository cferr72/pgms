//go:build livedb

package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// Used by against the server: what PostgreSQL records is listed, once per
// object and per overload, each with a definition; what it does not, a
// PL/pgSQL function reading the table, is absent. Run as
// TestLiveOpenSeveralFiles.
func TestLiveUsedBy(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sc, err := db.Connect(ctx, config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}, db.RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sc.Close)
	pool := sc.Server.Pool()
	schema := fmt.Sprintf("pgms_test_%08x W", rand.Uint32()) // quoted, so nothing may parse an identity
	q := pgsql.QuoteIdent(schema)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+q); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP SCHEMA "+q+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	// A server is in no schema: a wrapper of the test's own, no extension.
	server := strings.TrimSuffix(schema, " W")
	fdw := pgsql.QuoteIdent(server)
	if _, err := pool.Exec(ctx, "CREATE FOREIGN DATA WRAPPER "+fdw+"; CREATE SERVER "+fdw+" FOREIGN DATA WRAPPER "+fdw); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // before the schema's: CASCADE takes the server and its table
		if _, err := pool.Exec(context.Background(), "DROP FOREIGN DATA WRAPPER "+fdw+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	if _, err := pool.Exec(ctx, strings.NewReplacer("@", q, "#", fdw).Replace(`
		CREATE TABLE @.orders (id int PRIMARY KEY, total numeric);
		CREATE VIEW @.v AS SELECT id, total FROM @.orders;
		CREATE MATERIALIZED VIEW @.mv AS SELECT id FROM @.v;
		CREATE FUNCTION @.touch() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN new; END$$;
		CREATE TABLE @.lines (id int, order_id int CONSTRAINT fk_o REFERENCES @.orders);
		CREATE TRIGGER tr BEFORE INSERT ON @.lines FOR EACH ROW EXECUTE FUNCTION @.touch();
		CREATE FUNCTION @.f(int) RETURNS bigint LANGUAGE sql BEGIN ATOMIC SELECT count(*) FROM @.orders; END;
		CREATE FUNCTION @.f() RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT 1';
		CREATE PROCEDURE @.p() LANGUAGE sql BEGIN ATOMIC SELECT @.f(); END;
		CREATE DOMAIN @.dom AS int CHECK (value > @.f());
		CREATE FUNCTION @.pl() RETURNS bigint LANGUAGE plpgsql AS $$BEGIN RETURN (SELECT count(*) FROM @.orders); END$$;
		CREATE TYPE @.mood AS ENUM ('ok');
		CREATE SEQUENCE @.sq;
		CREATE AGGREGATE @.ag(int) (sfunc = int4pl, stype = int);
		CREATE TABLE @.kinds (a @.mood, b @.mood[], c @.dom, d int DEFAULT nextval('@.sq'));
		CREATE VIEW @.va AS SELECT @.ag(d) FROM @.kinds;
		CREATE FOREIGN TABLE @.ft (a int) SERVER #;
		CREATE VIEW @.fv AS SELECT a FROM @.ft`)); err != nil {
		t.Fatal(err)
	}
	l := loaderCtx{ctx: ctx, sc: sc}
	dbName := sc.Server.CurrentDatabase()

	for _, c := range []struct {
		typ        NodeType
		name, args string
		want       []string // name|type|through
		defs       []string // a piece of each definition
	}{
		{NodeTable, "orders", "", []string{"f(integer)|Function|", "lines|Table|table constraint fk_o", "v|View|"},
			[]string{"BEGIN ATOMIC", "fk_o", "CREATE VIEW"}},
		{NodeView, "v", "", []string{"mv|Materialized View|"}, []string{"CREATE MATERIALIZED VIEW"}},
		{NodeMaterializedView, "mv", "", nil, nil},
		{NodeFunction, "touch", "", []string{"lines|Table|trigger tr"}, []string{"CREATE TRIGGER tr"}},
		{NodeFunction, "f", "", []string{"p()|Procedure|", "dom|Type|domain constraint dom_check"}, []string{"CREATE OR REPLACE PROCEDURE", "CREATE DOMAIN"}},
		{NodeFunction, "f", "integer", nil, nil},
		{NodeProcedure, "p", "", nil, nil},
		{NodeDataType, "mood", "", []string{"kinds|Table|table column a, table column b"}, []string{"CREATE TABLE"}},
		{NodeDomain, "dom", "", []string{"kinds|Table|table column c"}, []string{"CREATE TABLE"}},
		{NodeSequence, "sq", "", []string{"kinds|Table|default value for " + q + ".kinds.d"}, []string{"nextval"}},
		{NodeAggregate, "ag", "integer", []string{"va|View|"}, []string{"CREATE VIEW"}},
		{NodeForeignTable, "ft", "", []string{"fv|View|"}, []string{"CREATE VIEW"}},
		{NodeForeignServer, server, "", []string{"ft|Foreign Table|"}, []string{"CREATE FOREIGN TABLE"}},
	} {
		owner := l.node(c.name, c.typ, schema, c.name, dbName)
		owner.data.Args = c.args
		if c.typ == NodeForeignServer {
			owner.data.Schema = ""
		}
		folders, err := childLoaders[c.typ](l, owner)
		if err != nil {
			t.Fatal(err)
		}
		folder := folders[len(folders)-1]
		if folder.data.Type != NodeUsedBy {
			t.Fatalf("%s: last folder is %s", c.name, folder.label)
		}
		got, err := loadUsedByChildren(l, folder)
		if err != nil {
			t.Fatal(err)
		}
		if c.want == nil {
			if len(got) != 1 || got[0].label != usedByNone {
				t.Errorf("%s(%s) lists %v, want the note", c.name, c.args, labels(got))
			}
			continue
		}
		var rows []string
		for _, n := range got {
			if n.detail == nil {
				t.Fatalf("%s lists the note %q", c.name, n.label)
			}
			rows = append(rows, strings.TrimPrefix(strings.Join(n.detail.cells, "|"), schema+"."))
			def, err := usedByDefinitionText(ctx, sc, n)
			if err != nil || !slices.ContainsFunc(c.defs, func(d string) bool { return strings.Contains(def, d) }) {
				t.Errorf("%s: definition of %s = %q, %v", c.name, n.label, def, err)
			}
		}
		slices.Sort(rows)
		slices.Sort(c.want)
		if !slices.Equal(rows, c.want) {
			t.Errorf("%s(%s) lists %q, want %q", c.name, c.args, rows, c.want)
		}
	}

	got, err := loadUsedByChildren(l, &explorerNode{data: nodeData{
		Type: NodeUsedBy, DBName: dbName, Schema: "pg_catalog", Name: "pg_class", Relation: NodeTable, conn: sc}})
	if err != nil || len(got) != 1 || got[0].label != usedByBuiltin {
		t.Errorf("pg_class lists %v, %v; want the built-in note", labels(got), err)
	}
}
