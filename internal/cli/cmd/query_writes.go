package cmd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/cli/safety"
)

// checkWriteTargets is --max-rows-affected's check on the server, after the
// offline one and before the script is sent: a command tag counts a write's
// own target only, so a target with an enabled trigger or rule the write
// fires, or referenced by a foreign key with an ON DELETE/ON UPDATE action it
// can fire, or with a function that may write in a default or a CHECK, could
// commit far more than the limit. Each such write is refused,
// as is one whose target is a view or a foreign table (what happens behind it
// is unknowable) or a name found nowhere and not created by the script: the
// check fails closed (docs/cli.md § Transactions).
//
// Ported from gossms's checkWriteTargets. What PostgreSQL adds: rules,
// functions in defaults, CHECKs and domains (they may write here), and
// partitions and inheritance children, whose row triggers fire, and whose own
// referencing keys act, for a write to the parent. Its catalogs are readable
// by every role, so there is no "cannot see" case.
//
// A name without a schema is looked for in every schema but the system ones,
// since the script may set search_path before the write runs. That
// over-approximates: a same-named table with a trigger elsewhere refuses a
// write that would not have reached it.
//
// The refusal is nil when every target is clear; err is a read that failed.
func checkWriteTargets(ctx context.Context, srv *pgmo.Server, sc *safety.Script, p safety.Policy) (*safety.Blocked, error) {
	c := &targetCheck{dbase: srv.DatabaseRef(srv.CurrentDatabase()), seen: map[string][]string{}}
	var refused []safety.Statement
	for _, w := range sc.Writes() {
		reasons, err := c.write(ctx, w)
		if err != nil {
			return nil, err
		}
		if len(reasons) > 0 {
			refused = append(refused, w.Describe(strings.Join(reasons, "; ")))
		}
	}
	return p.RefuseUncounted(sc, refused), nil
}

// targetCheck is one run's check. seen is each write's reasons by what
// decides them, so a table written ten times is read once.
type targetCheck struct {
	dbase *pgmo.Database
	seen  map[string][]string
	// triggers is every trigger of the database by relation, read once and
	// only for a target with partitions or children: one read however many.
	triggers map[pgmo.ObjectName][]*pgmo.Trigger
}

// write is why w's target fails the check, nil when it passes.
func (c *targetCheck) write(ctx context.Context, w safety.Write) ([]string, error) {
	key := fmt.Sprintf("%q %q %v %v", w.Parts, w.Events, w.Verb, []bool{w.Only, w.Created})
	if r, ok := c.seen[key]; ok {
		return r, nil
	}
	r, err := c.name(ctx, w)
	if err == nil {
		c.seen[key] = r
	}
	return r, err
}

func (c *targetCheck) name(ctx context.Context, w safety.Write) ([]string, error) {
	// A third part is the database, which the server requires to be this one.
	name := w.Parts[len(w.Parts)-1]
	f := pgmo.ObjectFilter{Name: pgmo.NameEquals(name)}
	if len(w.Parts) > 1 {
		f.Schema = pgmo.NameEquals(w.Parts[len(w.Parts)-2])
	} else {
		// Every other session's temporary tables are in system schemas too.
		f.System = new(false)
	}
	objs, err := c.dbase.Search(ctx, f)
	if err != nil {
		return nil, err
	}
	var reasons []string
	found := false
	for _, o := range objs {
		switch kindOf(o.Type) {
		case kindTable:
			found = true
			r, err := c.table(ctx, w, o)
			if err != nil {
				return nil, err
			}
			reasons = append(reasons, r...)
		case kindView, kindMaterializedView, kindForeignTable:
			found = true
			reasons = append(reasons, fmt.Sprintf("%s is a %s, and the check cannot see what a write to it changes", o.Identity, o.Type))
		}
	}
	if !found && !w.Created {
		return []string{"no table by that name in database " + pgsql.QuoteIdent(c.dbase.Name)}, nil
	}
	return reasons, nil
}

