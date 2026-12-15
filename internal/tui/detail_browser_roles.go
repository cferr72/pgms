package tui

import (
	"context"
	"strconv"

	"github.com/radix29/pgmo"
	dbconn "github.com/radix29/pgms/internal/db"
)

// detail_browser_roles.go is a role's tabbed Details (gossms's
// detail_browser_roles.go, e87fac0), on detail_browser_principal.go's pane:
// what each page reads and says it shows. A PostgreSQL role is the
// cluster's, so where gossms's database role reads one database, the
// Privileges and Ownership pages read every database the role appears in
// (pg_shdepend, through pgmo's Dependents) and the cluster's shared objects.

var roleDetailTabs = []string{"General", "Members", "Member of", "Privileges", "Ownership"}

// roleDetailTypes are the node types of a role's pages, General first: the
// role's own (a login or group role), then the hidden page folders.
func roleDetailTypes(role NodeType) []NodeType {
	return []NodeType{role, NodeRoleMembers, NodeRoleMemberOf, NodeRolePrivileges, NodeRoleOwnership}
}

// roleDetailsInfo is page tab's description line under the tab bar.
func roleDetailsInfo(_ *explorerNode, tab int) string {
	switch tab {
	case 1:
		return "Roles granted this role directly; members of a member are not listed.\n" +
			"Inherit and Set are each grant's options (16+); before 16 Inherit is the member's attribute."
	case 2:
		return "Roles this role was granted directly; no nested membership expansion.\n" +
			"Inherit and Set are each grant's options (16+); before 16 Inherit is this role's attribute."
	case 3:
		return "Privileges granted to this role or by it, and the policies naming it, in every database it\n" +
			"appears in and cluster-wide. Explicit grants only: an owner's own rights are on Ownership."
	case 4:
		return "Objects this role owns, in every database and cluster-wide (databases, tablespaces):\n" +
			"what DROP ROLE needs reassigned first (REASSIGN OWNED). A database you cannot connect to shows why."
	}
	return "A cluster-wide role: its attributes, membership and settings.\n" +
		"Use Properties to make changes."
}

// roleDetailsResult reads node's page: node.data.Type says which, Name is
// the role.
func roleDetailsResult(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode) *detailResult {
	r := &detailResult{}
	role, err := sc.Server.RoleByName(ctx, node.data.Name)
	if err != nil {
		r.err = err
		return r
	}
	switch node.data.Type {
	case NodeRoleMembers:
		r.cols = roleMembershipColumns("Member")
		for _, m := range role.Members {
			r.rows = append(r.rows, roleMembershipRow(m.Member, m))
		}
	case NodeRoleMemberOf:
		r.cols = roleMembershipColumns("Role")
		for _, m := range role.MemberOf {
			r.rows = append(r.rows, roleMembershipRow(m.Role, m))
		}
	case NodeRolePrivileges:
		return rolePrivileges(ctx, sc, role)
	case NodeRoleOwnership:
		return roleOwnership(ctx, sc, role)
	default:
		r.cols, r.rows = propertyValueColumns, roleGeneralRows(role)
	}
	return r
}

// roleGeneralRows are the General page's: the role's attributes, its
// membership counts and its settings.
func roleGeneralRows(role *pgmo.Role) [][]string {
	kind := "Group role"
	switch {
	case role.IsPredefined():
		kind = "Predefined role"
	case role.CanLogin:
		kind = "Login role"
	}
	rows := [][]string{
		{"Role name", role.Name},
		{"Role type", kind},
		{"Superuser", boolStr(role.Superuser)},
		{"Can login", boolStr(role.CanLogin)},
		{"Inherit", boolStr(role.Inherit)},
		{"Create role", boolStr(role.CreateRole)},
		{"Create database", boolStr(role.CreateDB)},
		{"Replication", boolStr(role.Replication)},
		{"Bypass RLS", boolStr(role.BypassRLS)},
		{"Connection limit", connectionLimit(role.ConnectionLimit)},
		{"Password valid until", validUntil(role.ValidUntil)},
		{"Direct members", strconv.Itoa(len(role.Members))},
		{"Member of (direct)", strconv.Itoa(len(role.MemberOf))},
	}
	if len(role.Settings) > 0 {
		rows = append(rows, []string{"Settings", settingsText(role.Settings)})
	}
	for _, d := range role.DatabaseSettings {
		rows = append(rows, []string{"Settings in " + d.Database, settingsText(d.Settings)})
	}
	return append(rows, []string{"Comment", oneLine(role.Comment)})
}

// roleMembershipColumns are a membership page's, other naming the role at
// the grant's other end.
func roleMembershipColumns(other string) []string {
	return []string{other, "Grantor", "Admin", "Inherit", "Set"}
}

