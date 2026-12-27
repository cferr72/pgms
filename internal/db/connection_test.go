package db

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
)

// clearLibpqEnv unsets every PG* variable and points HOME (and APPDATA) at
// an empty directory, so only what a test writes resolves.
func clearLibpqEnv(t *testing.T) string {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", home)
	return home
}

func TestRoleApplicationNames(t *testing.T) {
	for r, want := range map[Role]string{
		RoleExplorer:        "pgMS",
		RoleQuery:           "pgMS - Query",
		RoleActivityMonitor: "pgMS - Activity Monitor",
		RoleCLI:             "pgMS - CLI",
		RoleCLIRead:         "pgMS - CLI",
	} {
		if got := r.ApplicationName(); got != want {
			t.Errorf("Role(%d) = %q, want %q", r, got, want)
		}
	}
}

// TestReadOnlyRole: RoleCLIRead alone sends default_transaction_read_only,
// over the connection's own, and keeps target_session_attrs from testing it.
func TestReadOnlyRole(t *testing.T) {
	home := clearLibpqEnv(t)
	svc := filepath.Join(home, "services")
	if err := os.WriteFile(svc, []byte("[rw]\nhost=db1\ntarget_session_attrs=read-write\n[plain]\nhost=db1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICEFILE", svc)
	c := config.Connection{Host: "db1", ExtraProperties: "Default_Transaction_Read_Only=off;work_mem=1MB"}
	o, err := ToOptions(c, RoleCLIRead)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"default_transaction_read_only": "on", "work_mem": "1MB"}; !maps.Equal(o.Params, want) {
		t.Errorf("Params %v, want %v", o.Params, want)
	}
	if o, _ := ToOptions(c, RoleCLI); o.Params["Default_Transaction_Read_Only"] != "off" || len(o.Params) != 2 {
		t.Errorf("RoleCLI's Params %v", o.Params)
	}
	for _, tc := range []struct {
		service, env string
		want         pgmo.TargetSessionAttrs
	}{
		{"", "", ""},
		{"", "any", ""},
		{"", "read-write", pgmo.TargetSessionPrimary},
		{"", "read-only", pgmo.TargetSessionStandby},
		{"", "prefer-standby", ""},
		{"rw", "", pgmo.TargetSessionPrimary},
		{"rw", "read-only", pgmo.TargetSessionPrimary}, // the service wins
		{"plain", "read-only", pgmo.TargetSessionStandby},
	} {
		t.Setenv("PGTARGETSESSIONATTRS", tc.env)
		if tc.env == "" {
			os.Unsetenv("PGTARGETSESSIONATTRS")
		}
		c := config.Connection{Service: tc.service}
		if o, err := ToOptions(c, RoleCLIRead); err != nil || o.TargetSessionAttrs != tc.want {
			t.Errorf("service %q, env %q: %q, %v; want %q", tc.service, tc.env, o.TargetSessionAttrs, err, tc.want)
		}
		if o, _ := ToOptions(c, RoleCLI); o.TargetSessionAttrs != "" {
			t.Errorf("RoleCLI: target_session_attrs %q", o.TargetSessionAttrs)
		}
	}
}

func TestParseExtraProperties(t *testing.T) {
	got, err := ParseExtraProperties(" search_path = app, public ;statement_timeout=5s\nlock_timeout=1s & work_mem=64MB\n\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"search_path": "app, public", "statement_timeout": "5s", "lock_timeout": "1s", "work_mem": "64MB"}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, err := ParseExtraProperties("  \n"); got != nil || err != nil {
		t.Errorf("blank: %v, %v", got, err)
	}
	for in, wantText := range map[string]string{
		"search_path":                    "not key=value",
		"=x":                             "not key=value",
		"HOST=db1":                       "Host field",
		"dbname=app":                     "Database field",
		"sslmode=require":                "SSL Mode field",
		"application_name=x":             "set by pgMS",
		"work_mem=1MB;WORK_MEM=2MB":      "same setting",
		"passfile=/tmp/p":                "runtime parameters only",
		"not a name=1":                   "not a runtime parameter name",
		"search_path=a;channel_binding=": "runtime parameters only",
	} {
		_, err := ParseExtraProperties(in)
		if err == nil || !strings.Contains(err.Error(), wantText) {
			t.Errorf("%q: err = %v, want it to say %q", in, err, wantText)
		}
		if err != nil && strings.Contains(err.Error(), "ConnectionOptions") {
			t.Errorf("%q: pgmo's Go wording leaked: %v", in, err)
		}
	}
}

