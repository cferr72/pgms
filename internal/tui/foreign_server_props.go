package tui

import (
	"context"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// foreign_server_props.go is Foreign Server Properties: General (the owner,
// the version; the wrapper and type are fixed at CREATE SERVER), Options,
// Privileges (USAGE) and Comment. And User Mapping Properties: General
// (read-only: a mapping is its server and its role) and Options, whose
// secrets are never shown. gossms's counterpart is Linked Server Properties.
// The name is not edited here (Rename is the tree's).

func foreignServerPropPages(sc *db.ServerConn, dbName, name string) []propPage {
	return []propPage{
		pageForeignServerGeneral(sc, dbName, name),
		pageForeignServerOptions(sc, dbName, name),
		pageForeignServerPrivileges(sc, dbName, name),
		pageForeignServerComment(sc, dbName, name),
	}
}

func findForeignServer(ctx context.Context, sc *db.ServerConn, dbName, name string) (*pgmo.ForeignServer, error) {
	return sc.Server.DatabaseRef(dbName).ForeignServerByName(ctx, name)
}

func pageForeignServerGeneral(sc *db.ServerConn, dbName, name string) propPage {
	return propPage{
		title: "General",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := findForeignServer(ctx, sc, dbName, name)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			owner, picker := ownerRow(s.Owner, roles, true)
			version := propsheet.Text("Version", s.Version, 30)
			rows := []propsheet.Row{
				propsheet.Section("Foreign server"),
				propsheet.Static("Name", s.Name),
				propsheet.Static("OID", strconv.FormatUint(uint64(s.OID), 10)),
				owner,
				propsheet.Static("Foreign data wrapper", s.Wrapper),
				propsheet.Static("Server type", orNone(s.Type)),
				version,
			}
			rows = append(rows, extensionRows(s.Origin)...)
			rows = append(rows,
				propsheet.Note("The wrapper and the type are fixed when the server is created. The version is free text the wrapper may read; blank removes it."),
				propsheet.Note("A new owner needs USAGE on the foreign data wrapper."),
			)
			f := propsheet.NewForm(rows...)
			apply := func(ctx context.Context) error {
				ref := sc.Server.DatabaseRef(dbName).ForeignServerRef(name)
				if version.Dirty() {
					if err := ref.Alter(ctx, pgmo.ForeignServerChanges{Version: new(strings.TrimSpace(version.Value()))}); err != nil {
						return err
					}
				}
				// Last: the role may not alter the server once it is another's.
				if to, ok := picker.ChangedTo(); ok {
					return ref.SetOwner(ctx, to)
				}
				return nil
			}
			return ownerGated(sc, f, apply, s.Owner)
		},
	}
}

func pageForeignServerOptions(sc *db.ServerConn, dbName, name string) propPage {
	return propPage{
		title: "Options",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := findForeignServer(ctx, sc, dbName, name)
			if err != nil {
				return nil, nil, err
			}
			f, apply := optionsForm(s.Options, nil, serverOptionsNote, func(ctx context.Context, c pgmo.OptionChanges) error {
				return sc.Server.DatabaseRef(dbName).ForeignServerRef(name).Alter(ctx, pgmo.ForeignServerChanges{Options: c})
			})
			return ownerGated(sc, f, apply, s.Owner)
		},
	}
}

func pageForeignServerPrivileges(sc *db.ServerConn, dbName, name string) propPage {
	return propPage{
		title: "Privileges",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := findForeignServer(ctx, sc, dbName, name)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			d := sc.Server.DatabaseRef(dbName)
			sec := d.ForeignServerRef(name).Securable()
			f, apply := buildPrivilegesForm(roles, pgmo.SecurableForeignServer.Privileges(), s.Privileges, s.PrivilegesDefault,
				func(ctx context.Context, c pgmo.PrivilegeChange) error { return d.ApplyPrivileges(ctx, sec, c) })
			return privilegesGated(sc, f, apply, s.Owner, s.Privileges)
		},
	}
}