// roleMembershipRow is one grant of a membership page.
func roleMembershipRow(other string, m pgmo.RoleMembership) []string {
	return []string{other, m.Grantor, boolStr(m.Admin), boolStr(m.Inherit), boolStr(m.Set)}
}

// sharedObjectsDatabase is the Database cell of a cluster-wide object (a
// database, tablespace or parameter).
const sharedObjectsDatabase = "(cluster)"

// roleAcross reads a page that spans the cluster: the shared objects'
// rows (shared), then each database's (perDatabase) for every database
// role appears in (pg_shdepend: it owns an object there, or an ACL or
// policy there names it). A database that cannot be read (no CONNECT,
// datallowconn off, dropped since) is an Unavailable row and leaves the
// page uncached; the rest is shown.
func roleAcross(ctx context.Context, sc *dbconn.ServerConn, role *pgmo.Role, cols []string,
	shared func(context.Context) ([][]string, error),
	perDatabase func(context.Context, *pgmo.Database) ([][]string, error)) *detailResult {
	r := &detailResult{cols: cols}
	// unavailable is a read that failed: its database, why, and no cache.
	unavailable := func(database string, err error) {
		r.uncacheable = true
		row := make([]string, len(r.cols))
		row[0], row[1], row[2] = database, "Unavailable", displayError(err).Error()
		r.rows = append(r.rows, row)
	}
	add := func(database string, rows [][]string) {
		for _, row := range rows {
			r.rows = append(r.rows, append([]string{database}, row...))
		}
	}
	if rows, err := shared(ctx); err != nil {
		unavailable(sharedObjectsDatabase, err)
	} else {
		add(sharedObjectsDatabase, rows)
	}
	databases, err := sc.Server.DependentDatabases(ctx, role.Address())
	if err != nil {
		unavailable("(databases)", err)
		return r
	}
	for _, name := range databases {
		rows, err := perDatabase(ctx, sc.Server.DatabaseRef(name))
		if err != nil {
			unavailable(name, err)
			continue
		}
		add(name, rows)
	}
	return r
}

// roleOwnership is the Ownership page: the objects role owns.
func roleOwnership(ctx context.Context, sc *dbconn.ServerConn, role *pgmo.Role) *detailResult {
	owned := func(deps []pgmo.Dependency, err error) ([][]string, error) {
		var rows [][]string
		for _, d := range deps {
			if d.Kind == pgmo.DependencyOwner {
				rows = append(rows, []string{d.Type, d.Identity})
			}
		}
		return rows, err
	}
	addr := role.Address()
	return roleAcross(ctx, sc, role, []string{"Database", "Type", "Object"},
		func(ctx context.Context) ([][]string, error) { return owned(sc.Server.Dependents(ctx, addr)) },
		func(ctx context.Context, d *pgmo.Database) ([][]string, error) { return owned(d.Dependents(ctx, addr)) })
}

// rolePrivilegeColumns are the Privileges page's.
var rolePrivilegeColumns = []string{"Database", "Type", "Object", "Column", "Privilege", "Grantee", "Grantor", "Grantable"}

// rolePrivilegeRows are ps as the Privileges page's rows, after the
// Database cell; PUBLIC is named as GRANT names it.
func rolePrivilegeRows(ps []pgmo.RolePrivilege) [][]string {
	rows := make([][]string, len(ps))
	for i, p := range ps {
		grantee := p.Grantee
		if p.IsPublic() {
			grantee = "PUBLIC"
		}
		rows[i] = []string{p.Type, p.Identity, p.Column, string(p.Privilege), grantee, p.Grantor, boolStr(p.Grantable)}
	}
	return rows
}

// rolePrivileges is the Privileges page: every privilege an ACL records
// granted to role or by it (pgmo's RolePrivileges), and in each database
// the row-level security policies naming it, as a "policy" row on the
// policy's table.
func rolePrivileges(ctx context.Context, sc *dbconn.ServerConn, role *pgmo.Role) *detailResult {
	addr := role.Address()
	return roleAcross(ctx, sc, role, rolePrivilegeColumns,
		func(ctx context.Context) ([][]string, error) {
			ps, err := sc.Server.RolePrivileges(ctx, role.Name)
			return rolePrivilegeRows(ps), err
		},
		func(ctx context.Context, d *pgmo.Database) ([][]string, error) {
			ps, err := d.RolePrivileges(ctx, role.Name)
			if err != nil {
				return nil, err
			}
			deps, err := d.Dependents(ctx, addr)
			if err != nil {
				return nil, err
			}
			rows := rolePrivilegeRows(ps)
			for _, dep := range deps {
				if dep.Kind == pgmo.DependencyPolicyRole {
					rows = append(rows, []string{dep.Type, dep.Identity, "", "policy " + dep.Part, role.Name, "", ""})
				}
			}
			return rows, nil
		})
}
