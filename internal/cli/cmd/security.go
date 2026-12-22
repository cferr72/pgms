package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// SecurityCommands is the security group: its node and its commands. Its
// summary names only what exists.
//
// Ported from gossms's security.go. PostgreSQL has one kind of principal —
// a role, cluster-wide — where SQL Server has logins, server roles,
// database users and database roles, so gossms's logins list, users list
// and roles list are one roles list (--type login is the logins), and
// --scope says where a privilege is read rather than what a principal is.
// --effective asks the server's has_*_privilege functions, which take any
// role: nothing is impersonated, so no role is refused it. The changes
// are security_grant.go and security_role_members.go.
func SecurityCommands(d Deps) []*spec.Command {
	return slices.Concat([]*spec.Command{
		{
			Path:    []string{"security"},
			Summary: "List the roles and a role's members, change the members, show what a role is granted or may effectively do, and grant or revoke it",
			Class:   spec.ClassRead,
		},
		{
			Path:    []string{"security", "roles"},
			Summary: "List the cluster's roles",
			Class:   spec.ClassRead,
		},
		securityRolesListCommand(d),
		securityRoleMembersCommand(d),
		securityPermissionsCommand(d),
	}, grantCommands(d), roleMemberCommands(d))
}

// The security commands' options. --type is object list's; --scope, not
// --server: --server is the connection option.
const (
	optScope     = "scope"
	optEffective = "effective"
)

// The role types roles list shows and --type picks: the TUI's Login Roles
// and Group Roles folders, and the roles PostgreSQL defines itself.
const (
	roleTypeLogin      = "login"
	roleTypeGroup      = "group"
	roleTypePredefined = "predefined"
)

// The scopes security permissions reads.
const (
	scopeDatabase = "database"
	scopeServer   = "server"
	scopeAll      = "all"
)

// roleType is r's type cell.
func roleType(r *pgmo.Role) string {
	switch {
	case r.IsPredefined():
		return roleTypePredefined
	case r.CanLogin:
		return roleTypeLogin
	}
	return roleTypeGroup
}

// namedRole reads the role name names — matched exactly, as libpq matches
// a role. Not in the cluster is NOT_FOUND.
func namedRole(ctx context.Context, srv *pgmo.Server, name string) (*pgmo.Role, error) {
	r, err := srv.RoleByName(ctx, name)
	if errors.Is(err, pgmo.ErrNotFound) {
		return nil, output.NewError(output.CodeNotFound, fmt.Sprintf("no role %s in the cluster", pgsql.QuoteIdent(name)),
			"Run `pgms security roles list --include-system` for the roles. The name is matched exactly, case included.")
	}
	if err != nil {
		return nil, readError(err)
	}
	return r, nil
}

// validUntilCell is a role's password expiry: NULL for none, -infinity for
// a password that is always expired.
func validUntilCell(t time.Time) *string {
	if t.Equal(pgmo.ValidUntilNegativeInfinity) {
		return ptr("-infinity")
	}
	return timeCell(t)
}

// grantNames is the roles at the other end of grants, comma-separated, each
// once (from 16 a role may be granted the same role by several grantors);
// NULL for none.
func grantNames(grants []pgmo.RoleMembership, member bool) *string {
	var names []string
	for _, g := range grants {
		name := g.Role
		if member {
			name = g.Member
		}
		if len(names) == 0 || names[len(names)-1] != name {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return ptr(strings.Join(names, ", "))
}

// superuserWarning is the warning for a superuser role: no privilege check
// applies to it, so what it is granted does not bound what it may do.
func superuserWarning(r *pgmo.Role) string {
	return fmt.Sprintf("%s is a superuser: every privilege check passes for it, whatever is granted.", pgsql.QuoteIdent(r.Name))
}

// --- roles list -------------------------------------------------------------

func securityRolesListCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"security", "roles", "list"},
		Summary: "List the cluster's roles: type, attributes, connection limit, password expiry, memberships",
		Description: "One row per role of the cluster (pg_roles, which every role may read), by name. A role is " +
			"the cluster's, not a database's: -d changes nothing here. type is login (LOGIN), group (NOLOGIN) or " +
			"predefined (the pg_* roles PostgreSQL defines itself, left out unless --include-system). " +
			"connection_limit is NULL for none; valid_until is the password's expiry, NULL for none, " +
			"-infinity for always expired — other authentication methods ignore it. members and member_of name " +
			"the direct grants, comma-separated, each role once: a member of a member is not listed (security " +
			"role-members shows each grant's options). Whether a role has a password is not read: pg_roles " +
			"hides it.",
		Options: append(ConnectOptions(),
			spec.Option{Name: optType, Type: spec.TypeEnum, Enum: []string{roleTypeLogin, roleTypeGroup, roleTypePredefined},
				Help: "Only roles of this type (predefined needs no --include-system)"},
			spec.Option{Name: optIncludeSystem, Type: spec.TypeBool, Help: "Also list the predefined roles (pg_monitor, pg_read_all_data…)"},
		),
		Class: spec.ClassRead,
		Run:   d.securityRolesList,
		Examples: []string{
			"pgms security roles list -p prod-ro",
			"pgms security roles list --type login -p prod-ro -o json",
		},
	}
}

