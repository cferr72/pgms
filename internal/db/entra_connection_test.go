package db

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
)

func entraTestDraft(t *testing.T) EntraDraft {
	t.Helper()
	home := clearLibpqEnv(t)
	t.Setenv("USERPROFILE", home)
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR"} {
		t.Setenv(name, "")
	}
	return EntraDraft{
		Connection: config.Connection{
			AuthMethod: config.AuthEntraMFA, Host: "example.postgres.database.azure.com",
			Database: "postgres", User: "synthetic-user",
		},
		TenantID: "synthetic-tenant", ClientID: "synthetic-client",
	}
}

func TestValidateEntraTargets(t *testing.T) {
	draft := entraTestDraft(t)
	for _, host := range []string{
		"example.postgres.database.azure.com",
		"EXAMPLE.postgres.database.azure.com",
		"example.horizondb.fabric.microsoft.com",
		"example.region.daily.horizondb.fabric.microsoft.com",
	} {
		draft.Connection.Host = host
		draft.TokenScope = " https://fabric.example/.default "
		cfg, err := ValidateEntra(draft)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if cfg.fabric && cfg.scope != strings.TrimSpace(draft.TokenScope) {
			t.Fatal("Fabric scope was replaced or not trimmed")
		}
		if !cfg.fabric && cfg.scope != azurePostgresScope {
			t.Fatal("Azure scope was overridden")
		}
	}
	for _, host := range []string{
		"postgres.database.azure.com", "a.b.postgres.database.azure.com",
		"example.postgres.database.azure.com.attacker.invalid", "127.0.0.1",
		"example.postgres.database.azure.com,other", "example.postgres.database.azure.com:5432",
		"example@other.postgres.database.azure.com", "https://example.postgres.database.azure.com",
		"-example.postgres.database.azure.com", "example-.postgres.database.azure.com",
		"a_b.postgres.database.azure.com", "horizondb.fabric.microsoft.com",
		".horizondb.fabric.microsoft.com", "a..daily.horizondb.fabric.microsoft.com",
		"a.fabric.microsoft.com", "a.horizondb.fabric.microsoft.com.attacker.invalid",
		strings.Repeat("a", 64) + ".postgres.database.azure.com",
	} {
		draft.Connection.Host = host
		if _, err := ValidateEntra(draft); err == nil {
			t.Errorf("accepted unsupported host %q", host)
		}
	}
}

func TestValidateEntraRequiredInputs(t *testing.T) {
	base := entraTestDraft(t)
	for name, edit := range map[string]func(*EntraDraft){
		"ordinary":   func(d *EntraDraft) { d.Connection.AuthMethod = config.AuthPassword },
		"unknown":    func(d *EntraDraft) { d.Connection.AuthMethod = 99 },
		"database":   func(d *EntraDraft) { d.Connection.Database = "" },
		"user":       func(d *EntraDraft) { d.Connection.User = " " },
		"tenant":     func(d *EntraDraft) { d.TenantID = "tenant other" },
		"client":     func(d *EntraDraft) { d.ClientID = "client\x00other" },
		"low port":   func(d *EntraDraft) { d.Connection.Port = -1 },
		"high port":  func(d *EntraDraft) { d.Connection.Port = 65536 },
		"NUL":        func(d *EntraDraft) { d.Connection.Database = "a\x00b" },
		"missing CA": func(d *EntraDraft) { d.Connection.SSLRootCert = filepath.Join(t.TempDir(), "absent.pem") },
	} {
		t.Run(name, func(t *testing.T) {
			d := base
			edit(&d)
			if _, err := ValidateEntra(d); err == nil {
				t.Fatal("invalid draft accepted")
			}
		})
	}
	base.Connection.Host = "example.daily.horizondb.fabric.microsoft.com"
	for _, scope := range []string{" ", "scope other", "scope\tother", "scope\nother", "scope\x00"} {
		base.TokenScope = scope
		if _, err := ValidateEntra(base); err == nil {
			t.Errorf("accepted invalid Fabric scope %q", scope)
		}
	}
	base.TokenScope = "https://fabric.example/.default"
	base.Connection.Database = "other"
	if _, err := ValidateEntra(base); err == nil {
		t.Fatal("Fabric accepted another database")
	}
}

func TestValidateEntraFabricDefaultScope(t *testing.T) {
	base := entraTestDraft(t)
	for _, method := range []config.AuthMethod{config.AuthEntraMFA, config.AuthEntraDeviceCode} {
		for _, host := range []string{"example.horizondb.fabric.microsoft.com", "example.region.daily.horizondb.fabric.microsoft.com"} {
			draft := base
			draft.Connection.AuthMethod = method
			draft.Connection.Host = host
			draft.TenantID, draft.ClientID = "", ""
			cfg, err := ValidateEntra(draft)
			if err != nil {
				t.Fatalf("default HorizonDB sign-in rejected: %v", err)
			}
			if cfg.scope != "https://ossrdbms-aad.database.windows.net/.default" {
				t.Fatal("HorizonDB did not use the service-documented oss-rdbms scope")
			}
		}
	}
}

