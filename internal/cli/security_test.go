package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// secRoleTypes are pgmo's role read's column types, in SELECT order.
var secRoleTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID,
	pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.Int4OID,
	pgtype.TimestamptzOID, pgtype.TextArrayOID,
	pgtype.TextArrayOID, pgtype.TextArrayOID,
	pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID, pgtype.BoolArrayOID, pgtype.BoolArrayOID,
	pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID, pgtype.BoolArrayOID, pgtype.BoolArrayOID,
	pgtype.TextOID}

// secRolePrivilegeTypes are pgmo's RolePrivileges read's columns.
var secRolePrivilegeTypes = []uint32{pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
	pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID}

// secRole is pg_roles's row for a role in pgmo's SELECT order: memberOf
// and members each granted by postgres, no admin, inherit and set.
func secRole(oid uint32, name string, login, super bool, limit int32, memberOf, members []string) []any {
	opts := func(names []string) (any, any, any, any, any) {
		if names == nil {
			return nil, nil, nil, nil, nil
		}
		n := len(names)
		grantors, f, tr := make([]string, n), make([]bool, n), make([]bool, n)
		for i := range names {
			grantors[i], tr[i] = "postgres", true
		}
		return names, grantors, f, tr, tr
	}
	mo1, mo2, mo3, mo4, mo5 := opts(memberOf)
	mb1, mb2, mb3, mb4, mb5 := opts(members)
	return []any{oid, name, super, true, false, false, login, false, false, limit,
		nil, nil, nil, nil,
		mo1, mo2, mo3, mo4, mo5,
		mb1, mb2, mb3, mb4, mb5,
		""}
}

// secFake is a cluster of: app (a login with a connection limit, member of
// readers and pg_read_all_stats), readers (a group with app as its
// member), radu (a superuser) and the predefined pg_read_all_stats. app is
// granted SELECT on public.t and UPDATE of its column b in the connection
// database, CONNECT on appdb, and passed SELECT on public.t on to bob; the
// databases naming it are appdb and locked, whose read fails.
func secFake(t *testing.T) *pgmotest.Fake {
	f := pgmotest.New(t)
	all := [][]any{
		secRole(16400, "app", true, false, 5, []string{"pg_read_all_stats", "readers"}, nil),
		secRole(3375, "pg_read_all_stats", false, false, -1, nil, []string{"app"}),
		secRole(10, "radu", true, true, -1, nil, nil),
		secRole(16401, "readers", false, false, -1, nil, []string{"app"}),
	}
	f.On("AND r.rolname = $1", func(q pgmotest.Query) pgmotest.Result {
		for _, r := range all {
			if r[1] == q.Arg(0) {
				return pgmotest.Result{Types: secRoleTypes, Rows: [][]any{r}}
			}
		}
		return pgmotest.Result{Types: secRoleTypes}
	})
	f.On("r.rolconnlimit", func(q pgmotest.Query) pgmotest.Result {
		rows := all
		if strings.Contains(q.Text, "16384") { // System false: no predefined role
			rows = slices.DeleteFunc(slices.Clone(all), func(r []any) bool { return r[0].(uint32) < 16384 && r[0].(uint32) != 10 })
		}
		return pgmotest.Result{Types: secRoleTypes, Rows: rows}
	})
	effective := []uint32{pgtype.TextOID, pgtype.TextOID, pgtype.TextOID}
	f.On("pg_has_role", secRows(effective,
		[]any{"database", "appdb", "CONNECT"}, []any{"role", "readers", "USAGE"}, []any{"role", "readers", "MEMBER"}))
	f.On("has_schema_privilege", secRows(effective,
		[]any{"database", "postgres", "CONNECT"}, []any{"schema", "public", "USAGE"}))
	f.On("pg_parameter_acl", secRows(secRolePrivilegeTypes,
		[]any{"pg_database", uint32(16384), "database", "appdb", "", "app", "radu", "CONNECT", false}))
	privileges := secRows(secRolePrivilegeTypes,
		[]any{"pg_class", uint32(16501), "table", "public.t", "", "app", "radu", "SELECT", true},
		[]any{"pg_class", uint32(16501), "table", "public.t", "", "bob", "app", "SELECT", false},
		[]any{"pg_class", uint32(16501), "table", "public.t", "b", "app", "radu", "UPDATE", false})
	f.On("pg_attribute att", privileges)
	f.On("SELECT DISTINCT db.datname", secRows([]uint32{pgtype.TextOID}, []any{"appdb"}, []any{"locked"}))
	f.Database("appdb").On("pg_attribute att", privileges)
	f.Database("locked").On("pg_attribute att", func(pgmotest.Query) pgmotest.Result {
		return pgmotest.Result{Err: errors.New("permission denied for database locked")}
	})
	return f
}

