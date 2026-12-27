package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/propsheet"
)

// new_foreign_server_dialog.go is New Foreign Server (a wrapper's Foreign
// Servers folder): General (name, type, version, owner) and Options — one
// CREATE SERVER — then the owner, Privileges and Comment. And New User Mapping
// (a server's User Mappings folder): the role and Options, one CREATE USER
// MAPPING. gossms's counterpart is New Linked Server.

// foreignFolderDialog is a New dialog opened from a folder under a foreign
// object: parent is the folder's wrapper or server.
type foreignFolderDialog[P any] struct {
	dbFolderDialog[P]
	parent string
}

// show opens the dialog for node, the folder. The prefetch finds the parent
// in its scope's relation.
func (d *foreignFolderDialog[P]) show(sc *db.ServerConn, node *explorerNode) {
	d.parent = node.data.Name
	d.relation = pgmo.ObjectName{Name: node.data.Name}
	d.dbFolderDialog.show(sc, node)
}

// ---- New Foreign Server ----

// nfsPrefetch is everything New Foreign Server reads before it opens.
type nfsPrefetch struct {
	existing nameSet
	roles    []*pgmo.Role
}

func fetchNewForeignServerPrefetch(ctx context.Context, sc *db.ServerConn, at fetchScope) (*nfsPrefetch, error) {
	// Every wrapper's: a server's name is unique in the database.
	servers, err := sc.Server.DatabaseRef(at.database).ForeignServers(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &nfsPrefetch{existing: namesOf(servers, func(s *pgmo.ForeignServer) string { return s.Name }), roles: roles}, nil
}

// NewForeignServerDialog is the New Foreign Server dialog.
type NewForeignServerDialog struct {
	foreignFolderDialog[nfsPrefetch]
}

// NewNewForeignServerDialog creates the dialog and wires its callbacks.
func NewNewForeignServerDialog(app *App) *NewForeignServerDialog {
	d := &NewForeignServerDialog{}
	d.initInFolder(app, newObjectConfig[nfsPrefetch]{
		title: "New Foreign Server",
		noun:  "Foreign server",
		pages: []string{"General", "Options", "Privileges", "Comment"},
		fetch: fetchNewForeignServerPrefetch,
		build: d.build,
	})
	return d
}

func (d *NewForeignServerDialog) build(pf *nfsPrefetch) {
	sc, dbName, wrapper := d.sc, d.dbName, d.parent
	name := newNameRow("Name")
	owner := ownerPicker(pf.roles)
	typ := propsheet.Text("Server type", "", 30)
	version := propsheet.Text("Version", "", 30)
	d.forms[0] = propsheet.NewForm(
		propsheet.Section("Foreign server"),
		name,
		propsheet.Static("Foreign data wrapper", wrapper),
		propsheet.Static("Database", dbName),
		owner,
		typ,
		version,
		propsheet.Note(newNameNote),
		propsheet.Note("The type and version are free text the wrapper may read; most ignore them. The type cannot be changed afterwards."),
		propsheet.Note(ownerNote+" It needs USAGE on the wrapper too."),
	)
	options, collect := newOptionsForm(nil, serverOptionsNote)
	d.forms[1] = options

	var req pgmo.CreateForeignServerRequest
	d.objectName = func() string { return pgsql.QuoteIdent(typedName(name)) }
	d.preflight = func() error {
		n := typedName(name)
		if err := checkNewName("foreign server", n, pf.existing.has, "in database "+dbName); err != nil {
			return err
		}
		req = pgmo.CreateForeignServerRequest{Name: n, Wrapper: wrapper, Type: strings.TrimSpace(typ.Value()),
			Version: strings.TrimSpace(version.Value()), Options: collect()}
		return nil
	}
	ref := func() *pgmo.ForeignServer { return sc.Server.DatabaseRef(dbName).ForeignServerRef(req.Name) }
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.DatabaseRef(dbName).CreateForeignServer(ctx, req)
		return err
	}
	d.forms[2], d.applyFns[2] = newPrivilegesForm(pf.roles, pgmo.SecurableForeignServer,
		func(ctx context.Context, c pgmo.PrivilegeChange) error {
			return sc.Server.DatabaseRef(dbName).ApplyPrivileges(ctx, ref().Securable(), c)
		})
	var comment propApply
	d.forms[3], comment = newCommentForm(func(ctx context.Context, text string) error { return ref().SetComment(ctx, text) })
	d.applyFns[3] = func(ctx context.Context) error {
		if err := comment(ctx); err != nil {
			return err
		}
		// CREATE SERVER names no owner. Last: the role may not grant on or
		// comment on the server once it is another's.
		if to := pickedOwner(owner); to != "" {
			return ref().SetOwner(ctx, to)
		}
		return nil
	}
}

