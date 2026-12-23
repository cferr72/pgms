package cmd

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// db create and db drop: gossms's, both admin, over CREATE and DROP DATABASE.
// The options are New Database's; gossms's --recovery and --compat have no
// PostgreSQL counterpart.

// db create's and db drop's own options.
const (
	optOwner            = "owner"
	optTemplate         = "template"
	optTablespace       = "tablespace"
	optEncoding         = "encoding"
	optLocale           = "locale"
	optLocaleProvider   = "locale-provider"
	optLCCollate        = "lc-collate"
	optLCCType          = "lc-ctype"
	optICULocale        = "icu-locale"
	optICURules         = "icu-rules"
	optBuiltinLocale    = "builtin-locale"
	optConnectionLimit  = "connection-limit"
	optCloseConnections = "close-connections"
)

// maxNameBytes is NAMEDATALEN - 1: the server truncates a longer name, and
// the database made would not be the one named.
const maxNameBytes = 63

// objectInUse is SQLSTATE object_in_use: DROP DATABASE and SET TABLESPACE
// against a database with other sessions, prepared transactions or
// replication slots.
const objectInUse = "55006"

var localeProviders = map[string]pgmo.LocaleProvider{
	"libc":    pgmo.LocaleProviderLibc,
	"icu":     pgmo.LocaleProviderICU,
	"builtin": pgmo.LocaleProviderBuiltin,
}

func dbCreateCommands(d Deps) []*spec.Command {
	nameArg := spec.Arg{Name: "name", Help: "Database name, taken exactly as given", Required: true}
	text := func(name, help string) spec.Option { return spec.Option{Name: name, Type: spec.TypeString, Help: help} }
	return []*spec.Command{
		{
			Path:    []string{"db", "create"},
			Summary: "Create a database",
			Description: "CREATE DATABASE, as the New Database dialog sends it. Needs --allow admin, and CREATEDB " +
				"or a superuser (without: exit 9). An option not given is left to the server: the connected role as " +
				"owner, template1 copied, with its encoding, locale and tablespace. A locale or encoding other than " +
				"the template's needs --template template0. --icu-rules needs PostgreSQL 16, --builtin-locale and " +
				"--locale-provider builtin 17 (older: exit 11). A name already on the server, or over 63 bytes, is " +
				"exit 2 and a template that is not there exit 8, before anything runs. --dry-run prints the " +
				"statement and what the database would be, from the template read; otherwise the record is the " +
				"database read back.",
			Args: []spec.Arg{nameArg},
			Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
				text(optOwner, "Owning role; default the connected one"),
				text(optTemplate, "Database to copy; default template1"),
				text(optTablespace, "Default tablespace; default the template's"),
				text(optEncoding, "Encoding, such as UTF8; default the template's"),
				{Name: optLocaleProvider, Type: spec.TypeEnum, Enum: []string{"libc", "icu", "builtin"},
					Help: "Locale provider; default the template's"},
				text(optLocale, "Locale: LC_COLLATE and LC_CTYPE, and the provider's own"),
				text(optLCCollate, "LC_COLLATE"),
				text(optLCCType, "LC_CTYPE"),
				text(optICULocale, "ICU locale"),
				text(optICURules, "ICU tailoring rules (16+)"),
				text(optBuiltinLocale, "Builtin provider's locale (17+)"),
				{Name: optConnectionLimit, Type: spec.TypeInt, Help: "Most concurrent connections, -1 for no limit"},
			}),
			Class: spec.ClassAdmin,
			Run:   d.dbCreate,
			Examples: []string{
				"pgms db create scratch -p dev --allow admin --dry-run",
				"pgms db create scratch --owner app --template template0 --locale C -p dev --allow admin",
			},
		},
		{
			Path:    []string{"db", "drop"},
			Summary: "Drop a database, its files deleted",
			Description: "DROP DATABASE. Needs --allow admin, --confirm with the database's name exactly as given " +
				"(exit 7 without, before connecting), and ownership of the database or a superuser (without: exit 9). " +
				"A template database is refused with exit 7 (db set --option IS_TEMPLATE=OFF first) and the " +
				"connection's own database with exit 2 (connect elsewhere: -d postgres), before anything is sent. " +
				"A database with other sessions is exit 7; --close-connections adds WITH (FORCE), which terminates " +
				"them, rolling back their work, and does not get past a prepared transaction, an active replication " +
				"slot or a subscription. The record is the database as it stands before the drop. --dry-run prints " +
				"the statement; otherwise dropped says whether pg_database still holds the name afterwards.",
			Args: []spec.Arg{nameArg},
			Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
				{Name: optConfirm, Type: spec.TypeString, Help: "The database's name again, exactly as given: accepts the drop"},
				{Name: optCloseConnections, Type: spec.TypeBool,
					Help: "Terminate the database's sessions (WITH (FORCE)) instead of failing while it is in use"},
			}),
			Class: spec.ClassAdmin,
			Run:   d.dbDrop,
			Examples: []string{
				"pgms db drop scratch --confirm scratch -p dev --allow admin --dry-run",
				"pgms db drop scratch --confirm scratch --close-connections -p dev --allow admin",
			},
		},
	}
}

