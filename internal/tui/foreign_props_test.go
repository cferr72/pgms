package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/tuikit/propsheet"
)

// addOption adds name to an Options page and types its value, in the masked
// field for a secret.
func addOption(t *testing.T, f *propsheet.Form, name, value string, secret bool) {
	t.Helper()
	formRow[*propsheet.TextRow](t, f, "New option").Edit(name)
	pressButton(t, f, "Add")
	label := "Value"
	if secret {
		label = "New secret value"
	}
	formRow[*propsheet.TextRow](t, f, label).Edit(value)
}

func usageGrant(role string) []pgmo.PrivilegeGrant {
	return []pgmo.PrivilegeGrant{{Grantee: role, Privilege: pgmo.PrivilegeUsage}}
}

// The Options page writes one ALTER: the removed dropped, the changed set,
// the new added, names told apart by case.
func TestOptionsFormWritesOneAlter(t *testing.T) {
	var got []pgmo.OptionChanges
	stored := []pgmo.ParameterSetting{{Name: "host", Value: "h"}, {Name: "port", Value: "1"}, {Name: "search_path", Value: "a, b"}}
	sc := unprobed(t)
	ref := sc.Server.DatabaseRef("db").ForeignServerRef("sv")
	ctx, script := pgmo.WithScript(t.Context())
	f, apply := optionsForm(stored, nil, "", func(_ context.Context, c pgmo.OptionChanges) error {
		got = append(got, c)
		return ref.Alter(ctx, pgmo.ForeignServerChanges{Options: c})
	})
	formRow[*propsheet.TextRow](t, f, "Value").Edit("h2")
	f.Grids()[0].HandleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
	pressButton(t, f, "Remove")
	addOption(t, f, "Host", "x, y", false)
	f.Commit()
	if err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := `ALTER SERVER sv OPTIONS (DROP port, SET host 'h2', ADD "Host" 'x, y');`
	if s := strings.TrimSpace(script.String()); len(got) != 1 || s != want {
		t.Errorf("%d writes, script\n%s\nwant\n%s", len(got), s, want)
	}
}

// A secret is never shown: masked in the grid and in Value, typed in the
// masked field, where nothing typed keeps the stored one.
func TestOptionsFormMasksSecrets(t *testing.T) {
	var got []pgmo.OptionChanges
	f, apply := optionsForm([]pgmo.ParameterSetting{{Name: "password", Value: "s3cr3t"}, {Name: "user", Value: "u"}}, pgmo.IsSecretOption, "",
		func(_ context.Context, c pgmo.OptionChanges) error { got = append(got, c); return nil })
	value, secret := formRow[*propsheet.TextRow](t, f, "Value"), formRow[*propsheet.TextRow](t, f, "New secret value")
	if cell := f.Grids()[0].Row(0)[1]; cell != secretMask || value.Value() != secretMask || !value.ReadOnly() || !secret.Enabled() || secret.Value() != "" {
		t.Errorf("cell %q, Value %q (read-only %v), secret %q (enabled %v)", cell, value.Value(), value.ReadOnly(), secret.Value(), secret.Enabled())
	}
	f.Commit()
	if f.Dirty() {
		t.Error("an untouched secret is dirty")
	}
	secret.Edit("n3w")
	f.Commit()
	if cell := f.Grids()[0].Row(0)[1]; cell != secretMask || !f.Dirty() {
		t.Errorf("cell %q, dirty %v after typing", cell, f.Dirty())
	}
	if err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !slices.Equal(got[0].Set, []pgmo.ParameterSetting{{Name: "password", Value: "n3w"}}) || got[0].Add != nil || got[0].Drop != nil {
		t.Errorf("wrote %+v", got)
	}
	f.Revert()
	if f.Dirty() || secret.Value() != "" {
		t.Errorf("after Revert: dirty %v, secret %q", f.Dirty(), secret.Value())
	}
}