// showNewForeignServerDialog is a Foreign Servers folder's New Foreign
// Server....
func (a *App) showNewForeignServerDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newForeignServerDialog().show(sc, node)
}

// ---- New User Mapping ----

// publicMappingItem is the Role picker's entry for the PUBLIC mapping. A role
// cannot have the name: it is reserved, and this is not it in any case.
const publicMappingItem = "PUBLIC (every role without its own)"

// numPrefetch is everything New User Mapping reads before it opens.
type numPrefetch struct {
	server *pgmo.ForeignServer
	mapped nameSet // the roles the server has a mapping for, "" for PUBLIC
	roles  []*pgmo.Role
}

func fetchNewUserMappingPrefetch(ctx context.Context, sc *db.ServerConn, at fetchScope) (*numPrefetch, error) {
	s, err := sc.Server.DatabaseRef(at.database).ForeignServerByName(ctx, at.relation.Name)
	if err != nil {
		return nil, err
	}
	mappings, err := s.UserMappings(ctx)
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &numPrefetch{server: s, mapped: namesOf(mappings, func(m *pgmo.UserMapping) string { return m.User }), roles: roles}, nil
}

// NewUserMappingDialog is the New User Mapping dialog.
type NewUserMappingDialog struct {
	foreignFolderDialog[numPrefetch]
}

// NewNewUserMappingDialog creates the dialog and wires its callbacks.
func NewNewUserMappingDialog(app *App) *NewUserMappingDialog {
	d := &NewUserMappingDialog{}
	d.initInFolder(app, newObjectConfig[numPrefetch]{
		title: "New User Mapping",
		noun:  "User mapping",
		pages: []string{"General", "Options"},
		fetch: fetchNewUserMappingPrefetch,
		build: d.build,
	})
	return d
}

// mappableRoles are the roles the server has no mapping for that the
// connected role may map, "" (PUBLIC) first: every one for the server's
// owner, itself alone with USAGE on the server.
func mappableRoles(sc *db.ServerConn, pf *numPrefetch) []string {
	var out []string
	add := func(role string) {
		t := gate.Target{Owner: pf.server.Owner, Role: role, Grants: pf.server.Privileges}
		if !pf.mapped.has(role) && gate.AllowsAll(gate.FactsOf(sc), t, gate.UserMappingRights()...) {
			out = append(out, role)
		}
	}
	add("")
	for _, r := range pf.roles {
		if !r.IsPredefined() {
			add(r.Name)
		}
	}
	return out
}

func (d *NewUserMappingDialog) build(pf *numPrefetch) {
	sc, dbName, server := d.sc, d.dbName, pf.server.Name
	users := mappableRoles(sc, pf)
	items := make([]string, len(users))
	start := 0
	for i, u := range users {
		items[i] = u
		if u == "" {
			items[i] = publicMappingItem
		}
		if c := gate.FactsOf(sc).Caps; c.Probed() && u == c.Role {
			start = i
		}
	}
	role := propsheet.Select("Role", items, start)
	rows := []propsheet.Row{
		propsheet.Section("User mapping"),
		role,
		propsheet.Static("Foreign server", server),
		propsheet.Static("Database", dbName),
		propsheet.Note("The role whose sessions use the options on this server. The list leaves out those mapped already. " +
			"Without owning the server, a role maps only itself, with USAGE on it."),
	}
	if len(users) == 0 {
		rows[1] = propsheet.Static("Role", "(none left to map)")
	}
	d.forms[0] = propsheet.NewForm(rows...)
	options, collect := newOptionsForm(pgmo.IsSecretOption, mappingOptionsNote+" "+newSecretNote)
	d.forms[1] = options

	var req pgmo.CreateUserMappingRequest
	signature := func() string { return (&pgmo.UserMapping{Server: server, User: users[role.Selected()]}).Signature() }
	d.objectName = func() string {
		if len(users) == 0 {
			return ""
		}
		return signature()
	}
	d.preflight = func() error {
		if len(users) == 0 {
			return errors.New("there is no role left the connected role may map")
		}
		req = pgmo.CreateUserMappingRequest{Server: server, User: users[role.Selected()], Options: collect()}
		for _, o := range req.Options {
			if o.Value == "" && pgmo.IsSecretOption(o.Name) {
				return onPage(1, fmt.Errorf("type %s's value, or remove it", o.Name))
			}
		}
		return nil
	}
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.DatabaseRef(dbName).CreateUserMapping(ctx, req)
		return err
	}
}

// showNewUserMappingDialog is a User Mappings folder's New User Mapping....
func (a *App) showNewUserMappingDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newUserMappingDialog().show(sc, node)
}
