package safety

import (
	"slices"
	"strings"

	"github.com/radix29/pgms/internal/sqltext"
)

// Write is one table write whose command tag counts its rows — a
// statement's own INSERT, UPDATE, DELETE, MERGE or COPY … FROM, the one an
// EXECUTE of a statement prepared in the script runs — as
// --max-rows-affected reads it. The tag covers the target's own rows only:
// what a trigger or a rule on it does, and what a foreign key's ON DELETE or
// ON UPDATE action does to another table, is never counted. So the run checks
// each target on the server for them before the script is sent (docs/cli.md
// § Transactions), and refuses a target it cannot name.
//
// A write no tag counts at all — in a WITH, under EXPLAIN ANALYZE — is not a
// Write: its statement is flagged FlagUncounted.
type Write struct {
	// Verb is INSERT, UPDATE, DELETE, MERGE or COPY FROM.
	Verb string
	// Events are the kinds of change the statement may make, INSERT, UPDATE
	// and DELETE: an INSERT … ON CONFLICT DO UPDATE's are two, a MERGE's its
	// actions'.
	Events []string
	// Target is the name as written, "" when none could be read.
	Target string
	// Parts is Target's parts, unquoted and folded as the server folds them:
	// one to three. Nil when Unresolvable is set.
	Parts []string
	// Only: ONLY was written, so partitions and inheritance children are
	// left alone.
	Only bool
	// Created: the script creates a table of this name first, so finding none
	// on the server is no surprise.
	Created bool
	// Line is the verb's script line.
	Line int
	// Unresolvable says why the classifier cannot name the table; "" when
	// Parts names it.
	Unresolvable string
}

// Describe is w as a refusal names it: "UPDATE app.t (line 3): why".
func (w Write) Describe(why string) Statement {
	return Statement{Leader: w.Verb, Object: w.Target, Line: w.Line, Reason: why}
}

// Writes is every counted table write in sc, in script order.
func (sc *Script) Writes() []Write {
	var out []Write
	for _, st := range sc.Statements {
		out = append(out, st.Writes...)
	}
	return out
}

// readWrites reads the writes of a statement that runs now. One at its top
// level is the statement's own, whose tag counts it; one in parentheses — a
// WITH's, a COPY (query)'s — is counted by nothing and flags st.
func readWrites(st *Statement, toks []token) {
	for i, tk := range toks {
		if !writeVerb(toks, i) {
			continue
		}
		if tk.depth > 0 {
			st.Flags |= FlagUncounted
			continue
		}
		st.Writes = append(st.Writes, readWrite(toks, i))
	}
}

// writeVerb reports whether toks[i] begins a write, by the grammar's fixed
// second word: INSERT INTO, DELETE FROM, MERGE INTO. UPDATE has none, so it is
// one unless it is a row lock's (FOR UPDATE, FOR NO KEY UPDATE), an ON
// CONFLICT's or MERGE's action, or plainly a column of that name.
func writeVerb(toks []token, i int) bool {
	next := func(w string) bool { return i+1 < len(toks) && toks[i+1].is(w) }
	switch {
	case toks[i].is("INSERT"), toks[i].is("MERGE"):
		return next("INTO")
	case toks[i].is("DELETE"):
		return next("FROM")
	case toks[i].is("UPDATE"):
		if i > 0 {
			if p := toks[i-1]; p.is("FOR") || p.is("KEY") || p.is("DO") || p.is("THEN") || p.is("ON") || p.punct(".") {
				return false
			}
		}
		return i+1 < len(toks) && toks[i+1].isName() && !next("FROM") && !next("AS")
	}
	return false
}

// readWrite reads the write whose verb is toks[i].
func readWrite(toks []token, i int) Write {
	w := Write{Verb: toks[i].word, Line: toks[i].line}
	j := i + 1
	if w.Verb != "UPDATE" {
		j++ // INTO or FROM
	}
	if j+1 < len(toks) && toks[j].is("ONLY") {
		w.Only = true
		if j++; toks[j].punct("(") { // ONLY (t)
			j++
		}
	}
	w.setTarget(toks, j)

	add := func(event string) {
		if !slices.Contains(w.Events, event) {
			w.Events = append(w.Events, event)
		}
	}
	if w.Verb != "MERGE" {
		add(w.Verb)
	}
	for k := j; k < len(toks); k++ {
		tk, p := toks[k], toks[k-1]
		switch {
		case tk.depth != toks[i].depth:
		case w.Verb == "INSERT" && tk.is("UPDATE") && p.is("DO"):
			add("UPDATE")
		case w.Verb == "MERGE" && p.is("THEN") && (tk.is("INSERT") || tk.is("UPDATE") || tk.is("DELETE")):
			add(tk.word)
		}
	}
	return w
}

// setTarget reads the name at toks[i] into w.
func (w *Write) setTarget(toks []token, i int) {
	w.Target = objectName(toks, i)
	parts, ok := nameParts(toks, i)
	switch {
	case len(parts) == 0 || len(parts) > 3:
		w.Unresolvable = "no table name the check can read"
	case !ok:
		w.Unresolvable = `a U&"…" name, whose escapes the check does not read`
	default:
		w.Parts = parts
	}
}

// nameParts is the dotted name at toks[i], each part as the server stores it:
// a word's A-Z lowered, a quoted name unquoted. ok is false when a part is a
// U&"…" identifier, whose escapes are not undone.
func nameParts(toks []token, i int) (parts []string, ok bool) {
	ok = true
	for end := nameEnd(toks, i); i < end; i += 2 {
		if toks[i].kind == sqltext.KindQuotedIdent {
			parts = append(parts, toks[i].word)
			ok = ok && strings.HasPrefix(toks[i].raw, `"`)
			continue
		}
		parts = append(parts, sqltext.LowerASCII(toks[i].raw))
	}
	return parts, ok
}