func TestToOptionsCarriesEveryField(t *testing.T) {
	c := config.Connection{
		Host: "db1", Port: 5433, Database: "app", User: "alice", Password: "pw",
		Service: "svc", SSLMode: pgmo.SSLModeVerifyFull, SSLRootCert: "/ca.pem",
		ExtraProperties: "search_path=app",
	}
	co, err := ToOptions(c, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	if co.Host != "db1" || co.Port != 5433 || co.Database != "app" || co.User != "alice" ||
		co.Password != "pw" || co.Service != "svc" || co.SSLMode != pgmo.SSLModeVerifyFull ||
		co.SSLRootCert != "/ca.pem" || co.Params["search_path"] != "app" ||
		co.ApplicationName != "pgMS - Query" || co.ConnectTimeout != connectTimeout {
		t.Errorf("ToOptions = %+v", co)
	}
	c.ExtraProperties = "port=1"
	if _, err := ToOptions(c, RoleExplorer); err == nil {
		t.Error("a field's keyword in Custom Properties was accepted")
	}
}

func TestBuildConnectionStringMasksAndOmitsPgMSOwn(t *testing.T) {
	got, err := BuildConnectionString(config.Connection{
		Host: "db1", Database: "my app", User: "alice", Password: "s3cret", ExtraProperties: "search_path=app",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "host=db1 dbname='my app' user=alice password=" + pgmo.MaskedPassword + " search_path=app"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if _, err := BuildConnectionString(config.Connection{Port: 70000}); err == nil {
		t.Error("port 70000 accepted")
	}
}

func TestPasswordSource(t *testing.T) {
	home := clearLibpqEnv(t)
	c := config.Connection{Host: "db1", Port: 5432, Database: "app", User: "alice", SSLMode: pgmo.SSLModeDisable}
	if got := PasswordSource(c); got != "" {
		t.Errorf("nothing configured: %q", got)
	}

	pass := filepath.Join(home, "pgpass")
	if err := os.WriteFile(pass, []byte("db1:5432:app:alice:pw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGPASSFILE", pass)
	if got := PasswordSource(c); got != "the password file" {
		t.Errorf("pgpass entry: %q", got)
	}
	other := c
	other.User = "bob"
	if got := PasswordSource(other); got != "" {
		t.Errorf("no matching entry: %q", got)
	}
	typed := c
	typed.Password = "x"
	if got := PasswordSource(typed); got != "" {
		t.Errorf("typed password: %q", got)
	}

	svc := filepath.Join(home, "svc.conf")
	if err := os.WriteFile(svc, []byte("[s]\nhost=db2\nuser=carol\npassword=pw\nsslmode=disable\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICEFILE", svc)
	if got := PasswordSource(config.Connection{Service: "s"}); got != "the service file" {
		t.Errorf("service password: %q", got)
	}

	t.Setenv("PGPASSWORD", "env")
	if got := PasswordSource(other); got != "PGPASSWORD" {
		t.Errorf("PGPASSWORD: %q", got)
	}
}

func TestLabel(t *testing.T) {
	for _, tc := range []struct {
		c    config.Connection
		want string
	}{
		{config.Connection{Host: "db1", User: "alice"}, "db1 (alice)"},
		{config.Connection{Host: "db1", Port: 5433, User: "alice"}, "db1:5433 (alice)"},
		{config.Connection{Host: "db1", Port: 5432}, "db1"},
		{config.Connection{Service: "pg18"}, "service pg18"},
		{config.Connection{Host: "db1", User: "alice", SSH: config.SSHTunnel{Host: "eu", User: "u"}}, "db1 via eu (alice)"},
		{config.Connection{Host: "db1", Port: 5433, SSH: config.SSHTunnel{Host: "eu", Port: 2222, User: "u"}}, "db1:5433 via eu:2222"},
	} {
		if got := (&ServerConn{Opts: tc.c}).Label(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.c, got, tc.want)
		}
	}
}

// Address is Label without the user and release.
func TestAddress(t *testing.T) {
	for _, tc := range []struct {
		c    config.Connection
		want string
	}{
		{config.Connection{Host: "db1", User: "alice"}, "db1"},
		{config.Connection{Host: "db1", Port: 5433, User: "alice"}, "db1:5433"},
		{config.Connection{Host: "::1", Port: 5433}, "[::1]:5433"},
		{config.Connection{Host: "::1"}, "::1"},
		{config.Connection{Host: "/var/run/postgresql", Port: 5433}, "/var/run/postgresql:5433"},
		{config.Connection{Service: "pg18"}, "service pg18"},
	} {
		if got := (&ServerConn{Opts: tc.c}).Address(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.c, got, tc.want)
		}
	}
}

// ShortAddress cuts only an Azure or Fabric host to its first label, the
// port kept; IP literals and other names stay whole.
func TestShortAddress(t *testing.T) {
	for _, tc := range []struct {
		c    config.Connection
		want string
	}{
		{config.Connection{Host: "orders.postgres.database.azure.com"}, "orders"},
		{config.Connection{Host: "Orders.Postgres.Database.Azure.com", Port: 6432}, "Orders:6432"},
		{config.Connection{Host: "abc-123.eastus.horizondb.fabric.microsoft.com"}, "abc-123"},
		{config.Connection{Host: "db1.example.com"}, "db1.example.com"},
		{config.Connection{Host: "192.168.1.10", Port: 5433}, "192.168.1.10:5433"},
		{config.Connection{Host: "fe80::1", Port: 5433}, "[fe80::1]:5433"},
		{config.Connection{Service: "pg18"}, "service pg18"},
	} {
		if got := (&ServerConn{Opts: tc.c}).ShortAddress(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.c, got, tc.want)
		}
	}
}

func TestCloseMarksClosed(t *testing.T) {
	sc := &ServerConn{}
	if !sc.IsOpen() {
		t.Fatal("a fresh ServerConn reads closed")
	}

	sc.Close()
	if sc.IsOpen() {
		t.Error("open after Close")
	}
	var none *ServerConn
	if none.IsOpen() {
		t.Error("nil reads open")
	}
}

func TestNonordinaryAuthNeverUsesOrdinaryResolution(t *testing.T) {
	clearLibpqEnv(t)
	t.Setenv("PGPASSWORD", "nonfunctional-environment-fixture")
	for _, method := range []config.AuthMethod{config.AuthEntraMFA, config.AuthEntraDeviceCode, 99, -1} {
		opts := config.Connection{AuthMethod: method}
		if _, err := ToOptions(opts, RoleExplorer); err == nil {
			t.Errorf("method %d converted to ordinary options", method)
		}
		if text, err := BuildConnectionString(opts); err == nil || text != "" {
			t.Errorf("method %d produced a preview", method)
		}
		if source := PasswordSource(opts); source != "" {
			t.Errorf("method %d resolved ordinary password source %q", method, source)
		}
	}
}