// New Foreign Server: one CREATE SERVER on the folder's wrapper, the grants
// and comment, and the owner last.
func TestNewForeignServer(t *testing.T) {
	d := newTestApp().newForeignServerDialog()
	d.dbName, d.parent = "db", `W r`
	buildNew(&d.newObjectDialog, unprobed(t), &nfsPrefetch{existing: nameSet{"taken": true}, roles: []*pgmo.Role{{Name: "owner_role"}}})
	name := formRow[*propsheet.TextRow](t, d.forms[0], "Name")
	name.Edit("Remote")
	if got := mustScript(t, &d.newObjectDialog); strings.TrimSpace(got) != `CREATE SERVER remote FOREIGN DATA WRAPPER "W r";` {
		t.Errorf("defaults: %q", got)
	}
	formRow[*propsheet.TextRow](t, d.forms[0], "Server type").Edit("pg")
	formRow[*propsheet.TextRow](t, d.forms[0], "Version").Edit(" 18 ")
	formRow[*propsheet.SelectRow](t, d.forms[0], "Owner").Edit(1)
	addOption(t, d.forms[1], "host", "db.example", false)
	addOption(t, d.forms[1], "dbname", "o'b", false)
	formRow[*propsheet.EditorRow](t, d.forms[3], "Comment").Edit("c")
	got := mustScript(t, &d.newObjectDialog)
	at := 0
	for _, want := range []string{`CREATE SERVER remote TYPE 'pg' VERSION '18' FOREIGN DATA WRAPPER "W r" OPTIONS (host 'db.example', dbname 'o''b');`,
		`COMMENT ON SERVER remote IS 'c';`, `ALTER SERVER remote OWNER TO owner_role;`} {
		i := strings.Index(got[at:], want)
		if i < 0 {
			t.Fatalf("script\n%s\nlacks, in order\n%s", got, want)
		}
		at += i
	}
	name.Edit("taken")
	if _, err := scriptNew(t, &d.newObjectDialog); errString(err) != "a foreign server named taken already exists in database db" {
		t.Errorf("taken: %v", err)
	}
}

// New User Mapping: Script Changes holds the placeholder for a password; an
// empty one is refused on its page.
func TestNewUserMapping(t *testing.T) {
	d := newTestApp().newUserMappingDialog()
	d.dbName = "db"
	buildNew(&d.newObjectDialog, unprobed(t), &numPrefetch{server: &pgmo.ForeignServer{Name: "sv", Owner: "own"}, mapped: nameSet{"bob": true},
		roles: []*pgmo.Role{{Name: "Alice"}, {Name: "bob"}, {OID: 3373, Name: "pg_monitor"}}})
	role := formRow[*propsheet.SelectRow](t, d.forms[0], "Role")
	if got := role.Items(); !slices.Equal(got, []string{publicMappingItem, "Alice"}) {
		t.Errorf("roles %q", got)
	}
	if got := mustScript(t, &d.newObjectDialog); strings.TrimSpace(got) != "CREATE USER MAPPING FOR PUBLIC SERVER sv;" {
		t.Errorf("PUBLIC: %q", got)
	}
	role.Edit(1)
	addOption(t, d.forms[1], "user", "u", false)
	addOption(t, d.forms[1], "password", "", true)
	if _, err := scriptNew(t, &d.newObjectDialog); errString(err) != "type password's value, or remove it" {
		t.Errorf("no password: %v", err)
	}
	formRow[*propsheet.TextRow](t, d.forms[1], "New secret value").Edit("s3cr3t")
	want := `CREATE USER MAPPING FOR "Alice" SERVER sv OPTIONS ("user" 'u', password ` + pgmo.PasswordPlaceholder + `);`
	if got := mustScript(t, &d.newObjectDialog); strings.TrimSpace(got) != want {
		t.Errorf("script %q, want %q", got, want)
	}
}