func TestEntraConnectionPhaseBudget(t *testing.T) {
	base := entraTestDraft(t)
	for _, test := range []struct {
		host   string
		budget time.Duration
	}{
		{"example.postgres.database.azure.com", 30 * time.Second},
		{"example.daily.horizondb.fabric.microsoft.com", 2 * time.Minute},
	} {
		t.Run(test.host, func(t *testing.T) {
			draft := base
			draft.Connection.Host = test.host
			cfg, err := ValidateEntra(draft)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.pool.ConnConfig.ConnectTimeout != test.budget {
				t.Fatal("driver timeout does not match the service connection budget")
			}
			owner, err := newEntraOwner(cfg, &EntraToken{
				value: "nonfunctional-synthetic-credential", expires: time.Now().Add(time.Hour), config: cfg,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer owner.invalidate()
			observed := make(chan time.Duration, 1)
			pool := cfg.pool.Copy()
			pool.ConnConfig.Tracer = entraRequestTracer{}
			pool.BeforeConnect = func(ctx context.Context, _ *pgx.ConnConfig) error {
				deadline, ok := entraRequestContext(ctx).Deadline()
				if ok {
					select {
					case observed <- time.Until(deadline):
					default:
					}
				}
				return errors.New("synthetic stop before network")
			}
			if root, err := openEntraServer(context.Background(), owner, pool, cfg.connection, RoleQuery, true); root != nil || err == nil {
				if root != nil {
					root.Close()
				}
				t.Fatal("test dial unexpectedly connected")
			}
			select {
			case remaining := <-observed:
				if remaining <= test.budget-5*time.Second || remaining > test.budget {
					t.Fatal("backend request deadline does not match the service connection budget")
				}
			default:
				t.Fatal("connection attempt did not carry its bounded request context")
			}
		})
	}
}

func TestValidateEntraOptionalIdentityOverrides(t *testing.T) {
	base := entraTestDraft(t)
	for _, tenant := range []string{"", base.TenantID} {
		for _, client := range []string{"", base.ClientID} {
			draft := base
			draft.TenantID, draft.ClientID = tenant, client
			cfg, err := ValidateEntra(draft)
			if err != nil {
				t.Fatalf("optional identity overrides rejected: %v", err)
			}
			if cfg.tenantID != tenant || cfg.clientID != client || cfg.connection.User != base.Connection.User {
				t.Fatal("validation substituted identity defaults or changed the explicit database user")
			}
		}
	}
	for _, field := range []string{"Tenant ID", "Client ID"} {
		for _, value := range []string{" ", "\t", " leading", "trailing ", "internal space", "internal\tspace", "internal\nspace", "control\x00value", "control\x7fvalue"} {
			draft := base
			if field == "Tenant ID" {
				draft.TenantID = value
			} else {
				draft.ClientID = value
			}
			if _, err := ValidateEntra(draft); err == nil || !strings.Contains(err.Error(), field) {
				t.Fatalf("invalid %s did not receive a field-specific error", field)
			}
		}
	}
}

func TestEntraEnvironmentBoundary(t *testing.T) {
	for _, name := range strings.Fields(`PGHOST PGPORT PGDATABASE PGUSER PGPASSWORD PGPASSFILE PGAPPNAME PGCONNECT_TIMEOUT
		PGSSLMODE PGSSLKEY PGSSLCERT PGSSLCERTMODE PGSSLSNI PGSSLROOTCERT PGSSLPASSWORD PGSSLNEGOTIATION
		PGTARGETSESSIONATTRS PGSERVICE PGSERVICEFILE PGTZ PGOPTIONS PGMINPROTOCOLVERSION PGMAXPROTOCOLVERSION
		PGCHANNELBINDING PGREQUIREAUTH SSL_CERT_FILE SSL_CERT_DIR`) {
		err := entraEnvironmentError([]string{strings.ToLower(name) + "=nonfunctional-sensitive-value"})
		if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "sensitive-value") {
			t.Errorf("%s: missing names-only rejection", name)
		}
		wantErr := name == "PGSSLCERTMODE"
		if err := entraEnvironmentError([]string{name + "="}); (err != nil) != wantErr {
			t.Errorf("%s empty: %v", name, err)
		}
	}
	if err := entraEnvironmentError([]string{"PGMS_TEST=x", "PGSSLMODE_UNRELATED=x", "AZURE_AUTHORITY_HOST=https://ignored.example"}); err != nil {
		t.Fatal(err)
	}
	draft := entraTestDraft(t)
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR"} {
		for _, ca := range []string{"", "selected-but-not-read.pem"} {
			draft.Connection.SSLRootCert = ca
			t.Setenv(name, "nonfunctional-sensitive-value")
			if _, err := ValidateEntra(draft); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatal("trust override was not rejected before CA parsing")
			}
			t.Setenv(name, "")
		}
	}
}

