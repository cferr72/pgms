package cli

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// configFake is a cluster whose ALTER SYSTEM takes at the next reload.
// refuse is the parameter whose ALTER SYSTEM the server refuses; noReload is a
// role without EXECUTE on pg_reload_conf; commandLine has the server's command
// line set max_connections, marked pending as the server marks it, and
// work_mem.
type configFake struct {
	commandLine bool
	noReload    bool
	refuse      string
	sent        []string
	loads       int
}

func (m *configFake) rows() [][]any {
	row := func(name, value, context string, can bool) []any {
		r := settingRow(name, value, "", "Cat", "default", false)
		r[6], r[17] = context, can
		if m.commandLine && (name == "max_connections" || name == "work_mem") {
			r = settingRow(name, value, "", "Cat", "command line", context == "postmaster" && len(m.sent) > 0)
			r[6], r[17] = context, can
		}
		return r
	}
	return [][]any{
		row("block_size", "8192", "internal", true),
		row("max_connections", "100", "postmaster", true),
		row("search_path", `"$user", public`, "user", true),
		row("work_mem", "4096", "user", true),
		row("log_lock_waits", "off", "superuser", false),
	}
}

func runConfig(t *testing.T, m *configFake, argv ...string) (int, map[string]any) {
	t.Helper()
	d := newQueryHarness(t).deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		f := pgmotest.New(t)
		// unknownSetting's capability probe, unprobed here.
		f.On("pg_has_role", func(pgmotest.Query) pgmotest.Result {
			return pgmotest.Result{Err: &pgconn.PgError{Code: "42501"}}
		})
		f.On("FROM pg_catalog.pg_settings s\nWHERE true", func(q pgmotest.Query) pgmotest.Result {
			var rows [][]any
			for _, r := range m.rows() {
				if name, ok := q.Arg(0).(string); !ok || strings.EqualFold(r[0].(string), name) {
					rows = append(rows, r)
				}
			}
			return pgmotest.Result{Types: settingTypes, Rows: rows}
		})
		f.OnExec("ALTER SYSTEM", func(q pgmotest.Query) pgmotest.Result {
			if m.refuse != "" && strings.Contains(q.Text, m.refuse) {
				return pgmotest.Result{Err: &pgconn.PgError{Code: "22023", Message: "invalid value"}}
			}
			m.sent = append(m.sent, q.Text)
			return pgmotest.Result{Tag: "ALTER SYSTEM"}
		})
		f.On("has_function_privilege('pg_catalog.pg_reload_conf()'", pgmotest.Rows([]any{!m.noReload}))
		f.On("pg_reload_conf", func(q pgmotest.Query) pgmotest.Result {
			m.sent = append(m.sent, "reload")
			return pgmotest.Result{Types: []uint32{pgtype.BoolOID}, Rows: [][]any{{true}}}
		})
		f.On("pg_conf_load_time", func(pgmotest.Query) pgmotest.Result {
			m.loads++
			return pgmotest.Result{Types: []uint32{pgtype.TimestamptzOID},
				Rows: [][]any{{time.Unix(int64(m.loads), 0)}}}
		})
		return &db.ServerConn{Server: f.Server()}, nil
	}
	args := append([]string{"server", "config"}, argv...)
	r := runTree(t, context.Background(), newCommandTree(d), append(args, "--server", "db1", "-o", "json")...)
	return r.exit, envelope(t, r.stdout)
}

func TestServerConfigWrite(t *testing.T) {
	m := &configFake{}
	exit, env := runConfig(t, m, "set", "WORK_MEM", "64MB", "search_path", `"$user", app`, "--allow", "admin")
	want := []string{`ALTER SYSTEM SET work_mem = '64MB'`, `ALTER SYSTEM SET search_path = '$user', 'app'`, "reload"}
	if exit != 0 || !slices.Equal(m.sent, want) {
		t.Errorf("exit %d, sent %q, want %q\n%v", exit, m.sent, want, env)
	}
	if w := warnings(env); len(w) != 0 {
		t.Errorf("warnings %v", w)
	}

	m = &configFake{}
	exit, env = runConfig(t, m, "reset", "max_connections", "MAX_connections", "--allow", "admin")
	if want := []string{"ALTER SYSTEM RESET max_connections", "reload"}; exit != 0 || !slices.Equal(m.sent, want) {
		t.Errorf("exit %d, sent %q, want %q\n%v", exit, m.sent, want, env)
	}

	m = &configFake{}
	exit, env = runConfig(t, m, "set", "work_mem", "64MB", "--allow", "admin", "--dry-run")
	sql, _ := env["data"].(map[string]any)["sql"].(string)
	if exit != 0 || len(m.sent) != 0 || !strings.Contains(sql, "ALTER SYSTEM SET work_mem = '64MB'") ||
		!strings.Contains(sql, "pg_reload_conf") {
		t.Errorf("dry run: exit %d, sent %q, sql %q", exit, m.sent, sql)
	}
}