func (d Deps) securityRolesList(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	only, _ := inv.Values[optType].(string)
	system := inv.Values[optIncludeSystem].(bool) || only == roleTypePredefined
	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	f := pgmo.ObjectFilter{}
	if !system {
		f.System = new(false)
	}
	roles, err := sc.Server.Roles(ctx, f)
	if err != nil {
		return res, readError(err)
	}
	set := output.Set{Name: "roles", Columns: []output.Column{
		{Name: "name", Type: "text"}, {Name: "oid", Type: "oid"}, {Name: "type", Type: "text"},
		{Name: "superuser", Type: "bool"}, {Name: "can_login", Type: "bool"}, {Name: "inherit", Type: "bool"},
		{Name: "create_role", Type: "bool"}, {Name: "create_db", Type: "bool"}, {Name: "replication", Type: "bool"},
		{Name: "bypass_rls", Type: "bool"}, {Name: "connection_limit", Type: "int4", Nullable: true},
		{Name: "valid_until", Type: "timestamptz", Nullable: true},
		{Name: "member_count", Type: "int4"}, {Name: "members", Type: "text", Nullable: true},
		{Name: "member_of", Type: "text", Nullable: true}, {Name: "comment", Type: "text", Nullable: true},
	}}
	for _, r := range roles {
		typ := roleType(r)
		if only != "" && typ != only {
			continue
		}
		var limit *string
		if r.ConnectionLimit >= 0 {
			limit = ptr(strconv.Itoa(r.ConnectionLimit))
		}
		members := grantNames(r.Members, true)
		count := 0
		if members != nil {
			count = strings.Count(*members, ", ") + 1
		}
		set.Rows = append(set.Rows, []*string{
			ptr(r.Name), ptr(strconv.FormatUint(uint64(r.OID), 10)), ptr(typ),
			boolCell(r.Superuser), boolCell(r.CanLogin), boolCell(r.Inherit),
			boolCell(r.CreateRole), boolCell(r.CreateDB), boolCell(r.Replication), boolCell(r.BypassRLS),
			limit, validUntilCell(r.ValidUntil), ptr(strconv.Itoa(count)), members,
			grantNames(r.MemberOf, false), nonEmpty(r.Comment),
		})
	}
	set.TotalRowCount = len(set.Rows)
	res.Sets = []output.Set{set}
	return res, nil
}

// --- role-members -----------------------------------------------------------

func securityRoleMembersCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"security", "role-members"},
		Summary: "List a role's direct members and each grant's options",
		Description: "The roles granted <role> directly, by member name then grantor: one row per grant, so from " +
			"16 a member granted the role by two grantors has two rows. type is the member's (login, group, " +
			"predefined). admin is WITH ADMIN OPTION (the member may grant the role on); inherit whether the " +
			"member holds the role's privileges without SET ROLE, and set whether it may SET ROLE to it — each " +
			"grant's option from 16; before 16 inherit is the member's INHERIT attribute and set always true. " +
			"A member that is itself a role with members is not expanded: ask for its members in turn. " +
			"pg_database_owner lists none: its one member, in each database, is that database's owner. The " +
			"name is matched exactly; not found is NOT_FOUND.",
		Args:    []spec.Arg{{Name: "role", Help: "Role name, exactly as stored", Required: true}},
		Options: ConnectOptions(),
		Class:   spec.ClassRead,
		Run:     d.securityRoleMembers,
		Examples: []string{
			"pgms security role-members pg_monitor -p prod-ro",
			"pgms security role-members app_readers -p dev -o json",
		},
	}
}

