package safety

import (
	"slices"

	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/sqltext"
)

// calls.go finds the function calls in a statement. It fails closed: a name
// followed by '(' is a call unless it stands where the grammar takes something
// else — an alias's column list, a type's modifier, a form of the grammar's
// own — so a position nobody thought of is a call.

// calls raises st for each function it calls, by what the function may do
// (funcClass): a SELECT of a user function is write, a SELECT of
// pg_terminate_backend admin. toks[0] is never a call: it is the statement's
// leader, which the leader rule read, or the '(' or keyword a part starts at.
func calls(st *Statement, toks []token) {
	ctes := cteColumnLists(toks)
	for i := 0; i+1 < len(toks); i++ {
		t := toks[i]
		if !t.isName() || !toks[i+1].punct("(") || ctes[i] {
			continue
		}
		first := i
		for first >= 2 && toks[first-1].punct(".") && toks[first-2].isName() {
			first -= 2
		}
		if first == i && t.kind == sqltext.KindWord && grammarForm(toks, i) || !callPosition(toks, first) {
			continue
		}
		schema, name := "", t.name()
		qualified := name
		if first < i {
			schema = toks[i-2].name()
			qualified = schema + "." + name
		}
		if t.unread {
			st.raise(spec.ClassAdmin, "function "+t.raw+"'s name cannot be read"+at(t.line))
			continue
		}
		class, flag, why := funcClass(schema, name, t.kind == sqltext.KindQuotedIdent)
		st.Flags |= flag
		if class != spec.ClassRead {
			st.raise(class, "function "+qualified+" "+why+at(t.line))
		}
		if name == "set_config" {
			setConfig(st, toks[i+2:closing(toks, i+1)], t.line)
		}
	}
}

// callPosition reports whether the name starting at toks[i], a '(' after it,
// is a function's: everywhere but after a type's or an alias's introduction
// (AS, ::), after a table's name (INTO t (a), REFERENCES t (a)) and after
// what ends an expression or a FROM item, where only an alias's column list or
// a column's type can follow (FROM f() g(i), AS t(a vector(3))).
func callPosition(toks []token, i int) bool {
	if i == 0 {
		return false
	}
	p := toks[i-1]
	before := func(w string) bool { return i >= 2 && toks[i-2].is(w) }
	switch p.kind {
	case sqltext.KindPunct:
		switch p.raw {
		case ")":
			return callAfterParen(toks, i-1)
		case "]":
			return false
		case ":":
			return !(i >= 2 && toks[i-2].punct(":")) // a ::type
		}
		return true
	case sqltext.KindWord:
		if isPlainName(toks, i-1) || endsExpression[p.word] {
			return false
		}
		switch p.word {
		case "AS", "INTO", "REFERENCES", "TABLESAMPLE":
			return false
		case "USING":
			return !before("EXCLUDE") // EXCLUDE USING gist (…)
		case "ORDINALITY":
			return !before("WITH") // unnest(a) WITH ORDINALITY u(x, n)
		}
		return true
	case sqltext.KindQuotedIdent:
		// XMLTABLE's column options are any name before PostgreSQL 17:
		// COLUMNS a int "path" f().
		return p.word == "path"
	}
	return false // a literal, a number, a parameter
}

// endsExpression are the reserved words that are a whole expression or end
// one.
var endsExpression = wordSet(`NULL TRUE FALSE END CURRENT_CATALOG CURRENT_DATE CURRENT_ROLE CURRENT_TIME
CURRENT_TIMESTAMP CURRENT_USER LOCALTIME LOCALTIMESTAMP SESSION_USER SYSTEM_USER USER`)

// isPlainName reports whether toks[i], a word, is surely a name and not a
// keyword of the grammar: no keyword at all, a dotted name's part, or an
// unreserved one where only a name can stand.
func isPlainName(toks []token, i int) bool {
	w := toks[i].word
	if !reservedWords[w] && !columnWords[w] && !typeFuncWords[w] && !unreservedWords[w] {
		return true
	}
	if i == 0 {
		return false
	}
	p := toks[i-1]
	if p.punct(".") {
		return true
	}
	return !reservedWords[w] && !typeFuncWords[w] && (p.is("FROM") || p.is("JOIN") || p.is("INTO") ||
		p.is("UPDATE") || p.is("AS") || p.is("COLUMN") || p.is("ADD"))
}

// callAfterParen reports whether an expression may start after the ')' at
// toks[i]: after DISTINCT ON (…), OPERATOR(…) and RETURNING WITH (…).
func callAfterParen(toks []token, i int) bool {
	o := opening(toks, i)
	if o < 1 {
		return true
	}
	p := toks[o-1]
	return p.is("ON") && o >= 2 && toks[o-2].is("DISTINCT") || p.is("OPERATOR") || p.is("WITH")
}

