//go:build livedb

package tui

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgms/internal/config"
)

var (
	liveConnectNewProfile = flag.String("live-connect-new-profile", "", "saved profile for the live Connect New + Profile... test")
	liveConfigDir         = flag.String("live-config-dir", "", "the os.UserConfigDir holding that profile (TestMain sandboxes it)")
)

// liveSavedProfile reads name from the real configuration in dir, with its
// secrets, and copies dir's known_hosts into the sandbox: TestMain points the
// config directory at a temp dir, which every save of the test writes to.
func liveSavedProfile(t *testing.T, dir, name string) config.Connection {
	t.Helper()
	var saved []string
	for _, env := range configHomeEnv {
		saved = append(saved, os.Getenv(env))
		os.Setenv(env, dir)
	}
	cfg := config.Load()
	hosts, hostsErr := os.ReadFile(config.KnownHostsPath())
	for i, env := range configHomeEnv {
		os.Setenv(env, saved[i])
	}
	conn, err := cfg.ProfileByName(name)
	if err != nil {
		t.Fatal(err)
	}
	if hostsErr == nil {
		if err := os.MkdirAll(filepath.Dir(config.KnownHostsPath()), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config.KnownHostsPath(), hosts, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

// typeConnection types c into the form field by field, as a user would: not
// PreFill, which leaves New.
func typeConnection(d *ConnectDialog, c config.Connection) {
	d.fHost.SetValue(c.Host)
	d.fPort.SetValue("")
	if c.Port != 0 {
		d.fPort.SetValue(strconv.Itoa(c.Port))
	}
	d.fDatabase.SetValue(c.Database)
	d.fUser.SetValue(c.User)
	d.fPassword.SetValue(c.Password)
	d.setSSLMode(c.SSLMode)
	s := &d.ssh
	s.cbUse.SetChecked(c.UsesSSH())
	s.fHost.SetValue(c.SSH.Host)
	s.fPort.SetValue("")
	if c.SSH.Port != 0 {
		s.fPort.SetValue(strconv.Itoa(c.SSH.Port))
	}
	s.fUser.SetValue(c.SSH.User)
	s.authChoice.Select(c.SSH.Auth)
	s.fKeyFile.SetValue(c.SSH.KeyFile)
	s.fSecret.SetValue(c.SSH.Secret)
}

// New, then Profile..., names the connection being typed, and Connect saves it
// under that name; the saved profile that was highlighted is left alone
// (gossms d6ec21d). The new connection reaches the profile's server through
// the same bastion by another address (127.0.0.1 <-> localhost), so it is a
// separate saved entry; the query window's, another database.
//
//	go test -tags livedb ./internal/tui -run TestLiveConnectNewNamesTheNewConnection -v \
//	    -args -live-connect-new-profile SshPwd -live-config-dir "$APPDATA"
func TestLiveConnectNewNamesTheNewConnection(t *testing.T) {
	if *liveConnectNewProfile == "" || *liveConfigDir == "" {
		t.Skip("no -live-connect-new-profile / -live-config-dir")
	}
	scratchConfigHome(t) // each run its own config: names saved by the last are gone
	saved := liveSavedProfile(t, *liveConfigDir, *liveConnectNewProfile)
	other := saved
	other.Profile, other.MaxAllow, other.Name = "", "", ""
	if other.UsesSSH() {
		other.SSH.Host = map[bool]string{true: "localhost", false: "127.0.0.1"}[saved.SSH.Host == "127.0.0.1"]
	} else {
		other.Host = map[bool]string{true: "localhost", false: "127.0.0.1"}[saved.Host == "127.0.0.1"]
	}

	a, _ := newStatusTestApp(t, 160, 50)
	t.Cleanup(func() {
		for _, sc := range a.connections {
			sc.Close()
		}
	})
	a.cfg.AddOrUpdate(saved)
	if err := a.cfg.SetProfile(saved.GeneratedName(), saved.Profile, saved.Ceiling()); err != nil {
		t.Fatal(err)
	}
	d := a.connectDialog()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	currentDB := func(i int) string {
		t.Helper()
		var name string
		if err := a.connections[i].Server.Pool().QueryRow(ctx, "SELECT pg_catalog.current_database()").Scan(&name); err != nil {
			t.Fatal(err)
		}
		return name
	}
	waitConnected := func(n int, what string) {
		t.Helper()
		drainUntil(t, a, func() bool {
			if a.alertDialog().Visible() {
				t.Fatalf("%s: %s", what, a.alertDialog().Message())
			}
			return !d.Visible() && len(a.connections) >= n
		}, what)
	}

	d.Show()
	if d.historyConns[d.history.Selected()].Profile != saved.Profile {
		t.Fatalf("Connect opened on %q, want the %s profile", d.historyConns[d.history.Selected()].Name, saved.Profile)
	}
	d.ButtonGroup().Run(connectBtnNew)
	typeConnection(d, other)

	name := "LN" + time.Now().Format("150405") // within matchProfileWidth
	d.ButtonGroup().Run(connectBtnProfile)
	pd := a.profileDialog()
	if !strings.HasPrefix(pd.connection.Text(), other.Host) || !strings.Contains(pd.connection.Text(), other.SSH.Host) {
		t.Fatalf("Profile... opened on %q, want the connection being typed", pd.connection.Text())
	}
	pd.fName.SetValue(name)
	pd.accept()
	if pd.Visible() {
		t.Fatalf("Profile OK refused: %s", pd.status.Text())
	}

	// A failed attempt first (nothing listens on port 1): the row names it.
	if d.historyItems[0] != "["+name+"]" {
		t.Fatalf("[NEW] row reads %q before any attempt", d.historyItems[0])
	}
	d.fPort.SetValue("1")
	d.ButtonGroup().Run(connectBtnConnect)
	drainUntil(t, a, func() bool { return !d.connecting }, "the attempt on port 1")
	if l := d.historyItems[0]; !strings.HasPrefix(l, "["+name+"] ") || !strings.Contains(l, ":1") || !d.isNew {
		t.Fatalf("after the failed attempt the [NEW] row reads %q (isNew %v)", l, d.isNew)
	}
	a.alertDialog().Hide()
	d.fPort.SetValue("")
	if other.Port != 0 {
		d.fPort.SetValue(strconv.Itoa(other.Port))
	}
	d.ButtonGroup().Run(connectBtnConnect)
	waitConnected(1, "the new connection")
	if db := currentDB(0); db != other.Database {
		t.Fatalf("current_database() = %q, want %q", db, other.Database)
	}
	if o := a.connections[0].Opts; o.Profile != "" || o.MaxAllow != "" || a.profileOf(o) != name {
		t.Fatalf("the live connection carries %q/%q, shows %q; want the name looked up, %s", o.Profile, o.MaxAllow, a.profileOf(o), name)
	}
	got, err := a.cfg.ProfileByName(name)
	if err != nil || got.GeneratedName() != other.GeneratedName() {
		t.Fatalf("ProfileByName(%s) = %q, %v; want %q", name, got.Name, err, other.GeneratedName())
	}
	kept, err := a.cfg.ProfileByName(saved.Profile)
	if err != nil || kept.GeneratedName() != saved.GeneratedName() {
		t.Fatalf("ProfileByName(%s) = %q, %v; the saved profile was overwritten", saved.Profile, kept.Name, err)
	}

	// Reopened, the dialog lists both, the new one named, and no [NEW] row.
	d.Show()
	if d.isNew || d.savedCount() != 2 || d.historyConns[0].Profile != name {
		t.Fatalf("reopened: isNew %v, %d saved, first %q", d.isNew, d.savedCount(), d.historyConns[0].Name)
	}

	// New, New again: one [NEW] row over the two saved, reset each time.
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("typed-then-abandoned")
	d.ButtonGroup().Run(connectBtnNew)
	if !d.newRow(0) || len(d.historyConns) != 3 || d.historyItems[0] != "[NEW]" || d.fHost.Value() != "" {
		t.Fatalf("second New: rows %q, host %q", d.historyItems, d.fHost.Value())
	}
	// Choosing a saved row leaves New, the highlight on that row; the [NEW]
	// row stays until the next Show or New, so no row moves under the pointer.
	d.history.SetSelected(2)
	d.applyHistory(2)
	if d.isNew || len(d.historyConns) != 3 || d.historyItems[0] != "[NEW]" ||
		d.history.Selected() != 2 || d.historyConns[2].Profile != saved.Profile {
		t.Fatalf("choosing a saved row: isNew %v, rows %q", d.isNew, d.historyItems)
	}
	// An empty New left by Cancel is not there on reopening.
	d.ButtonGroup().Run(connectBtnNew)
	d.Hide()
	d.Show()
	if d.isNew || d.savedCount() != len(d.historyConns) || d.fHost.Value() == "" {
		t.Fatalf("reopened after an empty New: isNew %v, rows %q", d.isNew, d.historyItems)
	}
	// A half-typed New left by Cancel comes back as it was, [NEW] row and all.
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("half-typed")
	d.Hide()
	d.Show()
	if !d.isNew || d.history.Selected() != 0 || d.fHost.Value() != "half-typed" || len(d.historyConns) != 3 {
		t.Fatalf("reopened after a half-typed New: isNew %v, selected %d, rows %q", d.isNew, d.history.Selected(), d.historyItems)
	}

	// New typed as the saved profile's own connection, then named otherwise:
	// Connect would rename that profile, so it is refused before dialling.
	d.ButtonGroup().Run(connectBtnNew)
	if d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Fatal("Profile... is enabled on an empty [NEW] form")
	}
	typeConnection(d, saved)
	d.ButtonGroup().Run(connectBtnProfile)
	pd.fName.SetValue(name + "B")
	pd.accept()
	if !pd.Visible() || !strings.Contains(pd.status.Text(), "already saved as the profile") {
		t.Fatalf("Profile... named the saved profile's own connection otherwise: open %v, %q", pd.Visible(), pd.status.Text())
	}
	pd.Hide()
	// Named while the form was something else, then retyped as it: Connect
	// refuses what Profile... could not see.
	d.fHost.SetValue("not-yet-" + saved.Host)
	d.ButtonGroup().Run(connectBtnProfile)
	pd.fName.SetValue(name + "B")
	pd.accept()
	if pd.Visible() {
		t.Fatalf("Profile OK refused: %s", pd.status.Text())
	}
	typeConnection(d, saved)
	d.ButtonGroup().Run(connectBtnConnect)
	if d.connecting || !a.alertDialog().Visible() {
		t.Fatalf("New named over %s: connecting %v, alert %v; want refused", saved.Profile, d.connecting, a.alertDialog().Visible())
	}
	if kept, err := a.cfg.ProfileByName(saved.Profile); err != nil || kept.GeneratedName() != saved.GeneratedName() {
		t.Fatalf("after the refused Connect, ProfileByName(%s) = %q, %v", saved.Profile, kept.Name, err)
	}
	a.alertDialog().Hide()

	// An incomplete New left for the saved profile, connected for real: the
	// [NEW] row is gone on reopening, and nothing was saved for it.
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("incomplete")
	row := slices.IndexFunc(d.historyConns, func(c config.Connection) bool { return c.Profile == saved.Profile })
	d.history.SetSelected(row)
	d.applyHistory(row)
	d.ButtonGroup().Run(connectBtnConnect)
	waitConnected(2, "the saved profile")
	if db := currentDB(1); db != saved.Database {
		t.Fatalf("current_database() = %q, want %q", db, saved.Database)
	}
	d.Show()
	if d.newRowShown || d.savedCount() != len(d.historyConns) || slices.ContainsFunc(a.cfg.Connections, func(c config.Connection) bool {
		return c.Host == "incomplete" || c.Host == ""
	}) {
		t.Fatalf("after connecting the saved row: [NEW] shown %v, rows %q", d.newRowShown, d.historyItems)
	}
	if kept, err := a.cfg.ProfileByName(saved.Profile); err != nil || kept.GeneratedName() != saved.GeneratedName() {
		t.Fatalf("after connecting it, ProfileByName(%s) = %q, %v", saved.Profile, kept.Name, err)
	}
	d.Hide()

	// From a query window with no connection: New, Profile..., Connect names the
	// window's connection and saves it under that name. Another database is a
	// key neither earlier connection has.
	third := other
	third.Database = "postgres"
	qp := NewQueryPanel(a, "LiveNew")
	a.panels.AddPanel(qp)
	d.ShowForQueryPanel(qp, nil)
	d.ButtonGroup().Run(connectBtnNew)
	typeConnection(d, third)
	d.ButtonGroup().Run(connectBtnProfile)
	pd.fName.SetValue(name + "Q")
	pd.accept()
	if pd.Visible() {
		t.Fatalf("Profile OK refused: %s", pd.status.Text())
	}
	d.ButtonGroup().Run(connectBtnConnect)
	drainUntil(t, a, func() bool {
		if a.alertDialog().Visible() {
			t.Fatalf("the query window did not connect: %s", a.alertDialog().Message())
		}
		return !d.Visible() && qp.conn != nil
	}, "the query window")
	var database string
	if err := qp.conn.Server.Pool().QueryRow(ctx, "SELECT pg_catalog.current_database()").Scan(&database); err != nil || database != "postgres" {
		t.Fatalf("query window current_database() = %q, %v", database, err)
	}
	if got, err := a.cfg.ProfileByName(name + "Q"); err != nil || qp.profile != name+"Q" || got.Database != "postgres" {
		t.Fatalf("query window profile %q, ProfileByName = %q, %v", qp.profile, got.Name, err)
	}
	if o := qp.conn.Opts; o.Profile != "" || o.MaxAllow != "" {
		t.Fatalf("the query window's connection carries %q/%q", o.Profile, o.MaxAllow)
	}
	// Connect again for that window: Remember as the live connection had it,
	// not ticked by the password it holds in memory.
	d.ShowForQueryPanel(qp, nil)
	if o := qp.conn.Opts; d.cbRemember.Checked() != o.RememberPassword || d.ssh.cbRemember.Checked() != o.SSH.RememberSecret {
		t.Fatalf("reconnecting the query window: Remember %v/%v, the connection had %v/%v",
			d.cbRemember.Checked(), d.ssh.cbRemember.Checked(), o.RememberPassword, o.SSH.RememberSecret)
	}
	d.Hide()
	if kept, err := a.cfg.ProfileByName(saved.Profile); err != nil || kept.GeneratedName() != saved.GeneratedName() {
		t.Fatalf("after the query window connected, ProfileByName(%s) = %q, %v", saved.Profile, kept.Name, err)
	}
}
