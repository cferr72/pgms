package safety

import (
	"slices"
	"strings"

	"github.com/radix29/pgms/internal/sqltext"
)

// destructive.go is the query window's question before a run (gossms 4243bada),
// apart from the classes: Classify does not read it.

// Destruction is one statement that removes or changes a whole object.
type Destruction struct {
	// Line is the 1-based script line of the verb; of the EXECUTE for one a
	// prepared statement makes.
	Line int
	// Statement is the index in sqltext.SplitStatements of the statement it is in.
	Statement int
	// Verb is UPDATE, DELETE, TRUNCATE, DROP TABLE, DROP DATABASE or DROP SCHEMA.
	Verb string
	// Object is what it acts on as written, the permanent tables of a list; ""
	// when no name could be read.
	Object string
}

// Destructive is every statement of script that the query window asks about
// before running it, in script order: an UPDATE or DELETE without a WHERE,
// TRUNCATE, DROP TABLE, DROP DATABASE and DROP SCHEMA … CASCADE. A
// data-modifying WITH query is read as a statement of its own.
//
// It is a warning about a slip, not a check: it reads no class and refuses
// nothing. A WHERE of any kind counts as a limit, WHERE true included. Nothing
// else does: PostgreSQL refuses a reference to the target from inside USING or
// UPDATE's FROM, so a join condition there never limits it (checked on pg15 and
// pg19). Temporary tables are exempt: a pg_temp name, or one the script created.
// Nothing is reported for what does not run now (a routine's or rule's body,
// EXPLAIN without ANALYZE, PREPARE until its EXECUTE) and DO blocks, called
// routines and MERGE are not read.
func Destructive(script string) []Destruction {
	d := destructions{prepared: map[string][]Destruction{}, temp: map[string]bool{}}
	var out []Destruction
	for i, s := range sqltext.SplitStatements(script) {
		toks := lex(s)
		if len(toks) == 0 {
			continue
		}
		for _, x := range d.read(toks) {
			x.Statement = i
			out = append(out, x)
		}
		if name := tempCreated(toks); name != "" {
			d.temp[name] = true
		}
	}
	return out
}

// destructions is what the script's earlier statements left for the later ones.
type destructions struct {
	prepared map[string][]Destruction // by PREPARE name
	temp     map[string]bool          // the temporary tables created, by name
}

// read is what running the statement toks destroys.
func (d *destructions) read(toks []token) []Destruction {
	switch t := toks[0]; {
	case t.is("PREPARE"):
		for i, tk := range toks {
			if tk.depth == 0 && tk.is("AS") && i+1 < len(toks) {
				d.prepared[toks[1].name()] = d.read(toks[i+1:])
				break
			}
		}
		return nil
	case t.is("EXECUTE"):
		if len(toks) < 2 {
			return nil
		}
		out := slices.Clone(d.prepared[toks[1].name()])
		for i := range out {
			out[i].Line = t.line
		}
		return out
	case t.is("EXPLAIN"):
		if i, analyze := explained(toks); analyze && i < len(toks) {
			return d.read(toks[i:])
		}
		return nil
	case t.is("TRUNCATE"):
		i := 1
		if i < len(toks) && toks[i].is("TABLE") {
			i++
		}
		return d.list(toks, i, Destruction{Line: t.line, Verb: "TRUNCATE"})
	case t.is("DROP"):
		return d.drop(toks)
	case t.is("CREATE"):
		// Only CREATE TABLE … AS runs a query that may write.
		if _, typ, _ := objectType(toks); typ != "TABLE" {
			return nil
		}
	case t.is("SELECT"), t.is("WITH"), t.is("UPDATE"), t.is("DELETE"), t.is("INSERT"), t.is("MERGE"),
		t.is("COPY"), t.punct("("):
	default:
		return nil
	}
	var out []Destruction
	for i := range toks {
		if !(toks[i].is("UPDATE") || toks[i].is("DELETE")) || !writeVerb(toks, i) || !opensQuery(toks, i) || hasWhere(toks, i) {
			continue
		}
		at := i + 1
		if toks[i].is("DELETE") {
			at++ // FROM
		}
		name, _, temp := d.table(toks, at)
		if !temp {
			out = append(out, Destruction{Line: toks[i].line, Verb: toks[i].word, Object: name})
		}
	}
	return out
}

