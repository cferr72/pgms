package sqlparse

import "slices"

// call.go reads the call whose argument the cursor starts, for completing
// "name => ". Checked on pg15 and pg18:
//
//   - no positional argument follows a named one;
//   - VARIADIC comes last, and a variadic parameter is named only after it;
//   - "name := value" is the same as "name => value".

// Call is a function or procedure call with the cursor where an argument
// starts, seen from an argument that would be named there.
type Call struct {
	Schema, Name string // Schema is "" for a bare name
	Procedure    bool   // a CALL

	Positional int      // the arguments before the cursor passed by position
	Named      []string // the names given on either side of the cursor
	// AfterNamed reports a named argument before the cursor: this one must be
	// named too.
	AfterNamed bool
	Variadic   bool // VARIADIC is typed ahead of the name
	Last       bool // no argument follows
	HasArrow   bool // "=>" already follows the name being typed
}

// CallAt is the call the cursor starts an argument of. before is the
// statement's tokens ahead of the name being typed, after those past it. ok is
// false anywhere else, and where a named argument is a syntax error.
func CallAt(before, after []Token) (c Call, ok bool) {
	open := openParen(before)
	if open < 1 {
		return c, false
	}
	first := calleeStart(before[:open])
	if first < 0 || !callsHere(before, first) {
		return c, false
	}
	parts, _ := multipartName(before[:open], first)
	ref := refFromParts(parts)
	c = Call{Schema: ref.Schema, Name: ref.Name, Procedure: first == 1 && identFold(before[0], "call"), Last: true}

	given, _ := splitArgs(before[open+1:])
	n := len(given) - 1
	for _, arg := range given[:n] {
		name, variadic := argName(arg)
		switch {
		case variadic, name == "" && c.AfterNamed:
			return c, false
		case name == "":
			c.Positional++
		default:
			c.Named, c.AfterNamed = append(c.Named, name), true
		}
	}
	switch cur := given[n]; {
	case len(cur) == 1 && cur[0].Kind == TokenKeyword && cur[0].Text == "VARIADIC":
		c.Variadic = true
	case len(cur) != 0:
		return c, false
	}

	c.HasArrow = len(after) > 0 && after[0].Kind == TokenArrow
	rest, closed := splitArgs(after)
	if !closed {
		return c, true // what follows need not be this call's
	}
	// "f(| b => 1)": b is given, the comma still to come.
	if name, _ := argName(rest[0]); name != "" {
		c.Named, c.Last = append(c.Named, name), false
	}
	for _, arg := range rest[1:] {
		if len(arg) == 0 {
			continue
		}
		name, _ := argName(arg)
		if name == "" {
			return c, false
		}
		c.Named, c.Last = append(c.Named, name), false
	}
	return c, !c.Variadic || c.Last
}

// NamesProcedure reports whether tokens, a statement's up to the name being
// typed, end where a CALL names its procedure, a qualifier typed or not.
func NamesProcedure(tokens []Token) bool {
	n := len(tokens)
	for n >= 2 && tokens[n-1].Kind == TokenDot && tokens[n-2].Kind == TokenIdent {
		n -= 2
	}
	return n == 1 && IsCall(tokens)
}

// IsCall reports a CALL statement.
func IsCall(tokens []Token) bool { return len(tokens) > 0 && identFold(tokens[0], "call") }

