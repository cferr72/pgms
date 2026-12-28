package scripting

import (
	"context"

	"github.com/radix29/pgmo"
)

// database_select.go is Generate Scripts' choice of objects: the list to pick
// from, and the picks as DatabaseObjectsOptions.Select (gossms 0b3f3c51,
// database_script.go).

// selectionHeader follows DatabaseObjectsHeader in a script of picked objects.
const selectionHeader = "-- Only the objects selected: run it where what they need of the others\n" +
	"-- already exists.\n"

// SelectableObjects lists what Selection picks from: every object that is not
// part of another. A relation's constraints, indexes, triggers, rules,
// policies and statistics objects follow it (pgmo's
// ObjectScriptOptions.Select).
func SelectableObjects(ctx context.Context, srv *pgmo.Server, dbName string) ([]pgmo.ScriptedObject, error) {
	s := pgmo.NewScripter(srv.DatabaseRef(dbName), pgmo.DefaultScriptOptions())
	return s.ListDatabaseObjects(ctx, pgmo.ObjectScriptOptions{})
}

// Selection is the Select for objects picked from SelectableObjects: them and
// the schemas that hold them.
func Selection(picked []pgmo.ScriptedObject) func(pgmo.ScriptedObject) bool {
	type key struct {
		kind  pgmo.ScriptedKind
		label string
	}
	keep := map[key]bool{}
	schemas := map[string]bool{}
	for _, o := range picked {
		keep[key{o.Kind, o.Label}] = true
		if o.Schema != "" {
			schemas[o.Schema] = true
		}
	}
	return func(o pgmo.ScriptedObject) bool {
		return keep[key{o.Kind, o.Label}] || o.Kind == pgmo.ScriptedSchema && schemas[o.Name]
	}
}