func (d Deps) securityRoleMembers(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	r, err := namedRole(ctx, sc.Server, inv.Args[0])
	if err != nil {
		return res, err
	}
	// The members' types: one listing rather than a read per member.
	types := map[string]string{}
	if len(r.Members) > 0 {
		all, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
		if err != nil {
			return res, readError(err)
		}
		for _, m := range all {
			types[m.Name] = roleType(m)
		}
	}
	res.Fields = []output.Field{
		{Key: "role", Value: r.Name}, {Key: "type", Value: roleType(r)},
		{Key: "memberCount", Value: strconv.Itoa(len(r.Members))},
	}
	if r.IsDatabaseOwnerRole() {
		res.Warnings = append(res.Warnings, "pg_database_owner has no explicit members: in each database its one member is the database's owner.")
	}
	set := output.Set{Name: "members", Columns: []output.Column{
		{Name: "name", Type: "text"}, {Name: "type", Type: "text", Nullable: true},
		{Name: "grantor", Type: "text", Nullable: true}, {Name: "admin", Type: "bool"},
		{Name: "inherit", Type: "bool"}, {Name: "set", Type: "bool"},
	}}
	for _, m := range r.Members {
		set.Rows = append(set.Rows, []*string{
			ptr(m.Member), nonEmpty(types[m.Member]), nonEmpty(m.Grantor),
			boolCell(m.Admin), boolCell(m.Inherit), boolCell(m.Set),
		})
	}
	set.TotalRowCount = len(set.Rows)
	res.Sets = []output.Set{set}
	return res, nil
}

// --- permissions ------------------------------------------------------------

func securityPermissionsCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"security", "permissions"},
		Summary: "Show the privileges a role is granted, or what it may effectively do",
		Description: "By default the explicit grants recorded to <role> itself (ACL entries naming it as grantee): " +
			"with --scope database (the default) on the connection database's objects (-d) — tables, views, " +
			"sequences and their columns, schemas, routines, types, languages, large objects, foreign-data " +
			"wrappers and servers; with --scope server on the cluster's shared objects — databases, " +
			"tablespaces, parameters; with --scope all on both, in every database an ACL there names the role " +
			"(pg_shdepend), each read through its own connection — one the caller cannot connect to is a " +
			"warning, the rest still listed. What the role holds through a membership, by owning an object or " +
			"as a superuser is not a grant to it: memberOf names its direct roles, and security permissions on " +
			"each shows theirs. --effective asks the server instead what the role may do once memberships, " +
			"PUBLIC, ownership and superuser are resolved (has_database_privilege and its kin): on the " +
			"connection's database and each of its schemas but the system ones, or with --scope server on " +
			"every database, tablespace and parameter with an ACL, and which other roles it holds (USAGE: " +
			"their privileges without SET ROLE) or may take on (MEMBER) — not tables or other objects inside " +
			"a schema. Any role may ask about any other; nothing is impersonated. The name is matched exactly; " +
			"not found is NOT_FOUND.",
		Args: []spec.Arg{{Name: "role", Help: "Role name, exactly as stored", Required: true}},
		Options: append(ConnectOptions(),
			spec.Option{Name: optScope, Type: spec.TypeEnum, Enum: []string{scopeDatabase, scopeServer, scopeAll}, Default: scopeDatabase,
				Help: "database: the connection database's objects; server: the shared objects; all: both, in every database naming the role (not with --effective)"},
			spec.Option{Name: optEffective, Type: spec.TypeBool,
				Help: "What the role may do once memberships, ownership and superuser are resolved, instead of its explicit grants"},
		),
		Class: spec.ClassRead,
		Run:   d.securityPermissions,
		Examples: []string{
			"pgms security permissions app_reader -p prod-ro -d sales",
			"pgms security permissions app_reader -p prod-ro -d sales --effective",
			"pgms security permissions etl --scope all -p prod-ro -o json",
		},
	}
}

