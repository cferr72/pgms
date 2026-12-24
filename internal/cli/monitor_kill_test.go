package cli

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// killFake is monSessions' server, where a signal ends (terminate) or
// leaves (cancel) the session, and reports it sent.
func killFake() *monFake {
	m := &monFake{sessions: monSessions()}
	m.onSignal = func(pid int) pgmotest.Result {
		i := slices.IndexFunc(m.sessions, func(s pgmo.Session) bool { return s.PID == pid })
		if i < 0 {
			return pgmotest.Result{Rows: [][]any{{false}}}
		}
		if strings.Contains(m.signals[len(m.signals)-1], "terminate") {
			m.sessions = slices.Delete(m.sessions, i, i+1)
		}
		return pgmotest.Result{Rows: [][]any{{true}}}
	}
	return m
}

// runKill runs monitor kill ad hoc (no ceiling) over m; dials counts the
// connects.
func runKill(t *testing.T, m *monFake, argv string) (exit, dials int, env map[string]any) {
	t.Helper()
	d := newQueryHarness(t).deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		dials++
		return &db.ServerConn{Server: m.server(t).Server()}, nil
	}
	args := append([]string{"monitor", "kill", "--server", "db1", "-o", "json"}, strings.Fields(argv)...)
	r := runTree(t, context.Background(), newCommandTree(d), args...)
	return r.exit, dials, envelope(t, r.stdout)
}

func TestMonitorKill(t *testing.T) {
	m := killFake()
	exit, _, env := runKill(t, m, "10 --confirm 10 --allow admin")
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	if want := []string{"SELECT pg_catalog.pg_terminate_backend(10, 0)"}; !slices.Equal(m.signals, want) {
		t.Errorf("sent %q, want %q", m.signals, want)
	}
	data := env["data"].(map[string]any)
	if data["action"] != "terminate" || data["dryRun"] != "false" || data["signalled"] != "true" ||
		data["ended"] != "true" || data["sql"] != nil {
		t.Errorf("record %v", data)
	}
	if rows := contextSet(t, env, "session"); len(rows) != 1 || fmt.Sprint(rows[0][0]) != "10" {
		t.Errorf("session %v", rows)
	}
	if w := warnings(env); len(w) != 0 {
		t.Errorf("warnings %q", w)
	}
}

func TestMonitorKillDryRun(t *testing.T) {
	m := killFake()
	exit, _, env := runKill(t, m, "10 --confirm 10 --allow admin --dry-run")
	data := env["data"].(map[string]any)
	if exit != 0 || len(m.signals) != 0 || data["dryRun"] != "true" || data["signalled"] != "false" ||
		strings.TrimSpace(data["sql"].(string)) != "SELECT pg_catalog.pg_terminate_backend(10, 0);" {
		t.Errorf("exit %d, sent %q, record %v", exit, m.signals, data)
	}
	if _, ok := data["ended"]; ok {
		t.Errorf("a dry run says ended: %v", data)
	}
}

// --cancel cancels and does not watch the session; one running nothing is
// warned about.
func TestMonitorKillCancel(t *testing.T) {
	for pid, warned := range map[string]bool{"11": false, "10": true} {
		m := killFake()
		exit, _, env := runKill(t, m, pid+" --cancel --confirm "+pid+" --allow admin")
		data := env["data"].(map[string]any)
		if _, ok := data["ended"]; exit != 0 || ok || data["action"] != "cancel" || data["signalled"] != "true" {
			t.Errorf("%s: exit %d, record %v", pid, exit, data)
		}
		if want := []string{"SELECT pg_catalog.pg_cancel_backend(" + pid + ")"}; !slices.Equal(m.signals, want) {
			t.Errorf("%s: sent %q", pid, m.signals)
		}
		if w := warnings(env); (len(w) == 1 && strings.Contains(w[0], "running no statement")) != warned || len(w) > 1 {
			t.Errorf("%s: warnings %q", pid, w)
		}
	}
}

// Before connecting: a bad pid is a usage error, a missing or different
// --confirm and a class above --allow are refused.
func TestMonitorKillRefusedBeforeConnecting(t *testing.T) {
	for argv, want := range map[string]int{
		"abc --confirm abc --allow admin":               2,
		"0 --confirm 0 --allow admin":                   2,
		"2147483648 --confirm 2147483648 --allow admin": 2,
		"10 --allow admin":                              7,
		"10 --confirm 11 --allow admin":                 7,
		"10 --confirm 010 --allow admin":                7,
		"10 --confirm 10":                               7,
		"10 --confirm 10 --allow ddl --dry-run":         7,
	} {
		m := killFake()
		if exit, dials, _ := runKill(t, m, argv); exit != want || dials != 0 {
			t.Errorf("%q: exit %d, want %d; %d dials", argv, exit, want, dials)
		}
	}
}

