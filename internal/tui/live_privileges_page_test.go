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
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// TestLivePrivilegesPages checks every privilegesPage names its own object, with
// the privileges of its kind, and runs GRANT where that object is: the first
// privilege is granted to PUBLIC on each page, and read back.
func TestLivePrivilegesPages(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	sc, err := db.Connect(ctx, config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}, db.RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sc.Close)
	// Capitals: a name folded on the way would not be found.
	name := fmt.Sprintf("Pgms_test_%08x", rand.Uint32())
	if _, err := sc.Server.Pool().Exec(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := sc.Server.Pool().Exec(context.Background(), `DROP DATABASE "`+name+`" WITH (FORCE)`); err != nil {
			t.Error(err)
		}
	})
	d := sc.Server.DatabaseRef(name)
	if _, err := sc.Server.DatabaseQuerier(name).Exec(ctx, `CREATE SCHEMA "S"; CREATE SEQUENCE "S"."Q";
		CREATE FUNCTION "S"."F"(int) RETURNS int LANGUAGE sql AS 'SELECT 1'; REVOKE ALL ON FUNCTION "S"."F"(int) FROM PUBLIC;
		CREATE FUNCTION "S"."F"(text) RETURNS int LANGUAGE sql AS 'SELECT 2';
		CREATE PROCEDURE "S"."P"() LANGUAGE sql AS 'SELECT 1'; REVOKE ALL ON PROCEDURE "S"."P"() FROM PUBLIC;
		CREATE FOREIGN DATA WRAPPER w; CREATE SERVER "V" FOREIGN DATA WRAPPER w`); err != nil {
		t.Fatal(err)
	}
	fn := routineKey{sc: sc, dbName: name, schema: "S", name: "F", args: "integer"}
	proc := routineKey{sc: sc, dbName: name, schema: "S", name: "P"}
	for _, c := range []struct {
		page propPage
		want string // the GRANT
		read func() ([]pgmo.PrivilegeGrant, error)
	}{
		{pageSchemaPrivileges(sc, name, "S"), `GRANT USAGE ON SCHEMA "S" TO PUBLIC`, func() ([]pgmo.PrivilegeGrant, error) {
			s, err := d.SchemaByName(ctx, "S")
			if err != nil {
				return nil, err
			}
			return s.Privileges, nil
		}},
		{pageSequencePrivileges(sc, name, "S", "Q"), `ON SEQUENCE "S"."Q" TO PUBLIC`, func() ([]pgmo.PrivilegeGrant, error) {
			s, err := d.SequenceByName(ctx, "S", "Q")
			if err != nil {
				return nil, err
			}
			return s.Privileges, nil
		}},
		{pageForeignServerPrivileges(sc, name, "V"), `GRANT USAGE ON FOREIGN SERVER "V" TO PUBLIC`, func() ([]pgmo.PrivilegeGrant, error) {
			s, err := d.ForeignServerByName(ctx, "V")
			if err != nil {
				return nil, err
			}
			return s.Privileges, nil
		}},
		{pageRoutinePrivileges(fn, readFunctionPart), `GRANT EXECUTE ON FUNCTION "S"."F"(integer) TO PUBLIC`, func() ([]pgmo.PrivilegeGrant, error) {
			f, err := findFunction(ctx, fn)
			if err != nil {
				return nil, err
			}
			return f.Privileges, nil
		}},
		{pageRoutinePrivileges(proc, readProcedurePart), `GRANT EXECUTE ON PROCEDURE "S"."P"() TO PUBLIC`, func() ([]pgmo.PrivilegeGrant, error) {
			p, err := findProcedure(ctx, proc)
			if err != nil {
				return nil, err
			}
			return p.Privileges, nil
		}},
		{pageDatabasePrivileges(sc, name), `GRANT CREATE ON DATABASE "` + name + `" TO PUBLIC`, func() ([]pgmo.PrivilegeGrant, error) {
			d, err := sc.Server.DatabaseByName(ctx, name)
			if err != nil {
				return nil, err
			}
			return d.Privileges, nil
		}},
		// Scripted only: a tablespace is the cluster's, not this test's.
		{pageTablespacePrivileges(sc, "pg_default"), `GRANT CREATE ON TABLESPACE pg_default TO PUBLIC`, nil},
	} {
		f, apply, err := c.page.load(ctx)
		if err != nil {
			t.Errorf("%s: %v", c.want, err)
			continue
		}
		grantees, privs := f.Grids()[0], f.Grids()[1]
		grantees.SetSelectedRow(0) // PUBLIC
		grantees.OnSelectRow(0)
		privs.OnActivateCell(0, 1)
		sctx, script := pgmo.WithScript(ctx)
		if err := apply(sctx); err != nil {
			t.Errorf("%s: %v", c.want, err)
			continue
		}
		if got := script.String(); !strings.Contains(got, c.want) {
			t.Errorf("scripted %q, want %q", got, c.want)
		}
		if c.read == nil {
			continue
		}
		if err := apply(ctx); err != nil {
			t.Errorf("%s: %v", c.want, err)
			continue
		}
		grants, err := c.read()
		if err != nil || !slices.ContainsFunc(grants, func(g pgmo.PrivilegeGrant) bool { return g.Grantee == "" }) {
			t.Errorf("%s: PUBLIC holds nothing after it: %+v (%v)", c.want, grants, err)
		}
	}
}
