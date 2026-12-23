package sqltext

import (
	"iter"
	"slices"
)

// head.go tells what statement a text is, from Next's tokens: its first
// keyword, whether it holds one, and what a CREATE, ALTER or DROP acts on.

// codeTokens yields buf's tokens without comments and line ends.
func codeTokens(buf []rune) iter.Seq[Token] {
	return func(yield func(Token) bool) {
		var st State
		for i := 0; ; {
			var t Token
			t, st = Next(buf, i, len(buf), st)
			i = t.End
			switch t.Kind {
			case KindEnd:
				return
			case KindNewline, KindComment:
				continue
			}
			if !yield(t) {
				return
			}
		}
	}
}

// FirstKeyword is text's first word, upper-cased, comments skipped; "(" for
// a parenthesised statement, "" when it starts with anything else.
func FirstKeyword(text string) string {
	buf := []rune(text)
	for t := range codeTokens(buf) {
		switch {
		case t.Kind == KindWord:
			return UpperASCII(string(buf[t.Start:t.End]))
		case t.Kind == KindPunct && buf[t.Start] == '(':
			return "("
		}
		return ""
	}
	return ""
}

// HasWord reports whether text holds word, in any ASCII case, as a word of
// its own outside every literal, quoted identifier and comment.
func HasWord(text, word string) bool {
	buf := []rune(text)
	for t := range codeTokens(buf) {
		if t.Kind == KindWord && EqualFoldASCII(string(buf[t.Start:t.End]), word) {
			return true
		}
	}
	return false
}

// typeModifiers are the words CREATE, ALTER and DROP may put before the
// object type: CREATE TEMP TABLE, CREATE UNIQUE INDEX, CREATE TRUSTED
// PROCEDURAL LANGUAGE, CREATE RECURSIVE VIEW, CREATE CONSTRAINT TRIGGER.
var typeModifiers = map[string]bool{
	"TEMP": true, "TEMPORARY": true, "UNLOGGED": true, "GLOBAL": true, "LOCAL": true, "UNIQUE": true,
	"TRUSTED": true, "PROCEDURAL": true, "RECURSIVE": true, "CONSTRAINT": true,
}

// objectWords are the object types longer than one word, each prefix that
// continues listed, so ObjectType can read them word by word.
var objectWords = map[string]bool{
	"MATERIALIZED VIEW": true, "FOREIGN TABLE": true, "FOREIGN DATA": true, "FOREIGN DATA WRAPPER": true,
	"EVENT TRIGGER": true, "USER MAPPING": true, "ACCESS METHOD": true, "TEXT SEARCH": true,
	"TEXT SEARCH CONFIGURATION": true, "TEXT SEARCH DICTIONARY": true, "TEXT SEARCH PARSER": true,
	"TEXT SEARCH TEMPLATE": true, "OPERATOR CLASS": true, "OPERATOR FAMILY": true, "LARGE OBJECT": true,
	"DEFAULT PRIVILEGES": true, "DEFAULT CONVERSION": true, "OWNED BY": true,
}

// ObjectType reads the head of a CREATE, ALTER or DROP: its verb, the object
// type words after it ("TABLE", "MATERIALIZED VIEW", "FOREIGN DATA WRAPPER")
// with OR REPLACE and the modifiers (TEMP, UNIQUE, …) skipped, and the index
// of the token after them. word is the statement's i'th token, comments and
// line ends not counted: a bare word upper-cased (UpperASCII), "" for any
// other token and past the end. typ is "" when no word stands there.
func ObjectType(word func(i int) string) (verb, typ string, next int) {
	verb = word(0)
	i := 1
	if verb == "CREATE" && word(i) == "OR" && word(i+1) == "REPLACE" {
		i += 2
	}
	for typeModifiers[word(i)] {
		i++
	}
	typ = word(i)
	if typ == "" {
		return verb, "", i
	}
	i++
	for objectWords[typ+" "+word(i)] {
		typ += " " + word(i)
		i++
	}
	return verb, typ, i
}

// IsCreateTableAs reports whether text is a CREATE TABLE … AS or CREATE
// MATERIALIZED VIEW … AS, the CREATEs that run a query: the type's own words,
// then an AS outside parentheses, where a column's GENERATED … AS stands
// inside them. An AS after a dot is a name (s.as).
func IsCreateTableAs(text string) bool {
	buf := []rune(text)
	toks := slices.Collect(codeTokens(buf))
	word := func(i int) string {
		if i < len(toks) && toks[i].Kind == KindWord {
			return UpperASCII(string(buf[toks[i].Start:toks[i].End]))
		}
		return ""
	}
	verb, typ, next := ObjectType(word)
	if verb != "CREATE" || typ != "TABLE" && typ != "MATERIALIZED VIEW" {
		return false
	}
	depth, dot := 0, false
	for i := next; i < len(toks); i++ {
		c := rune(0)
		if toks[i].Kind == KindPunct {
			c = buf[toks[i].Start]
		}
		switch {
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth == 0 && !dot && word(i) == "AS":
			return true
		}
		dot = c == '.'
	}
	return false
}