func runSecurity(t *testing.T, argv ...string) (int, map[string]any) {
	t.Helper()
	d := newQueryHarness(t).deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return &db.ServerConn{Server: secFake(t).Server()}, nil
	}
	r := runTree(t, context.Background(), newCommandTree(d), append(argv, "-o", "json")...)
	return r.exit, envelope(t, r.stdout)
}

// secColumn is column name's cells of set, each as fmt prints it.
func secColumn(t *testing.T, env map[string]any, set, name string) []string {
	t.Helper()
	for _, rs := range env["resultSets"].([]any) {
		rs := rs.(map[string]any)
		if rs["name"] != set {
			continue
		}
		i := slices.IndexFunc(rs["columns"].([]any), func(c any) bool { return c.(map[string]any)["name"] == name })
		if i < 0 {
			t.Fatalf("set %s has no column %s", set, name)
		}
		var out []string
		for _, row := range rs["rows"].([]any) {
			if v := row.([]any)[i]; v != nil {
				out = append(out, fmt.Sprint(v))
			} else {
				out = append(out, "NULL")
			}
		}
		return out
	}
	t.Fatalf("no set %s", set)
	return nil
}

// roles list leaves the predefined roles out unless asked, types each role
// and joins its memberships; --type narrows.
func TestSecurityRolesList(t *testing.T) {
	exit, env := runSecurity(t, "security", "roles", "list", "-p", "dev")
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	if got := secColumn(t, env, "roles", "name"); !slices.Equal(got, []string{"app", "radu", "readers"}) {
		t.Errorf("names %v", got)
	}
	if got := secColumn(t, env, "roles", "type"); !slices.Equal(got, []string{"login", "login", "group"}) {
		t.Errorf("types %v", got)
	}
	if got := secColumn(t, env, "roles", "connection_limit"); !slices.Equal(got, []string{"5", "NULL", "NULL"}) {
		t.Errorf("limits %v", got)
	}
	if got := secColumn(t, env, "roles", "member_of"); got[0] != "pg_read_all_stats, readers" {
		t.Errorf("member_of %v", got)
	}
	if got := secColumn(t, env, "roles", "members"); got[2] != "app" {
		t.Errorf("members %v", got)
	}

	_, env = runSecurity(t, "security", "roles", "list", "--type", "predefined", "-p", "dev")
	if got := secColumn(t, env, "roles", "name"); !slices.Equal(got, []string{"pg_read_all_stats"}) {
		t.Errorf("--type predefined: %v", got)
	}
}

// role-members lists each grant with the member's type; a missing role is
// NOT_FOUND.
func TestSecurityRoleMembers(t *testing.T) {
	exit, env := runSecurity(t, "security", "role-members", "readers", "-p", "dev")
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	data := env["data"].(map[string]any)
	if data["role"] != "readers" || data["type"] != "group" || data["memberCount"] != "1" {
		t.Errorf("record %v", data)
	}
	if got := secColumn(t, env, "members", "type"); !slices.Equal(got, []string{"login"}) {
		t.Errorf("member types %v", got)
	}
	if got := secColumn(t, env, "members", "grantor"); !slices.Equal(got, []string{"postgres"}) {
		t.Errorf("grantors %v", got)
	}

	if exit, env := runSecurity(t, "security", "role-members", "Readers", "-p", "dev"); exit != 8 {
		t.Errorf("a name differing in case: exit %d, want 8 (exact match): %v", exit, env)
	}
}