// Refusals known from the read send nothing, whichever pair they are in.
func TestServerConfigWriteRefusals(t *testing.T) {
	for _, c := range []struct {
		argv []string
		exit int
	}{
		{[]string{"set", "work_mem", "1MB"}, 7},
		{[]string{"set", "work_mem", "1MB", "nope", "1", "--allow", "admin"}, 8},
		{[]string{"set", "work_mem", "1MB", "block_size", "1", "--allow", "admin"}, 11},
		{[]string{"set", "work_mem", "1MB", "log_lock_waits", "on", "--allow", "admin"}, 9},
		{[]string{"set", "work_mem", "1MB", "WORK_MEM", "2MB", "--allow", "admin"}, 2},
		{[]string{"set", "work_mem", "1MB", "max_connections", "--allow", "admin"}, 2},
	} {
		m := &configFake{}
		exit, env := runConfig(t, m, c.argv...)
		if exit != c.exit || len(m.sent) != 0 {
			t.Errorf("%v: exit %d (want %d), sent %q\n%v", c.argv, exit, c.exit, m.sent, env)
		}
	}
}

// A value the server refuses leaves the earlier ones written and reloaded.
func TestServerConfigWriteHalfWay(t *testing.T) {
	m := &configFake{refuse: "max_connections"}
	exit, env := runConfig(t, m, "set", "work_mem", "64MB", "max_connections", "x", "--allow", "admin")
	if want := []string{"ALTER SYSTEM SET work_mem = '64MB'", "reload"}; exit != 5 || !slices.Equal(m.sent, want) {
		t.Errorf("exit %d, sent %q\n%v", exit, m.sent, env)
	}
	if got := setRows(t, env); len(got) != 2 {
		t.Errorf("change set %v", got)
	}
}

// A role that may not reload writes, sends no reload and is warned, with exit
// 0; a restart-only parameter, which no reload marked pending, still says so.
func TestServerConfigWriteWithoutReload(t *testing.T) {
	m := &configFake{noReload: true}
	exit, env := runConfig(t, m, "set", "work_mem", "64MB", "max_connections", "200", "--allow", "admin")
	want := []string{"ALTER SYSTEM SET work_mem = '64MB'", "ALTER SYSTEM SET max_connections = '200'"}
	if exit != 0 || !slices.Equal(m.sent, want) {
		t.Errorf("exit %d, sent %q, want %q\n%v", exit, m.sent, want, env)
	}
	if w := warnings(env); len(w) != 2 || !strings.Contains(w[0], "may not reload") ||
		!strings.Contains(w[1], "max_connections runs 100 until the server restarts") {
		t.Errorf("warnings %q", w)
	}

	m = &configFake{noReload: true}
	exit, env = runConfig(t, m, "set", "work_mem", "64MB", "--allow", "admin", "--dry-run")
	sql, _ := env["data"].(map[string]any)["sql"].(string)
	if w := warnings(env); exit != 0 || len(m.sent) != 0 || strings.Contains(sql, "pg_reload_conf") ||
		len(w) != 1 || !strings.Contains(w[0], "may not reload") {
		t.Errorf("dry run: exit %d, sent %q, sql %q, warnings %q", exit, m.sent, sql, w)
	}

	m = &configFake{noReload: true, refuse: "max_connections"}
	exit, env = runConfig(t, m, "set", "work_mem", "64MB", "max_connections", "x", "--allow", "admin")
	if w := warnings(env); exit != 5 || len(m.sent) != 1 || len(w) != 1 || !strings.Contains(w[0], "may not reload") {
		t.Errorf("half way: exit %d, sent %q, warnings %q", exit, m.sent, w)
	}
}

// A parameter the server's command line sets keeps that value at a reload and
// at a restart: the warning says so, and does not promise a restart applies the
// change, though the server marks it pending.
func TestServerConfigWriteCommandLine(t *testing.T) {
	for _, argv := range [][]string{
		{"set", "max_connections", "200", "--allow", "admin"},
		{"set", "max_connections", "200", "--allow", "admin", "--dry-run"},
		{"reset", "max_connections", "--allow", "admin"},
		{"reset", "max_connections", "--allow", "admin", "--dry-run"},
		{"set", "work_mem", "64MB", "--allow", "admin"},
		{"set", "work_mem", "64MB", "--allow", "admin", "--dry-run"},
	} {
		exit, env := runConfig(t, &configFake{commandLine: true}, argv...)
		w := warnings(env)
		if exit != 0 || len(w) != 1 || !strings.Contains(w[0], argv[1]+" is set on the server's command line") ||
			strings.Contains(w[0], "until the server restarts") {
			t.Errorf("%v: exit %d, warnings %q", argv, exit, w)
		}
	}

	// One the command line does not set still waits for the restart.
	_, env := runConfig(t, &configFake{}, "set", "max_connections", "200", "--allow", "admin", "--dry-run")
	if w := warnings(env); len(w) != 1 || !strings.Contains(w[0], "only at a server restart") {
		t.Errorf("no command line: warnings %q", w)
	}
}
