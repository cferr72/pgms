package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/cli/output"
)

// objectname.go is how an object command reads its <object> argument and
// finds the object: gossms's objectname.go and resolveObject, adapted to
// PostgreSQL's names. Three things differ: a name is folded as the server
// folds an identifier (pgsql.SplitIdentifiers), not compared under a
// collation; a function, procedure or aggregate may be overloaded, so its
// argument types pick one (name(int, text)); and a trigger is named on its
// table, so `trigger ON table` picks one, as DROP TRIGGER spells it.

// ObjectName is an object argument split into its parts, each the stored
// name it means: Sales."Order.Detail" is schema "sales", name
// "Order.Detail". Schema is "" for an unqualified name, which resolveObject
// looks up across schemas.
type ObjectName struct {
	Schema string
	Name   string
	// Args are a routine's argument types as written (int, character
	// varying), resolved by the server; HasArgs tells name() — no
	// arguments — from no list at all.
	Args    []string
	HasArgs bool
	// Table is a trigger's table, from `trigger ON [schema.]table`; the
	// table's schema is Schema.
	Table string
}

// String is the name as SQL would write it, each part quoted where needed.
func (n ObjectName) String() string {
	name := pgsql.QuoteIdent(n.Name)
	if n.Table != "" {
		table := pgsql.QuoteIdent(n.Table)
		if n.Schema != "" {
			table = pgsql.QualifiedName(n.Schema, n.Table)
		}
		return name + " ON " + table
	}
	if n.Schema != "" {
		name = pgsql.QualifiedName(n.Schema, n.Name)
	}
	if n.HasArgs {
		name += "(" + strings.Join(n.Args, ", ") + ")"
	}
	return name
}

// objectNameHint is the usage hint for a malformed object argument.
const objectNameHint = `Write schema.name or name, double-quoting a part that holds a dot, a space or capitals: ` +
	`sales."Order Detail". Pick a routine's overload by its argument types, f(int, text), and a trigger by its ` +
	`table, trg ON sales.orders.`

// parseObjectName splits s, an object argument, into its parts: one
// (name), two (schema.name), or three (database.schema.name) when the
// database is the connection's own, database — another one is refused
// naming -d, since PostgreSQL has no cross-database reference and the
// commands look only in the connection's database. Each part folds as an
// identifier does: unquoted ASCII lowered, a "quoted" part kept as is. A
// routine's argument types follow in parentheses; a trigger is `name ON
// [schema.]table`. An empty part, an unclosed quote or parenthesis, or text
// after the closing one is a usage error.
func parseObjectName(s, database string) (ObjectName, error) {
	bad := func(why string) error {
		return usageError(fmt.Sprintf("object name %q: %s", s, why), objectNameHint)
	}
	if strings.TrimSpace(s) == "" {
		return ObjectName{}, bad("it is empty")
	}
	if before, after, ok := cutOn(s); ok {
		trigger, err := pgsql.SplitIdentifiers(before, '.')
		if err != nil {
			return ObjectName{}, bad(err.Error())
		}
		if len(trigger) != 1 {
			return ObjectName{}, bad("a trigger's name is not schema-qualified: qualify its table instead")
		}
		table, err := splitName(s, after, database, bad)
		if err != nil {
			return ObjectName{}, err
		}
		return ObjectName{Schema: table.Schema, Name: trigger[0], Table: table.Name}, nil
	}
	namePart, args, hasArgs, err := cutArgs(s)
	if err != nil {
		return ObjectName{}, bad(err.Error())
	}
	n, err := splitName(s, namePart, database, bad)
	if err != nil {
		return ObjectName{}, err
	}
	n.Args, n.HasArgs = args, hasArgs
	return n, nil
}

// splitName is part, a [database.][schema.]name, as an ObjectName.
func splitName(s, part, database string, bad func(string) error) (ObjectName, error) {
	parts, err := pgsql.SplitIdentifiers(part, '.')
	if err != nil {
		return ObjectName{}, bad(err.Error())
	}
	switch len(parts) {
	case 1:
		return ObjectName{Name: parts[0]}, nil
	case 2:
		return ObjectName{Schema: parts[0], Name: parts[1]}, nil
	case 3:
		if parts[0] != database {
			return ObjectName{}, usageError(
				fmt.Sprintf("object name %q names database %s; this command looks in %s", s,
					pgsql.QuoteIdent(parts[0]), pgsql.QuoteIdent(database)),
				fmt.Sprintf("Pass -d %s and name the object as schema.name.", pgsql.QuoteIdent(parts[0])))
		}
		return ObjectName{Schema: parts[1], Name: parts[2]}, nil
	}
	return ObjectName{}, bad(fmt.Sprintf("it has %d parts", len(parts)))
}

