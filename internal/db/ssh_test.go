package db

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/radix29/pgms/internal/config"
	"golang.org/x/crypto/ssh"
)

// bastion is an in-process SSH server: password "pw" for user "u",
// forwarding direct-tcpip channels to the target asked for, unless refuse.
type bastion struct {
	addr    string
	hostKey ssh.Signer
	// extraKey is a second host key, of another type, when set.
	extraKey atomic.Pointer[ssh.Signer]
	// auth replaces the login's rules when set.
	auth   atomic.Pointer[ssh.ServerConfig]
	ln     net.Listener
	refuse atomic.Bool
	logins atomic.Int32
	conns  chan net.Conn
}

func newBastion(t *testing.T) *bastion {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &bastion{addr: ln.Addr().String(), hostKey: signer, ln: ln, conns: make(chan net.Conn, 16)}
	t.Cleanup(func() { ln.Close() })
	go b.serve()
	return b
}

func (b *bastion) serve() {
	for {
		nc, err := b.ln.Accept()
		if err != nil {
			return
		}
		b.conns <- nc
		go b.handle(nc)
	}
}

func (b *bastion) handle(nc net.Conn) {
	cfg := &ssh.ServerConfig{PasswordCallback: func(m ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if m.User() == "u" && string(pw) == "pw" {
			b.logins.Add(1)
			return nil, nil
		}
		return nil, errors.New("denied")
	}, KeyboardInteractiveCallback: func(ssh.ConnMetadata, ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		// Refused before any prompt, as OpenSSH answers when PAM declines.
		return nil, errors.New("denied")
	}}
	if a := b.auth.Load(); a != nil {
		cfg = &ssh.ServerConfig{PasswordCallback: a.PasswordCallback, PublicKeyCallback: a.PublicKeyCallback,
			KeyboardInteractiveCallback: a.KeyboardInteractiveCallback, MaxAuthTries: a.MaxAuthTries}
	}
	cfg.AddHostKey(b.hostKey)
	if k := b.extraKey.Load(); k != nil {
		cfg.AddHostKey(*k)
	}
	_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		var target struct {
			Host     string
			Port     uint32
			OrigHost string
			OrigPort uint32
		}
		if err := ssh.Unmarshal(nch.ExtraData(), &target); err != nil || b.refuse.Load() {
			nch.Reject(ssh.Prohibited, "administratively prohibited")
			continue
		}
		up, err := net.Dial("tcp", net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port))))
		if err != nil {
			nch.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		ch, creqs, _ := nch.Accept()
		go ssh.DiscardRequests(creqs)
		go func() { io.Copy(ch, up); ch.Close() }()
		go func() { io.Copy(up, ch); up.Close() }()
	}
}

// dropAll closes every SSH connection the bastion accepted.
func (b *bastion) dropAll() {
	for {
		select {
		case c := <-b.conns:
			c.Close()
		default:
			return
		}
	}
}

// echoServer answers each connection with what it reads.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	return ln.Addr().String()
}

func (b *bastion) tunnel(secret string) config.SSHTunnel {
	host, port, _ := net.SplitHostPort(b.addr)
	p, _ := strconv.Atoi(port)
	return config.SSHTunnel{Host: host, Port: p, User: "u", Auth: config.SSHAuthPassword, Secret: secret}
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func echoThrough(t *testing.T, tn *sshTunnel, target string) {
	t.Helper()
	conn, err := tn.dial(ctxT(t), "tcp", target)
	if err != nil {
		t.Fatalf("dial %s: %v", target, err)
	}
	defer conn.Close()
	if got := conn.RemoteAddr().String(); got != target {
		t.Errorf("RemoteAddr = %q, want %q (pgx's cancel request dials it)", got, target)
	}
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo = %q, %v", buf, err)
	}
}

// TestSSHTunnelHostKeyTOFU: an unknown key fails with UnknownHostKeyError
// until TrustHostKey pins it; then the channel carries data and reports the
// database address. A different key for the pinned host is refused with the
// ssh-keygen -R command.
func TestSSHTunnelHostKeyTOFU(t *testing.T) {
	clearLibpqEnv(t)
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b := newBastion(t)
	target := echoServer(t)

	tn := acquireTunnel(b.tunnel("pw"))
	_, err := tn.dial(ctxT(t), "tcp", target)
	unknown, ok := errors.AsType[*UnknownHostKeyError](err)
	if !ok {
		t.Fatalf("first dial = %v, want *UnknownHostKeyError", err)
	}
	if unknown.Fingerprint() != ssh.FingerprintSHA256(b.hostKey.PublicKey()) {
		t.Errorf("fingerprint %s is not the bastion's", unknown.Fingerprint())
	}
	if err := TrustHostKey(unknown); err != nil {
		t.Fatal(err)
	}
	echoThrough(t, tn, target)

	// The same address with another key: the pin is refused.
	tn.release()
	b.dropAll()
	b.ln.Close()
	b2 := newBastionAt(t, b.addr)
	if b2 == nil {
		t.Skip("could not rebind the bastion's port")
	}
	other := acquireTunnel(b2.tunnel("pw"))
	defer other.release()
	_, err = other.dial(ctxT(t), "tcp", target)
	if err == nil || !strings.Contains(err.Error(), "CHANGED") || !strings.Contains(err.Error(), "ssh-keygen -R") {
		t.Fatalf("changed key = %v, want a CHANGED refusal naming ssh-keygen -R", err)
	}
}