// table is what in table o changes rows w's count leaves out.
func (c *targetCheck) table(ctx context.Context, w safety.Write, o pgmo.SearchResult) ([]string, error) {
	t, err := c.dbase.TableByName(ctx, o.Schema, o.Name)
	if err != nil {
		return nil, err
	}
	var reasons []string
	add := func(format string, args ...any) {
		if r := fmt.Sprintf(format, args...); !slices.Contains(reasons, r) {
			reasons = append(reasons, r)
		}
	}

	own, err := t.Triggers(ctx)
	if err != nil {
		return nil, err
	}
	for _, tr := range own {
		if fires(tr, w.Events) {
			add("%s has trigger %s", t.QualifiedName(), pgsql.QuoteIdent(tr.Name))
		}
	}
	// COPY FROM fires triggers but no rules.
	if w.Verb != "COPY FROM" {
		rules, err := t.Rules(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rules {
			if r.Enabled != pgmo.TriggerDisabled && slices.Contains(w.Events, r.Event.String()) {
				add("%s has rule %s", t.QualifiedName(), pgsql.QuoteIdent(r.Name))
			}
		}
	}

	if err := c.functions(ctx, w, t, add); err != nil {
		return nil, err
	}

	oids := []pgmo.OID{t.OID}
	if !w.Only {
		kids, err := t.Descendants(ctx)
		if err != nil {
			return nil, err
		}
		if len(kids) > 0 {
			if err := c.readTriggers(ctx); err != nil {
				return nil, err
			}
		}
		// An UPDATE that moves a row to another partition deletes it from one
		// and inserts it into the other, firing those row triggers.
		events := w.Events
		if t.IsPartitioned() && slices.Contains(events, "UPDATE") {
			events = []string{"INSERT", "UPDATE", "DELETE"}
		}
		inherited := map[string]bool{} // by name: one line for a trigger every partition copies
		for _, tr := range own {
			inherited[tr.Name] = fires(tr, w.Events)
		}
		for _, k := range kids {
			oids = append(oids, k.OID)
			child := pgsql.QualifiedName(k.Schema, k.Name)
			if k.Kind == pgmo.RelationForeignTable {
				add("%s, which holds rows of %s, is a foreign table, and the check cannot see what a write to it changes",
					child, t.QualifiedName())
			}
			for _, tr := range c.triggers[k.ObjectName] {
				// Only the row triggers: a child's statement triggers and its
				// rules are for statements naming it.
				if !tr.ForEachRow || !fires(tr, events) || tr.Inherited && inherited[tr.Name] {
					continue
				}
				if tr.Inherited {
					inherited[tr.Name] = true
				}
				add("%s, which holds rows of %s, has trigger %s", child, t.QualifiedName(), pgsql.QuoteIdent(tr.Name))
			}
		}
	}

	if !slices.Contains(w.Events, "UPDATE") && !slices.Contains(w.Events, "DELETE") {
		return reasons, nil
	}
	keys, err := c.dbase.ForeignKeysReferencing(ctx, oids)
	if err != nil {
		return nil, err
	}
	type action struct {
		on     string
		action pgmo.ForeignKeyAction
	}
	reported := map[string]bool{} // a key has a copy for each partition it references
	for _, fk := range keys {
		if !fk.Enforced {
			continue
		}
		for _, a := range []action{{"DELETE", fk.OnDelete}, {"UPDATE", fk.OnUpdate}} {
			if !slices.Contains(w.Events, a.on) || a.action == pgmo.ForeignKeyNoAction || a.action == pgmo.ForeignKeyRestrict {
				continue
			}
			from := pgsql.QualifiedName(fk.Table.Schema, fk.Table.Name)
			key := fmt.Sprintf("%s %s %s %q", from, a.on, a.action, fk.Columns)
			if reported[key] {
				continue
			}
			reported[key] = true
			add("foreign key %s on %s is ON %s %s", pgsql.QuoteIdent(fk.Name), from, a.on, a.action)
		}
	}
	return reasons, nil
}

// functions adds the functions a write to t runs by itself that could change
// other rows: those in a column's default, for an INSERT, and in a CHECK or a
// column type's domain, for an UPDATE too. It reads t's own edges: a CHECK
// only a partition or child has is not seen.
func (c *targetCheck) functions(ctx context.Context, w safety.Write, t *pgmo.Table, add func(string, ...any)) error {
	inserts := slices.Contains(w.Events, "INSERT")
	if !inserts && !slices.Contains(w.Events, "UPDATE") {
		return nil
	}
	deps, err := c.dbase.Dependencies(ctx, t.Address())
	if err != nil {
		return err
	}
	for _, d := range deps {
		switch {
		case d.Type == kindFunction && (d.OwnPartType == "table constraint" || d.OwnPartType == "default value" && inserts):
			writes, err := c.mayWrite(ctx, d)
			if err != nil {
				return err
			}
			if writes {
				add("%s calls function %s in %s %s", t.QualifiedName(), d.Identity, d.OwnPartType, d.OwnPart)
			}
		case d.Catalog == "pg_type" && d.OwnPartType == "table column":
			// A domain's own default and CHECKs; other types' functions do not write.
			ofType, err := c.dbase.Dependencies(ctx, d.Address())
			if err != nil {
				return err
			}
			for _, f := range ofType {
				if f.Type != kindFunction {
					continue
				}
				writes, err := c.mayWrite(ctx, f)
				if err != nil {
					return err
				}
				if writes {
					add("%s calls function %s in type %s", t.QualifiedName(), f.Identity, d.Identity)
				}
			}
		}
	}
	return nil
}

// mayWrite reports whether the function d names could change rows: a volatile
// one in SQL or a procedural language. PostgreSQL refuses a write in a stable
// or immutable one, and a C function used here (uuid_generate_v4) computes a
// value.
func (c *targetCheck) mayWrite(ctx context.Context, d pgmo.Dependency) (bool, error) {
	f, err := c.dbase.FunctionByName(ctx, d.Schema, d.Name, d.ArgumentTypes)
	if err != nil {
		return false, err
	}
	return f.Volatility == pgmo.VolatilityVolatile && f.Language != "c" && f.Language != "internal", nil
}

// fires reports whether any of events fires tr. A replica trigger counts: the
// session's role may be set to replica.
func fires(tr *pgmo.Trigger, events []string) bool {
	return tr.Enabled != pgmo.TriggerDisabled &&
		slices.ContainsFunc(tr.Events, func(e pgmo.TriggerEvent) bool { return slices.Contains(events, string(e)) })
}

func (c *targetCheck) readTriggers(ctx context.Context) error {
	if c.triggers != nil {
		return nil
	}
	all, err := c.dbase.Triggers(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return err
	}
	c.triggers = map[pgmo.ObjectName][]*pgmo.Trigger{}
	for _, tr := range all {
		n := pgmo.ObjectName{Schema: tr.Schema, Name: tr.Table}
		c.triggers[n] = append(c.triggers[n], tr)
	}
	return nil
}
