package dataload

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// copytable.go copies a table's rows to another table — of another schema,
// database or server — making it first when asked: COPY TO on one session
// piped into COPY FROM on the other, nothing kept on this machine. Text
// format, not binary: binary needs the same types on both sides, down to an
// extension type's version.

// CopySpec is a table copy.
type CopySpec struct {
	Source, Target pgmo.ObjectName

	// Create makes the target like the source: columns with their types, NOT
	// NULL, identities and generation expressions; Defaults their defaults,
	// PrimaryKey the primary key. Nothing else is copied (indexes, other
	// constraints, triggers, grants).
	Create, Defaults, PrimaryKey bool

	// Truncate empties an existing target first, in the copy's transaction.
	Truncate bool
}

// CopyResult is a copy that succeeded: the rows stored, and what differs from
// the source that the caller may not expect.
type CopyResult struct {
	Rows     int64
	Warnings []string
}

// SourceSettings are the source session's settings, pg_dump's for the same
// reasons: values another server reads alike whatever the role's own settings,
// names in expressions qualified, and a row security policy an error rather
// than rows silently missing.
var SourceSettings = []string{
	"datestyle = 'ISO, YMD'", "intervalstyle = 'postgres'", "extra_float_digits = 3", "bytea_output = 'hex'",
	"lc_monetary = 'C'", "search_path = ''", "row_security = off",
}

// TargetSettings are the target session's: dates and money read as
// SourceSettings write them.
var TargetSettings = []string{"datestyle = 'ISO, YMD'", "intervalstyle = 'postgres'", "lc_monetary = 'C'"}

// CreateLike is the CREATE TABLE of spec's target from the source's columns
// and constraints, read under SourceSettings, and what it leaves out.
func CreateLike(cols []*pgmo.Column, cons []*pgmo.Constraint, spec CopySpec) (pgmo.CreateTableRequest, []string) {
	req := pgmo.CreateTableRequest{Schema: spec.Target.Schema, Name: spec.Target.Name}
	var notes []string
	for _, c := range cols {
		// Rows from before a NOT NULL added NOT VALID (18) may hold NULLs.
		unchecked := slices.ContainsFunc(cons, func(k *pgmo.Constraint) bool {
			return k.Kind == pgmo.ConstraintNotNull && !k.Validated && slices.Equal(k.Columns, []string{c.Name})
		})
		if unchecked {
			notes = append(notes, fmt.Sprintf("Column %s allows NULLs: the source's NOT NULL is not validated.", pgsql.QuoteIdent(c.Name)))
		}
		cs := pgmo.ColumnSpec{Name: c.Name, Type: c.Type, Collation: c.Collation, NotNull: c.NotNull && !unchecked,
			Identity: c.Identity, Generated: c.Generated, GenerationExpression: c.GenerationExpression}
		if c.IdentitySequence != nil {
			cs.IdentityOptions = identityOptions(c.IdentitySequence, c.Type)
		}
		switch {
		case c.Default == "" || !spec.Defaults:
		case strings.Contains(c.Default, "nextval("):
			notes = append(notes, fmt.Sprintf("Column %s has no default: the source's takes the next value of a sequence, "+
				"which is not copied.", pgsql.QuoteIdent(c.Name)))
		default:
			cs.Default = c.Default
		}
		req.Columns = append(req.Columns, cs)
	}
	if spec.PrimaryKey {
		for _, c := range cons {
			if c.Kind == pgmo.ConstraintPrimaryKey {
				// Unnamed: the server's own name cannot be taken in the schema.
				req.Constraints = append(req.Constraints, pgmo.ConstraintSpec{Kind: c.Kind, Columns: c.Columns,
					Deferrable: c.Deferrable, InitiallyDeferred: c.InitiallyDeferred})
				def := quotedName.ReplaceAllString(c.Definition, "")
				for _, part := range []string{"INCLUDE", "WITHOUT OVERLAPS"} {
					if strings.Contains(def, " "+part) {
						notes = append(notes, "The primary key is made without the source's "+part+".")
					}
				}
			}
		}
	}
	return req, notes
}

