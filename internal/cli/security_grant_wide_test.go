package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// wideFake is grantFake's cluster for the targets that are not one named
// object: the parameters work_mem (user) and log_min_messages (superuser),
// the large object 77, the schema app holding the sequences q1 and q2, and
// the default privileges radu, the connected role, has set. An ACL is
// before's until a statement is sent, then after's; entries' column is the
// sequence's name, or the default privileges' schema.
type wideFake struct {
	grantFake
}

func (g *wideFake) server(t *testing.T) *pgmotest.Fake {
	f := g.grantFake.server(t)
	exec := func(q pgmotest.Query) pgmotest.Result {
		g.sent = append(g.sent, q.Text)
		return pgmotest.Result{Tag: "GRANT", Err: g.err}
	}
	f.OnExec("GRANT", exec)
	f.OnExec("REVOKE", exec)
	f.On("pg_has_role", pgmotest.Rows([]any{"radu", true, false, false, false, false,
		[]string{"pg_monitor"}, []string{"pg_monitor"}, []string{"radu"}, []bool{true}, []bool{true}, []bool{true}}))
	f.On("FROM pg_catalog.pg_settings s\nWHERE true", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: settingTypes}
		for name, context := range map[string]string{"work_mem": "user", "log_min_messages": "superuser"} {
			if strings.EqualFold(q.Arg(0).(string), name) {
				row := settingRow(name, "1", "", "x", "default", false)
				row[6] = context
				r.Rows = [][]any{row}
			}
		}
		return r
	})
	f.On("FROM pg_catalog.pg_parameter_acl p", func(pgmotest.Query) pgmotest.Result {
		text := uint32(pgtype.TextOID)
		r := pgmotest.Result{Types: []uint32{text, text, text, pgtype.BoolOID}}
		if acl := g.acl(""); acl[0] != nil {
			for i, grantee := range acl[0].([]string) {
				r.Rows = append(r.Rows, []any{grantee, acl[1].([]string)[i], acl[2].([]string)[i], acl[3].([]bool)[i]})
			}
		}
		return r
	})
	d := f.Database(pgmotest.DefaultDatabase)
	text, boolean, i8 := uint32(pgtype.TextOID), uint32(pgtype.BoolOID), uint32(pgtype.Int8OID)
	arrays := uint32(pgtype.TextArrayOID)
	d.On("FROM pg_catalog.pg_largeobject_metadata m", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: slices.Concat([]uint32{pgtype.OIDOID, text}, grantACLTypes, []uint32{text})}
		if q.Arg(0) == pgmo.OID(77) {
			r.Rows = [][]any{slices.Concat([]any{uint32(77), "radu"}, g.acl(""), []any{""})}
		}
		return r
	})
	d.On("FROM pg_catalog.pg_namespace n", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: slices.Concat([]uint32{pgtype.OIDOID, text, text, boolean, text, boolean}, grantACLTypes,
			[]uint32{arrays, arrays}, grantACLTypes, []uint32{text})}
		if name := q.Arg(0); name == "app" || name == "empty" {
			none := []any{nil, nil, nil, nil}
			r.Rows = [][]any{slices.Concat([]any{uint32(9), name, "radu", false, "", true}, none, []any{nil, nil}, none, []any{""})}
		}
		return r
	})
	d.On("WHERE c.relkind = 'S'", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: slices.Concat([]uint32{pgtype.OIDOID, text, text, text, boolean, text, text, text,
			i8, i8, i8, i8, i8, boolean, text, text, text, boolean, boolean}, grantACLTypes, []uint32{text})}
		if q.Arg(0) != "app" {
			return r
		}
		for i, name := range []string{"q1", "q2"} {
			r.Rows = append(r.Rows, slices.Concat([]any{uint32(20 + i), "app", name, "radu", false, "", "p", "bigint",
				int64(1), int64(1), int64(1), int64(9), int64(1), false, "", "", "", false, false}, g.acl(name), []any{""}))
		}
		return r
	})
	d.On("FROM pg_catalog.pg_default_acl d", func(pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: slices.Concat([]uint32{text, text, text}, grantACLTypes)}
		for _, schema := range []string{"", "app"} {
			if acl := g.acl(schema); acl[0] != nil {
				r.Rows = append(r.Rows, slices.Concat([]any{"radu", schema, "f"}, acl))
			}
		}
		return r
	})
	return f
}

func runWide(t *testing.T, g *wideFake, argv ...string) (int, map[string]any) {
	t.Helper()
	d := newQueryHarness(t).deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return &db.ServerConn{Server: g.server(t).Server()}, nil
	}
	r := runTree(t, context.Background(), newCommandTree(d),
		append(append([]string{"security"}, argv...), "--server", "db1", "-o", "json", "--allow", "admin")...)
	return r.exit, envelope(t, r.stdout)
}

