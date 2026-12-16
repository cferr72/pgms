package cmd

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// --- db space ---------------------------------------------------------------

func dbSpaceCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"db", "space"},
		Summary: "Show a database's size on disk split by what holds it: tables, indexes, TOAST, other",
		Description: "One row per database, read inside it in one round trip (pgmo Database.SpaceByKind): total " +
			"is pg_database_size, every file of the database's directory in each tablespace; tables is the " +
			"tables' and materialized views' own files (main data, free space and visibility maps), the system " +
			"catalogs' included; indexes every index's, the TOAST tables' included; toast the TOAST tables'; " +
			"other the rest of total (sequences, the files no relation owns), never negative. The shared " +
			"catalogs are in the cluster's global tablespace and in no database's figures. The server stats " +
			"every file on each call. --all reports every database, templates included; one the role cannot " +
			"connect to (no CONNECT, ALLOW_CONNECTIONS false, invalid) is named under warnings instead. A named " +
			"one that cannot be read fails: exit 9 for a missing CONNECT, 8 for a database nobody can connect to.",
		Args:    []spec.Arg{{Name: "name", Help: "Database name, exactly as stored; or --all"}},
		Options: append(ConnectOptions(), allOption(), unitOption()),
		Class:   spec.ClassRead,
		Run:     d.dbSpace,
		Examples: []string{
			"pgms db space -p dev appdb",
			"pgms db space -p dev --all -o json",
			"pgms db space -p dev --all --unit gb",
		},
	}
}

// spaceRow is one database db space reports.
type spaceRow struct {
	Database string
	Space    pgmo.DatabaseSpace
}

func (d Deps) dbSpace(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	name, all, err := nameOrAll(inv)
	if err != nil {
		return nil, err
	}
	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	srv := sc.Server

	var dbs []storageDB
	if all {
		dbs, err = storageDatabases(ctx, srv, res)
	} else {
		var t storageDB
		t, err = storageDatabase(ctx, srv, name, res)
		if err == nil && t.Unreadable != "" {
			err = t.unreadableError()
		}
		dbs = []storageDB{t}
	}
	if err != nil {
		return res, err
	}

	var rows []spaceRow
	for _, t := range dbs {
		if t.Unreadable != "" {
			res.Warnings = append(res.Warnings, t.unreadableWarning("space"))
			continue
		}
		sp, err := t.DB.SpaceByKind(ctx)
		if err != nil {
			if !all || ctx.Err() != nil {
				return res, readError(err)
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: space not read: %v.", pgsql.QuoteIdent(t.DB.Name), err))
			continue
		}
		rows = append(rows, spaceRow{Database: t.DB.Name, Space: sp})
		// Each database has its own pool; --all would otherwise keep one
		// open per database until the command ends.
		srv.ReleaseDatabase(ctx, t.DB.Name)
	}
	res.Sets = []output.Set{spaceSet(rows, unitOf(inv))}
	return res, nil
}

// spaceSet is rows as db space's result set, sizes in u.
func spaceSet(rows []spaceRow, u sizeUnit) output.Set {
	set := output.Set{Columns: []output.Column{
		{Name: "database", Type: "text"},
		u.column("total", false), u.column("tables", false), u.column("indexes", false),
		u.column("toast", false), u.column("other", false),
	}}
	for _, r := range rows {
		s := r.Space
		set.Rows = append(set.Rows, []*string{ptr(r.Database),
			u.cell(s.Total), u.cell(s.Tables), u.cell(s.Indexes), u.cell(s.TOAST), u.cell(s.Other())})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