func TestValidateEntraIsolatedConfig(t *testing.T) {
	d := entraTestDraft(t)
	d.Connection.Database = `a db/'\?sslmode=disable&host=other`
	d.Connection.User = `user ' \&password=other`
	d.Connection.Service = "stale-service"
	d.Connection.Password = "nonfunctional-stale-fixture"
	d.Connection.ExtraProperties = "host=other"
	d.Connection.RememberPassword = true
	cfg, err := ValidateEntra(d)
	if err != nil {
		t.Fatal(err)
	}

	cc := cfg.pool.ConnConfig
	if cc.Host != d.Connection.Host || cc.Port != 5432 || cc.Database != d.Connection.Database || cc.User != d.Connection.User {
		t.Fatal("explicit values changed during safe encoding")
	}
	if cc.Password != "" || cfg.connection.Password != "" || cfg.connection.Service != "" || cfg.connection.RememberPassword {
		t.Fatal("stale ordinary credentials survived validation")
	}
	if cc.TLSConfig == nil || cc.TLSConfig.InsecureSkipVerify || cc.TLSConfig.ServerName != cc.Host ||
		cc.TLSConfig.RootCAs == nil || len(cc.Fallbacks) != 0 || cc.SSLCertMode != "disable" {
		t.Fatal("TLS policy permits fallback or implicit client certificates")
	}
	if cc.ConnectTimeout != connectTimeout || cc.BuildContextWatcherHandler == nil {
		t.Fatal("existing timeout/cancellation policy missing")
	}
	home := os.Getenv("APPDATA")
	for _, path := range []string{
		filepath.Join(home, "postgresql", "postgresql.crt"),
		filepath.Join(home, "postgresql", "postgresql.key"),
		filepath.Join(home, "postgresql", "root.crt"),
		filepath.Join(home, "postgresql", "pgpass.conf"),
		filepath.Join(home, "postgresql", ".pg_service.conf"),
		filepath.Join(home, ".postgresql", "postgresql.crt"),
		filepath.Join(home, ".postgresql", "postgresql.key"),
		filepath.Join(home, ".postgresql", "root.crt"),
		filepath.Join(home, ".pgpass"),
		filepath.Join(home, ".pg_service.conf"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("nonfunctional-invalid-fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ValidateEntra(d); err != nil {
		t.Fatalf("default files affected explicit configuration: %v", err)
	}
}

func testEntraOwner(t *testing.T) (*EntraConfig, *entraOwner) {
	t.Helper()
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := newEntraOwner(cfg, &EntraToken{
		value: "nonfunctional-synthetic-credential", expires: time.Now().Add(time.Hour), config: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.invalidate)
	return cfg, owner
}

func TestEntraOwnerCutoffAndCancellation(t *testing.T) {
	cfg, owner := testEntraOwner(t)
	now := time.Date(2030, time.January, 2, 3, 4, 5, 0, time.UTC)
	for _, remaining := range []time.Duration{time.Minute - time.Nanosecond, time.Minute, time.Minute + time.Nanosecond, 0} {
		owner.mu.Lock()
		owner.expires = now.Add(remaining)
		err := owner.check(context.Background(), now, true)
		owner.mu.Unlock()
		if (err == nil) != (remaining >= time.Minute) {
			t.Errorf("remaining %v: %v", remaining, err)
		}
	}
	owner.mu.Lock()
	owner.expires = time.Now().Add(time.Hour)
	owner.mu.Unlock()
	request, cancel := context.WithCancel(context.Background())
	copied := cfg.pool.ConnConfig.Copy()
	if err := owner.beforeConnect(request, copied); err != nil || copied.Password == "" {
		t.Fatalf("usable physical connection: %v", err)
	}
	if cfg.pool.ConnConfig.Password != "" {
		t.Fatal("base pool config acquired a credential")
	}
	cancel()
	if err := owner.afterConnect(request, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("late canceled success accepted: %v", err)
	}
	if err := owner.beforeConnect(request, cfg.pool.ConnConfig.Copy()); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled request was not rejected")
	}
	if err := owner.beforeConnect(context.Background(), cfg.pool.ConnConfig.Copy()); err != nil {
		t.Fatal("individual cancellation invalidated the owner")
	}
	owner.invalidate()
	owner.mu.Lock()
	retained := owner.value != "" || !owner.expires.IsZero()
	owner.mu.Unlock()
	if retained {
		t.Fatal("invalidation retained application-owned credentials")
	}
	cc := cfg.pool.ConnConfig.Copy()
	if err := owner.beforeConnect(context.Background(), cc); err == nil || cc.Password != "" {
		t.Fatal("invalidated owner supplied a credential")
	}
	if err := owner.afterConnect(context.Background(), nil); err == nil {
		t.Fatal("late invalidated success accepted")
	}
}

func TestEntraRequestSurvivesPoolCancellationDetachment(t *testing.T) {
	cfg, owner := testEntraOwner(t)
	request, cancel := context.WithCancel(context.Background())
	traced := (entraRequestTracer{}).TraceAcquireStart(request, nil, pgxpool.TraceAcquireStartData{})
	detached := context.WithoutCancel(traced)
	cancel()
	if detached.Err() != nil {
		t.Fatal("test did not reproduce the detached pool constructor")
	}
	if err := owner.beforeConnect(detached, cfg.pool.ConnConfig.Copy()); !errors.Is(err, context.Canceled) {
		t.Fatal("pool detachment bypassed request cancellation")
	}
	if err := owner.afterConnect(detached, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("late detached request accepted")
	}
}

func TestEntraMissingAssociationAndChildClose(t *testing.T) {
	cfg, owner := testEntraOwner(t)
	root := &ServerConn{Opts: cfg.connection, entra: owner, entraPool: cfg.pool, entraRoot: true}
	child := &ServerConn{Opts: cfg.connection, entra: owner, entraPool: cfg.pool}
	child.Close()
	child.Close()
	if !root.EntraActive() || child.EntraActive() || root.WorkspaceKey() != child.WorkspaceKey() {
		t.Fatal("child close affected root ownership or lost workspace identity")
	}
	for _, parent := range []*ServerConn{nil, {Opts: cfg.connection}} {
		if _, err := ConnectChild(context.Background(), parent, cfg.connection, RoleQuery); err == nil {
			t.Fatal("missing Entra association used ordinary fallback")
		}
	}
	changed := cfg.connection
	changed.Host = "other.postgres.database.azure.com"
	if _, err := ConnectChild(context.Background(), root, changed, RoleQuery); err == nil {
		t.Fatal("child was allowed to change destination")
	}
	root.Close()
	if root.EntraActive() || owner.ctx.Err() == nil {
		t.Fatal("root close did not invalidate its workspace")
	}
	if _, err := ConnectChild(context.Background(), root, cfg.connection, RoleQuery); err == nil {
		t.Fatal("inactive parent accepted")
	}
	_, other := testEntraOwner(t)
	if root.WorkspaceKey() == other.key || (&ServerConn{}).WorkspaceKey() != "" {
		t.Fatal("runtime workspace identity was reused")
	}
}

func TestEntraPhysicalTargetPolicy(t *testing.T) {
	cfg, owner := testEntraOwner(t)
	for _, edit := range []func(*pgx.ConnConfig){
		func(c *pgx.ConnConfig) { c.Host = "other.postgres.database.azure.com" },
		func(c *pgx.ConnConfig) { c.Port++ },
		func(c *pgx.ConnConfig) { c.User = "other" },
		func(c *pgx.ConnConfig) { c.TLSConfig = nil },
		func(c *pgx.ConnConfig) { c.TLSConfig = c.TLSConfig.Clone(); c.TLSConfig.InsecureSkipVerify = true },
	} {
		cc := cfg.pool.ConnConfig.Copy()
		edit(cc)
		if err := owner.beforeConnect(context.Background(), cc); err == nil || cc.Password != "" {
			t.Fatal("altered physical target accepted")
		}
	}
	owner.config.fabric = true
	cc := cfg.pool.ConnConfig.Copy()
	cc.Database = "other"
	if err := owner.beforeConnect(context.Background(), cc); err == nil {
		t.Fatal("Fabric physical connection allowed another database")
	}
}

// An entirely in-memory TLS/PostgreSQL peer: no DNS, listening port, or provider.
type entraTestPeer struct {
	cert            tls.Certificate
	authenticated   atomic.Int32
	dials           atomic.Int32
	closed          atomic.Int32
	version         string
	authError       *pgproto3.ErrorResponse
	mu              sync.Mutex
	conns           []net.Conn
	wg              sync.WaitGroup
	readFailures    int32
	readFailure     string
	readAttempts    atomic.Int32
	writeFailure    string
	writeAttempts   atomic.Int32
	pauseDatabase   string
	authStarted     chan struct{}
	authRelease     chan struct{}
	releaseOnce     sync.Once
	cancelRequests  atomic.Int32
	cancelRequested chan struct{}
	queryStarted    chan struct{}
	beforeTLS       func()
}

func newEntraTestPeer(t *testing.T, cfg *EntraConfig, trusted bool) *entraTestPeer {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "synthetic peer"},
		DNSNames: []string{cfg.connection.Host}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	p := &entraTestPeer{
		cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, version: "180001",
		authStarted: make(chan struct{}, 1), authRelease: make(chan struct{}),
		cancelRequested: make(chan struct{}, 1), queryStarted: make(chan struct{}, 1),
	}
	cfg.pool.ConnConfig.TLSConfig = cfg.pool.ConnConfig.TLSConfig.Clone()
	cfg.pool.ConnConfig.TLSConfig.RootCAs = x509.NewCertPool()
	if trusted {
		ca, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		cfg.pool.ConnConfig.TLSConfig.RootCAs.AddCert(ca)
	}
	cfg.pool.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.pool.ConnConfig.LookupFunc = func(context.Context, string) ([]string, error) {
		return []string{"127.0.0.1"}, nil
	}
	cfg.pool.ConnConfig.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		client, server := net.Pipe()
		p.mu.Lock()
		p.conns = append(p.conns, server)
		p.mu.Unlock()
		p.dials.Add(1)
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			defer server.Close()
			defer p.closed.Add(1)
			p.serve(server)
		}()
		return client, nil
	}
	t.Cleanup(func() {
		p.releaseOnce.Do(func() { close(p.authRelease) })
		p.mu.Lock()
		for _, conn := range p.conns {
			_ = conn.Close()
		}
		p.mu.Unlock()
		p.wg.Wait()
	})
	return p
}

