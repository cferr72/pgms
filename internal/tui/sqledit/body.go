package sqledit

import "github.com/radix29/pgms/internal/sqltext"

// body.go finds the dollar quotes that hold a routine's body, and lexes what
// is inside them, for the highlighter alone. To the server, the executor and
// Ctrl+Enter a body stays one string token (sqltext.Next).

// bodyLang is the language code is coloured as.
type bodyLang uint8

const (
	langUnset   bodyLang = iota // no LANGUAGE read yet
	langSQL                     // SQL: a script's own text, or a LANGUAGE sql body
	langPLpgSQL                 // PL/pgSQL: SQL and plpgsqlKeywords
	langOther                   // anything else, whose text is not coloured as code
)

// languageOf is the bodyLang of a LANGUAGE clause's name as written: bare,
// "quoted", or 'quoted' as old scripts have it.
func languageOf(name []rune) bodyLang {
	if n := len(name); n >= 2 && (name[0] == '\'' || name[0] == '"') && name[n-1] == name[0] {
		name = name[1 : n-1]
	}
	switch {
	case isWord(name, "SQL"):
		return langSQL
	case isWord(name, "PLPGSQL"):
		return langPLpgSQL
	}
	return langOther
}

// isWord reports whether word is keyword (upper case), ignoring ASCII case,
// without allocating.
func isWord(word []rune, keyword string) bool {
	if len(word) != len(keyword) {
		return false
	}
	for i, c := range word {
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != rune(keyword[i]) {
			return false
		}
	}
	return true
}

// stmtKind is what a statement has shown itself to be so far.
type stmtKind uint8

const (
	stmtStart   stmtKind = iota // nothing read yet
	stmtCreate                  // CREATE [OR REPLACE]
	stmtRoutine                 // CREATE [OR REPLACE] FUNCTION | PROCEDURE
	stmtDo                      // DO
	stmtOther                   // no statement with a body
)

// stmtHead is what must be known of a statement to tell a body from a string
// when a dollar quote opens: `CREATE FUNCTION … AS $$` and `DO $$` open one;
// `DEFAULT $$x$$`, `COMMENT … IS $$x$$` and `SELECT $$x$$` do not.
type stmtHead struct {
	kind  stmtKind
	depth int      // of parentheses: an argument may be named language
	lang  bodyLang // the LANGUAGE clause's, langUnset before one
	// afterAs and afterLanguage are set when that word was the last token.
	afterAs, afterLanguage bool
}

// next is h after a token of the statement, text being its runes.
func (h stmtHead) next(kind sqltext.Kind, text []rune) stmtHead {
	switch kind {
	case sqltext.KindComment, sqltext.KindNewline:
		return h
	}
	afterLanguage := h.afterLanguage
	h.afterAs, h.afterLanguage = false, false
	if kind == sqltext.KindPunct {
		switch text[0] {
		case ';':
			// Inside parentheses too: one left open while typing must not
			// take the rest of the script with it.
			return stmtHead{}
		case '(':
			h.depth++
		case ')':
			h.depth = max(0, h.depth-1)
		}
		if h.kind == stmtStart {
			h.kind = stmtOther
		}
		return h
	}
	if h.depth > 0 {
		return h
	}
	if afterLanguage {
		h.lang = languageOf(text)
		return h
	}
	word := kind == sqltext.KindWord
	switch h.kind {
	case stmtStart:
		switch {
		case word && isWord(text, "CREATE"):
			h.kind = stmtCreate
		case word && isWord(text, "DO"):
			h.kind = stmtDo
		default:
			h.kind = stmtOther
		}
	case stmtCreate:
		switch {
		case word && (isWord(text, "FUNCTION") || isWord(text, "PROCEDURE")):
			h.kind = stmtRoutine
		case word && (isWord(text, "OR") || isWord(text, "REPLACE")):
		default:
			h.kind = stmtOther
		}
	case stmtRoutine, stmtDo:
		h.afterLanguage = word && isWord(text, "LANGUAGE")
		h.afterAs = h.kind == stmtRoutine && word && isWord(text, "AS")
	}
	return h
}

// body is the language of the dollar quote opening after h, langOther when it
// is a string. A LANGUAGE clause after the body is not known yet when its
// lines are coloured, so without one before it the body is taken for PL/pgSQL,
// whose keywords include SQL's; pg_get_functiondef writes LANGUAGE first.
func (h stmtHead) body() bodyLang {
	switch {
	case h.depth > 0 || h.kind != stmtDo && !(h.kind == stmtRoutine && h.afterAs):
		return langOther
	case h.lang == langUnset:
		return langPLpgSQL
	}
	return h.lang
}

// lineState is what the highlighter carries from one line to the next.
// States compare with ==, as editor.LineStateAt needs.
type lineState struct {
	script sqltext.State // the script's, as the executor lexes it
	head   stmtHead
	// body is the language of the dollar quote script is in, and inner the
	// lexer state inside it. Both are zero outside one.
	body  bodyLang
	inner sqltext.State
}

// lineEnd is scan for the state alone, editor.LineStateAt's step.
func lineEnd(line []rune, s lineState) lineState { return s.scan(line, nil) }

// scan lexes line, which s is the state at the start of, and returns the state
// the next line starts in. emit, when not nil, gets each token with the
// language it is code of. A routine's body gives its opening delimiter, the
// tokens inside it and its closing delimiter, the delimiters as
// KindDollarString; a dollar quote inside a body is a string.
func (s lineState) scan(line []rune, emit func(t sqltext.Token, lang bodyLang)) lineState {
	for i := 0; ; {
		was := s.script
		var t sqltext.Token
		t, s.script = sqltext.Next(line, i, len(line), was)
		if t.Kind == sqltext.KindEnd {
			s.script, s.inner = s.script.NextLine(), s.inner.NextLine()
			return s
		}
		i = t.End
		if t.Kind != sqltext.KindDollarString {
			s.head = s.head.next(t.Kind, line[t.Start:t.End])
			if emit != nil {
				emit(t, langSQL)
			}
			continue
		}

		from, to := t.Start, t.End
		tagLen := len([]rune(was.Tag))
		if was.Mode != sqltext.ModeDollarString { // it opens here
			s.body, s.inner = s.head.body(), sqltext.State{}
			tagLen = 2
			for line[t.Start+tagLen-1] != '$' {
				tagLen++
			}
			from += tagLen
		}
		closed := s.script.Mode != sqltext.ModeDollarString
		if closed {
			to -= tagLen
		}
		if s.body == langOther {
			if emit != nil {
				emit(t, langOther)
			}
		} else {
			if emit != nil && from > t.Start {
				emit(sqltext.Token{Kind: sqltext.KindDollarString, Start: t.Start, End: from}, langOther)
			}
			for from < to {
				var in sqltext.Token
				in, s.inner = sqltext.Next(line, from, to, s.inner)
				if in.Kind == sqltext.KindEnd {
					break
				}
				from = in.End
				if emit != nil {
					emit(in, s.body)
				}
			}
			if emit != nil && closed {
				emit(sqltext.Token{Kind: sqltext.KindDollarString, Start: to, End: t.End}, langOther)
			}
		}
		if closed {
			s.body, s.inner = langUnset, sqltext.State{}
			s.head = s.head.next(t.Kind, nil)
		}
	}
}