// dbCreateRequest is db create's request from its options, checked before
// connecting.
func dbCreateRequest(inv *spec.Invocation) (pgmo.CreateDatabaseRequest, error) {
	req := pgmo.CreateDatabaseRequest{Name: inv.Args[0]}
	switch {
	case req.Name == "":
		return req, usageError("the database name is empty", "")
	case len(req.Name) > maxNameBytes:
		return req, usageError(fmt.Sprintf("the database name is over %d bytes", maxNameBytes),
			"The server would truncate it: give a shorter one.")
	}
	for _, o := range []struct {
		name string
		to   *string
	}{
		{optOwner, &req.Owner}, {optTemplate, &req.Template}, {optTablespace, &req.Tablespace},
		{optEncoding, &req.Encoding}, {optLocale, &req.Locale}, {optLCCollate, &req.Collate},
		{optLCCType, &req.CType}, {optICULocale, &req.ICULocale}, {optICURules, &req.ICURules},
		{optBuiltinLocale, &req.BuiltinLocale},
	} {
		if !inv.Given[o.name] {
			continue
		}
		// pgmo leaves an empty field out of the statement.
		if *o.to = inv.Values[o.name].(string); *o.to == "" {
			return req, usageError("--"+o.name+": empty", "Leave the option out for the server's default.")
		}
	}
	if p, _ := inv.Values[optLocaleProvider].(string); p != "" {
		req.LocaleProvider = localeProviders[p]
	}
	if inv.Given[optConnectionLimit] {
		n := inv.Values[optConnectionLimit].(int)
		if n < -1 || n > math.MaxInt32 {
			return req, usageError(fmt.Sprintf("--connection-limit %d: it is -1 (none) or more", n), "")
		}
		req.ConnectionLimit = &n
	}
	return req, nil
}

// databaseFields is db create's record of a database made, or to be made.
func databaseFields(db *pgmo.Database) []output.Field {
	return []output.Field{
		{Key: "name", Value: db.Name},
		{Key: "owner", Value: db.Owner},
		{Key: "encoding", Value: db.Encoding},
		{Key: "localeProvider", Value: db.LocaleProvider.String()},
		{Key: "collate", Value: db.Collate},
		{Key: "ctype", Value: db.CType},
		{Key: "locale", Value: db.Locale, Null: db.Locale == ""},
		{Key: "tablespace", Value: db.Tablespace},
		{Key: "connectionLimit", Value: strconv.Itoa(db.ConnectionLimit)},
	}
}

// plannedDatabase is what req would create: template's facts, req's over
// them.
func plannedDatabase(req pgmo.CreateDatabaseRequest, template *pgmo.Database, role string) *pgmo.Database {
	p := *template
	p.Name, p.Owner, p.ConnectionLimit = req.Name, role, -1
	if req.LocaleProvider != "" && req.LocaleProvider != p.LocaleProvider {
		p.LocaleProvider, p.Locale = req.LocaleProvider, ""
	}
	set := func(to *string, v string) {
		if v != "" {
			*to = v
		}
	}
	set(&p.Owner, req.Owner)
	set(&p.Encoding, req.Encoding)
	set(&p.Tablespace, req.Tablespace)
	set(&p.Collate, req.Locale)
	set(&p.CType, req.Locale)
	if p.LocaleProvider != pgmo.LocaleProviderLibc {
		set(&p.Locale, req.Locale)
	}
	set(&p.Collate, req.Collate)
	set(&p.CType, req.CType)
	switch p.LocaleProvider {
	case pgmo.LocaleProviderICU:
		set(&p.Locale, req.ICULocale)
	case pgmo.LocaleProviderBuiltin:
		set(&p.Locale, req.BuiltinLocale)
	}
	if req.ConnectionLimit != nil {
		p.ConnectionLimit = *req.ConnectionLimit
	}
	return &p
}

func (d Deps) dbCreate(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	req, err := dbCreateRequest(inv)
	if err != nil {
		return nil, err
	}
	res := &output.Result{}
	sc, err := d.connectGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	srv := sc.Server

	switch _, err := srv.DatabaseByName(ctx, req.Name); {
	case err == nil:
		return res, usageError(fmt.Sprintf("database %s already exists", pgsql.QuoteIdent(req.Name)),
			"Choose another name, or drop it first with db drop.")
	case !errors.Is(err, pgmo.ErrNotFound):
		return res, readError(err)
	}
	templateName := req.Template
	if templateName == "" {
		templateName = "template1"
	}
	template, err := namedDatabase(ctx, srv, templateName, res)
	if err != nil {
		return res, err
	}
	res.Database = req.Name

	create := func(ctx context.Context) error {
		_, err := srv.CreateDatabase(ctx, req)
		return err
	}
	if dryRun(inv) {
		res.Fields = databaseFields(plannedDatabase(req, template, sc.User()))
		return res, applyWrite(ctx, inv, res, create)
	}
	werr := applyWrite(ctx, inv, res, create)
	made, err := srv.DatabaseByName(ctx, req.Name)
	if err != nil {
		if werr != nil {
			return res, werr
		}
		e := readError(err)
		e.Message = "the database was created, but could not be read back: " + e.Message
		return res, e
	}
	if werr != nil {
		return res, werr
	}
	res.Fields = slices.Concat(databaseFields(made), res.Fields)
	return res, nil
}

