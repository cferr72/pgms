//go:build livedb

package tui

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/layout"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// File > Open of several scripts while a server is connected: each opens in
// its own panel with its own backend on the connected database, and choosing
// the same files again opens no second panel and no second backend. Closing
// the panels ends their backends, checked gone on the server.
//
// TestMain sandboxes HOME, so name the credential files:
//
//	PGSERVICEFILE=~/.pg_service.conf PGPASSFILE=~/.pgpass go test -tags livedb ./internal/tui -run TestLiveOpenSeveralFiles -v -livedb 'service=pg18'
func TestLiveOpenSeveralFiles(t *testing.T) {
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
	var database string
	if err := pool.QueryRow(ctx, "SELECT pg_catalog.current_database()").Scan(&database); err != nil {
		t.Fatal(err)
	}

	a, _ := newStatusTestApp(t, 120, 40)
	a.connections = append(a.connections, sc)
	// Before sc.Close (cleanups run last first), and on any early failure:
	// every panel still open ends its own backend.
	t.Cleanup(func() {
		for i := a.panels.Count() - 1; i >= 0; i-- {
			if _, ok := a.panels.PanelAt(i).(*QueryPanel); ok {
				a.closePanelAt(i)
			}
		}
	})
	wait := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s: %s", what, a.statusText)
			}
			a.drainPending()
		}
	}
	// A backend is its PID and start time: the system can hand a freed PID
	// to the next one, which must not count as the panel's still alive.
	backendOf := func(pid uint32) (name string, start time.Time, n int) {
		t.Helper()
		rows, err := pool.Query(ctx, "SELECT datname::text, backend_start FROM pg_catalog.pg_stat_activity WHERE pid = $1", int32(pid))
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for ; rows.Next(); n++ {
			if err := rows.Scan(&name, &start); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return name, start, n
	}
	backends := map[uint32]time.Time{}
	connected := func(qp *QueryPanel) {
		t.Helper()
		wait(qp.Title()+" to connect", func() bool { return qp.session != nil && qp.connectingTo == "" })
		pid := qp.pid
		if _, dup := backends[pid]; dup {
			t.Fatalf("two panels share backend %d", pid)
		}
		name, start, n := backendOf(pid)
		if n != 1 || name != database {
			t.Fatalf("%s: backend %d on %q (%d rows), want %s", qp.Title(), pid, name, n, database)
		}
		backends[pid] = start
	}

	names := []string{"a.sql", "b.sql", "c.sql"}
	dir := writeQueryFiles(t, map[string]string{
		"a.sql": "SELECT 'a'", "b.sql": "SELECT 'b'", "c.sql": "SELECT 'c'",
		"probe.sql": "SELECT current_database() AS db, pg_backend_pid() AS pid",
	})
	openThroughDialog(t, a, dir, names...)
	if a.statusText != "Opened 3 files" {
		t.Fatalf("status %q", a.statusText)
	}
	var panels []*QueryPanel
	for _, n := range names {
		ps := panelsFor(a, dir, n)
		if len(ps) != 1 {
			t.Fatalf("%s open in %d panels", n, len(ps))
		}
		connected(ps[0])
		panels = append(panels, ps[0])
	}

	count := a.panels.Count()
	openThroughDialog(t, a, dir, names...)
	if a.panels.Count() != count || a.statusText != "3 files already open" {
		t.Fatalf("reopening: panels %d -> %d, status %q", count, a.panels.Count(), a.statusText)
	}
	for i, qp := range panels {
		if _, same := backends[qp.pid]; len(panelsFor(a, dir, names[i])) != 1 || !same || qp.connectingTo != "" {
			t.Fatalf("%s gained a panel or a backend", names[i])
		}
	}

	// A script opened beside a file that fails runs on its own backend.
	openThroughDialog(t, a, dir, "probe.sql", "missing.sql")
	probe := panelsFor(a, dir, "probe.sql")
	if len(probe) != 1 {
		t.Fatalf("probe.sql open in %d panels; status %q", len(probe), a.statusText)
	}
	qp := probe[0]
	connected(qp)
	panels = append(panels, qp)
	qp.Execute()
	wait("probe.sql to finish", func() bool { return !qp.executing })
	if qp.result == nil || len(qp.result.Sets) != 1 ||
		strings.Join(qp.result.Sets[0].Rows[0], " ") != fmt.Sprintf("%s %d", database, qp.pid) {
		t.Fatalf("probe.sql returned %+v, want %s on backend %d", qp.result, database, qp.pid)
	}

	// Closed as the tab's [x] closes them, which ends each panel's backend.
	for _, qp := range panels {
		a.closePanelAt(a.panels.FindIndex(func(p layout.Panel) bool { return p == qp }))
	}
	for pid, start := range backends {
		wait(fmt.Sprintf("backend %d to end", pid), func() bool {
			_, now, n := backendOf(pid)
			return n == 0 || !now.Equal(start)
		})
	}
}