func (p *entraTestPeer) serve(raw net.Conn) {
	_ = raw.SetDeadline(time.Now().Add(3 * time.Second))
	backend := pgproto3.NewBackend(raw, raw)
	msg, err := backend.ReceiveStartupMessage()
	if err != nil {
		return
	}
	if _, ok := msg.(*pgproto3.SSLRequest); !ok {
		return
	}
	if _, err := raw.Write([]byte("S")); err != nil {
		return
	}
	if p.beforeTLS != nil {
		p.beforeTLS()
	}
	conn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{p.cert}})
	if err := conn.Handshake(); err != nil {
		return
	}
	backend = pgproto3.NewBackend(conn, conn)
	msg, err = backend.ReceiveStartupMessage()
	if err != nil {
		return
	}
	if cancel, ok := msg.(*pgproto3.CancelRequest); ok {
		if cancel.ProcessID == 1 && string(cancel.SecretKey) == "\x00\x00\x00\x02" {
			p.cancelRequests.Add(1)
			select {
			case p.cancelRequested <- struct{}{}:
			default:
			}
		}
		return
	}
	start, ok := msg.(*pgproto3.StartupMessage)
	if !ok {
		return
	}
	database := start.Parameters["database"]
	if database == p.pauseDatabase {
		select {
		case p.authStarted <- struct{}{}:
		default:
		}
		<-p.authRelease
	}
	backend.Send(&pgproto3.AuthenticationCleartextPassword{})
	if err := backend.Flush(); err != nil {
		return
	}
	backend.SetAuthType(pgproto3.AuthTypeCleartextPassword)
	password, err := backend.Receive()
	if err != nil {
		return
	}
	if password, ok := password.(*pgproto3.PasswordMessage); !ok || password.Password != "nonfunctional-synthetic-credential" {
		failure := p.authError
		if failure == nil {
			failure = &pgproto3.ErrorResponse{Severity: "FATAL", Code: "28P01", Message: "synthetic credential rejected"}
		}
		backend.Send(failure)
		_ = backend.Flush()
		return
	}
	p.authenticated.Add(1)
	backend.Send(&pgproto3.AuthenticationOk{})
	backend.Send(&pgproto3.ParameterStatus{Name: "server_version", Value: "18.1"})
	backend.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
	backend.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
	backend.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 2}})
	backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if err := backend.Flush(); err != nil {
		return
	}
	for {
		msg, err := backend.Receive()
		if err != nil {
			return
		}
		switch q := msg.(type) {
		case *pgproto3.Terminate:
			return
		case *pgproto3.Query:
			if q.String == "SELECT pg_sleep(60)" {
				select {
				case p.queryStarted <- struct{}{}:
				default:
				}
				select {
				case <-p.cancelRequested:
					backend.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "57014", Message: "synthetic query cancellation"})
					backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
					if err := backend.Flush(); err != nil {
						return
					}
					continue
				case <-time.After(2 * time.Second):
					return
				}
			}
			failure := ""
			if strings.Contains(q.String, "pg_database_size(") {
				if p.readAttempts.Add(1) <= p.readFailures {
					failure = p.readFailure
				}
			}
			if strings.HasPrefix(q.String, "COMMENT ON DATABASE ") {
				p.writeAttempts.Add(1)
				failure = p.writeFailure
			}
			if failure == "disconnect" {
				backend.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: "57P01", Message: "synthetic backend termination"})
				_ = backend.Flush()
				return
			}
			if failure == "server" {
				backend.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "40001", Message: "synthetic retryable failure"})
				backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				if err := backend.Flush(); err != nil {
					return
				}
				continue
			}
			fields := []pgproto3.FieldDescription{{Name: []byte("value"), DataTypeOID: 23, DataTypeSize: 4}}
			values := [][]byte{[]byte("1")}
			if strings.Contains(q.String, "server_version_num") {
				fields = append(fields, pgproto3.FieldDescription{Name: []byte("database"), DataTypeOID: 25, DataTypeSize: -1})
				values = [][]byte{[]byte(p.version), []byte(database)}
			}
			backend.Send(&pgproto3.RowDescription{Fields: fields})
			backend.Send(&pgproto3.DataRow{Values: values})
			backend.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
			backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			if err := backend.Flush(); err != nil {
				return
			}
		}
	}
}

func TestEntraConfiguredRootChildrenAndSessions(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	token := &EntraToken{value: "nonfunctional-synthetic-credential", expires: time.Now().Add(time.Hour), config: cfg}
	attempt, hide := context.WithCancel(context.Background())
	root, err := ConnectEntra(attempt, cfg, token, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	hide()
	if !root.EntraActive() || root.Server.Pool().Config().ConnConfig.Password != "" || token.value != "" {
		t.Fatal("promotion retained a transferable credential or inherited the dialog lifetime")
	}
	// Children must copy validated config even if the ordinary environment changes.
	t.Setenv("PGHOST", "nonfunctional-other-host")
	t.Setenv("SSL_CERT_FILE", "nonfunctional-other-trust")
	opts := root.Opts
	opts.Database = "other"
	child, err := ConnectChild(context.Background(), root, opts, RoleActivityMonitor)
	if err != nil {
		t.Fatal(err)
	}
	if child.WorkspaceKey() != root.WorkspaceKey() || child.Server.CurrentDatabase() != "other" {
		t.Fatal("child did not retain owner or database")
	}
	child.Close()
	if !root.EntraActive() {
		t.Fatal("child close invalidated root")
	}
	session, err := root.Server.OpenSession(context.Background(), "another", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	_ = session.Close(context.Background())
	var value int
	if err := root.Server.DatabaseQuerier("pool-db").QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
		t.Fatalf("wrapped-pool additional database: %v", err)
	}
	beforeReplacement := peer.authenticated.Load()
	root.Server.Pool().Reset()
	if err := root.Server.Pool().QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil ||
		peer.authenticated.Load() <= beforeReplacement {
		t.Fatalf("normal pool replacement did not reuse the owner: %v", err)
	}
	before := peer.authenticated.Load()
	root.entra.mu.Lock()
	root.entra.expires = time.Now().Add(59 * time.Second)
	root.entra.mu.Unlock()
	if _, err := root.Server.OpenSession(context.Background(), "", pgmo.SessionHandlers{}); err == nil || !strings.Contains(err.Error(), entraSignInRequired) {
		t.Fatal("dedicated session bypassed expiry guard")
	}
	if peer.authenticated.Load() != before {
		t.Fatal("cutoff opened another physical connection")
	}
	if !root.EntraActive() {
		t.Fatal("cutoff deliberately invalidated existing sessions")
	}
	if err := root.Server.Pool().QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil {
		t.Fatalf("cutoff closed an existing session: %v", err)
	}
	root.Server.Pool().Reset()
	if err := root.Server.Pool().QueryRow(context.Background(), "SELECT 1").Scan(&value); err == nil ||
		!strings.Contains(err.Error(), entraSignInRequired) || peer.authenticated.Load() != before {
		t.Fatal("pool replacement bypassed the token cutoff")
	}
}

func TestEntraCutoffDuringTLSDoesNotPanic(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	token, _ := acquireEntraTestToken(t, cfg)
	owner, err := newEntraOwner(cfg, token)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.invalidate()
	cc := cfg.pool.ConnConfig.Copy()
	if err := owner.beforeConnect(context.Background(), cc); err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	owner.expires = time.Now().Add(59 * time.Second)
	owner.mu.Unlock()
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("pre-authentication cutoff panicked in pgx cleanup: %v", p)
		}
	}()
	conn, err := pgx.ConnectConfig(context.Background(), cc)
	if conn != nil {
		_ = conn.Close(context.Background())
		t.Fatal("cutoff during connection establishment was ignored")
	}
	if err == nil || !strings.Contains(err.Error(), entraSignInRequired) {
		t.Fatalf("cutoff did not retain its recovery error: %v", err)
	}
	if peer.authenticated.Load() != 0 {
		t.Fatal("cutoff sent a credential after TLS negotiation")
	}
}