// dropConfirmed is db drop's --confirm check, before connecting: it must
// repeat the name exactly as given, else BLOCKED.
func dropConfirmed(inv *spec.Invocation) error {
	name := inv.Args[0]
	confirm, _ := inv.Values[optConfirm].(string)
	if confirm == name {
		return nil
	}
	msg := "db drop deletes " + pgsql.QuoteIdent(name) + " and its files"
	if inv.Given[optConfirm] {
		msg += fmt.Sprintf("; --confirm %q is not the database's name as given", confirm)
	}
	return output.NewError(output.CodeBlocked, msg, "Add --confirm "+name+" to accept it.")
}

// ownDatabase is the refusal of a change the connection's own database
// cannot take.
func ownDatabase(name string) *output.Error {
	return usageError(pgsql.QuoteIdent(name)+" is the connection's own database",
		"Connect to another database for this change: add -d postgres (or -d template1).")
}

func (d Deps) dbDrop(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	if err := dropConfirmed(inv); err != nil {
		return nil, d.confirmRefusal(inv, err)
	}
	force := inv.Values[optCloseConnections].(bool)
	res := &output.Result{}
	sc, err := d.connectGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	srv := sc.Server

	current := srv.CurrentDatabase()
	db, err := namedDatabase(ctx, srv, inv.Args[0], res)
	if err != nil {
		return res, err
	}
	name := pgsql.QuoteIdent(db.Name)
	if db.IsTemplate {
		return res, output.NewError(output.CodeBlocked, name+" is a template database: DROP DATABASE refuses one",
			fmt.Sprintf("If it is to go: db set %s --option IS_TEMPLATE=OFF, then drop it.", db.Name))
	}
	if db.Name == current {
		return res, ownDatabase(db.Name)
	}

	res.Fields = dropFields(ctx, db, res)
	res.Fields = append(res.Fields, output.Field{Key: "closeConnections", Value: boolText(force)})
	drop := func(ctx context.Context) error { return db.Drop(ctx, pgmo.DropDatabaseOptions{Force: force}) }
	if err := applyWrite(ctx, inv, res, drop); err != nil {
		return res, dropError(err, db.Name, force)
	}
	if dryRun(inv) {
		return res, nil
	}
	_, err = srv.DatabaseByName(ctx, db.Name)
	gone := errors.Is(err, pgmo.ErrNotFound)
	if err != nil && !gone {
		res.Warnings = append(res.Warnings, "Whether the database is gone was not read back: "+err.Error())
		res.Fields = append(res.Fields, output.Field{Key: "dropped", Null: true})
		return res, nil
	}
	res.Fields = append(res.Fields, output.Field{Key: "dropped", Value: boolText(gone)})
	if !gone {
		res.Warnings = append(res.Warnings, name+" is still in pg_database after the drop.")
	}
	return res, nil
}

// dropFields is the record db drop prints of db before dropping it. A size
// the role may not read is NULL, with a warning.
func dropFields(ctx context.Context, db *pgmo.Database, res *output.Result) []output.Field {
	size := output.Field{Key: "sizeMb", Null: true}
	if n, err := db.Size(ctx); err != nil {
		res.Warnings = append(res.Warnings, "The size was not read: "+err.Error())
	} else {
		size = output.Field{Key: "sizeMb", Value: bytesMB(n)}
	}
	return []output.Field{
		{Key: "name", Value: db.Name},
		{Key: "oid", Value: strconv.FormatUint(uint64(db.OID), 10)},
		{Key: "owner", Value: db.Owner},
		{Key: "tablespace", Value: db.Tablespace},
		size,
		{Key: "invalid", Value: boolText(db.IsInvalid())},
	}
}

// dropError is db drop's failure, a database in use made BLOCKED with the way
// past it.
func dropError(err error, db string, force bool) error {
	e, ok := errors.AsType[*output.Error](err)
	if !ok || e.SQL == nil || e.SQL.SQLState != objectInUse {
		return err
	}
	e.Code = output.CodeBlocked
	e.Hint = fmt.Sprintf("Other sessions are in the database. --close-connections terminates them, rolling back "+
		"their open transactions: db drop %s --confirm %s --close-connections.", db, db)
	if force {
		e.Hint = "WITH (FORCE) terminates sessions only: end the prepared transaction, replication slot or " +
			"subscription the message names, then drop it."
	}
	return e
}