// After the read and before any signal: an ended session, the command's own,
// the server's processes.
func TestMonitorKillRefusedAfterRead(t *testing.T) {
	for argv, want := range map[string]int{"99": 8, "1": 2, "30": 7} {
		m := killFake()
		if exit, _, env := runKill(t, m, argv+" --confirm "+argv+" --allow admin"); exit != want || len(m.signals) != 0 {
			t.Errorf("%s: exit %d, want %d, sent %q: %v", argv, exit, want, m.signals, env)
		}
	}
}

// The signal's own failures: no such process by then, and a refusal — of a
// session whose details are hidden, which is no reason not to try.
func TestMonitorKillSignalFails(t *testing.T) {
	m := killFake()
	m.onSignal = pgResult(pgmotest.Result{Rows: [][]any{{false}}})
	if exit, _, env := runKill(t, m, "10 --confirm 10 --allow admin"); exit != 8 ||
		!strings.Contains(firstError(t, env)["hint"].(string), "ended after it was read") {
		t.Errorf("false: exit %d, %v", exit, env)
	}
	m.onSignal = pgResult(pgmotest.Result{Err: &pgconn.PgError{Code: "42501", Severity: "ERROR",
		Message: "permission denied to terminate process"}})
	exit, _, env := runKill(t, m, "13 --confirm 13 --allow admin")
	if exit != 9 || !strings.Contains(firstError(t, env)["hint"].(string), "pg_signal_backend") {
		t.Errorf("42501: exit %d, %v", exit, env)
	}
	if w := warnings(env); len(w) != 1 || !strings.Contains(w[0], "details hidden") {
		t.Errorf("42501: warnings %q", w)
	}
}

func pgResult(r pgmotest.Result) func(int) pgmotest.Result {
	return func(int) pgmotest.Result { return r }
}

// The write gate over a profile: its ceiling caps --allow, a refusal is
// audited with the target it never reached, and an audit log that cannot be
// written refuses the change before connecting.
func TestWriteGate(t *testing.T) {
	kill := []string{"monitor", "kill", "10", "--confirm", "10", "-p", "dev", "--allow", "admin"}
	h := newQueryHarness(t)
	r := h.run(t, "", kill...)
	if r.exit != 7 || h.dialled != 0 || !strings.Contains(r.stdout, "ceiling (max_allow) is write") ||
		!strings.Contains(r.stdout, "DETECTED_CLASS: admin\nALLOWED_CLASS: write") {
		t.Errorf("exit %d, dialled %d\n%s", r.exit, h.dialled, r.stdout)
	}
	// A --confirm refusal comes before the gate and is audited alike.
	h.run(t, "", "monitor", "kill", "10", "-p", "dev", "--allow", "admin")
	b, err := os.ReadFile(h.audit)
	if lines := strings.Split(strings.TrimSpace(string(b)), "\n"); err != nil || len(lines) != 2 {
		t.Errorf("audit %s %v", b, err)
	} else {
		for _, l := range lines {
			if !strings.Contains(l, `"server":"db1:5433"`) || !strings.Contains(l, `"class":"admin"`) ||
				!strings.Contains(l, `"outcome":"blocked"`) {
				t.Errorf("audit line %s", l)
			}
		}
	}

	h = newQueryHarness(t)
	h.cfg.Connections[0].MaxAllow = config.AllowAdmin
	h.audit = t.TempDir() // a directory: not writable as a log
	r = h.run(t, "", append(kill, "--dry-run")...)
	if r.exit != 1 || h.dialled != 0 || !strings.Contains(r.stdout, "the audit log cannot be written") {
		t.Errorf("unwritable audit log: exit %d, dialled %d\n%s", r.exit, h.dialled, r.stdout)
	}
}

// A role without pg_read_all_stats does not see a process's type: one with no
// database, or in pg_stat_replication, is refused all the same.
func TestMonitorKillHiddenServerProcess(t *testing.T) {
	m := killFake()
	m.sessions = append(m.sessions,
		pgmo.Session{PID: 40, Role: "repl", ApplicationName: "standby1", DetailsHidden: true},
		pgmo.Session{PID: 41, Role: "repl", Database: "shop", ApplicationName: "sub1", DetailsHidden: true})
	m.senders = []int{40, 41}
	for _, pid := range []string{"40", "41"} {
		exit, _, env := runKill(t, m, pid+" --confirm "+pid+" --allow admin")
		if exit != 7 || len(m.signals) != 0 || !strings.Contains(firstError(t, env)["message"].(string), "the server's own") {
			t.Errorf("%s: exit %d, sent %q: %v", pid, exit, m.signals, env)
		}
	}
	// A hidden client session is still signalled.
	if exit, _, env := runKill(t, m, "13 --confirm 13 --allow admin"); exit != 0 || len(m.signals) != 1 {
		t.Errorf("13: exit %d, sent %q: %v", exit, m.signals, env)
	}
}
