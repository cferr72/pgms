package cmd

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/cli/connect"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/config"
)

// AgentContextCommand is `agent context`: the live facts an agent grounds
// itself in. `agent guide` takes the same connection options and, given one,
// adds this command's answer as its last section.
//
// Ported from gossms's agent.go. gossms's missing_permissions set and
// --target-database wait for the first pgms command that needs a privilege
// beyond connecting (docs/open-threads.md W15): the commands pgms has so far
// need none, so the set would always be empty.
func AgentContextCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"agent", "context"},
		Summary: "Show what a profile reaches: server, role, database, ceiling, databases, profiles",
		Description: "Connects as every command will and reports what an agent should know before it acts: the " +
			"server's version, whether it is a standby and the managed service it runs on, the role privileges " +
			"are checked against (current_user) with its attributes and the predefined roles whose privileges " +
			"it holds, the connection's database and the role's privileges there, the default --allow and the " +
			"profile's ceiling (max_allow) that caps it, every database with whether the role may connect to " +
			"it, and the profiles saved on this machine. A read that fails is a warning, and what it would have " +
			"said is null.",
		Options: ConnectOptions(),
		Class:   spec.ClassRead,
		Run:     d.agentContext,
		Examples: []string{
			"pgms agent context -p dev",
			"pgms agent context -p dev -o json",
			"pgms agent context --service pg18",
		},
	}
}