func TestEntraCancelRequestOutlivesConnectionRequest(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	token, acquisitions := acquireEntraTestToken(t, cfg)
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	openCtx, cancelOpen := context.WithCancel(context.Background())
	defer cancelOpen()
	session, err := root.Server.OpenSession(openCtx, "", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close(context.Background())
	cancelOpen()
	root.entra.mu.Lock()
	root.entra.expires = time.Now().Add(-time.Second)
	root.entra.mu.Unlock()
	before := peer.dials.Load()
	cancelCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := session.PgConn().CancelRequest(cancelCtx); err != nil {
		t.Fatalf("completed connection request prevented cancellation delivery: %v", err)
	}
	if peer.cancelRequests.Load() != 1 || peer.dials.Load() != before+1 ||
		peer.authenticated.Load() != 2 || acquisitions.Load() != 1 {
		t.Fatal("cancellation was not delivered through a separate TLS connection without reauthentication")
	}
	cancel()
	if err := session.PgConn().CancelRequest(cancelCtx); !errors.Is(err, context.Canceled) ||
		peer.dials.Load() != before+1 {
		t.Fatal("cancellation delivery ignored its own canceled request")
	}
	var value int
	if err := session.QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
		t.Fatalf("cancellation closed the established session: %v", err)
	}
}

func TestEntraQueryCancellationPreservesSession(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	token, _ := acquireEntraTestToken(t, cfg)
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	openCtx, cancelOpen := context.WithCancel(context.Background())
	defer cancelOpen()
	session, err := root.Server.OpenSession(openCtx, "", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close(context.Background())
	cancelOpen()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := session.Exec(ctx, "SELECT pg_sleep(60)")
		result <- err
	}()
	select {
	case <-peer.queryStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("query did not reach its execution wait")
	}
	cancel()
	select {
	case err := <-result:
		if !pgmo.IsQueryCanceled(err) || session.IsClosed() || peer.cancelRequests.Load() != 1 {
			t.Fatalf("query cancellation did not preserve the session with SQLSTATE 57014: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("query cancellation did not reach the server")
	}
	var value int
	if err := session.QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
		t.Fatalf("session was not usable after query cancellation: %v", err)
	}
}

func TestEntraTLSFailureSendsNoCredential(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, false)
	token := &EntraToken{value: "nonfunctional-synthetic-credential", expires: time.Now().Add(time.Hour), config: cfg}
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if err == nil || root != nil {
		t.Fatal("untrusted TLS peer connected")
	}
	if !strings.Contains(err.Error(), "try Connect again") || strings.Contains(err.Error(), "disconnect") {
		t.Fatalf("initial TLS failure did not direct a fresh Connect: %v", err)
	}
	if peer.authenticated.Load() != 0 || token.value != "" {
		t.Fatal("TLS failure sent or retained a credential")
	}
}

