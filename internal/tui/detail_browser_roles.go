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
		return "Objects whose privileges (ACL), initial privileges or policies name this role, as grantee\n" +
			"or grantor, in every database it appears in. The privileges themselves: the object's Properties."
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
		return roleDependents(ctx, sc, role, true)
	case NodeRoleOwnership:
		return roleDependents(ctx, sc, role, false)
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

// roleDependents is the Privileges page (privileges) or the Ownership page:
// the objects role's pg_shdepend edges reach, the cluster's shared objects
// first, then each database's that names it. A database that cannot be read
// (no CONNECT, datallowconn off, dropped since) is an Unavailable row and
// leaves the page uncached; the rest is shown.
func roleDependents(ctx context.Context, sc *dbconn.ServerConn, role *pgmo.Role, privileges bool) *detailResult {
	r := &detailResult{cols: []string{"Database", "Type", "Object"}}
	if privileges {
		r.cols = append(r.cols, "Via")
	}
	addr := role.Address()
	add := func(database string, deps []pgmo.Dependency) {
		for _, d := range deps {
			via, ok := roleDependentVia(d.Kind, privileges)
			if !ok {
				continue
			}
			row := []string{database, d.Type, d.Identity}
			if privileges {
				row = append(row, via)
			}
			r.rows = append(r.rows, row)
		}
	}
	// unavailable is a read that failed: its database, why, and no cache.
	unavailable := func(database string, err error) {
		r.uncacheable = true
		row := make([]string, len(r.cols))
		row[0], row[1], row[2] = database, "Unavailable", displayError(err).Error()
		r.rows = append(r.rows, row)
	}
	shared, err := sc.Server.Dependents(ctx, addr)
	if err != nil {
		unavailable(sharedObjectsDatabase, err)
	}
	add(sharedObjectsDatabase, shared)
	databases, err := sc.Server.DependentDatabases(ctx, addr)
	if err != nil {
		unavailable("(databases)", err)
		return r
	}
	for _, name := range databases {
		deps, err := sc.Server.DatabaseRef(name).Dependents(ctx, addr)
		if err != nil {
			unavailable(name, err)
			continue
		}
		add(name, deps)
	}
	return r
}

// roleDependentVia is the Via cell of an edge of kind, and whether it
// belongs on the page: the Ownership page takes owner edges, the
// Privileges page the ACL, initial-ACL and policy ones. A tablespace edge
// (a partitioned table's) names no role and is on neither.
func roleDependentVia(kind pgmo.DependencyKind, privileges bool) (string, bool) {
	if !privileges {
		return "", kind == pgmo.DependencyOwner
	}
	switch kind {
	case pgmo.DependencyPrivilege:
		return "privileges", true
	case pgmo.DependencyInitialPrivilege:
		return "initial privileges", true
	case pgmo.DependencyPolicyRole:
		return "policy", true
	}
	return "", false
}
