package tui

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"golang.org/x/crypto/ssh"
)

// TestConnectDialogSSHTabRoundTrips: a saved SSH connection fills the SSH
// Tunnel tab, its remembered secret included (masked), and the form gives
// the same route back; untick Use SSH tunnel and the connection is direct.
// Entra has no SSH tab.
func TestConnectDialogSSHTabRoundTrips(t *testing.T) {
	saved := config.Connection{
		Host: "postgres", Port: 5432, Database: "testdb", User: "test", Password: "dbpw", RememberPassword: true,
		SSH: config.SSHTunnel{Host: "127.0.0.1", Port: 2222, User: "sshuser", Auth: config.SSHAuthPassword, Secret: "sshpw", RememberSecret: true},
	}
	_, d := newConnectApp(t, saved)
	d.Show()
	defer d.Hide()
	d.PreFill(&saved)

	if n := tabCount(d); n != 3 {
		t.Fatalf("%d tabs, want Connection Properties, Connection String and SSH Tunnel", n)
	}
	d.ssh.fSecret.SelectAll()
	if d.ssh.fSecret.CanCopy() || d.ssh.fSecret.Value() != "sshpw" {
		t.Errorf("SSH secret field = %q (copyable %v), want the saved secret, masked", d.ssh.fSecret.Value(), d.ssh.fSecret.CanCopy())
	}
	got, err := d.currentOptions()
	if err != nil {
		t.Fatal(err)
	}
	if got.SSH != saved.SSH || got.Password != "dbpw" {
		t.Errorf("currentOptions SSH = %+v, want %+v", got.SSH, saved.SSH)
	}

	d.ssh.cbUse.SetChecked(false)
	if got, _ := d.currentOptions(); got.UsesSSH() {
		t.Errorf("Use SSH tunnel unticked, still routed via %s", got.SSH.Endpoint())
	}

	d.ssh.cbUse.SetChecked(true)
	d.ssh.fPort.SetValue("99999")
	if _, err := d.currentOptions(); err == nil {
		t.Error("an SSH port of 99999 was accepted")
	}

	d.setAuthentication(config.AuthEntraMFA)
	if n := tabCount(d); n != 1 {
		t.Errorf("Entra shows %d tabs, want its properties alone", n)
	}
}

// tabCount is how many tabs the right pane lays out.
func tabCount(d *ConnectDialog) int {
	d.layoutFields()
	n := 0
	for _, row := range d.tabs.Segments() {
		n += len(row)
	}
	return n
}

// A right-click on an SSH Tunnel field focuses it for the Cut/Copy/Paste
// menu, as one on the properties page does.
func TestConnectDialogSSHFieldTakesClipboardFocus(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	defer d.Hide()
	d.setTab(connectTabSSH)
	d.Draw(a.screen)
	f := d.ssh.fHost
	if !d.FocusClipboardTargetAt(f.InputX()+1, f.Bounds().Y) || d.FocusedClipboardTarget() == nil || !f.Focused() {
		t.Error("a right-click on SSH Host did not focus it")
	}
}

// A History row names its SSH bastion within the budget, so entries for one
// address, direct and through two bastions, differ, and the user is whole.
func TestMatchLabelTellsBastionsApart(t *testing.T) {
	long := strings.Repeat("h", 40)
	for _, base := range []config.Connection{
		{Host: "db", User: "app"},
		{Host: "postgres", Database: "testdb", User: "test"},
		{Host: long, Port: 5433, Database: long, User: "alice"},
	} {
		seen := map[string]string{}
		for _, bastion := range []string{"", "eu-bastion.example.com", "us-bastion.example.com", "192.168.178.97", "192.168.178.98"} {
			c := base
			c.SSH.Host = bastion
			got := matchLabel(c)
			if w := core.DisplayWidth(got); w > historyLabelWidth {
				t.Errorf("%q is %d columns, budget %d", got, w, historyLabelWidth)
			}
			if prev, dup := seen[got]; dup {
				t.Errorf("bastions %q and %q share the row %q", prev, bastion, got)
			}
			if !strings.Contains(got+" ", " "+c.User+" ") {
				t.Errorf("%q cut the user", got)
			}
			seen[got] = bastion
			if bastion == "" {
				continue
			}
			for _, auth := range []config.SSHAuth{config.SSHAuthKey, config.SSHAuthAgent} {
				c.SSH.Auth = auth
				got := matchLabel(c)
				if w := core.DisplayWidth(got); w > historyLabelWidth || !strings.Contains(got, " "+c.User+" ") {
					t.Errorf("%q is %d columns, budget %d, with its user", got, w, historyLabelWidth)
				}
				if prev, dup := seen[got]; dup {
					t.Errorf("%s by %s and %q share the row %q", bastion, auth, prev, got)
				}
				seen[got] = bastion + " by " + string(auth)
			}
			t.Logf("%q", got)
		}
	}
	named := config.Connection{Host: long, Port: 5415, Database: long, User: "radu", Profile: "a-long-profile-name"}
	named.SSH.Host = "bastion"
	if got := matchLabel(named); core.DisplayWidth(got) > historyLabelWidth || !strings.HasSuffix(got, " radu") {
		t.Errorf("named row %q, want it in the budget with its user", got)
	}
}

// While the Unknown SSH Host Key prompt waits, the status bar says so rather
// than reporting a connection error; an unasked one is still an error.
func TestHostKeyPromptIsNotAConnectionError(t *testing.T) {
	a, d := newConnectApp(t)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	unknown := &db.UnknownHostKeyError{Address: "bastion:22", Key: key}

	a.reportConnectError("db", unknown, false)
	if !strings.HasPrefix(a.statusText, "Connection error") {
		t.Errorf("status with no prompt = %q, want the error", a.statusText)
	}
	d.Show()
	defer d.Hide()
	d.askHostKey(unknown, config.Connection{})
	a.reportConnectError("db", unknown, false)
	if !strings.HasPrefix(a.statusText, "Waiting for an answer") {
		t.Errorf("status under the prompt = %q", a.statusText)
	}
}