// What a grant on each wide target sends, reads back and warns of.
func TestSecurityGrantWideTargets(t *testing.T) {
	e := func(column, grantee, privilege string) grantEntry {
		return grantEntry{column, grantee, privilege, "radu", false}
	}
	for _, c := range []struct {
		argv          []string
		before, after []grantEntry
		sent          string // "" for none sent
		exit, rows    int
		warnings      []string
	}{
		{[]string{"grant", "set", "--on", "parameter::LOG_MIN_MESSAGES", "--to", "app"}, nil, []grantEntry{e("", "app", "SET")},
			"GRANT SET ON PARAMETER log_min_messages TO app", 0, 1, nil},
		{[]string{"grant", "set", "--on", "PARAMETER::work_mem", "--to", "app"}, nil, []grantEntry{e("", "app", "SET")},
			"GRANT SET ON PARAMETER work_mem TO app", 0, 1, []string{"context is user"}},
		{[]string{"grant", "set", "--on", "PARAMETER::my.thing", "--to", "app"}, nil, []grantEntry{e("", "app", "SET")},
			`GRANT SET ON PARAMETER "my.thing" TO app`, 0, 1, []string{"No loaded library defines my.thing"}},
		{[]string{"grant", "set", "--on", "PARAMETER::nosuch", "--to", "app"}, nil, nil, "", 8, 0, nil},
		{[]string{"grant", "select", "--on", "Large  Object::77", "--to", "app"}, nil, []grantEntry{e("", "app", "SELECT")},
			"GRANT SELECT ON LARGE OBJECT 77 TO app", 0, 1, nil},
		{[]string{"grant", "select", "--on", "LARGE OBJECT::78", "--to", "app"}, nil, nil, "", 8, 0, nil},
		{[]string{"grant", "select", "--on", "LARGE OBJECT::photo", "--to", "app"}, nil, nil, "", 2, 0, nil},

		{[]string{"grant", "usage", "--on", "ALL SEQUENCES IN SCHEMA::app", "--to", "app"}, nil,
			[]grantEntry{e("q1", "app", "USAGE"), e("q2", "app", "USAGE")},
			"GRANT USAGE ON ALL SEQUENCES IN SCHEMA app TO app", 0, 2, nil},
		// One object of the two not granted: named.
		{[]string{"grant", "usage", "--on", "ALL SEQUENCES IN SCHEMA::app", "--to", "app"}, nil, []grantEntry{e("q1", "app", "USAGE")},
			"GRANT USAGE ON ALL SEQUENCES IN SCHEMA app TO app", 0, 1, []string{"does not hold USAGE on app.q2:"}},
		{[]string{"grant", "usage", "--on", "ALL SEQUENCES IN SCHEMA::empty", "--to", "app"}, nil, nil,
			"GRANT USAGE ON ALL SEQUENCES IN SCHEMA empty TO app", 0, 0, []string{"holds none"}},
		{[]string{"grant", "usage", "--on", "ALL SEQUENCES IN SCHEMA::nosuch", "--to", "app"}, nil, nil, "", 8, 0, nil},
		{[]string{"grant", "usage", "--on", "ALL TYPES IN SCHEMA::app", "--to", "app"}, nil, nil, "", 2, 0, nil},

		// No entry: PUBLIC's EXECUTE is the server's own default, taken back.
		{[]string{"revoke", "execute", "--on", "default functions", "--from", "PUBLIC"}, nil, []grantEntry{e("", "radu", "EXECUTE")},
			"ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC", 0, 0, nil},
		// In a schema there is none to take back, and the wide one stands.
		{[]string{"revoke", "execute", "--on", "DEFAULT FUNCTIONS IN SCHEMA::app", "--from", "PUBLIC"}, nil, nil,
			"ALTER DEFAULT PRIVILEGES IN SCHEMA app REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC", 0, 0,
			[]string{"granted none of it", "by the database-wide default"}},
		{[]string{"grant", "execute", "--on", "DEFAULT FUNCTIONS IN SCHEMA::app", "--to", "app", "--for-role", "radu"}, nil,
			[]grantEntry{e("app", "app", "EXECUTE")},
			"ALTER DEFAULT PRIVILEGES FOR ROLE radu IN SCHEMA app GRANT EXECUTE ON FUNCTIONS TO app", 0, 1, nil},
		{[]string{"grant", "execute", "--on", "DEFAULT FUNCTIONS", "--to", "app", "--for-role", "nosuch"}, nil, nil, "", 8, 0, nil},
		{[]string{"grant", "usage", "--on", "DEFAULT SCHEMAS IN SCHEMA::app", "--to", "app"}, nil, nil, "", 2, 0, nil},
		{[]string{"grant", "usage", "--on", "SCHEMA::app", "--to", "app", "--for-role", "radu"}, nil, nil, "", 2, 0, nil},
		{[]string{"grant", "select", "--on", "DEFAULT FUNCTIONS", "--to", "app"}, nil, nil, "", 2, 0, nil},
	} {
		g := &wideFake{grantFake{before: c.before, after: c.after}}
		exit, env := runWide(t, g, c.argv...)
		var want []string
		if c.sent != "" {
			want = []string{c.sent}
		}
		if exit != c.exit || !slices.Equal(g.sent, want) {
			t.Errorf("%q: exit %d, sent %q; want %d, %q\n%v", c.argv, exit, g.sent, c.exit, want, env["errors"])
			continue
		}
		if exit != 0 {
			continue
		}
		if got := len(contextSet(t, env, "permissions")); got != c.rows {
			t.Errorf("%q: %d entries, want %d", c.argv, got, c.rows)
		}
		w := warnings(env)
		if len(w) != len(c.warnings) || slices.ContainsFunc(c.warnings, func(s string) bool { return !strings.Contains(strings.Join(w, "\n"), s) }) {
			t.Errorf("%q: warnings %q, want %q", c.argv, w, c.warnings)
		}
	}
}