// cutOn splits s at a standalone ON keyword outside double quotes — white
// space on both sides, folded in ASCII as the lexer folds a keyword.
func cutOn(s string) (before, after string, found bool) {
	quoted := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			quoted = !quoted
		case quoted || !isSpace(c) || i+3 >= len(s):
		case (s[i+1]|0x20) == 'o' && (s[i+2]|0x20) == 'n' && isSpace(s[i+3]):
			return s[:i], s[i+4:], true
		}
	}
	return "", "", false
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// cutArgs splits s at its argument list: the name before the first '('
// outside double quotes, and the types inside it, split at the commas
// outside quotes and nested parentheses (numeric(10, 2)). No '(' is no
// list.
func cutArgs(s string) (name string, args []string, hasArgs bool, err error) {
	open := -1
	quoted := false
	for i := 0; i < len(s) && open < 0; i++ {
		switch s[i] {
		case '"':
			quoted = !quoted
		case '(':
			if !quoted {
				open = i
			}
		}
	}
	if open < 0 {
		return s, nil, false, nil
	}
	rest := strings.TrimRight(s[open+1:], " \t\n\r\f\v")
	if !strings.HasSuffix(rest, ")") {
		return "", nil, false, errors.New("the argument list is not closed by a final )")
	}
	rest = rest[:len(rest)-1]
	if strings.TrimSpace(rest) == "" {
		return s[:open], []string{}, true, nil
	}
	depth, start := 0, 0
	quoted = false
	for i := 0; i <= len(rest); i++ {
		if i < len(rest) {
			switch c := rest[i]; {
			case c == '"':
				quoted = !quoted
				continue
			case quoted:
				continue
			case c == '(':
				depth++
				continue
			case c == ')':
				if depth--; depth < 0 {
					return "", nil, false, errors.New("an unmatched ) in the argument list")
				}
				continue
			case c != ',' || depth > 0:
				continue
			}
		} else if quoted || depth > 0 {
			return "", nil, false, errors.New("an unclosed quote or ( in the argument list")
		}
		arg := strings.TrimSpace(rest[start:i])
		if arg == "" {
			return "", nil, false, errors.New("an empty argument type")
		}
		args = append(args, arg)
		start = i + 1
	}
	return s[:open], args, true, nil
}

// routineKinds are the kinds an argument list picks an overload of.
var routineKinds = []string{kindFunction, kindProcedure, kindAggregate}

// ambiguousKindHint is the hint for a name two objects of different kinds or
// schemas have; a command without --type says it its own way.
const ambiguousKindHint = "Name the schema (schema.name), or the kind with --type."

// maxSuggestions caps the similar names a NOT_FOUND hint offers.
const maxSuggestions = 5

// resolveObject finds n in dbase: the objects object search finds by name
// (pgmo Database.Search, system schemas included), narrowed by n's schema,
// table and argument types and by kind — "" for any. One is that object;
// none is NOT_FOUND with similar names; two or more a usage error listing
// each by its identity and saying how to pick one.
func resolveObject(ctx context.Context, dbase *pgmo.Database, n ObjectName, kind string) (*pgmo.SearchResult, error) {
	var kinds []string
	if kind != "" {
		kinds = []string{kind}
	}
	return resolveObjectOf(ctx, dbase, n, kinds, kind)
}

