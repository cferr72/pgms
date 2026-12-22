//go:build livedb

package db

import (
	"context"
	"flag"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// liveConnection is -livedb as the Connect dialog would save it.
func liveConnection(t *testing.T) config.Connection {
	t.Helper()
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	return config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}
}

// TestLiveConnectReportsRoleAndParams dials as each role and reads back the
// application_name the session reports and a Custom Properties setting.
func TestLiveConnectReportsRoleAndParams(t *testing.T) {
	c := liveConnection(t)
	c.ExtraProperties = "statement_timeout=12345"
	for _, role := range []Role{RoleExplorer, RoleQuery, RoleActivityMonitor} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		sc, err := Connect(ctx, c, role)
		if err != nil {
			cancel()
			t.Fatalf("%s: %v", role.ApplicationName(), err)
		}
		var app, timeout string
		err = sc.Server.Pool().QueryRow(ctx,
			"SELECT pg_catalog.current_setting('application_name'), pg_catalog.current_setting('statement_timeout')").
			Scan(&app, &timeout)
		cancel()
		label := sc.Label()
		sc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if app != role.ApplicationName() || timeout != "12345ms" {
			t.Errorf("%s: application_name %q, statement_timeout %q", role.ApplicationName(), app, timeout)
		}
		if !strings.Contains(label, "PostgreSQL ") {
			t.Errorf("label %q has no version", label)
		}
	}
}

// TestLiveCapabilityProbe checks the probe against a real server: an
// Object Explorer connection knows its role at connect, a query connection
// does not ask, and one read answers for every database — template0 refuses
// connections, the connected database takes them.
func TestLiveCapabilityProbe(t *testing.T) {
	c := liveConnection(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	sc, err := Connect(ctx, c, RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	var user, dbname string
	if err := sc.Server.Pool().QueryRow(ctx, "SELECT current_user, pg_catalog.current_database()").Scan(&user, &dbname); err != nil {
		t.Fatal(err)
	}
	caps := sc.Capabilities()
	if !caps.Probed() || caps.Role != user || !caps.Defines("pg_monitor") {
		t.Errorf("Capabilities = %+v, want a probed answer for %s", caps, user)
	}

	if p, known := sc.DatabasePrivileges(ctx, "template0"); !known || p.CanConnect() {
		t.Errorf("template0 = %+v, %v; want known, refusing connections", p, known)
	}
	if p, known := sc.CachedDatabasePrivileges(dbname); !known || !p.CanConnect() {
		t.Errorf("%s = %+v, %v; want known from the same read, connectable", dbname, p, known)
	}

	qc, err := Connect(ctx, c, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer qc.Close()
	if qc.Capabilities() != nil {
		t.Error("a query connection probed the cluster-scope capabilities")
	}
}

// TestLiveEndpoint: a connection saved with only a service name resolves to
// the host and port the service names, before and after Close.
func TestLiveEndpoint(t *testing.T) {
	c := liveConnection(t)
	if c.Service == "" {
		t.Skip("-livedb names no service")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sc, err := Connect(ctx, config.Connection{Service: c.Service}, RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	var want int
	if err := sc.Server.Pool().QueryRow(ctx, "SELECT pg_catalog.current_setting('port')::int").Scan(&want); err != nil {
		t.Fatal(err)
	}
	host, port := sc.Endpoint()
	if host == "" || host == c.Service || port != want {
		t.Errorf("Endpoint() = %q, %d; want the service's host, %d", host, port, want)
	}
	sc.Close()
	if h, p := sc.Endpoint(); h != host || p != port {
		t.Errorf("after Close: %q, %d; want %q, %d", h, p, host, port)
	}
}

// TestLiveMultiHostPinned: with nothing on the first host, the connection
// names the second; what is opened from it stays there, and Reconnect (a
// closed parent) resolves the hosts again.
func TestLiveMultiHostPinned(t *testing.T) {
	c := liveConnection(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	one, err := Connect(ctx, c, RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	host, port := one.Endpoint()
	cc := one.Server.Pool().Config().ConnConfig
	c.User, c.Database, c.Password = cc.User, cc.Database, cc.Password
	one.Close()

	// The password file has no entry for 127.0.0.1, so it is given here.
	c.Service, c.Host, c.Port = "", "127.0.0.1,"+host, port
	if nc, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second); err == nil {
		nc.Close()
		t.Skipf("something listens on 127.0.0.1:%d", port)
	}
	sc, err := Connect(ctx, c, RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	want := config.HostPort(host, port)
	if got := sc.Address(); got != want {
		t.Errorf("Address() = %q, want %q", got, want)
	}
	if got, want := sc.ClusterKey(), config.InstanceKey(host, port); got != want {
		t.Errorf("ClusterKey() = %q, want %q", got, want)
	}
	co, err := sc.Options(RoleExplorer)
	if err != nil || co.Host != host || co.Port != port {
		t.Errorf("Options() reach %s:%d, %v; want %s", co.Host, co.Port, err, want)
	}

	opts := sc.Opts
	opts.Database = "postgres"
	child, err := ConnectChild(ctx, sc, opts, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if got := child.Address(); got != want || child.Opts != opts {
		t.Errorf("child on %q, want %q; its fields kept: %v", got, want, child.Opts == opts)
	}
	if err := child.Server.Pool().QueryRow(ctx, "SELECT 1").Scan(new(int)); err != nil {
		t.Error(err)
	}

	sc.Close()
	if co, err := sc.Options(RoleQuery); err != nil || co.Host != c.Host {
		t.Errorf("after Close, Options() reach %q, %v; want the whole list", co.Host, err)
	}
}
