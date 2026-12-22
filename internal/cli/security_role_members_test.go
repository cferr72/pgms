package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// memberFake is a cluster of readers, app and bob, where a GRANT makes its
// member one of readers and a REVOKE takes back postgres's grant alone, as
// 16 and later do. grantors is readers' grants to app.
type memberFake struct {
	grantors []string
	err      error
	sent     []string
}

func (m *memberFake) server(t *testing.T) *pgmotest.Fake {
	f := pgmotest.New(t)
	f.On("AND r.rolname = $1", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: secRoleTypes}
		switch q.Arg(0) {
		case "readers":
			// carol is a member throughout: another's grant is not app's.
			members := []string{"carol"}
			for range m.grantors {
				members = append(members, "app")
			}
			row := secRole(16401, "readers", false, false, -1, nil, members)
			row[20] = append([]string{"postgres"}, m.grantors...)
			r.Rows = [][]any{row}
		case "app", "bob":
			r.Rows = [][]any{secRole(16400, q.Arg(0).(string), true, false, -1, nil, nil)}
		}
		return r
	})
	f.OnExec("GRANT readers", func(q pgmotest.Query) pgmotest.Result {
		m.sent = append(m.sent, q.Text)
		if m.err == nil && !slices.Contains(m.grantors, "postgres") {
			m.grantors = append(m.grantors, "postgres")
		}
		return pgmotest.Result{Tag: "GRANT ROLE", Err: m.err}
	})
	f.OnExec("REVOKE", func(q pgmotest.Query) pgmotest.Result {
		m.sent = append(m.sent, q.Text)
		if m.err == nil && !strings.Contains(q.Text, "OPTION FOR") {
			m.grantors = slices.DeleteFunc(m.grantors, func(g string) bool { return g == "postgres" })
		}
		return pgmotest.Result{Tag: "REVOKE ROLE", Err: m.err}
	})
	return f
}

func runMember(t *testing.T, m *memberFake, argv string) (exit int, env map[string]any) {
	t.Helper()
	d := newQueryHarness(t).deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return &db.ServerConn{Server: m.server(t).Server()}, nil
	}
	args := append([]string{"security", "role"}, strings.Fields(argv)...)
	r := runTree(t, context.Background(), newCommandTree(d), append(args, "--server", "db1", "-o", "json")...)
	return r.exit, envelope(t, r.stdout)
}

// What each command sends, reports and warns of; grantors is what app's
// membership rests on before.
func TestSecurityRoleMemberChanges(t *testing.T) {
	for _, c := range []struct {
		argv     string
		grantors []string
		sent     string
		was, is  string
		warning  string
	}{
		{"add-member readers app", nil, "GRANT readers TO app", "false", "true", ""},
		{"add-member readers app --admin --no-inherit --granted-by bob", nil,
			"GRANT readers TO app WITH ADMIN TRUE, INHERIT FALSE GRANTED BY bob", "false", "true", ""},
		{"add-member readers app", []string{"postgres"}, "GRANT readers TO app", "true", "true", "already a member"},
		{"remove-member readers app", []string{"postgres"}, "REVOKE readers FROM app", "true", "false", ""},
		{"remove-member readers app --cascade --granted-by postgres", []string{"postgres"},
			"REVOKE readers FROM app GRANTED BY postgres CASCADE", "true", "false", ""},
		{"remove-member readers app", nil, "REVOKE readers FROM app", "false", "false", "is not a direct member"},
		// bob's grant stays: the superuser's REVOKE is the bootstrap one's.
		{"remove-member readers app", []string{"bob", "postgres"}, "REVOKE readers FROM app", "true", "true", "granted by bob"},
		{"remove-member readers app --option admin", []string{"postgres"},
			"REVOKE ADMIN OPTION FOR readers FROM app", "true", "true", ""},
		{"remove-member readers app --option set", []string{"postgres"},
			"REVOKE SET OPTION FOR readers FROM app", "true", "true", "a member of readers with SET"},
	} {
		m := &memberFake{grantors: slices.Clone(c.grantors)}
		exit, env := runMember(t, m, c.argv+" --allow admin")
		if exit != 0 {
			t.Errorf("%s: exit %d: %v", c.argv, exit, env)
			continue
		}
		data := env["data"].(map[string]any)
		if !slices.Equal(m.sent, []string{c.sent}) || data["wasMember"] != c.was || data["isMember"] != c.is ||
			data["memberType"] != "login" {
			t.Errorf("%s (%v): sent %q, record %v", c.argv, c.grantors, m.sent, data)
		}
		if got := len(contextSet(t, env, "grants")); got != len(m.grantors) {
			t.Errorf("%s: %d grants read back, want %d", c.argv, got, len(m.grantors))
		}
		w := strings.Join(warnings(env), "\n")
		if c.warning == "" && w != "" || !strings.Contains(w, c.warning) {
			t.Errorf("%s (%v): warnings %q, want %q", c.argv, c.grantors, w, c.warning)
		}
	}
}

// A dry run sends nothing and shows the grants as they stand.
func TestSecurityRoleMemberDryRun(t *testing.T) {
	m := &memberFake{grantors: []string{"postgres"}}
	exit, env := runMember(t, m, "remove-member readers app --allow admin --dry-run")
	data := env["data"].(map[string]any)
	if exit != 0 || len(m.sent) != 0 || strings.TrimSpace(data["sql"].(string)) != "REVOKE readers FROM app;" ||
		len(contextSet(t, env, "grants")) != 1 {
		t.Errorf("exit %d, sent %q, record %v", exit, m.sent, data)
	}
	if _, ok := data["isMember"]; ok {
		t.Errorf("a dry run says isMember: %v", data)
	}
}

func TestSecurityRoleMemberRefusals(t *testing.T) {
	pgErr := func(code string) error { return &pgconn.PgError{Code: code, Severity: "ERROR", Message: "refused"} }
	for _, c := range []struct {
		argv string
		err  error
		exit int
		hint string
		sent int
	}{
		{"add-member readers app", nil, 7, "--allow admin", 0},
		{"add-member readers App --allow admin", nil, 8, "matched exactly", 0},
		{"remove-member nosuch app --allow admin", nil, 8, "matched exactly", 0},
		{"add-member readers app --allow admin --granted-by=", nil, 2, "", 0},
		{"add-member readers app --allow admin", pgErr("42501"), 9, "ADMIN OPTION", 1},
		{"remove-member readers app --allow admin", pgErr("2BP01"), 5, "--cascade", 1},
	} {
		m := &memberFake{grantors: []string{"postgres"}, err: c.err}
		exit, env := runMember(t, m, c.argv)
		hint, _ := firstError(t, env)["hint"].(string)
		if exit != c.exit || !strings.Contains(hint, c.hint) || len(m.sent) != c.sent {
			t.Errorf("%s: exit %d, want %d; hint %q; sent %q", c.argv, exit, c.exit, hint, m.sent)
		}
	}
}