func pageForeignServerComment(sc *db.ServerConn, dbName, name string) propPage {
	return commentPage(sc, func(ctx context.Context) (text, owner string, err error) {
		s, err := findForeignServer(ctx, sc, dbName, name)
		if err != nil {
			return "", "", err
		}
		return s.Comment, s.Owner, nil
	}, func(ctx context.Context, text string) error {
		return sc.Server.DatabaseRef(dbName).ForeignServerRef(name).SetComment(ctx, text)
	})
}

// showForeignServerPropertiesFor opens Foreign Server Properties.
func (a *App) showForeignServerPropertiesFor(sc *db.ServerConn, dbName, name string) {
	a.propDialog().showReloadingRights(sc, dbName, "Foreign Server Properties", "Foreign server: "+name, "Database: "+dbName,
		func() []propPage { return foreignServerPropPages(sc, dbName, name) },
		nodeData{Type: NodeForeignServer, DBName: dbName, Name: name}.key(),
		NodeForeignServers)
}

// ---- user mappings ----

func userMappingPropPages(sc *db.ServerConn, dbName, server, user string) []propPage {
	return []propPage{
		pageUserMappingGeneral(sc, dbName, server, user),
		pageUserMappingOptions(sc, dbName, server, user),
	}
}

func findUserMapping(ctx context.Context, sc *db.ServerConn, dbName, server, user string) (*pgmo.UserMapping, error) {
	return sc.Server.DatabaseRef(dbName).UserMappingByName(ctx, server, user)
}

func pageUserMappingGeneral(sc *db.ServerConn, dbName, server, user string) propPage {
	return propPage{
		title: "General",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			m, err := findUserMapping(ctx, sc, dbName, server, user)
			if err != nil {
				return nil, nil, err
			}
			s, err := findForeignServer(ctx, sc, dbName, server)
			if err != nil {
				return nil, nil, err
			}
			role := m.User
			if m.IsPublic() {
				role = publicMappingItem
			}
			return propsheet.NewForm(
				propsheet.Section("User mapping"),
				propsheet.Static("Role", role),
				propsheet.Static("Foreign server", m.Server),
				propsheet.Static("OID", strconv.FormatUint(uint64(m.OID), 10)),
				propsheet.Static("Foreign data wrapper", s.Wrapper),
				propsheet.Static("Server owner", s.Owner),
				propsheet.Note("A mapping is its server and its role: to map another role, create another. PUBLIC's serves every role with none of its own."),
			), nil, nil
		},
	}
}

// pageUserMappingOptions is a mapping's Options. It asks the gate nothing: the
// server shows the options only to a role that may alter them, and withheld
// ones (OptionsHidden) cannot be edited, since ALTER must say whether each is
// there.
func pageUserMappingOptions(sc *db.ServerConn, dbName, server, user string) propPage {
	return propPage{
		title: "Options",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			m, err := findUserMapping(ctx, sc, dbName, server, user)
			if err != nil {
				return nil, nil, err
			}
			if m.OptionsHidden {
				return propsheet.NewForm(
					propsheet.Section("Options"),
					propsheet.Note("The server withholds this mapping's options from the connected role. It shows them to the mapped role with USAGE on the server, "+
						"PUBLIC's to the server's owner, and all to a superuser."),
				), nil, nil
			}
			f, apply := optionsForm(m.Options, pgmo.IsSecretOption, mappingOptionsNote+" "+newSecretNote,
				sc.Server.DatabaseRef(dbName).UserMappingRef(server, user).AlterOptions)
			return f, apply, nil
		},
	}
}

// showUserMappingPropertiesFor opens User Mapping Properties, user "" for
// PUBLIC's.
func (a *App) showUserMappingPropertiesFor(sc *db.ServerConn, dbName, server, user string) {
	a.propDialog().showReloading(sc, dbName, "User Mapping Properties",
		"User mapping: "+(&pgmo.UserMapping{Server: server, User: user}).Signature(), "Database: "+dbName,
		func() []propPage { return userMappingPropPages(sc, dbName, server, user) },
		folderOf(dbName, NodeUserMappings))
}
