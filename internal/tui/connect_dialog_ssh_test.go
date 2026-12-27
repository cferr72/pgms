package tui

import (
	"testing"

	"github.com/radix29/pgms/internal/config"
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