func TestEntraConstructorFailureClosesPool(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	peer.version = "140000"
	token := &EntraToken{value: "nonfunctional-synthetic-credential", expires: time.Now().Add(time.Hour), config: cfg}
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if root != nil || err == nil || !strings.Contains(err.Error(), "PostgreSQL 14") {
		t.Fatalf("unsupported constructor result: %v", err)
	}
	if !strings.Contains(err.Error(), "try Connect again") || strings.Contains(err.Error(), "disconnect") {
		t.Fatalf("initial constructor failure did not direct a fresh Connect: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for peer.closed.Load() != peer.dials.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if peer.closed.Load() != peer.dials.Load() {
		t.Fatal("constructor failure left pool connections open")
	}
	if strings.Contains(fmt.Sprintf("%v %#v", token, token), "nonfunctional-synthetic-credential") {
		t.Fatal("opaque token formatting exposed its value")
	}
}

func TestEntraServerAuthenticationRejectionGuidance(t *testing.T) {
	for _, child := range []bool{false, true} {
		name := "initial"
		if child {
			name = "child"
		}
		t.Run(name, func(t *testing.T) {
			cfg, err := ValidateEntra(entraTestDraft(t))
			if err != nil {
				t.Fatal(err)
			}
			newEntraTestPeer(t, cfg, true)
			const rejected = "nonfunctional-rejected-credential"
			token := &EntraToken{value: "nonfunctional-synthetic-credential", expires: time.Now().Add(time.Hour), config: cfg}
			var sc *ServerConn
			if child {
				root, connectErr := ConnectEntra(context.Background(), cfg, token, RoleQuery)
				if connectErr != nil {
					t.Fatal(connectErr)
				}
				defer root.Close()
				root.entra.mu.Lock()
				root.entra.value = rejected
				root.entra.mu.Unlock()
				opts := root.Opts
				opts.Database = "auth-rejected"
				sc, err = ConnectChild(context.Background(), root, opts, RoleQuery)
				if !root.EntraActive() {
					t.Fatal("server rejection invalidated the existing workspace")
				}
			} else {
				token.value = rejected
				sc, err = ConnectEntra(context.Background(), cfg, token, RoleQuery)
			}
			if sc != nil {
				sc.Close()
				t.Fatal("server rejection unexpectedly connected")
			}
			if err == nil {
				t.Fatal("server rejection was not reported")
			}
			text := err.Error()
			if !strings.Contains(text, "28P01") || !strings.Contains(text, "synthetic credential rejected") ||
				strings.Contains(text, rejected) || strings.Contains(text, "expired") {
				t.Fatalf("server rejection lost its sanitized reason or claimed expiry: %v", err)
			}
			if child {
				if !strings.Contains(text, "disconnect and connect again") || strings.Contains(text, "try Connect again") {
					t.Fatalf("workspace rejection did not direct root recovery: %v", err)
				}
			} else if !strings.Contains(text, "try Connect again") || strings.Contains(text, "disconnect") {
				t.Fatalf("initial rejection directed recovery of a nonexistent workspace: %v", err)
			}
			if token.value != "" {
				t.Fatal("server rejection left the acquisition token reusable")
			}
		})
	}
}

func TestEntraEstablishedPhysicalAuthenticationRejectionGuidance(t *testing.T) {
	for _, path := range []string{"dedicated session", "replacement", "extra pool"} {
		t.Run(path, func(t *testing.T) {
			cfg, err := ValidateEntra(entraTestDraft(t))
			if err != nil {
				t.Fatal(err)
			}
			peer := newEntraTestPeer(t, cfg, true)
			const rejected = "nonfunctional-rejected-credential"
			peer.authError = &pgproto3.ErrorResponse{
				Severity: "FATAL", Code: "28P01",
				Message: "synthetic credential rejected: " + rejected,
				Detail:  rejected, Hint: rejected, Where: rejected, InternalQuery: rejected,
			}
			onPgError := cfg.pool.ConnConfig.OnPgError
			var handled atomic.Int32
			cfg.pool.ConnConfig.OnPgError = func(conn *pgconn.PgConn, err *pgconn.PgError) bool {
				handled.Add(1)
				if strings.Contains(err.Message+err.Detail+err.Hint+err.Where+err.InternalQuery, rejected) {
					t.Error("configured error handler observed its credential")
				}
				return onPgError == nil || onPgError(conn, err)
			}
			token, acquisitions := acquireEntraTestToken(t, cfg)
			root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			root.entra.mu.Lock()
			root.entra.value = rejected
			root.entra.mu.Unlock()
			switch path {
			case "dedicated session":
				session, openErr := root.Server.OpenSession(context.Background(), "", pgmo.SessionHandlers{})
				if session != nil {
					_ = session.Close(context.Background())
				}
				err = openErr
			case "replacement":
				root.Server.Pool().Reset()
				var value int
				err = root.Server.Pool().QueryRow(context.Background(), "SELECT 1").Scan(&value)
			case "extra pool":
				var value int
				err = root.Server.DatabaseQuerier("auth-rejected").QueryRow(context.Background(), "SELECT 1").Scan(&value)
			}
			if err == nil || !strings.Contains(err.Error(), "28P01") ||
				!strings.Contains(err.Error(), "synthetic credential rejected") {
				t.Fatalf("physical authentication failure lost its server reason: %v", err)
			}
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || handled.Load() != 1 {
				t.Fatal("physical authentication error lost its structured fields or configured handler")
			}
			if strings.Contains(err.Error()+pgErr.Detail+pgErr.Hint+pgErr.Where+pgErr.InternalQuery, rejected) {
				t.Fatal("physical authentication error exposed its credential")
			}
			if !strings.Contains(err.Error(), "disconnect and connect again from the server root") {
				t.Fatalf("physical authentication rejection did not direct root recovery: %v", err)
			}
			if strings.Contains(err.Error(), "try Connect again") || strings.Contains(err.Error(), "expired") {
				t.Fatalf("workspace rejection was treated as initial Connect failure or proven expiry: %v", err)
			}
			if !root.EntraActive() || acquisitions.Load() != 1 || peer.authenticated.Load() != 1 {
				t.Fatal("authentication rejection invalidated the owner, signed in again or unexpectedly connected")
			}
		})
	}
}

func TestValidateEntraExplicitCAWithSafelyEncodedPath(t *testing.T) {
	draft := entraTestDraft(t)
	cfg, err := ValidateEntra(draft)
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	draft.Connection.SSLRootCert = filepath.Join(t.TempDir(), "selected CA ' trusted.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.cert.Certificate[0]})
	if err := os.WriteFile(draft.Connection.SSLRootCert, cert, 0o600); err != nil {
		t.Fatal(err)
	}
	validated, err := ValidateEntra(draft)
	if err != nil {
		t.Fatal(err)
	}
	if !validated.pool.ConnConfig.TLSConfig.RootCAs.Equal(cfg.pool.ConnConfig.TLSConfig.RootCAs) {
		t.Fatal("selected CA path was not safely decoded and used")
	}
}

func TestEntraInitialCutoffAndSingleUseToken(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	token := &EntraToken{value: "nonfunctional-synthetic-credential", expires: time.Now().Add(59 * time.Second), config: cfg}
	if root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery); root != nil || err == nil ||
		!strings.Contains(err.Error(), "try Connect again") || strings.Contains(err.Error(), "disconnect") {
		t.Fatalf("initial cutoff did not allow retrying Connect: %v", err)
	}
	if token.value != "" {
		t.Fatal("failed initial connection retained a reusable token")
	}
	if peer.dials.Load() != 0 || peer.authenticated.Load() != 0 {
		t.Fatal("already-short initial token reached a physical dial")
	}
	if _, err := ConnectEntra(context.Background(), cfg, token, RoleQuery); err == nil {
		t.Fatal("consumed token was reusable")
	}
}

func TestEntraCutoffRecheckedAfterDNSAtExactBoundary(t *testing.T) {
	for _, remaining := range []time.Duration{time.Minute - time.Nanosecond, time.Minute, time.Minute + time.Nanosecond} {
		t.Run(remaining.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg, err := ValidateEntra(entraTestDraft(t))
				if err != nil {
					t.Fatal(err)
				}
				peer := newEntraTestPeer(t, cfg, true)
				token, acquisitions := acquireEntraTestToken(t, cfg)
				owner, err := newEntraOwner(cfg, token)
				if err != nil {
					t.Fatal(err)
				}
				defer owner.invalidate()
				cc := cfg.pool.ConnConfig.Copy()
				if err := owner.beforeConnect(context.Background(), cc); err != nil {
					t.Fatal(err)
				}
				lookup := cc.LookupFunc
				cc.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
					addresses, err := lookup(ctx, host)
					owner.mu.Lock()
					owner.expires = time.Now().Add(remaining)
					owner.mu.Unlock()
					return addresses, err
				}
				conn, err := pgx.ConnectConfig(context.Background(), cc)
				if remaining < time.Minute {
					if conn != nil {
						_ = conn.Close(context.Background())
						t.Fatal("late DNS result bypassed the physical cutoff")
					}
					if err == nil || !strings.Contains(err.Error(), entraSignInRequired) || peer.authenticated.Load() != 0 {
						t.Fatalf("below-cutoff connection sent a credential or lost its recovery error: %v", err)
					}
				} else {
					if err != nil {
						t.Fatalf("exactly/above60s physical connection refused: %v", err)
					}
					defer conn.Close(context.Background())
					var value int
					if err := conn.QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
						t.Fatalf("admitted boundary session not usable: %v", err)
					}
					if peer.authenticated.Load() != 1 {
						t.Fatal("boundary session did not authenticate exactly once")
					}
				}
				if acquisitions.Load() != 1 || cfg.pool.ConnConfig.Password != "" {
					t.Fatal("boundary handling reacquired or retained a base credential")
				}
			})
		})
	}
}

func TestEntraPendingDialCancellationIsRequestScoped(t *testing.T) {
	cfg, owner := testEntraOwner(t)
	client, server := net.Pipe()
	defer server.Close()
	cfg.pool.ConnConfig.DialFunc = func(context.Context, string, string) (net.Conn, error) { return client, nil }
	request, cancel := context.WithCancel(context.Background())
	cc := cfg.pool.ConnConfig.Copy()
	if err := owner.beforeConnect(request, cc); err != nil {
		t.Fatal(err)
	}
	conn, err := cc.DialFunc(context.Background(), "tcp", "unused")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cancel()
	_ = server.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := server.Read(make([]byte, 1)); err == nil {
		t.Fatal("canceled physical connection stayed open")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("physical connection was not closed promptly by request cancellation")
	}
	if err := owner.beforeConnect(context.Background(), cfg.pool.ConnConfig.Copy()); err != nil {
		t.Fatal("canceling one physical request invalidated sibling ownership")
	}
}

