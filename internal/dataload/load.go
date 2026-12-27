package dataload

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"time"

	"github.com/radix29/pgmo"
)

// load.go runs a load the TUI asks for: a file into a table, the table made or
// emptied first in the same transaction, so a load that fails leaves the
// database as it was. The command line's data import drives its own.

// OpenSession opens a session of its own on database, for work in one
// transaction there: a Server's pool reaches a transaction on its own database
// alone. settings are SET name = value pairs ("row_security = off"). The
// caller closes the Server.
func OpenSession(ctx context.Context, srv *pgmo.Server, database string, settings ...string) (*pgmo.Server, error) {
	conn, err := srv.OpenSession(ctx, database, pgmo.SessionHandlers{})
	if err != nil {
		return nil, err
	}
	abandon := func(err error) (*pgmo.Server, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = conn.Close(cctx)
		return nil, err
	}
	for _, s := range settings {
		if _, err := conn.Exec(ctx, "SET "+s); err != nil {
			return abandon(fmt.Errorf("set %s: %w", s, err))
		}
	}
	own, err := pgmo.NewServer(ctx, conn)
	if err != nil {
		return abandon(err)
	}
	return own, nil
}

// UseFileSettings has the rest of ctx's transaction (InTransaction's, on srv)
// read money as ExportSettings writes it. For every load, not only one with a
// money column: an array's or a composite's money is read by it too.
func UseFileSettings(ctx context.Context, srv *pgmo.Server) error {
	return srv.SettingRef("lc_monetary").SetLocal(ctx, "C")
}

// LoadSpec is a file and the table it goes into.
type LoadSpec struct {
	Path    string
	Format  Format
	Options Options
	Plan    *Plan // over the file's columns, in its order

	Schema, Table string
	// Create, when set, makes the table first; Truncate empties it.
	Create   *pgmo.CreateTableRequest
	Truncate bool
}

// LoadResult is a load that succeeded: the rows stored, and what the file
// made of it that the caller may not expect.
type LoadResult struct {
	Rows     int64
	Warnings []string
}

// Load runs spec on srv's own database in one transaction. progress, which may
// be nil, hears the rows read so far, at most every progressEvery, from
// another goroutine.
func Load(ctx context.Context, srv *pgmo.Server, spec LoadSpec, progress func(rows int64)) (LoadResult, error) {
	file, closer, err := Open(spec.Path, spec.Format, spec.Options)
	if err != nil {
		return LoadResult{}, err
	}
	defer closer.Close()
	if !slices.EqualFunc(file.Columns(), spec.Plan.Columns, func(name string, c Column) bool { return name == c.File }) {
		return LoadResult{}, errors.New("the file's columns are not those it had when it was opened: open it again")
	}
	target := pgmo.CopyTarget{Schema: spec.Schema, Table: spec.Table, Columns: spec.Plan.LoadColumns()}
	d := srv.DatabaseRef(srv.CurrentDatabase())
	read := &Rows{}
	var res LoadResult
	err = srv.InTransaction(ctx, func(ctx context.Context) error {
		if spec.Create != nil {
			if _, err := d.CreateTable(ctx, *spec.Create); err != nil {
				return err
			}
		}
		if spec.Truncate {
			if err := d.TableRef(spec.Schema, spec.Table).Truncate(ctx, pgmo.TruncateOptions{}); err != nil {
				return err
			}
		}
		if err := UseFileSettings(ctx, srv); err != nil {
			return err
		}
		cc, err := d.CopyColumns(ctx, target)
		if err != nil {
			return err
		}
		// A column left out takes any value: its cells are not used.
		asJSON := slices.Repeat([]bool{true}, len(spec.Plan.Columns))
		for i, json := range JSONColumns(cc) {
			asJSON[spec.Plan.Load[i]] = json
		}
		SetJSONColumns(file, asJSON)
		read.Money = MoneyColumns(cc)
		res.Rows, err = d.CopyFrom(ctx, target, counted(read.Read(spec.Plan, file), read, progress))
		return err
	})
	if err != nil {
		at, value, ok := Fault(err, spec.Table, read.Lines)
		switch {
		case ok && value:
			err = at
		case ok:
			err = fmt.Errorf("%w (line %d of the file)", err, at.Line)
		}
		return LoadResult{}, err
	}
	if CutShort(file) {
		res.Warnings = append(res.Warnings, "The file has no _summary line, which pgms writes last: rows may be missing.")
	}
	if note := OneColumnNote(spec.Format, len(file.Columns()), read.EmptyCells); note != "" {
		res.Warnings = append(res.Warnings, note)
	}
	if spec.Create == nil {
		if note := IdentityNote(spec.Plan.Identities()); note != "" {
			res.Warnings = append(res.Warnings, note)
		}
	}
	return res, nil
}

// progressEvery is the least time between two progress reports.
const progressEvery = 200 * time.Millisecond

// throttled is progress called at most every progressEvery; a no-op for nil.
func throttled(progress func(int64)) func(int64) {
	if progress == nil {
		return func(int64) {}
	}
	last := time.Now()
	return func(n int64) {
		if now := time.Now(); now.Sub(last) >= progressEvery {
			last = now
			progress(n)
		}
	}
}

// counted is rows reporting read.Count as they are taken.
func counted(rows iter.Seq2[[]any, error], read *Rows, progress func(int64)) iter.Seq2[[]any, error] {
	tell := throttled(progress)
	return func(yield func([]any, error) bool) {
		for r, err := range rows {
			if !yield(r, err) {
				return
			}
			tell(read.Count)
		}
	}
}