// openParen is the index of the innermost '(' tokens leave open, or -1.
func openParen(tokens []Token) int {
	depth := 0
	for i, t := range slices.Backward(tokens) {
		switch t.Kind {
		case TokenParenClose:
			depth++
		case TokenParenOpen:
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

// calleeStart is the index of the first part of the dotted name ending tokens,
// or -1.
func calleeStart(tokens []Token) int {
	i := len(tokens) - 1
	if i < 0 || tokens[i].Kind != TokenIdent {
		return -1
	}
	for i >= 2 && tokens[i-1].Kind == TokenDot && tokens[i-2].Kind == TokenIdent {
		i -= 2
	}
	return i
}

// notCallAfter are the keywords a name with parentheses is no call after: a
// relation's or CTE's column list, an alias's, a type's modifier.
var notCallAfter = map[string]bool{
	"AS": true, "INTO": true, "TABLE": true, "EXISTS": true, "REFERENCES": true, "UPDATE": true, "ONLY": true,
	"PRIMARY": true, "FOREIGN": true, "CONSTRAINT": true, "WITH": true, "COLLATE": true,
	"END": true, "NULL": true, "TRUE": true, "FALSE": true,
}

// callsHere reports whether the name at toks[i], a '(' after it, is called
// rather than defined, dropped, aliased or a type. An identifier before it
// makes it one of those ("FUNCTION f(", "orders o("), save CALL.
func callsHere(toks []Token, i int) bool {
	if i == 0 {
		return false
	}
	switch first := toks[0]; {
	case first.Kind == TokenKeyword && (first.Text == "DROP" || first.Text == "GRANT"), identFold(first, "revoke"):
		return false // "DROP FUNCTION f(int), g(": signatures
	}
	switch prev := toks[i-1]; prev.Kind {
	case TokenIdent:
		return i == 1 && identFold(prev, "call")
	case TokenParenClose, TokenLiteral, TokenCast, TokenDot:
		return false
	case TokenOther:
		return prev.Text != "]"
	case TokenKeyword:
		if prev.Text == "ON" && createsIndex(toks) {
			return false
		}
		return !notCallAfter[prev.Text]
	case TokenComma:
		return !bindsCTE(toks[:i-1])
	}
	return true
}

func createsIndex(toks []Token) bool {
	if toks[0].Kind != TokenKeyword || toks[0].Text != "CREATE" {
		return false
	}
	i := 1
	if i < len(toks) && toks[i].Kind == TokenKeyword && toks[i].Text == "UNIQUE" {
		i++
	}
	return i < len(toks) && identFold(toks[i], "index")
}

// bindsCTE reports whether the comma after toks separates a WITH's bindings.
func bindsCTE(toks []Token) bool {
	depth := 0
	for i, t := range slices.Backward(toks) {
		switch t.Kind {
		case TokenParenClose:
			depth++
		case TokenParenOpen:
			if depth == 0 {
				return false
			}
			depth--
		case TokenKeyword:
			if depth > 0 || t.Text == "AS" || t.Text == "NOT" {
				continue
			}
			return t.Text == "WITH" && !(i+1 < len(toks) && identFold(toks[i+1], "ordinality"))
		}
	}
	return false
}

// splitArgs splits tokens at the commas of their own level, up to the ')' that
// closes it; closed reports one. There is always one part, maybe empty.
func splitArgs(tokens []Token) (args [][]Token, closed bool) {
	depth, start := 0, 0
	for i, t := range tokens {
		switch {
		case t.Kind == TokenParenOpen, t.Kind == TokenOther && t.Text == "[":
			depth++
		case t.Kind == TokenParenClose && depth == 0:
			return append(args, tokens[start:i]), true
		case t.Kind == TokenParenClose, t.Kind == TokenOther && t.Text == "]":
			depth = max(depth-1, 0)
		case t.Kind == TokenComma && depth == 0:
			args = append(args, tokens[start:i])
			start = i + 1
		}
	}
	return append(args, tokens[start:]), false
}

// argName is the name arg is passed by, "" for a positional one, and whether
// VARIADIC leads it.
func argName(arg []Token) (name string, variadic bool) {
	if len(arg) > 0 && arg[0].Kind == TokenKeyword && arg[0].Text == "VARIADIC" {
		arg, variadic = arg[1:], true
	}
	if len(arg) >= 2 && arg[1].Kind == TokenArrow {
		// A parameter may be named by a word the tokenizer calls a keyword.
		return aliasText(arg[0]), variadic
	}
	return "", variadic
}
