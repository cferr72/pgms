package config

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
)

// SSHAuth is how pgMS signs in to an SSH bastion.
type SSHAuth string

const (
	SSHAuthPassword SSHAuth = "password"
	SSHAuthKey      SSHAuth = "key"
	SSHAuthAgent    SSHAuth = "agent"
)

// DefaultSSHPort is the port a zero SSHTunnel.Port dials.
const DefaultSSHPort = 22

// SSHTunnel is a connection's route through an SSH bastion: every
// PostgreSQL dial of the connection is a TCP channel the bastion opens to
// Host and Port of the Connection (internal/db/ssh.go). The zero value is no
// tunnel. Comparable: the whole value keys a shared SSH session.
type SSHTunnel struct {
	Host string  `json:"host"`
	Port int     `json:"port,omitempty"`
	User string  `json:"user"`
	Auth SSHAuth `json:"auth"`
	// KeyFile is the OpenSSH private key for SSHAuthKey; "~/" is the home
	// directory.
	KeyFile string `json:"key_file,omitempty"`
	// Secret is the SSH password (SSHAuthPassword) or the key's passphrase
	// (SSHAuthKey): plaintext in memory, sealed on disk (secret.go), written
	// only when RememberSecret is set.
	Secret         string `json:"secret,omitempty"`
	RememberSecret bool   `json:"remember_secret,omitempty"`

	// sealed is Secret's ciphertext Load could not open, written back by Save
	// as Connection.sealed is.
	sealed string
}

// UsesSSH reports whether c connects through an SSH bastion.
func (c Connection) UsesSSH() bool { return c.SSH.Host != "" }

// SSHPort is t's port, DefaultSSHPort when unset.
func (t SSHTunnel) SSHPort() int {
	if t.Port == 0 {
		return DefaultSSHPort
	}
	return t.Port
}

// Endpoint is "user@host[:port]", the port left out when it is 22.
func (t SSHTunnel) Endpoint() string {
	return t.User + "@" + t.Address()
}

// Address is "host[:port]", the port left out when it is 22, an IPv6 address
// bracketed before a port.
func (t SSHTunnel) Address() string {
	if p := t.SSHPort(); p != DefaultSSHPort {
		if strings.Contains(t.Host, ":") {
			return net.JoinHostPort(t.Host, strconv.Itoa(p))
		}
		return t.Host + ":" + strconv.Itoa(p)
	}
	return t.Host
}

// RouteKey is Endpoint for a key: one spelling per bastion, the host
// lowercased and the port always there.
func (t SSHTunnel) RouteKey() string {
	return t.User + "@" + strings.ToLower(t.Host) + ":" + strconv.Itoa(t.SSHPort())
}

// SecretUnreadable reports whether Load could not open a saved SSH secret.
func (t SSHTunnel) SecretUnreadable() bool { return t.Secret == "" && t.sealed != "" }

// ValidateSSH checks c's SSH route before anything is dialled. A route is
// one bastion to one database host: a service, a host list or a socket
// directory could name a server the tunnel does not reach.
func ValidateSSH(c Connection) error {
	t := c.SSH
	switch {
	case strings.TrimSpace(t.Host) == "":
		return errors.New("SSH host is empty")
	case strings.TrimSpace(t.User) == "":
		return errors.New("SSH user is empty")
	case t.Port < 0 || t.Port > 65535:
		return fmt.Errorf("SSH port %d must be a number from 1 to 65535", t.Port)
	case strings.TrimSpace(c.Host) == "":
		return errors.New("an SSH tunnel needs the database Host, as the bastion resolves it")
	case strings.Contains(c.Host, ","):
		return errors.New("an SSH tunnel reaches one database host, not a list")
	case IsSocketDir(c.Host):
		return errors.New("an SSH tunnel cannot reach a Unix-domain socket directory")
	case c.Service != "":
		return errors.New("a service is not supported through an SSH tunnel")
	}
	switch t.Auth {
	case SSHAuthPassword, SSHAuthAgent:
	case SSHAuthKey:
		if strings.TrimSpace(t.KeyFile) == "" {
			return errors.New("SSH key file is empty")
		}
	default:
		return fmt.Errorf("unknown SSH authentication %q", t.Auth)
	}
	return nil
}

// sshAAD is the SSH route's part of connectionAAD: the bastion and the SSH
// user decide where the passwords go, so retargeting them must make the
// saved ones fail to open. Empty for a direct connection, whose AAD is the
// one it always had.
func sshAAD(t SSHTunnel) string {
	if t.Host == "" {
		return ""
	}
	return fmt.Sprintf("\x00ssh\x00%s\x00%d\x00%s", t.Host, t.SSHPort(), t.User)
}

// KnownHostsPath is pgMS's own known_hosts, beside config.json: the SSH host
// keys accepted at the Connect dialog's prompt.
func KnownHostsPath() string { return filepath.Join(ConfigDir(), "known_hosts") }
