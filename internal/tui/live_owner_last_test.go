//go:build livedb

package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// A General page gives the object away after its other changes: a NOINHERIT
// member of the new owner may not alter the object once it is that role's.
func TestLiveOwnerChangedLast(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	connect := func(database, props string) *db.ServerConn {
		t.Helper()
		sc, err := db.Connect(ctx, config.Connection{
			Host: o.Host, Port: o.Port, Database: database, User: o.User,
			Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert, ExtraProperties: props,
		}, db.RoleExplorer)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sc.Close)
		return sc
	}
	name := fmt.Sprintf("pgms_test_%08x", rand.Uint32())
	to := name + "_to"
	admin := connect(o.Database, "")
	exec := func(sc *db.ServerConn, sql string) {
		t.Helper()
		if _, err := sc.Server.Pool().Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	create := func(what, options string) {
		t.Helper()
		exec(admin, "CREATE "+what+" "+options)
		t.Cleanup(func() {
			if _, err := admin.Server.Pool().Exec(context.Background(), "DROP "+what); err != nil {
				t.Error(err)
			}
		})
	}
	create("ROLE "+to, "NOLOGIN")
	create("ROLE "+name, "NOLOGIN NOINHERIT IN ROLE "+to)
	create("DATABASE "+name, "OWNER "+name)
	sc := connect(name, "role="+name)
	exec(sc, `CREATE SCHEMA s; GRANT ALL ON SCHEMA s TO PUBLIC; CREATE TABLE s.t (a int);
		CREATE VIEW s.v AS SELECT 1 AS a; CREATE PROCEDURE s.p() LANGUAGE sql AS 'SELECT 1'`)
	proc := routineKey{sc: sc, dbName: name, schema: "s", name: "p"}
	for _, c := range []struct {
		page  propPage
		check string // a row to tick with the owner
		read  func() (owner string, ticked bool, err error)
	}{
		{pageTableGeneral(sc, name, "s", "t"), "Enabled", func() (string, bool, error) {
			x, err := findTable(ctx, sc, name, "s", "t")
			if err != nil {
				return "", false, err
			}
			return x.Owner, x.RowSecurity, nil
		}},
		{pageViewGeneral(sc, name, "s", "v"), "Security barrier", func() (string, bool, error) {
			x, err := findView(ctx, sc, name, "s", "v")
			if err != nil {
				return "", false, err
			}
			return x.Owner, x.SecurityBarrier, nil
		}},
		{pageProcedureGeneral(proc), "Security definer", func() (string, bool, error) {
			x, err := findProcedure(ctx, proc)
			if err != nil {
				return "", false, err
			}
			return x.Owner, x.SecurityDefiner, nil
		}},
	} {
		t.Run(c.check, func(t *testing.T) {
			f, apply, err := c.page.load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if apply == nil {
				t.Fatal("the page is read-only for the owner")
			}
			owner := formRow[*propsheet.PreservingSelectRow](t, f, "Owner")
			owner.Edit(slices.Index(owner.Items(), to))
			formRow[*propsheet.CheckRow](t, f, c.check).Edit(true)
			if err := apply(ctx); err != nil {
				t.Error(err)
			}
			if owner, ticked, err := c.read(); err != nil || owner != to || !ticked {
				t.Errorf("owner %q, %s %v, %v; want %q, true", owner, c.check, ticked, err, to)
			}
		})
	}
}
