package tui

import (
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_arguments.go offers "name => " where an argument of a call
// starts, for the parameters of the overloads that what is already given
// leaves, and procedures after CALL.

// procedureItems is the procedures matching prefix, as routineItems.
func (c *sqlCompletion) procedureItems(inv *completionInventory, path []string, schema, prefix string, next rune, quoted bool) []editor.CompletionItem {
	return c.routineItemsWhere(inv, path, schema, prefix, next, quoted, func(r *pgmo.CatalogRoutine) bool {
		return r.Kind == "procedure"
	})
}

// parameter is one name a call can pass, over the overloads that have it.
type parameter struct {
	name     string
	types    []string
	mode     pgmo.ArgumentMode
	optional bool // every overload has a default for it
}

// argumentItems is the parameters call can still name, in declaration order,
// full matches first. only reports that nothing else can start the argument: a
// known routine, and a named argument before the cursor.
func (c *sqlCompletion) argumentItems(inv *completionInventory, path []string, call sqlparse.Call, prefix string, quoted bool) (items []editor.CompletionItem, only bool) {
	overloads := inv.callable(path, call)
	var params []parameter
	for _, r := range overloads {
		for _, a := range nameable(r, call) {
			i := slices.IndexFunc(params, func(p parameter) bool { return p.name == a.Name })
			if i < 0 {
				params = append(params, parameter{name: a.Name, types: []string{a.Type}, mode: a.Mode, optional: a.HasDefault})
				continue
			}
			p := &params[i]
			if !slices.Contains(p.types, a.Type) {
				p.types = append(p.types, a.Type)
			}
			p.optional = p.optional && a.HasDefault
		}
	}
	pl := strings.ToLower(prefix)
	for _, p := range params {
		ok, partial := nameMatch(p.name, pl)
		if !ok {
			continue
		}
		text := pgsql.QuoteIdent(p.name)
		if p.mode == pgmo.ArgumentVariadic && !call.Variadic {
			if quoted {
				continue // the keyword goes ahead of the '"' already typed
			}
			text = "VARIADIC " + text
		}
		if !call.HasArrow {
			text += " => "
		}
		items = append(items, editor.CompletionItem{Text: text, Label: p.name + " =>", Detail: p.detail(), Icon: c.icon(NodeColumn), Partial: partial,
			// The name typed in full may be a column's too: Enter breaks the line.
			Soft: prefix != "" && !quoted && pgsql.FoldIdent(prefix) == p.name})
	}
	slices.SortStableFunc(items, func(a, b editor.CompletionItem) int {
		switch {
		case a.Partial == b.Partial:
			return 0
		case a.Partial:
			return 1
		}
		return -1
	})
	return items, call.AfterNamed && len(overloads) > 0
}

// mergeArgumentItems puts params ahead of names, a Partial match only ahead of
// the Partial ones: "f(r" is random before "extra =>".
func mergeArgumentItems(params, names []editor.CompletionItem) []editor.CompletionItem {
	isPartial := func(it editor.CompletionItem) bool { return it.Partial }
	split := func(items []editor.CompletionItem) int {
		if i := slices.IndexFunc(items, isPartial); i >= 0 {
			return i
		}
		return len(items)
	}
	p, n := split(params), split(names)
	return slices.Concat(params[:p], names[:n], params[p:], names[n:])
}

// detail is a parameter's popup detail: its type, then what a caller must know.
func (p parameter) detail() string {
	d := strings.Join(p.types, " | ")
	switch p.mode {
	case pgmo.ArgumentOut, pgmo.ArgumentVariadic:
		d += ", " + p.mode.String()
	}
	if p.optional {
		d += ", DEFAULT"
	}
	return d
}

// callable is the overloads call may mean: those of its schema, or of every
// schema on path, as the server gathers them. Aggregates and window functions
// are left out: an aggregate refuses named arguments.
func (inv *completionInventory) callable(path []string, call sqlparse.Call) []*pgmo.CatalogRoutine {
	kind := "function"
	if call.Procedure {
		kind = "procedure"
	}
	schemas := path
	if call.Schema != "" {
		schemas = []string{call.Schema}
	}
	var out []*pgmo.CatalogRoutine
	for i, s := range schemas {
		if slices.Contains(schemas[:i], s) {
			continue
		}
		for _, r := range inv.routines[s][call.Name] {
			if r.Kind == kind {
				out = append(out, r)
			}
		}
	}
	return out
}

// nameable is the arguments of r that call can name where the cursor is: none
// when what it already gives does not fit r. A procedure's OUT arguments are
// passed, a function's are not (checked on pg15 and pg18).
func nameable(r *pgmo.CatalogRoutine, call sqlparse.Call) []pgmo.CatalogArgument {
	var args []pgmo.CatalogArgument
	for _, a := range r.Arguments {
		if a.Mode.IsInput() || a.Mode == pgmo.ArgumentOut && r.Kind == "procedure" {
			args = append(args, a)
		}
	}
	if call.Positional > len(args) {
		return nil
	}
	args = args[call.Positional:]
	for _, name := range call.Named {
		if !slices.ContainsFunc(args, func(a pgmo.CatalogArgument) bool { return a.Name == name }) {
			return nil
		}
	}
	var out []pgmo.CatalogArgument
	for _, a := range args {
		variadic := a.Mode == pgmo.ArgumentVariadic
		switch {
		case a.Name == "" && (variadic || !a.HasDefault):
			return nil // only a positional argument can give it, and none can follow
		case a.Name == "", slices.Contains(call.Named, a.Name):
		case variadic && !call.Last, call.Variadic && !variadic:
		default:
			out = append(out, a)
		}
	}
	return out
}