// newBastionAt is newBastion on addr, nil when the port cannot be had.
func newBastionAt(t *testing.T, addr string) *bastion {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil
	}
	b := &bastion{addr: addr, hostKey: signer, ln: ln, conns: make(chan net.Conn, 16)}
	t.Cleanup(func() { ln.Close() })
	go b.serve()
	return b
}

// pinned is a bastion whose key is already trusted.
func pinned(t *testing.T) *bastion {
	t.Helper()
	clearLibpqEnv(t)
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b := newBastion(t)
	if err := TrustHostKey(&UnknownHostKeyError{Address: b.addr, Key: b.hostKey.PublicKey()}); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSSHTunnelWrongPassword(t *testing.T) {
	b := pinned(t)
	tn := acquireTunnel(b.tunnel("nope"))
	defer tn.release()
	if _, err := tn.dial(ctxT(t), "tcp", echoServer(t)); !errors.Is(err, ErrSSHAuth) {
		t.Fatalf("dial = %v, want ErrSSHAuth", err)
	}
}

// TestSSHTunnelSharedAndRedialled: one session serves every dial of the same
// settings; another secret gets its own; a dropped session is replaced.
func TestSSHTunnelSharedAndRedialled(t *testing.T) {
	b := pinned(t)
	target := echoServer(t)
	a1, a2 := acquireTunnel(b.tunnel("pw")), acquireTunnel(b.tunnel("pw"))
	defer a1.release()
	defer a2.release()
	if a1 != a2 {
		t.Fatal("the same settings got two tunnels")
	}
	echoThrough(t, a1, target)
	echoThrough(t, a2, target)
	if n := b.logins.Load(); n != 1 {
		t.Errorf("logins = %d, want 1 shared session", n)
	}
	if other := acquireTunnel(b.tunnel("other")); other == a1 {
		t.Error("another secret shared the authenticated session")
	} else {
		other.release()
	}

	old, err := a1.dial(ctxT(t), "tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	b.dropAll()
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-a1.done:
		default:
			if time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			t.Fatal("the dropped session was not noticed")
		}
		break
	}
	if !old.(*tunnelConn).retired() {
		t.Error("a channel of the dropped session is not retired, so the pool would lend it")
	}
	echoThrough(t, a1, target)
	if n := b.logins.Load(); n != 2 {
		t.Errorf("logins = %d, want 2 (a new session after the drop)", n)
	}
}

func TestSSHTunnelForwardingRefused(t *testing.T) {
	b := pinned(t)
	b.refuse.Store(true)
	tn := acquireTunnel(b.tunnel("pw"))
	defer tn.release()
	_, err := tn.dial(ctxT(t), "tcp", echoServer(t))
	if err == nil || !strings.Contains(err.Error(), "AllowTcpForwarding") {
		t.Fatalf("dial = %v, want the forwarding hint", err)
	}
}

// TestSSHConnectSurfacesUnknownHostKey: db.Connect on an SSH route reports
// the unknown host key through pgx's and pgmo's error chain (the Connect
// dialog's prompt depends on it), and never dials the database directly.
func TestSSHConnectSurfacesUnknownHostKey(t *testing.T) {
	clearLibpqEnv(t)
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b := newBastion(t)
	opts := config.Connection{Host: "db.invalid", Port: 5432, User: "u", Database: "d", SSH: b.tunnel("pw")}
	_, err := Connect(ctxT(t), opts, RoleCLI)
	if _, ok := errors.AsType[*UnknownHostKeyError](err); !ok {
		t.Fatalf("Connect = %v, want *UnknownHostKeyError in the chain", err)
	}
	tunnels.Lock()
	n := len(tunnels.m)
	tunnels.Unlock()
	if n != 0 {
		t.Errorf("%d tunnels left open after a failed connect", n)
	}
}

// TestSSHConnectionRefusesTools: an SSH connection never hands its options
// to a client tool, which would connect around the tunnel.
func TestSSHConnectionRefusesTools(t *testing.T) {
	sc := &ServerConn{Opts: config.Connection{Host: "db", SSH: config.SSHTunnel{Host: "b", User: "u", Auth: config.SSHAuthAgent}}}
	if _, err := sc.Options(RoleExplorer); !errors.Is(err, ErrToolsDirectOnly) {
		t.Fatalf("Options = %v, want ErrToolsDirectOnly", err)
	}
}

// A server with several host keys, only one of them known: the known type is
// asked for, though x/crypto prefers ECDSA, and is not reported as changed.
func TestSSHAsksForTheKnownHostKeyType(t *testing.T) {
	clearLibpqEnv(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b := newBastion(t)
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	extra, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	b.extraKey.Store(&extra)
	if err := TrustHostKey(&UnknownHostKeyError{Address: b.addr, Key: b.hostKey.PublicKey()}); err != nil {
		t.Fatal(err)
	}
	c, err := openSSH(ctxT(t), b.tunnel("pw"))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}