func (d Deps) securityPermissions(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	scope := inv.Values[optScope].(string)
	effective := inv.Values[optEffective].(bool)
	if effective && scope == scopeAll {
		return &output.Result{}, usageError("--effective takes --scope database or server, not all",
			"--scope server answers for every database's CONNECT, CREATE and TEMPORARY; --scope database (with -d) for one database's schemas.")
	}
	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	r, err := namedRole(ctx, sc.Server, inv.Args[0])
	if err != nil {
		return res, err
	}
	mode := "explicit"
	if effective {
		mode = "effective"
	}
	res.Fields = []output.Field{
		{Key: "role", Value: r.Name}, {Key: "type", Value: roleType(r)},
		{Key: "superuser", Value: boolText(r.Superuser)}, {Key: "scope", Value: scope}, {Key: "mode", Value: mode},
	}
	if memberOf := grantNames(r.MemberOf, false); memberOf != nil {
		res.Fields = append(res.Fields, output.Field{Key: "memberOf", Value: *memberOf})
	} else {
		res.Fields = append(res.Fields, output.Field{Key: "memberOf", Null: true})
	}
	if r.Superuser {
		res.Warnings = append(res.Warnings, superuserWarning(r))
	}

	var set output.Set
	if effective {
		set, err = effectivePrivilegesSet(ctx, sc.Server, r, scope)
	} else {
		set, err = explicitPrivilegesSet(ctx, sc.Server, r, scope, res)
	}
	if err != nil {
		return res, err
	}
	res.Sets = []output.Set{set}
	return res, nil
}

// explicitPrivilegesSet is the explicit form's permissions set: the grants
// to r the scope's ACLs record (pgmo's RolePrivileges, the TUI's Privileges
// page, less the grants r made to others). An unreadable database under
// --scope all is a warning on res.
func explicitPrivilegesSet(ctx context.Context, srv *pgmo.Server, r *pgmo.Role, scope string, res *output.Result) (output.Set, error) {
	set := output.Set{Name: "permissions", Columns: []output.Column{
		{Name: "database", Type: "text", Nullable: true}, {Name: "type", Type: "text"},
		{Name: "object", Type: "text"}, {Name: "column", Type: "text", Nullable: true},
		{Name: "privilege", Type: "text"}, {Name: "grantor", Type: "text", Nullable: true},
		{Name: "grantable", Type: "bool"},
	}}
	add := func(database *string, ps []pgmo.RolePrivilege) {
		for _, p := range ps {
			if p.Grantee != r.Name {
				continue
			}
			set.Rows = append(set.Rows, []*string{database, ptr(p.Type), ptr(p.Identity), nonEmpty(p.Column),
				ptr(string(p.Privilege)), nonEmpty(p.Grantor), boolCell(p.Grantable)})
		}
	}
	if scope != scopeDatabase {
		ps, err := srv.RolePrivileges(ctx, r.Name)
		if err != nil {
			return set, readError(err)
		}
		add(nil, ps)
	}
	var databases []string
	switch scope {
	case scopeDatabase:
		databases = []string{srv.CurrentDatabase()}
	case scopeAll:
		var err error
		if databases, err = srv.DependentDatabases(ctx, r.Address()); err != nil {
			return set, readError(err)
		}
	}
	for _, name := range databases {
		ps, err := srv.DatabaseRef(name).RolePrivileges(ctx, r.Name)
		switch {
		case err == nil:
			add(ptr(name), ps)
		case scope == scopeDatabase, ctx.Err() != nil:
			return set, readError(err)
		default:
			res.Warnings = append(res.Warnings, fmt.Sprintf("database %s not read: %v.", pgsql.QuoteIdent(name), err))
		}
	}
	set.TotalRowCount = len(set.Rows)
	return set, nil
}

// effectivePrivilegesSet is --effective's permissions set: what r may do in
// the connection's database, or with scope server cluster-wide.
func effectivePrivilegesSet(ctx context.Context, srv *pgmo.Server, r *pgmo.Role, scope string) (output.Set, error) {
	set := output.Set{Name: "permissions", Columns: []output.Column{
		{Name: "type", Type: "text"}, {Name: "name", Type: "text"}, {Name: "privilege", Type: "text"},
	}}
	var (
		ps  []pgmo.EffectivePrivilege
		err error
	)
	if scope == scopeServer {
		ps, err = srv.EffectivePrivileges(ctx, r.Name)
	} else {
		ps, err = srv.DatabaseRef(srv.CurrentDatabase()).EffectivePrivileges(ctx, r.Name)
	}
	if err != nil {
		return set, readError(err)
	}
	for _, p := range ps {
		set.Rows = append(set.Rows, []*string{ptr(p.Type), ptr(p.Name), ptr(string(p.Privilege))})
	}
	set.TotalRowCount = len(set.Rows)
	return set, nil
}