func (d Deps) agentContext(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	cfg, profile, ceiling, err := d.profileCeiling(inv)
	if err != nil {
		return nil, err
	}
	_, sc, err := d.dial(ctx, inv, cfg, profile, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	srv := sc.Server

	maxAllow, source := string(ceiling), "profile"
	switch {
	case profile == "":
		maxAllow, source = string(config.AllowAdmin), "none (ad-hoc connection: only --allow applies)"
	default:
		if p, err := cfg.ProfileByName(profile); err == nil && p.MaxAllow == "" {
			source = "default (the profile sets no max_allow)"
		}
	}

	info, err := srv.Info(ctx)
	if err != nil {
		res.Warnings = append(res.Warnings, "The server's details were not read: "+err.Error())
	}
	caps, err := srv.Capabilities(ctx)
	if err != nil {
		res.Warnings = append(res.Warnings, "The role's attributes and predefined roles were not probed: "+err.Error())
	}
	privs, err := srv.DatabasePrivileges(ctx)
	if err != nil {
		res.Warnings = append(res.Warnings, "Database privileges were not read: "+err.Error())
	}

	role := sc.User()
	if caps.Probed() {
		role = caps.Role
	}
	database := srv.CurrentDatabase()
	p, ok := privs[database]
	dbPrivs := output.Field{Key: "databasePrivileges", Null: !ok}
	if ok {
		dbPrivs.Value = strings.Join(heldPrivileges(p), ", ")
	}
	res.Fields = slices.Concat([]output.Field{
		{Key: "profile", Value: profile, Null: profile == ""},
		{Key: "address", Value: sc.Address()},
		{Key: "serverVersion", Value: srv.Version().String()},
		{Key: "majorVersion", Value: strconv.Itoa(srv.Version().Major())},
	}, infoFields(info), []output.Field{
		{Key: "role", Value: role},
	}, capabilityFields(caps), []output.Field{
		{Key: "database", Value: database},
		dbPrivs,
		{Key: "defaultAllow", Value: string(spec.ClassRead)},
		{Key: "maxAllow", Value: maxAllow},
		{Key: "maxAllowSource", Value: source},
	})

	res.Sets = append(res.Sets, contextDatabases(ctx, srv, privs, res))
	profiles, err := d.contextProfiles(cfg, profile)
	if err != nil {
		res.Warnings = append(res.Warnings, "Profiles were not read: "+err.Error())
	}
	res.Sets = append(res.Sets, profiles)
	return res, nil
}

// infoFields is what Server.Info adds to the record: null when it was not
// read.
func infoFields(info *pgmo.ServerInfo) []output.Field {
	if info == nil {
		return []output.Field{{Key: "inRecovery", Null: true}, {Key: "managedService", Null: true}}
	}
	return []output.Field{
		{Key: "inRecovery", Value: boolText(info.InRecovery)},
		{Key: "managedService", Value: string(info.Managed)},
	}
}

// capabilityFields is the role's cluster-scope capabilities: null when they
// were not probed, since "not probed" is not "not held".
func capabilityFields(caps *pgmo.Capabilities) []output.Field {
	if !caps.Probed() {
		return []output.Field{{Key: "isSuperuser", Null: true}, {Key: "roleAttributes", Null: true},
			{Key: "predefinedRoles", Null: true}}
	}
	var attrs []string
	for _, a := range []struct {
		name string
		held bool
	}{
		{"CREATEROLE", caps.CreateRole}, {"CREATEDB", caps.CreateDB},
		{"REPLICATION", caps.Replication}, {"BYPASSRLS", caps.BypassRLS},
	} {
		if a.held {
			attrs = append(attrs, a.name)
		}
	}
	var roles []string
	for _, r := range pgmo.ProbedPredefinedRoles {
		if caps.InRole(r) {
			roles = append(roles, r)
		}
	}
	return []output.Field{
		{Key: "isSuperuser", Value: boolText(caps.IsSuperuser())},
		{Key: "roleAttributes", Value: strings.Join(attrs, ", ")},
		{Key: "predefinedRoles", Value: strings.Join(roles, ", ")},
	}
}

// heldPrivileges is the database privileges p holds, in GRANT's words.
func heldPrivileges(p pgmo.DatabasePrivileges) []string {
	var out []string
	for _, h := range []struct {
		name string
		held bool
	}{{"CREATE", p.Create}, {"CONNECT", p.Connect}, {"TEMPORARY", p.Temporary}} {
		if h.held {
			out = append(out, h.name)
		}
	}
	return out
}

// contextDatabases is every database of the cluster and what the role may
// do with it: accessible is DatabasePrivileges.CanConnect (CONNECT held, and
// the database takes connections), create and temporary its privileges —
// NULL when the privileges were not read.
func contextDatabases(ctx context.Context, srv *pgmo.Server, privs map[string]pgmo.DatabasePrivileges,
	res *output.Result) output.Set {
	set := output.Set{Name: "databases", Columns: []output.Column{
		{Name: "name", Type: "name"}, {Name: "accessible", Type: "bool", Nullable: true},
		{Name: "create", Type: "bool", Nullable: true}, {Name: "temporary", Type: "bool", Nullable: true},
		{Name: "is_template", Type: "bool"},
	}}
	dbs, err := srv.Databases(ctx, pgmo.ObjectFilter{})
	if err != nil {
		res.Warnings = append(res.Warnings, "Databases were not read: "+err.Error())
		return set
	}
	for _, db := range dbs {
		var accessible, create, temporary *string
		if p, ok := privs[db.Name]; ok {
			accessible, create, temporary = boolCell(p.CanConnect()), boolCell(p.Create), boolCell(p.Temporary)
		}
		set.Rows = append(set.Rows, []*string{ptr(db.Name), accessible, create, temporary, boolCell(db.IsTemplate)})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// contextProfiles is the saved profiles, by name. An ad-hoc call has read no
// configuration yet; it reads it here, and a failure is only a warning.
func (d Deps) contextProfiles(cfg *config.Config, profile string) (output.Set, error) {
	set := output.Set{Name: "profiles", Columns: []output.Column{
		{Name: "name"}, {Name: "server"}, {Name: "database"}, {Name: "max_allow"},
	}}
	if profile == "" {
		loaded, err := d.load()
		if err != nil {
			return set, err
		}
		cfg = loaded
	}
	for _, c := range cfg.Profiles() {
		set.Rows = append(set.Rows, []*string{ptr(c.Profile), ptr(connect.Address(c)), ptr(c.Database),
			ptr(string(c.Ceiling()))})
	}
	set.TotalRowCount = len(set.Rows)
	return set, nil
}

// boolText is a record field's boolean.
func boolText(b bool) string { return strconv.FormatBool(b) }

// boolCell is a bool column's cell.
func boolCell(b bool) *string { return ptr(boolText(b)) }