// resolveObjectOf is resolveObject narrowed to kinds (nil for any); what
// names them in a NOT_FOUND ("table or view"; "" for "object").
func resolveObjectOf(ctx context.Context, dbase *pgmo.Database, n ObjectName, kinds []string, what string) (*pgmo.SearchResult, error) {
	f := pgmo.ObjectFilter{Name: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(n.Name)}}}
	if n.Schema != "" {
		f.Schema = []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(n.Schema)}}
	}
	found, err := dbase.Search(ctx, f)
	if err != nil {
		return nil, readError(err)
	}
	found = slices.DeleteFunc(found, func(r pgmo.SearchResult) bool {
		k := kindOf(r.Type)
		switch {
		case kinds != nil && !slices.Contains(kinds, k):
			return true
		case n.Table != "":
			return k != kindTrigger || r.Table != n.Table
		case n.HasArgs:
			return !slices.Contains(routineKinds, k)
		}
		return false
	})
	if n.HasArgs && len(found) > 0 {
		if found, err = pickOverload(ctx, dbase, n, found); err != nil {
			return nil, err
		}
	}
	switch len(found) {
	case 0:
		return nil, objectNotFound(ctx, dbase, n, what)
	case 1:
		return &found[0], nil
	}
	names := make([]string, len(found))
	routines, triggers := 0, 0
	for i, r := range found {
		names[i] = kindOf(r.Type) + " " + r.Identity
		switch k := kindOf(r.Type); {
		case slices.Contains(routineKinds, k):
			routines++
		case k == kindTrigger:
			triggers++
		}
	}
	hint := ambiguousKindHint
	switch len(found) {
	case routines:
		hint = "Give the overload's argument types: name(int, text), as listed."
	case triggers:
		hint = "Name the trigger's table: trg ON schema.table, as listed."
	}
	return nil, usageError(fmt.Sprintf("%s names %d objects: %s", n, len(found), strings.Join(names, "; ")), hint)
}

// pickOverload keeps the routine among found whose input argument types
// are n.Args, resolved by the server (pgmo Database.TypeOIDs) — one per
// schema at most, since a schema holds one routine of a name and argument
// types.
func pickOverload(ctx context.Context, dbase *pgmo.Database, n ObjectName, found []pgmo.SearchResult) ([]pgmo.SearchResult, error) {
	oids, err := dbase.TypeOIDs(ctx, n.Args)
	if errors.Is(err, pgmo.ErrNotFound) {
		return nil, output.NewError(output.CodeNotFound, err.Error(),
			"Write each argument type as in a signature: int, text, character varying, a user type schema-qualified.")
	}
	if err != nil {
		return nil, readError(err)
	}
	var schemas []string
	for _, r := range found {
		if !slices.Contains(schemas, r.Schema) {
			schemas = append(schemas, r.Schema)
		}
	}
	var keep []pgmo.SearchResult
	for _, schema := range schemas {
		id, err := dbase.RoutineByName(ctx, schema, n.Name, oids)
		if errors.Is(err, pgmo.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, readError(err)
		}
		for _, r := range found {
			if r.OID == id.OID {
				keep = append(keep, r)
			}
		}
	}
	return keep, nil
}

// objectNotFound is NOT_FOUND for n in dbase, suggesting the objects
// outside the system schemas (in n's schema, when it names one) whose names
// contain n's, ASCII case ignored: orders suggests "Orders", which only the
// quoted name reaches. It reads those objects whole, only on this path. A
// failed suggestion read leaves the hint out rather than replacing the
// answer.
func objectNotFound(ctx context.Context, dbase *pgmo.Database, n ObjectName, kind string) *output.Error {
	what := "object"
	if kind != "" {
		what = kind
	}
	msg := fmt.Sprintf("no %s %s in database %s", what, n, pgsql.QuoteIdent(dbase.Name))
	hint := "Check the name, or pass -d to look in another database. Unquoted names fold to lower case: " +
		`double-quote one with capitals ("Orders").`
	f := pgmo.ObjectFilter{System: new(false)}
	if n.Schema != "" {
		f.Schema = []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(n.Schema)}}
	}
	objects, err := dbase.Search(ctx, f)
	if err != nil {
		return output.NewError(output.CodeNotFound, msg, hint)
	}
	want := lowerASCII(n.Name)
	// The names equal but for case first: they are what was meant.
	slices.SortStableFunc(objects, func(a, b pgmo.SearchResult) int {
		ea, eb := lowerASCII(a.Name) == want, lowerASCII(b.Name) == want
		switch {
		case ea && !eb:
			return -1
		case eb && !ea:
			return 1
		}
		return 0
	})
	names := make([]string, 0, maxSuggestions)
	for _, r := range objects {
		if strings.Contains(lowerASCII(r.Name), want) && !slices.Contains(names, r.Identity) {
			names = append(names, r.Identity)
			if len(names) == maxSuggestions {
				break
			}
		}
	}
	if len(names) > 0 {
		hint = "Did you mean " + strings.Join(names, ", ") + "?"
	}
	return output.NewError(output.CodeNotFound, msg, hint)
}

// lowerASCII is s with ASCII A–Z lowered and every other byte kept, as the
// server folds an unquoted identifier.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