// The server's owner maps every role, one with USAGE itself alone, any other
// none; and one mapped already is not offered.
func TestMappableRoles(t *testing.T) {
	sc := probedConn(t, 160000) // app, holding grp's privileges
	roles := []*pgmo.Role{{Name: "app"}, {Name: "grp"}, {Name: "other"}}
	for _, c := range []struct {
		name   string
		server pgmo.ForeignServer
		mapped nameSet
		want   []string
	}{
		{"owner", pgmo.ForeignServer{Owner: "grp"}, nil, []string{"", "app", "grp", "other"}},
		{"owner, some mapped", pgmo.ForeignServer{Owner: "app"}, nameSet{"": true, "grp": true}, []string{"app", "other"}},
		{"USAGE", pgmo.ForeignServer{Owner: "other", Privileges: usageGrant("")}, nil, []string{"app"}},
		{"USAGE, mapped", pgmo.ForeignServer{Owner: "other", Privileges: usageGrant("app")}, nameSet{"app": true}, nil},
		{"neither", pgmo.ForeignServer{Owner: "other"}, nil, nil},
	} {
		if got := mappableRoles(sc, &numPrefetch{server: &c.server, mapped: c.mapped, roles: roles}); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The New items are gated on the ACL and owner their folder carries.
func TestForeignNewItemsGated(t *testing.T) {
	a := newTestApp()
	sc := probedConn(t, 160000)
	for _, c := range []struct {
		typ    NodeType
		owner  string
		grants []pgmo.PrivilegeGrant
		want   bool
	}{
		{NodeForeignServers, "other", nil, false},
		{NodeForeignServers, "other", usageGrant("grp"), true},
		{NodeUserMappings, "other", nil, false},
		{NodeUserMappings, "other", usageGrant(""), true},
		{NodeUserMappings, "app", nil, true},
	} {
		n := folderNode(sc, c.typ)
		n.data.Owner, n.data.Grants = c.owner, c.grants
		items := a.newObjectMenuItems(n)
		if enabled, note := itemState(t, items, items[0].Label); enabled != c.want {
			t.Errorf("%s of %s, %v: enabled %v (%q)", nodeTypeName(c.typ), c.owner, c.grants, enabled, note)
		}
	}
	_, l := fakeLoader(t)
	got, err := loadForeignDataWrapperChildren(l, &explorerNode{data: nodeData{Type: NodeForeignDataWrapper, Name: "w", Owner: "own", Grants: usageGrant("app")}})
	if err != nil || len(got) != 1 || got[0].data.Name != "w" || got[0].data.Owner != "own" || len(got[0].data.Grants) != 1 {
		t.Errorf("Foreign Servers folder %+v, %v", got, err)
	}
}

// Options the server withholds are said to be, and offer nothing to write;
// readable ones are edited through the mapping's handle.
func TestUserMappingOptionsPage(t *testing.T) {
	sc, f := opFake(t)
	row := func(database string, options []string, hidden bool) {
		f.Database(database).On("FROM pg_catalog.pg_user_mappings um", pgmotest.Rows([]any{uint32(1), uint32(2), "sv", uint32(0), "", options, hidden}))
	}
	row("hid", []string{}, true)
	form, apply, err := pageUserMappingOptions(sc, "hid", "sv", "").load(t.Context())
	if err != nil || apply != nil || !formHasNote(form, "withholds this mapping's options") {
		t.Errorf("hidden: %v, apply %v", err, apply != nil)
	}
	row("db", []string{"password=s3cr3t"}, false)
	form, apply, err = pageUserMappingOptions(sc, "db", "sv", "").load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	formRow[*propsheet.TextRow](t, form, "New secret value").Edit("n3w")
	form.Commit()
	ctx, script := pgmo.WithScript(t.Context())
	if err := apply(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(script.String()), "ALTER USER MAPPING FOR PUBLIC SERVER sv OPTIONS (SET password "+pgmo.PasswordPlaceholder+");"; got != want {
		t.Errorf("script %q, want %q", got, want)
	}
}