// grammarForm reports whether the unqualified word toks[i], a '(' after it,
// is the grammar's own: a keyword that cannot name a function, or one that
// can, where the grammar takes it as itself. OVER (, FILTER (, COLUMNS ( and
// the others that follow an expression need no case: callPosition finds no
// call there.
func grammarForm(toks []token, i int) bool {
	w := toks[i].word
	if reservedWords[w] || columnWords[w] {
		return true
	}
	prev := func(k int, words ...string) bool {
		return i >= k && slices.ContainsFunc(words, toks[i-k].is)
	}
	switch w {
	case "BY":
		return prev(1, "GROUP", "ORDER", "PARTITION")
	case "SETS":
		return prev(1, "GROUPING")
	case "ROLLUP", "CUBE":
		return inGroupBy(toks, i)
	case "ZONE":
		return prev(1, "TIME")
	case "FIRST", "NEXT":
		return prev(1, "FETCH")
	case "SECOND":
		return prev(1, "INTERVAL") || prev(1, "TO") && prev(2, "DAY", "HOUR", "MINUTE")
	case "VARYING":
		return prev(1, "CHARACTER", "CHAR", "NCHAR", "BIT")
	case "MATERIALIZED":
		return prev(1, "NOT") && prev(2, "AS")
	case "JOIN":
		return prev(1, "INNER", "LEFT", "RIGHT", "FULL", "OUTER", "CROSS", "NATURAL")
	case "ILIKE":
		return prev(1, "NOT") && i >= 2 && !callPosition(toks, i-1) // x NOT ILIKE (…)
	case "CONFLICT":
		return prev(1, "ON")
	case "SET":
		return prev(1, "UPDATE") // ON CONFLICT … DO UPDATE SET (a, b) = …
	case "INSERT": // MERGE … THEN INSERT (a, b) VALUES …
		end := closing(toks, i+1) + 1
		return prev(1, "THEN") && end < len(toks) && (toks[end].is("VALUES") || toks[end].is("OVERRIDING"))
	case "KEY":
		return prev(1, "PRIMARY", "FOREIGN")
	case "EXCLUDE":
		return prev(1, "ADD")
	case "OPERATOR": // OPERATOR(pg_catalog.+)
		end := closing(toks, i+1)
		last := toks[end-1]
		return end > i+2 && last.kind == sqltext.KindPunct && last.raw != ")" && last.raw != "]"
	case "DOCUMENT", "CONTENT": // XMLPARSE(DOCUMENT (…))
		return i >= 2 && toks[i-1].punct("(") && prev(2, "XMLPARSE", "XMLSERIALIZE")
	}
	return false
}

// inGroupBy reports whether toks[i] is an item of a GROUP BY, or of a
// GROUPING SETS (…) in one, where ROLLUP and CUBE are the grammar's.
func inGroupBy(toks []token, i int) bool {
	d := toks[i].depth
	for j := i - 1; j >= 0; j-- {
		t := toks[j]
		switch {
		case t.depth < d:
			return j > 0 && toks[j-1].is("SETS")
		case t.depth > d || t.kind != sqltext.KindWord:
		case t.is("GROUP"):
			return true
		case t.is("SELECT") || t.is("FROM") || t.is("WHERE") || t.is("HAVING") || t.is("ORDER") || t.is("WINDOW"):
			return false
		}
	}
	return false
}

// cteColumnLists is the indexes of the WITH queries' names that have a column
// list: WITH a(x) AS (…), b(y) AS NOT MATERIALIZED (…).
func cteColumnLists(toks []token) map[int]bool {
	var out map[int]bool
	for i, t := range toks {
		if !t.is("WITH") {
			continue
		}
		j := i + 1
		if j < len(toks) && toks[j].is("RECURSIVE") {
			j++
		}
		for first := true; j < len(toks); first = false {
			if end, list := cteHead(toks, j); end > 0 {
				if list {
					if out == nil {
						out = map[int]bool{}
					}
					out[j] = true
				}
				j = end
			} else if first {
				break // not a WITH query: WITH ORDINALITY, WITH TIME ZONE
			}
			// The next one is after a comma, though a SEARCH or CYCLE clause
			// may have commas of its own first.
			for j < len(toks) && toks[j].depth == t.depth && !toks[j].punct(",") && !toks[j].punct("(") && !startsQuery[toks[j].word] {
				j++
			}
			if j >= len(toks) || toks[j].depth != t.depth || !toks[j].punct(",") {
				break
			}
			j++
		}
	}
	return out
}

// startsQuery are the words that end a WITH clause.
var startsQuery = wordSet(`SELECT VALUES TABLE INSERT UPDATE DELETE MERGE`)

// cteHead reads name [(columns)] AS [[NOT] MATERIALIZED] (…) at toks[i]: the
// index after it, 0 when it is not one, and whether it has columns.
func cteHead(toks []token, i int) (end int, list bool) {
	is := func(j int, w string) bool { return j < len(toks) && toks[j].is(w) }
	open := func(j int) bool { return j < len(toks) && toks[j].punct("(") }
	if i >= len(toks) || !toks[i].isName() {
		return 0, false
	}
	j := i + 1
	if open(j) {
		list = true
		j = closing(toks, j) + 1
	}
	if !is(j, "AS") {
		return 0, false
	}
	if j++; is(j, "NOT") {
		j++
	}
	if is(j, "MATERIALIZED") {
		j++
	}
	if !open(j) {
		return 0, false
	}
	return closing(toks, j) + 1, list
}

// closing is the index of the bracket that closes toks[i], len(toks) for none.
func closing(toks []token, i int) int {
	for j := i + 1; j < len(toks); j++ {
		if toks[j].depth == toks[i].depth && (toks[j].punct(")") || toks[j].punct("]")) {
			return j
		}
	}
	return len(toks)
}

// opening is the index of the bracket toks[i] closes, -1 for none.
func opening(toks []token, i int) int {
	for j := i - 1; j >= 0; j-- {
		if toks[j].depth == toks[i].depth && (toks[j].punct("(") || toks[j].punct("[")) {
			return j
		}
	}
	return -1
}
