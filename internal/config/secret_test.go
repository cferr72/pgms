package config

import (
	"strings"
	"testing"

	"github.com/radix29/gokit/secret"
	"github.com/radix29/pgmo"
)

// testConn is a saved connection with pwd as its password; its identity is the
// AAD.
func testConn(pwd string) Connection {
	return Connection{
		Name: "prod", Host: "pg-prod", Port: 5432, Database: "app",
		User: "alice", Password: pwd, Service: "prod",
		SSLMode: pgmo.SSLModeVerifyFull, SSLRootCert: "/etc/ssl/certs/ca.pem",
	}
}

func TestEncryptDecryptPasswordRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}

	cases := []string{"s3cr3t!", "with spaces and 'quotes'", "unicode: пароль 密码"}
	for _, plaintext := range cases {
		c := testConn(plaintext)
		enc, err := encryptPassword(key, c)
		if err != nil {
			t.Fatalf("encryptPassword(%q): %v", plaintext, err)
		}
		if enc == plaintext {
			t.Errorf("encryptPassword(%q) returned the plaintext unchanged", plaintext)
		}
		c.Password = enc
		got, ok := decryptPassword(key, c)
		if !ok || got != plaintext {
			t.Errorf("decryptPassword(encryptPassword(%q)) = (%q, %v), want (%q, true)",
				plaintext, got, ok, plaintext)
		}
	}
}

func TestEncryptEmptyPassword(t *testing.T) {
	key := make([]byte, 32)
	enc, err := encryptPassword(key, testConn(""))
	if err != nil {
		t.Fatalf("encryptPassword(\"\"): %v", err)
	}
	if enc != "" {
		t.Errorf("encryptPassword(\"\") = %q, want \"\"", enc)
	}
}

func TestDecryptEmptyString(t *testing.T) {
	key := make([]byte, 32)
	// An empty stored password is not a failed open: ok is true, so Save
	// re-seals normally.
	got, ok := decryptPassword(key, testConn(""))
	if !ok || got != "" {
		t.Errorf("decryptPassword(key, \"\") = (%q, %v), want (\"\", true)", got, ok)
	}
}

func TestDecryptGarbageReturnsEmpty(t *testing.T) {
	key := make([]byte, 32)
	cases := []string{"not base64!!", "aGVsbG8=", "AAAA", aadPrefix + "not base64!!", aadPrefix + "AAAA", aadPrefix}
	for _, garbage := range cases {
		got, ok := decryptPassword(key, testConn(garbage))
		if ok || got != "" {
			t.Errorf("decryptPassword(key, %q) = (%q, %v), want (\"\", false) — garbage should fail closed and report it",
				garbage, got, ok)
		}
	}
}

func TestDecryptWithWrongKeyReturnsEmpty(t *testing.T) {
	key1 := make([]byte, 32)
	key2 := make([]byte, 32)
	for i := range key2 {
		key2[i] = 0xFF
	}

	c := testConn("s3cr3t!")
	enc, err := encryptPassword(key1, c)
	if err != nil {
		t.Fatalf("encryptPassword: %v", err)
	}
	c.Password = enc
	got, ok := decryptPassword(key2, c)
	if ok || got != "" {
		t.Errorf("decryptPassword with wrong key = (%q, %v), want (\"\", false) (GCM auth should fail)", got, ok)
	}
}

// A sealed password must not open under a different connection identity;
// otherwise someone with write access to config.json could move it onto an
// entry aimed at their own host.
func TestPasswordCiphertextIsBoundToItsConnection(t *testing.T) {
	key := make([]byte, 32)
	orig := testConn("s3cr3t!")
	enc, err := encryptPassword(key, orig)
	if err != nil {
		t.Fatalf("encryptPassword: %v", err)
	}

	for _, c := range []struct {
		label  string
		mutate func(Connection) Connection
	}{
		{"retargeted host", func(c Connection) Connection { c.Host = "attacker-host"; return c }},
		{"different user", func(c Connection) Connection { c.User = "other"; return c }},
		{"different port", func(c Connection) Connection { c.Port = 15432; return c }},
		// A service entry can supply the host, port and user.
		{"different service", func(c Connection) Connection { c.Service = "attacker"; return c }},
		{"service dropped", func(c Connection) Connection { c.Service = ""; return c }},
		// TLS settings: changing either downgrades the connection.
		{"TLS turned off", func(c Connection) Connection { c.SSLMode = pgmo.SSLModeDisable; return c }},
		{"TLS left to the chain", func(c Connection) Connection { c.SSLMode = ""; return c }},
		{"another CA", func(c Connection) Connection { c.SSLRootCert = "/tmp/attacker-ca.pem"; return c }},
		{"extra properties", func(c Connection) Connection { c.ExtraProperties = "search_path=attacker"; return c }},
	} {
		t.Run(c.label, func(t *testing.T) {
			moved := c.mutate(orig)
			moved.Password = enc
			got, ok := decryptPassword(key, moved)
			if ok || got != "" {
				t.Errorf("decryptPassword after %s = (%q, %v), want (\"\", false) — the ciphertext was not bound to its connection",
					c.label, got, ok)
			}
		})
	}
}

// Renaming a connection or pointing it at another database on the same server
// is an ordinary edit; neither is in the AAD, so the password survives both.
// So does Remember Password and a profile name.
func TestPasswordSurvivesNameAndDatabaseEdits(t *testing.T) {
	key := make([]byte, 32)
	orig := testConn("s3cr3t!")
	enc, err := encryptPassword(key, orig)
	if err != nil {
		t.Fatalf("encryptPassword: %v", err)
	}

	edited := orig
	edited.Name = "production (renamed)"
	edited.Database = "reporting"
	edited.RememberPassword = !edited.RememberPassword
	edited.Profile, edited.MaxAllow = "prod", AllowRead
	edited.Password = enc
	got, ok := decryptPassword(key, edited)
	if !ok || got != "s3cr3t!" {
		t.Errorf("decryptPassword after a rename/database edit = (%q, %v), want (%q, true)", got, ok, "s3cr3t!")
	}
}

// Only aadPrefix opens: pgms has no earlier format, and an unprefixed value
// (gossms's pre-binding format, or a hand-pasted blob) carries no AAD, so it
// could be transplanted onto an entry pointing elsewhere. The ciphertext of a
// valid current value with its prefix stripped must not open either.
func TestUnprefixedPasswordNeverOpens(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i * 3)
	}
	unbound, err := sealWithForTest(key, "", nil, "s3cr3t")
	if err != nil {
		t.Fatal(err)
	}
	c := testConn("s3cr3t")
	bound, err := encryptPassword(key, c)
	if err != nil {
		t.Fatal(err)
	}
	for label, stored := range map[string]string{
		"no AAD, no prefix":   unbound,
		"bound, prefix cut":   strings.TrimPrefix(bound, aadPrefix),
		"no AAD, with prefix": aadPrefix + unbound,
		"gossms v4 prefix":    "v4:" + strings.TrimPrefix(bound, aadPrefix),
	} {
		c.Password = stored
		if got, ok := decryptPassword(key, c); ok || got != "" {
			t.Errorf("%s: decryptPassword = (%q, %v), want (\"\", false)", label, got, ok)
		}
	}
}

// sealWithForTest produces prefix + base64(nonce||ciphertext) sealed under aad.
func sealWithForTest(key []byte, prefix string, aad []byte, plaintext string) (string, error) {
	sealed, err := secret.Seal(key, plaintext, aad)
	return prefix + sealed, err
}
