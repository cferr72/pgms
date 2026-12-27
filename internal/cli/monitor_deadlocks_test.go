package cli

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// deadlockJSON is a jsonlog deadlock at time at (CET), over rows.
func deadlockJSON(at, victim string) string {
	return `{"timestamp":"` + at + ` CET","pid":` + victim + `,"user":"app","dbname":"shop","application_name":"psql","error_severity":"ERROR",` +
		`"state_code":"40P01","message":"deadlock detected","detail":"Process ` + victim + ` waits for ShareLock on transaction 7; blocked by process 99.\n` +
		`Process 99 waits for ShareLock on transaction 8; blocked by process ` + victim + `.\nProcess ` + victim + `: update a\nProcess 99: update b",` +
		`"context":"while updating tuple (0,2) in relation \"a\""}` + "\n"
}

func runDeadlocks(t *testing.T, l *logFake, argv ...string) (int, map[string]any) {
	t.Helper()
	h := newQueryHarness(t)
	r := runTree(t, context.Background(), newCommandTree(l.deps(t, h)), append(append([]string{"monitor", "deadlocks", "-p", "dev"}, argv...), "-o", "json")...)
	return r.exit, envelope(t, r.stdout)
}

func deadlockRows(env map[string]any, i int) [][]any {
	var out [][]any
	for _, r := range env["resultSets"].([]any)[i].(map[string]any)["rows"].([]any) {
		out = append(out, r.([]any))
	}
	return out
}

func TestMonitorDeadlocks(t *testing.T) {
	l := newLogFake()
	l.files["log/b.json"] = logJSON + deadlockJSON("2026-12-16 11:30:00.000", "41") + deadlockJSON("2026-12-16 11:40:00.000", "42")
	l.files["log/a.json"] += deadlockJSON("2026-12-15 23:00:00.000", "40")
	window := []string{"--since", "2026-12-15", "--until", "2026-12-17"}

	exit, env := runDeadlocks(t, l, window...)
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env["errors"])
	}
	// Both files, newest first; one row per process of each.
	got, processes := deadlockRows(env, 0), deadlockRows(env, 1)
	if len(got) != 3 || len(processes) != 6 {
		t.Fatalf("%d deadlocks, %d processes", len(got), len(processes))
	}
	if want := []any{1.0, "2026-12-16 11:40:00.000+01:00", 42.0, "app", "shop", "psql", 2.0, nil, `while updating tuple (0,2) in relation "a"`}; !slices.Equal(got[0], want) {
		t.Errorf("row %v, want %v", got[0], want)
	}
	if got[2][2] != 40.0 {
		t.Errorf("the older file's: %v", got[2])
	}
	if want := []any{1.0, 99.0, false, "ShareLock", "transaction 8", 42.0, "update b"}; !slices.Equal(processes[1], want) {
		t.Errorf("process %v, want %v", processes[1], want)
	}
	if d := env["data"].(map[string]any); d["files"] != "b.json, a.json" || d["deadlocksInWindow"] != "3" || d["from"] != "2026-12-15 00:00:00.000+01:00" {
		t.Errorf("record %v", d)
	}

	// The window ends before --until, and a file last written before it is
	// not read.
	_, env = runDeadlocks(t, l, "--since", "2026-12-16T11:30", "--until", "2026-12-16T10:40Z")
	if got := deadlockRows(env, 0); len(got) != 1 || got[0][2] != 41.0 {
		t.Errorf("window: %v", got)
	}
	_, env = runDeadlocks(t, l, "--since", "2026-12-16T12:30")
	if f := env["data"].(map[string]any)["files"]; f != "b.json" || len(deadlockRows(env, 0)) != 0 {
		t.Errorf("read %v", f)
	}
	_, env = runDeadlocks(t, l, append(window, "--top", "1")...)
	if len(deadlockRows(env, 0)) != 1 || env["data"].(map[string]any)["deadlocksInWindow"] != "3" {
		t.Errorf("--top 1: %v", env["data"])
	}
}

func TestMonitorDeadlocksWarnsAndRefuses(t *testing.T) {
	l := newLogFake()
	l.files["log/b.json"] = strings.Replace(deadlockJSON("2026-12-16 11:30:00.000", "41"), "waits for", "wartet auf", 2)
	delete(l.files, "log/a.json") // removed after the listing
	exit, env := runDeadlocks(t, l, "--since", "2026-12-14")
	if w := strings.Join(warnings(env), "\n"); exit != 0 || !strings.Contains(w, "without processes") || !strings.Contains(w, "a.json was removed") {
		t.Errorf("exit %d, warnings %q", exit, w)
	}
	if got := deadlockRows(env, 0); len(got) != 1 || got[0][2] != 41.0 || got[0][6] != nil || len(deadlockRows(env, 1)) != 0 {
		t.Errorf("an unreadable one: %v", got)
	}
	l.canList = false
	if _, env := runDeadlocks(t, l, "--since", "2026-12-14"); !strings.Contains(strings.Join(warnings(env), "\n"), "written now was read") {
		t.Errorf("warnings %q", warnings(env))
	}
	for _, c := range []struct {
		argv  []string
		setup func()
		exit  int
	}{
		{[]string{"--top", "0"}, nil, 2},
		{[]string{"--until", "soon"}, nil, 2},
		{[]string{"--since", "2026-12-17", "--until", "2026-12-16"}, nil, 2},
		{nil, func() { l.canRead = false }, 9},
		{nil, func() { l.collector = false }, 11},
	} {
		if c.setup != nil {
			c.setup()
		}
		if exit, env := runDeadlocks(t, l, c.argv...); exit != c.exit {
			t.Errorf("%q: exit %d (%v), want %d", c.argv, exit, env["errors"], c.exit)
		}
	}
}