func TestEntraCanceledAcquireStopsPendingLookup(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	var blockLookup atomic.Bool
	started, stopped := make(chan struct{}), make(chan struct{})
	cfg.pool.ConnConfig.LookupFunc = func(ctx context.Context, _ string) ([]string, error) {
		if blockLookup.Load() {
			close(started)
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		}
		return []string{"127.0.0.1"}, nil
	}
	token, acquisitions := acquireEntraTestToken(t, cfg)
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	blockLookup.Store(true)
	request, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		var value int
		result <- root.Server.DatabaseQuerier("pending-lookup").QueryRow(request, "SELECT 1").Scan(&value)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not reach synthetic DNS lookup")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled acquire lost its request cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled acquire did not release its caller")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("canceled acquire left its DNS lookup running on the detached pool context")
	}
	blockLookup.Store(false)
	var value int
	if err := root.Server.DatabaseQuerier("sibling").QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
		t.Fatalf("canceled DNS lookup affected a sibling request: %v", err)
	}
	if !root.EntraActive() || acquisitions.Load() != 1 || peer.authenticated.Load() != 2 {
		t.Fatal("DNS cancellation invalidated the owner, signed in again or authenticated the canceled request")
	}
}

func TestEntraPendingSessionBoundaryCancellation(t *testing.T) {
	for _, boundary := range []string{"DNS", "dial", "TLS", "authentication"} {
		for _, disconnect := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/root-disconnect=%t", boundary, disconnect), func(t *testing.T) {
				cfg, err := ValidateEntra(entraTestDraft(t))
				if err != nil {
					t.Fatal(err)
				}
				peer := newEntraTestPeer(t, cfg, true)
				var blocking atomic.Bool
				started, release := make(chan struct{}, 1), make(chan struct{})
				var releaseOnce sync.Once
				unblock := func() { releaseOnce.Do(func() { close(release) }) }
				defer unblock()
				pause := func(ctx context.Context) error {
					started <- struct{}{}
					<-ctx.Done()
					return ctx.Err()
				}
				switch boundary {
				case "DNS":
					lookup := cfg.pool.ConnConfig.LookupFunc
					cfg.pool.ConnConfig.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
						if blocking.Load() {
							return nil, pause(ctx)
						}
						return lookup(ctx, host)
					}
				case "dial":
					dial := cfg.pool.ConnConfig.DialFunc
					cfg.pool.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
						if blocking.Load() {
							return nil, pause(ctx)
						}
						return dial(ctx, network, address)
					}
				case "TLS":
					peer.beforeTLS = func() {
						if blocking.Load() {
							started <- struct{}{}
							<-release
						}
					}
				case "authentication":
					peer.pauseDatabase = "pending-boundary"
					started = peer.authStarted
					unblock = func() { peer.releaseOnce.Do(func() { close(peer.authRelease) }) }
					defer unblock()
				}
				token, acquisitions := acquireEntraTestToken(t, cfg)
				root, err := ConnectEntra(context.Background(), cfg, token, RoleExplorer)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				sibling, err := ConnectChild(context.Background(), root, root.Opts, RoleQuery)
				if err != nil {
					t.Fatal(err)
				}
				defer sibling.Close()
				blocking.Store(true)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				result := make(chan error, 1)
				go func() {
					session, err := root.Server.OpenSession(ctx, "pending-boundary", pgmo.SessionHandlers{})
					if session != nil {
						_ = session.Close(context.Background())
					}
					result <- err
				}()
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("pending session did not reach the selected boundary")
				}
				if disconnect {
					root.Close()
				} else {
					cancel()
				}
				select {
				case err := <-result:
					if err == nil {
						t.Fatal("pending session attached after cancellation/disconnect")
					}
				case <-time.After(time.Second):
					t.Fatal("pending physical work did not release its caller")
				}
				unblock()
				blocking.Store(false)
				if acquisitions.Load() != 1 || peer.authenticated.Load() != 2 {
					t.Fatal("canceled session authenticated or reacquired a token")
				}
				if disconnect {
					if root.EntraActive() || sibling.EntraActive() {
						t.Fatal("root disconnect retained active workspace ownership")
					}
				} else {
					for _, sc := range []*ServerConn{root, sibling} {
						var value int
						if !sc.EntraActive() {
							t.Fatal("individual cancellation invalidated an established sibling")
						}
						if err := sc.Server.Pool().QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
							t.Fatalf("established sibling was not usable: %v", err)
						}
					}
				}
				sibling.Close()
				root.Close()
				stopped := make(chan struct{})
				go func() { peer.wg.Wait(); close(stopped) }()
				select {
				case <-stopped:
				case <-time.After(time.Second):
					t.Fatal("synthetic physical connections did not finish bounded cleanup")
				}
			})
		}
	}
}

func TestEntraConcurrentInvalidationAndCredentialRead(t *testing.T) {
	cfg, owner := testEntraOwner(t)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			_ = owner.beforeConnect(context.Background(), cfg.pool.ConnConfig.Copy())
		}
	}()
	go func() {
		defer wg.Done()
		owner.invalidate()
	}()
	wg.Wait()
	if (&ServerConn{Opts: cfg.connection, entra: owner}).EntraActive() {
		t.Fatal("concurrent invalidation left the workspace active")
	}
}

