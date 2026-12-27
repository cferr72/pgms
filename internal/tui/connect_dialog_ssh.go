package tui

// The Connect dialog's SSH Tunnel tab: the bastion a connection is reached
// through (config.SSHTunnel, internal/db/ssh.go), and the prompt for an SSH
// host key no known_hosts file holds.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/widgets"
)

// sshAuthMethods are SSH Authentication's rows, top to bottom.
var sshAuthMethods = []config.SSHAuth{config.SSHAuthPassword, config.SSHAuthKey, config.SSHAuthAgent}

func sshAuthLabel(a config.SSHAuth) string {
	switch a {
	case config.SSHAuthKey:
		return "Key File"
	case config.SSHAuthAgent:
		return "SSH Agent"
	}
	return "Password"
}

// connectSSHNote says where the first tab's Host and Port are resolved.
const connectSSHNote = "Host and Port are as the bastion sees them"

// sshTab is the SSH Tunnel tab's fields and page.
type sshTab struct {
	cbUse      *widgets.CheckBox
	fHost      *widgets.InputField
	fPort      *widgets.InputField
	fUser      *widgets.InputField
	ddAuth     *widgets.DropDown
	authChoice *widgets.DropDownBinding[config.SSHAuth]
	fKeyFile   *widgets.InputField
	// fSecret is the SSH password, or the key file's passphrase.
	fSecret    *widgets.InputField
	cbRemember *widgets.CheckBox
	page       *propsheet.Form

	// asking is set while the Unknown SSH Host Key prompt waits.
	asking bool
}

// initSSH builds the SSH Tunnel tab.
func (d *ConnectDialog) initSSH() {
	label := func(s string) string { return core.PadRight(s, connectLabelWidth) }
	s := &d.ssh
	s.cbUse = widgets.NewCheckBox("Use SSH tunnel")
	s.fHost = widgets.NewInputField(label("SSH Host"), connectValueWidth, false)
	s.fPort = widgets.NewInputField(label("SSH Port"), connectValueWidth, false)
	s.fUser = widgets.NewInputField(label("SSH User"), connectValueWidth, false)
	s.ddAuth = widgets.NewDropDown(label("SSH Authentication"), nil, connectValueWidth)
	s.authChoice = widgets.BindDropDown(s.ddAuth, sshAuthMethods, sshAuthLabel)
	s.authChoice.Select(config.SSHAuthPassword)
	s.fKeyFile = widgets.NewInputField(label("Key File"), connectValueWidth, false)
	s.fSecret = widgets.NewInputField(label("Password/Passphrase"), connectValueWidth, true)
	s.cbRemember = widgets.NewCheckBox("Remember SSH Password/Passphrase")
	var rows []propsheet.Row
	for _, f := range []propsheet.Field{s.cbUse, s.fHost, s.fPort, s.fUser, s.ddAuth, s.fKeyFile, s.fSecret, s.cbRemember} {
		rows = append(rows, propsheet.NewFieldRow(f))
	}
	s.page = propsheet.NewForm(append(rows, propsheet.Note(connectSSHNote))...)
}

// prefillSSH fills the tab from c, its saved SSH secret included (masked),
// as PreFill fills the database password.
func (d *ConnectDialog) prefillSSH(c *config.Connection) {
	s := &d.ssh
	t := c.SSH
	s.cbUse.SetChecked(c.UsesSSH())
	s.fHost.SetValue(t.Host)
	s.fPort.SetValue("")
	if t.Port != 0 {
		s.fPort.SetValue(strconv.Itoa(t.Port))
	}
	s.fUser.SetValue(t.User)
	auth := t.Auth
	if auth == "" {
		auth = config.SSHAuthPassword
	}
	s.authChoice.Select(auth)
	s.fKeyFile.SetValue(t.KeyFile)
	s.fSecret.SetValue(t.Secret)
	s.cbRemember.SetChecked(t.RememberSecret || t.Secret != "" || t.SecretUnreadable())
	for _, f := range []*widgets.InputField{s.fHost, s.fPort, s.fUser, s.fKeyFile, s.fSecret} {
		f.ShowFromStart()
	}
}

// resetSSH clears the tab to its built state.
func (d *ConnectDialog) resetSSH() { d.prefillSSH(&config.Connection{}) }

// sshOptions is the tab as a config.SSHTunnel, zero when Use SSH tunnel is
// off; an error for an SSH Port that is not a number from 1 to 65535.
func (d *ConnectDialog) sshOptions() (config.SSHTunnel, error) {
	s := &d.ssh
	if !s.cbUse.Checked() {
		return config.SSHTunnel{}, nil
	}
	auth, _ := s.authChoice.Selected()
	t := config.SSHTunnel{
		Host: strings.TrimSpace(s.fHost.Value()), User: strings.TrimSpace(s.fUser.Value()), Auth: auth,
		KeyFile: strings.TrimSpace(s.fKeyFile.Value()), Secret: s.fSecret.Value(), RememberSecret: s.cbRemember.Checked(),
	}
	if auth == config.SSHAuthAgent {
		t.Secret, t.RememberSecret = "", false
	}
	if p := strings.TrimSpace(s.fPort.Value()); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return t, fmt.Errorf("the SSH port %q must be a number from 1 to 65535", p)
		}
		t.Port = n
	}
	if t.Host == "" {
		return t, errors.New("the SSH Host is empty (Use SSH tunnel is ticked)")
	}
	return t, nil
}

// askHostKey asks whether to trust the SSH host key err names, default No;
// Yes pins it and connects opts again.
func (d *ConnectDialog) askHostKey(err *db.UnknownHostKeyError, opts config.Connection) {
	kind := "ed25519"
	switch t := err.Key.Type(); {
	case strings.HasPrefix(t, "ecdsa-"):
		kind = "ecdsa"
	case t == "ssh-rsa":
		kind = "rsa"
	}
	msg := fmt.Sprintf("The SSH host %s is not known.\n\n"+
		"Key type:    %s\nFingerprint: %s\n\n"+
		"Compare the fingerprint with one obtained through a trusted channel "+
		"(for example ssh-keygen -lf /etc/ssh/ssh_host_%s_key.pub run on the bastion).\n\n"+
		"Trust this key and connect?", err.Address, err.Key.Type(), err.Fingerprint(), kind)
	d.ssh.asking = true
	d.app.confirmDialog().ShowConfirmDefaultNo("Unknown SSH Host Key", msg, func(yes bool) {
		d.ssh.asking = false
		if !yes {
			d.app.setStatus("SSH host key not trusted: " + err.Address)
			return
		}
		if werr := db.TrustHostKey(err); werr != nil {
			d.app.alertDialog().ShowAlert("Unknown SSH Host Key", "Could not save the host key: "+werr.Error())
			return
		}
		d.startConnect(opts)
	})
}