// drop reads a DROP.
func (d *destructions) drop(toks []token) []Destruction {
	_, typ, i := objectType(toks)
	if i+1 < len(toks) && toks[i].is("IF") && toks[i+1].is("EXISTS") {
		i += 2
	}
	x := Destruction{Line: toks[0].line, Verb: "DROP " + typ}
	switch typ {
	case "TABLE":
		out := d.list(toks, i, x)
		// A name dropped is a permanent table's again.
		for ; i < len(toks); i++ {
			if toks[i].isName() {
				delete(d.temp, toks[i].name())
			}
		}
		return out
	case "SCHEMA":
		// Without CASCADE the server refuses one that holds anything.
		if !slices.ContainsFunc(toks[i:], func(t token) bool { return t.is("CASCADE") }) {
			return nil
		}
		return d.list(toks, i, x)
	case "DATABASE":
		x.Object = objectName(toks, i)
		return []Destruction{x}
	}
	return nil
}

// list is x over the comma-separated names at toks[i], the temporary tables
// left out; nothing when all of them are.
func (d *destructions) list(toks []token, i int, x Destruction) []Destruction {
	var names []string
	for {
		name, next, temp := d.table(toks, i)
		if name == "" && len(names) == 0 {
			return []Destruction{x} // no name read: ask all the same
		}
		if name != "" && !temp {
			names = append(names, name)
		}
		if next >= len(toks) || !toks[next].punct(",") {
			break
		}
		i = next + 1
	}
	if len(names) == 0 {
		return nil
	}
	x.Object = strings.Join(names, ", ")
	return []Destruction{x}
}

// table reads the relation at toks[i], [ONLY] name [*] or ONLY (name): its name
// as written, the index past it, and whether it is a temporary table.
func (d *destructions) table(toks []token, i int) (name string, next int, temp bool) {
	paren := false
	if i+1 < len(toks) && toks[i].is("ONLY") {
		i++
		if paren = toks[i].punct("("); paren {
			i++
		}
	}
	next = nameEnd(toks, i)
	name = objectName(toks, i)
	switch (next - i + 1) / 2 {
	case 1:
		temp = d.temp[toks[i].name()]
	case 2:
		temp = isPgTemp(toks[i])
	}
	if next < len(toks) && (paren && toks[next].punct(")") || toks[next].raw == "*") {
		next++
	}
	return name, next, temp
}

func isPgTemp(t token) bool { return !t.unread && t.name() == "pg_temp" }

// opensQuery reports whether the verb at toks[i], which writeVerb takes, opens
// a query: it opens the statement, is a WITH query's or a COPY's in its
// parentheses, or follows the WITH list of its own. A column or alias may be
// called delete too (SELECT delete FROM t).
func opensQuery(toks []token, i int) bool {
	if i == 0 {
		return true
	}
	if p := toks[i-1]; p.punct("(") {
		return i > 1 && (toks[i-2].is("AS") || toks[i-2].is("MATERIALIZED") || toks[i-2].is("COPY") || toks[i-2].is("BINARY"))
	}
	// The WITH its list would open with, at the verb's own level.
	with := i
	for with > 0 && toks[with-1].depth >= toks[i].depth {
		with--
	}
	if with == 0 && toks[0].is("CREATE") {
		return false // CREATE TABLE … AS takes no bare UPDATE or DELETE
	}
	// The list ends in a query's ')', or in SEARCH … SET c or CYCLE … USING c.
	return toks[with].is("WITH") &&
		(toks[i-1].punct(")") || i > 1 && toks[i-1].isName() && (toks[i-2].is("SET") || toks[i-2].is("USING")))
}

// hasWhere reports whether the UPDATE or DELETE at toks[i] has a WHERE of its
// own, WHERE CURRENT OF included.
func hasWhere(toks []token, i int) bool {
	for _, t := range toks[i:] {
		if t.depth < toks[i].depth {
			break // the parenthesis it is in
		}
		if t.depth == toks[i].depth && t.is("WHERE") {
			return true
		}
	}
	return false
}

// tempCreated is the name of the temporary table a statement creates, "" for
// none.
func tempCreated(toks []token) string {
	from, i := 0, 0
	if toks[0].is("CREATE") {
		_, typ, at := objectType(toks)
		if typ != "TABLE" {
			return ""
		}
		for i = at; i < len(toks) && (toks[i].is("IF") || toks[i].is("NOT") || toks[i].is("EXISTS")); i++ {
		}
	} else {
		if toks[0].is("EXPLAIN") || toks[0].is("PREPARE") {
			return ""
		}
		into := selectIntoAt(toks)
		if into < 0 {
			return ""
		}
		from, i = into, intoTarget(toks, into+1)
	}
	end := nameEnd(toks, i)
	if end == i || toks[end-1].unread {
		return ""
	}
	temp := slices.ContainsFunc(toks[from:i], func(t token) bool { return t.is("TEMP") || t.is("TEMPORARY") })
	if temp || end-i == 3 && isPgTemp(toks[i]) {
		return toks[end-1].name()
	}
	return ""
}