// createdTable is the name of the table a statement creates, nil when it
// creates none or a partition: a partition gets its parent's triggers, so
// one the server does not hold yet cannot be passed.
func createdTable(toks []token) []string {
	i := 0
	switch {
	case toks[0].is("CREATE"):
		verb, typ, at := objectType(toks)
		if verb != "CREATE" || typ != "TABLE" {
			return nil
		}
		for i = at; i < len(toks) && (toks[i].is("IF") || toks[i].is("NOT") || toks[i].is("EXISTS")); i++ {
		}
		if end := nameEnd(toks, i); end < len(toks) && toks[end].is("PARTITION") {
			return nil
		}
	default:
		if i = selectIntoAt(toks); i < 0 {
			return nil
		}
		i = intoTarget(toks, i+1)
	}
	parts, _ := nameParts(toks, i)
	return parts
}

// markCreated sets Created on st's writes whose table's name is in created.
// The last part decides: a name found nowhere on the server, in any schema,
// can only be the script's own.
func (st *Statement) markCreated(created map[string]bool) {
	for i := range st.Writes {
		if p := st.Writes[i].Parts; len(p) > 0 {
			st.Writes[i].Created = created[p[len(p)-1]]
		}
	}
}

// uncountedDDL reports whether a CREATE, ALTER or DROP may remove or rewrite
// rows no command tag counts: DROP TABLE, a DROP that takes tables or columns
// with it (CASCADE, DROP OWNED, an extension's members), ALTER TABLE … DROP
// COLUMN or a change of a column's type or generation expression, ALTER TYPE
// … CASCADE, and an extension's scripts. at is the index after the object
// type's words.
func uncountedDDL(verb, typ string, toks []token, at int) bool {
	cascade := slices.ContainsFunc(toks, func(t token) bool { return t.is("CASCADE") })
	switch {
	case typ == "EXTENSION":
		return true
	case verb == "DROP":
		return typ == "TABLE" || typ == "OWNED" || typ == "OWNED BY" || cascade
	case verb == "ALTER" && typ == "TYPE":
		return cascade
	case verb == "ALTER" && typ == "TABLE":
		return slices.ContainsFunc(tableActions(toks, at), rewritesColumn)
	}
	return false
}

// tableActions is the actions of an ALTER TABLE, split at its top-level
// commas, the first past IF EXISTS, ONLY, the table's name and '*'.
func tableActions(toks []token, i int) [][]token {
	for i < len(toks) && (toks[i].is("IF") || toks[i].is("EXISTS") || toks[i].is("ONLY")) {
		i++
	}
	i = nameEnd(toks, i)
	if i < len(toks) && toks[i].raw == "*" {
		i++
	}
	var out [][]token
	start := i
	for ; i < len(toks); i++ {
		if toks[i].depth == 0 && toks[i].punct(",") {
			out = append(out, toks[start:i])
			start = i + 1
		}
	}
	return append(out, toks[min(start, len(toks)):])
}

// rewritesColumn reports whether an ALTER TABLE action drops a column (DROP
// [COLUMN] c; every other DROP names its kind, CONSTRAINT, first) or rewrites
// one: ALTER [COLUMN] c [SET DATA] TYPE …, … SET EXPRESSION.
func rewritesColumn(a []token) bool {
	switch {
	case len(a) < 2:
		return false
	case a[0].is("DROP"):
		return !a[1].is("CONSTRAINT")
	case !a[0].is("ALTER"):
		return false
	}
	i := 1
	if a[i].is("COLUMN") {
		i++
	}
	i++ // the column's name
	next := func(j int, w string) bool { return j < len(a) && a[j].is(w) }
	return next(i, "TYPE") || next(i, "SET") && (next(i+1, "DATA") || next(i+1, "EXPRESSION"))
}

// rewires reports whether a CREATE or ALTER may change what a write to a
// table that exists does beyond its own rows, or which table a name is: a new
// trigger or rule, ALTER TABLE … ENABLE TRIGGER or RULE, a foreign key added,
// a table renamed, moved to another schema, attached or made to inherit, a
// schema renamed. The server is read before the script runs, so the check
// would not see it (FlagRewires).
func rewires(verb, typ string, toks []token, at int) bool {
	switch {
	case verb == "CREATE":
		return typ == "TRIGGER" || typ == "RULE"
	case verb != "ALTER":
		return false
	case typ == "SCHEMA":
		return slices.ContainsFunc(toks, func(t token) bool { return t.is("RENAME") })
	case typ != "TABLE":
		return false
	}
	for _, a := range tableActions(toks, at) {
		is := func(i int, w string) bool { return i < len(a) && a[i].is(w) }
		switch {
		case is(0, "ENABLE") || is(0, "DISABLE"):
			// ENABLE [REPLICA | ALWAYS] TRIGGER or RULE; not ROW LEVEL SECURITY.
			if !is(1, "ROW") {
				return true
			}
		case is(0, "ATTACH"), is(0, "INHERIT"), is(0, "RENAME") && is(1, "TO"), is(0, "SET") && is(1, "SCHEMA"):
			return true
		case slices.ContainsFunc(a, func(t token) bool { return t.is("REFERENCES") }):
			return true
		}
	}
	return false
}