// quotedName is a quoted identifier in a constraint's definition.
var quotedName = regexp.MustCompile(`"(?:[^"]|"")*"`)

// identityOptions are the options of s, an identity column's of type
// dataType, that are not a new sequence's.
func identityOptions(s *pgmo.IdentitySequence, dataType string) pgmo.SequenceOptions {
	var o pgmo.SequenceOptions
	down := s.Increment < 0
	most := int64(math.MaxInt64)
	switch dataType {
	case "smallint":
		most = math.MaxInt16
	case "integer":
		most = math.MaxInt32
	}
	if s.Increment != 1 {
		o.Increment = &s.Increment
	}
	if down || s.MinValue != 1 {
		o.MinValue = &s.MinValue
	}
	if down || s.MaxValue != most {
		o.MaxValue = &s.MaxValue
	}
	// Unsaid, it starts at its MINVALUE.
	if down || s.Start != s.MinValue {
		o.Start = &s.Start
	}
	if s.Cache > 1 {
		o.Cache = &s.Cache
	}
	if s.Cycle {
		o.Cycle = &s.Cycle
	}
	return o
}

// ReadSource reads what CreateLike needs of the source table on src.
func ReadSource(ctx context.Context, src *pgmo.Server, table pgmo.ObjectName) ([]*pgmo.Column, []*pgmo.Constraint, error) {
	t, err := src.DatabaseRef(src.CurrentDatabase()).TableByName(ctx, table.Schema, table.Name)
	if err != nil {
		return nil, nil, err
	}
	cols, err := t.Columns(ctx)
	if err != nil {
		return nil, nil, err
	}
	cons, err := t.Constraints(ctx)
	return cols, cons, err
}

