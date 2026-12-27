package config

import (
	"os"
	"strings"
	"testing"
)

// TestSSHRouteRoundTripsSealed: an SSH connection's route comes back from
// config.json with its remembered secret, which is sealed on disk, and an
// edit pointing the entry at another bastion opens neither the secret nor
// the database password.
func TestSSHRouteRoundTripsSealed(t *testing.T) {
	scratchConfigDir(t)
	conn := Connection{
		Host: "db.internal", User: "app", Password: "dbpw", RememberPassword: true,
		SSH: SSHTunnel{Host: "bastion", Port: 2222, User: "jump", Auth: SSHAuthPassword, Secret: "sshpw", RememberSecret: true},
	}
	cfg := &Config{}
	cfg.AddOrUpdate(conn)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(configPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sshpw") || strings.Contains(string(data), "dbpw") {
		t.Fatalf("a secret is in plaintext on disk:\n%s", data)
	}
	got := Load().Connections
	if len(got) != 1 || got[0].SSH.Secret != "sshpw" || got[0].Password != "dbpw" || got[0].SSH.Port != 2222 {
		t.Fatalf("loaded %+v, want the route and both secrets back", got)
	}
	if name := got[0].Name; !strings.HasSuffix(name, " via jump@bastion:2222 (password)") {
		t.Errorf("Name = %q, want the route and its auth in it", name)
	}
	keyed := conn
	keyed.SSH.Auth, keyed.SSH.KeyFile = SSHAuthKey, "id"
	if conn.GeneratedName() == keyed.GeneratedName() {
		t.Errorf("a password and a key route to one bastion share the name %q", conn.GeneratedName())
	}

	retargeted := strings.Replace(string(data), `"bastion"`, `"evil"`, 1)
	if err := os.WriteFile(configPath(), []byte(retargeted), 0o600); err != nil {
		t.Fatal(err)
	}
	got = Load().Connections
	if got[0].SSH.Secret != "" || got[0].Password != "" || !got[0].SSH.SecretUnreadable() || !got[0].PasswordUnreadable() {
		t.Errorf("after retargeting the bastion: %+v, want both secrets unreadable", got[0])
	}

	// Not remembered: the route is kept, the secret is not.
	conn.SSH.RememberSecret = false
	cfg = &Config{}
	cfg.AddOrUpdate(conn)
	if s := cfg.Connections[0].SSH.Secret; s != "" {
		t.Errorf("unremembered SSH secret stored: %q", s)
	}
}

func TestValidateSSH(t *testing.T) {
	ok := Connection{Host: "db", SSH: SSHTunnel{Host: "b", User: "u", Auth: SSHAuthPassword}}
	if err := ValidateSSH(ok); err != nil {
		t.Fatalf("ValidateSSH(%+v) = %v", ok, err)
	}
	for name, edit := range map[string]func(*Connection){
		"no db host":  func(c *Connection) { c.Host = "" },
		"host list":   func(c *Connection) { c.Host = "a,b" },
		"socket dir":  func(c *Connection) { c.Host = "/var/run/postgresql" },
		"service":     func(c *Connection) { c.Service = "prod" },
		"no ssh user": func(c *Connection) { c.SSH.User = "" },
		"key no file": func(c *Connection) { c.SSH.Auth = SSHAuthKey },
		"bad auth":    func(c *Connection) { c.SSH.Auth = "otp" },
	} {
		c := ok
		edit(&c)
		if ValidateSSH(c) == nil {
			t.Errorf("%s: ValidateSSH accepted %+v", name, c)
		}
	}
}

func TestSSHAddress(t *testing.T) {
	for _, c := range []struct {
		host string
		port int
		want string
	}{
		{"b", 0, "b"}, {"b", 22, "b"}, {"b", 2222, "b:2222"},
		{"fe80::1", 0, "fe80::1"}, {"fe80::1", 2222, "[fe80::1]:2222"},
	} {
		if got := (SSHTunnel{Host: c.host, Port: c.port}).Address(); got != c.want {
			t.Errorf("Address of %s port %d = %q, want %q", c.host, c.port, got, c.want)
		}
	}
}
