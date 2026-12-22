package safety

import (
	"strings"

	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/sqltext"
)

// calls raises st for each function it calls, by what the function may do
// (funcClass): a SELECT of a user function is write, a SELECT of
// pg_terminate_backend admin. A call is a name — schema-qualified or not,
// quoted or not — followed by '(' where an expression may start: not after
// AS or :: (a type or an alias), not after a name or ')' (an alias's column
// list), and not one of the keywords that take parentheses themselves
// (notCalls).
func calls(st *Statement, toks []token) {
	for i := 0; i+1 < len(toks); i++ {
		t := toks[i]
		if !t.isName() || !toks[i+1].punct("(") {
			continue
		}
		if t.kind == sqltext.KindWord && notCalls[t.word] {
			continue
		}
		schema, first := "", i
		if i >= 2 && toks[i-1].punct(".") && toks[i-2].isName() {
			schema, first = toks[i-2].word, i-2
			if toks[i-2].kind == sqltext.KindWord {
				schema = asciiLower(toks[i-2].raw)
			}
		}
		if !callPosition(toks, first) {
			continue
		}
		name := t.word
		if t.kind == sqltext.KindWord {
			name = asciiLower(t.raw)
		}
		class, flag, why := funcClass(schema, name, t.kind == sqltext.KindQuotedIdent)
		st.Flags |= flag
		if class != spec.ClassRead {
			qualified := name
			if schema != "" {
				qualified = schema + "." + name
			}
			st.raise(class, "function "+qualified+" "+why+at(t.line))
		}
	}
}

// callPosition reports whether a name starting at toks[i] stands where an
// expression may start.
func callPosition(toks []token, i int) bool {
	if i == 0 {
		return false // the statement's leader: the leader rule read it
	}
	p := toks[i-1]
	switch p.kind {
	case sqltext.KindPunct:
		switch p.raw {
		case ")", "]", ".":
			return false
		case ":":
			return !(i >= 2 && toks[i-2].punct(":")) // a ::type
		}
		return true
	case sqltext.KindWord:
		return callPositions[p.word]
	}
	return false
}

// funcClass is what a call of schema.name may do: its class, the flag it
// sets, and why when it is above read. A schema other than pg_catalog, or
// a quoted name (a built-in's name is lower case and never needs quoting),
// is the user's own function.
func funcClass(schema, name string, quoted bool) (spec.Class, Flag, string) {
	builtin := !quoted && (schema == "" || schema == "pg_catalog")
	switch {
	case builtin && stableFuncs[name]:
		return spec.ClassRead, 0, ""
	case builtin && (readVolatile[name] || hasPrefix(name, readVolatilePrefixes)):
		return spec.ClassRead, 0, ""
	case builtin && sequenceFuncs[name]:
		return spec.ClassWrite, FlagSequence, "advances a sequence"
	case builtin && writeFuncs[name]:
		if strings.HasPrefix(name, "lo") { // a large object's
			return spec.ClassWrite, FlagUncounted, "changes data"
		}
		return spec.ClassWrite, 0, "changes data"
	case adminFuncs[name] || hasPrefix(name, adminPrefixes):
		return spec.ClassAdmin, 0, "is administration"
	case dynamicFuncs[name]:
		return spec.ClassWrite, FlagDynamic, "runs SQL the classifier cannot see"
	}
	return spec.ClassWrite, FlagExec, "is not a built-in read function; its body is unseen"
}

func hasPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