func acquireEntraTestToken(t *testing.T, cfg *EntraConfig) (*EntraToken, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	token, err := acquireEntra(context.Background(), cfg, nil, func(*azidentity.InteractiveBrowserCredentialOptions) (azcore.TokenCredential, error) {
		return entraTestCredential(func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
			calls.Add(1)
			return azcore.AccessToken{Token: "nonfunctional-synthetic-credential", ExpiresOn: time.Now().Add(time.Hour)}, nil
		}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return token, calls
}

func TestEntraPhysicalPathsShareCutoffWithoutAcquisition(t *testing.T) {
	for _, path := range []string{"extra pool", "dedicated session", "replacement", "child"} {
		t.Run(path, func(t *testing.T) {
			cfg, err := ValidateEntra(entraTestDraft(t))
			if err != nil {
				t.Fatal(err)
			}
			peer := newEntraTestPeer(t, cfg, true)
			token, acquisitions := acquireEntraTestToken(t, cfg)
			root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if peer.authenticated.Load() != 1 {
				t.Fatal("root did not establish its first guarded physical connection")
			}
			open := func(database string) error {
				switch path {
				case "extra pool":
					var value int
					return root.Server.DatabaseQuerier(database).QueryRow(context.Background(), "SELECT 1").Scan(&value)
				case "dedicated session":
					session, err := root.Server.OpenSession(context.Background(), database, pgmo.SessionHandlers{})
					if err == nil {
						_ = session.Close(context.Background())
					}
					return err
				case "replacement":
					root.Server.Pool().Reset()
					var value int
					return root.Server.Pool().QueryRow(context.Background(), "SELECT 1").Scan(&value)
				default:
					opts := root.Opts
					opts.Database = database
					child, err := ConnectChild(context.Background(), root, opts, RoleActivityMonitor)
					if err == nil {
						child.Close()
					}
					return err
				}
			}
			if err := open("allowed"); err != nil || peer.authenticated.Load() != 2 {
				t.Fatalf("usable token did not open the requested physical connection: %v", err)
			}
			root.entra.mu.Lock()
			root.entra.expires = time.Now().Add(59 * time.Second)
			root.entra.mu.Unlock()
			before := peer.dials.Load()
			if err := open("blocked"); err == nil || !strings.Contains(err.Error(), entraSignInRequired) {
				t.Fatalf("physical path bypassed the shared cutoff: %v", err)
			}
			if peer.dials.Load() != before || acquisitions.Load() != 1 ||
				root.Server.Pool().Config().ConnConfig.Password != "" || !root.EntraActive() {
				t.Fatal("cutoff dialed, acquired again, retained a base credential, or killed the workspace")
			}
		})
	}
}

func TestEntraCancellationLeavesRootAndSiblingUsable(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	peer.pauseDatabase = "cancel-this"
	token, acquisitions := acquireEntraTestToken(t, cfg)
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	sibling, err := ConnectChild(context.Background(), root, root.Opts, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer sibling.Close()
	request, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	opts := root.Opts
	opts.Database = peer.pauseDatabase
	go func() {
		child, err := ConnectChild(request, root, opts, RoleActivityMonitor)
		if child != nil {
			child.Close()
		}
		result <- err
	}()
	select {
	case <-peer.authStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("child did not reach the pending authentication handshake")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("canceled child attached")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child cancellation did not abort its physical connection")
	}
	peer.releaseOnce.Do(func() { close(peer.authRelease) })
	for _, sc := range []*ServerConn{root, sibling} {
		var value int
		if !sc.EntraActive() || sc.WorkspaceKey() != root.WorkspaceKey() {
			t.Fatal("individual request cancellation invalidated root/sibling ownership")
		}
		if err := sc.Server.Pool().QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
			t.Fatalf("root/sibling session was canceled: %v", err)
		}
	}
	if acquisitions.Load() != 1 || peer.authenticated.Load() != 2 {
		t.Fatal("individual cancellation acquired again or completed the canceled handshake")
	}
}

func TestEntraFabricRejectsOtherDatabasesOnEveryPath(t *testing.T) {
	draft := entraTestDraft(t)
	draft.Connection.Host = "example.region.daily.horizondb.fabric.microsoft.com"
	draft.TokenScope = "https://fabric.example/.default"
	cfg, err := ValidateEntra(draft)
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	token, acquisitions := acquireEntraTestToken(t, cfg)
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	session, err := root.Server.OpenSession(context.Background(), "postgres", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	_ = session.Close(context.Background())
	before := peer.dials.Load()
	opts := root.Opts
	opts.Database = "other"
	if child, err := ConnectChild(context.Background(), root, opts, RoleQuery); child != nil || err == nil {
		if child != nil {
			child.Close()
		}
		t.Fatal("Fabric child accepted another database")
	}
	if session, err := root.Server.OpenSession(context.Background(), "other", pgmo.SessionHandlers{}); session != nil || err == nil {
		if session != nil {
			_ = session.Close(context.Background())
		}
		t.Fatal("Fabric dedicated session accepted another database")
	}
	var value int
	if err := root.Server.DatabaseQuerier("other").QueryRow(context.Background(), "SELECT 1").Scan(&value); err == nil {
		t.Fatal("Fabric extra pool accepted another database")
	}
	if peer.dials.Load() != before || acquisitions.Load() != 1 || !root.EntraActive() {
		t.Fatal("Fabric policy dialed another database, acquired again, or invalidated postgres")
	}
}

func TestEntraReadRetriesRemainBoundedAndWritesAreNotReplayed(t *testing.T) {
	for _, tc := range []struct {
		name         string
		failures     int32
		readFailure  string
		writeFailure string
		wantReadOK   bool
	}{
		{"transient server failure", 2, "server", "server", true},
		{"persistent server failure", 100, "server", "server", false},
		{"transient connection loss", 2, "disconnect", "disconnect", true},
		{"persistent connection loss", 100, "disconnect", "disconnect", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := ValidateEntra(entraTestDraft(t))
			if err != nil {
				t.Fatal(err)
			}
			peer := newEntraTestPeer(t, cfg, true)
			peer.readFailures, peer.readFailure, peer.writeFailure = tc.failures, tc.readFailure, tc.writeFailure
			token, acquisitions := acquireEntraTestToken(t, cfg)
			root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			database := root.Server.DatabaseRef("synthetic_target")
			size, err := database.Size(context.Background())
			if (err == nil) != tc.wantReadOK || tc.wantReadOK && size != 1 {
				t.Fatalf("idempotent read outcome: size=%d error=%v", size, err)
			}
			if peer.readAttempts.Load() != 3 {
				t.Fatalf("idempotent read made %d attempts, expected existing limit of three", peer.readAttempts.Load())
			}
			if tc.readFailure == "disconnect" && peer.authenticated.Load() < 3 {
				t.Fatal("read retry did not replace lost physical connections with the same owner")
			}
			err = database.SetComment(context.Background(), "synthetic comment")
			if err == nil || !pgmo.IsRetryable(err) || peer.writeAttempts.Load() != 1 || database.Comment != "" {
				t.Fatalf("ambiguous/retryable write was replayed or reported applied: attempts=%d error=%v", peer.writeAttempts.Load(), err)
			}
			if acquisitions.Load() != 1 || !root.EntraActive() {
				t.Fatal("existing retry policy acquired a new credential or invalidated the owner")
			}
		})
	}
}

func TestEntraExpiryLeavesEstablishedSessionsUsable(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t))
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	token, acquisitions := acquireEntraTestToken(t, cfg)
	root, err := ConnectEntra(context.Background(), cfg, token, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dedicated, err := root.Server.OpenSession(context.Background(), "", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer dedicated.Close(context.Background())
	child, err := ConnectChild(context.Background(), root, root.Opts, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	before := peer.authenticated.Load()
	root.entra.mu.Lock()
	root.entra.expires = time.Now().Add(-time.Second)
	root.entra.mu.Unlock()
	for _, connection := range []pgmo.Querier{root.Server.Pool(), dedicated, child.Server.Pool()} {
		var value int
		if err := connection.QueryRow(context.Background(), "SELECT 1").Scan(&value); err != nil || value != 1 {
			t.Fatalf("expiry deliberately closed an established session: %v", err)
		}
	}
	if session, err := root.Server.OpenSession(context.Background(), "", pgmo.SessionHandlers{}); session != nil || err == nil ||
		!strings.Contains(err.Error(), entraSignInRequired) {
		if session != nil {
			_ = session.Close(context.Background())
		}
		t.Fatalf("expired owner allowed a new physical session: %v", err)
	}
	if !root.EntraActive() || !child.EntraActive() || root.Server.Context().Err() != nil ||
		peer.authenticated.Load() != before || acquisitions.Load() != 1 {
		t.Fatal("expiry killed ownership, created a physical connection, or acquired another token")
	}
}