// The explicit form lists the grants to the role, not those it made; scope
// all adds the shared objects and every database naming it, an unreadable
// one warned.
func TestSecurityPermissionsExplicit(t *testing.T) {
	exit, env := runSecurity(t, "security", "permissions", "app", "-p", "dev")
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	data := env["data"].(map[string]any)
	if data["mode"] != "explicit" || data["scope"] != "database" || data["memberOf"] != "pg_read_all_stats, readers" {
		t.Errorf("record %v", data)
	}
	if got := secColumn(t, env, "permissions", "privilege"); !slices.Equal(got, []string{"SELECT", "UPDATE"}) {
		t.Errorf("privileges %v: the grant app made to bob is not app's", got)
	}
	if got := secColumn(t, env, "permissions", "column"); !slices.Equal(got, []string{"NULL", "b"}) {
		t.Errorf("columns %v", got)
	}

	exit, env = runSecurity(t, "security", "permissions", "app", "--scope", "all", "-p", "dev")
	if exit != 0 {
		t.Fatalf("--scope all: exit %d: %v", exit, env)
	}
	if got := secColumn(t, env, "permissions", "database"); !slices.Equal(got, []string{"NULL", "appdb", "appdb"}) {
		t.Errorf("--scope all databases %v", got)
	}
	warnings := env["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), `database locked not read`) {
		t.Errorf("warnings %v", warnings)
	}
}

// --effective asks the server; with --scope all it is a usage error, and a
// superuser is warned about.
func TestSecurityPermissionsEffective(t *testing.T) {
	exit, env := runSecurity(t, "security", "permissions", "app", "--effective", "-p", "dev")
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	if got := secColumn(t, env, "permissions", "name"); !slices.Equal(got, []string{"postgres", "public"}) {
		t.Errorf("database scope %v", got)
	}
	_, env = runSecurity(t, "security", "permissions", "app", "--effective", "--scope", "server", "-p", "dev")
	if got := secColumn(t, env, "permissions", "privilege"); !slices.Equal(got, []string{"CONNECT", "USAGE", "MEMBER"}) {
		t.Errorf("server scope %v", got)
	}
	if exit, _ := runSecurity(t, "security", "permissions", "app", "--effective", "--scope", "all", "-p", "dev"); exit != 2 {
		t.Errorf("--effective --scope all: exit %d, want 2", exit)
	}
	_, env = runSecurity(t, "security", "permissions", "radu", "-p", "dev")
	if w, _ := env["warnings"].([]any); len(w) != 1 || !strings.Contains(w[0].(string), "superuser") {
		t.Errorf("superuser warnings %v", w)
	}
}

// secRows answers every statement with rows of types.
func secRows(types []uint32, rows ...[]any) pgmotest.Responder {
	return func(pgmotest.Query) pgmotest.Result { return pgmotest.Result{Types: types, Rows: rows} }
}

// member_count counts the members, not the commas in their names.
func TestSecurityMemberCount(t *testing.T) {
	h := newQueryHarness(t)
	d := h.deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		f := pgmotest.New(t)
		f.On("r.rolconnlimit", secRows(secRoleTypes,
			secRole(16401, "readers", false, false, -1, nil, []string{"Doe, John", "app"})))
		return &db.ServerConn{Server: f.Server()}, nil
	}
	r := runTree(t, context.Background(), newCommandTree(d), "security", "roles", "list", "-p", "dev", "-o", "json")
	if got := secColumn(t, envelope(t, r.stdout), "roles", "member_count"); !slices.Equal(got, []string{"2"}) {
		t.Errorf("member_count %v, want 2", got)
	}
}