// matchColumns are the columns copied into an existing table: every one of
// source's that target takes values for, by exact name. A source column target
// does not have is refused, unless the server generates it.
func matchColumns(source, target []*pgmo.Column, name string) ([]string, error) {
	var out, missing []string
	for _, c := range source {
		i := slices.IndexFunc(target, func(t *pgmo.Column) bool { return t.Name == c.Name })
		switch {
		case i >= 0 && target[i].Generated == pgmo.GeneratedNone:
			out = append(out, c.Name)
		case i < 0 && c.Generated == pgmo.GeneratedNone:
			missing = append(missing, pgsql.QuoteIdent(c.Name))
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%s has no column %s, which the source has", name, strings.Join(missing, ", "))
	}
	return out, nil
}

// CopyTable copies spec's source on src's database into its target on dst's,
// each a session of its own (OpenSession with SourceSettings and
// TargetSettings). The target's side is one transaction: a copy that fails
// leaves it as it was, and no table made, but may have ended src's session.
// progress is Load's.
func CopyTable(ctx context.Context, src, dst *pgmo.Server, spec CopySpec, progress func(rows int64)) (CopyResult, error) {
	source, cons, err := ReadSource(ctx, src, spec.Source)
	if err != nil {
		return CopyResult{}, err
	}
	from, to := src.DatabaseRef(src.CurrentDatabase()), dst.DatabaseRef(dst.CurrentDatabase())
	target := to.TableRef(spec.Target.Schema, spec.Target.Name)
	var res CopyResult
	err = dst.InTransaction(ctx, func(tx context.Context) error {
		var names []string
		var identities []*pgmo.Column
		if spec.Create {
			req, notes := CreateLike(source, cons, spec)
			res.Warnings = notes
			if _, err := to.CreateTable(tx, req); err != nil {
				return err
			}
			for _, c := range source {
				if c.Generated == pgmo.GeneratedNone {
					names = append(names, c.Name)
				}
				if c.Identity != pgmo.IdentityNone {
					identities = append(identities, c)
				}
			}
		} else {
			existing, err := to.TableByName(tx, spec.Target.Schema, spec.Target.Name)
			if err != nil {
				return err
			}
			cols, err := existing.Columns(tx)
			if err != nil {
				return err
			}
			if names, err = matchColumns(source, cols, target.QualifiedName()); err != nil {
				return err
			}
			var kept []string
			for _, c := range cols {
				if c.Identity != pgmo.IdentityNone && slices.Contains(names, c.Name) {
					kept = append(kept, pgsql.QuoteIdent(c.Name))
				}
			}
			if len(kept) > 0 {
				res.Warnings = append(res.Warnings, "Identity column "+strings.Join(kept, ", ")+
					" takes the source's values, and its sequence is not advanced.")
			}
			if spec.Truncate {
				if err := target.Truncate(tx, pgmo.TruncateOptions{}); err != nil {
					return err
				}
			}
		}
		if len(names) == 0 {
			return errors.New("the table has no column to copy")
		}
		// The source reads under ctx: tx is the target's transaction.
		n, err := pipe(ctx, tx, from, to, spec, names, progress)
		if err != nil {
			return err
		}
		res.Rows = n
		return advanceIdentities(tx, dst, target, identities)
	})
	if err != nil {
		return CopyResult{}, err
	}
	return res, nil
}

// pipe streams the source's rows into the target.
func pipe(ctx, tx context.Context, from, to *pgmo.Database, spec CopySpec, names []string, progress func(int64)) (int64, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	r, w := io.Pipe()
	read := make(chan struct{})
	go func() {
		defer close(read)
		_, err := from.CopyTo(ctx, &rowCounter{w: w, tell: throttled(progress)},
			pgmo.CopyTarget{Schema: spec.Source.Schema, Table: spec.Source.Name, Columns: names}, pgmo.CopyOptions{})
		w.CloseWithError(err) // nil is the end of the rows
	}()
	n, err := to.CopyFromReader(tx, pgmo.CopyTarget{Schema: spec.Target.Schema, Table: spec.Target.Name, Columns: names},
		r, pgmo.CopyOptions{})
	// A target that refused a row leaves the source writing: end it, and wait,
	// as its session is the caller's to close.
	r.CloseWithError(errors.New("the target stopped reading"))
	if err != nil {
		stop()
	}
	<-read
	return n, err
}

// rowCounter is w counting the rows of COPY text written to it: a line each,
// a line break inside a value being escaped.
type rowCounter struct {
	w    io.Writer
	n    int64
	tell func(int64)
}

func (c *rowCounter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(bytes.Count(p[:n], []byte{'\n'}))
	c.tell(c.n)
	return n, err
}

// advanceIdentities moves each new identity column's sequence past the values
// copied, as the source's is: the first insert would take 1 otherwise. A value
// the sequence cannot reach (0, a negative one) is passed over, as setval
// refuses it; with none left it stays (setval of NULL does nothing).
func advanceIdentities(ctx context.Context, dst *pgmo.Server, table *pgmo.Table, cols []*pgmo.Column) error {
	for _, c := range cols {
		last, lo, hi := "max", int64(1), int64(math.MaxInt64)
		if s := c.IdentitySequence; s != nil {
			lo, hi = s.MinValue, s.MaxValue
			if s.Increment < 0 {
				last = "min"
			}
		}
		col := pgsql.QuoteIdent(c.Name)
		// dst is one session, so its Querier runs inside the transaction.
		if _, err := dst.Querier().Exec(ctx, "SELECT pg_catalog.setval(pg_catalog.pg_get_serial_sequence($1, $2)::pg_catalog.regclass, "+
			"(SELECT pg_catalog."+last+"("+col+") FROM "+table.QualifiedName()+" WHERE "+col+" BETWEEN $3 AND $4))",
			table.QualifiedName(), c.Name, lo, hi); err != nil {
			return fmt.Errorf("restart the sequence of identity column %s: %w", col, err)
		}
	}
	return nil
}
