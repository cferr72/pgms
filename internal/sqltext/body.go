package sqltext

// body.go finds the dollar quotes that hold a routine's body, for the
// highlighter and IntelliSense, which read what is inside them. To the server,
// the executor and Ctrl+Enter a body stays one string token (Next).

// BodyLang is the language a routine's body is code of.
type BodyLang uint8

const (
	LangUnset   BodyLang = iota // no LANGUAGE read yet
	LangSQL                     // SQL: a script's own text, or a LANGUAGE sql body
	LangPLpgSQL                 // PL/pgSQL: SQL and its own statements
	LangOther                   // anything else, whose text is not read as code
)

// LanguageOf is the BodyLang of a LANGUAGE clause's name as written: bare,
// "quoted", or 'quoted' as old scripts have it.
func LanguageOf(name []rune) BodyLang {
	if n := len(name); n >= 2 && (name[0] == '\'' || name[0] == '"') && name[n-1] == name[0] {
		name = name[1 : n-1]
	}
	switch {
	case WordIs(name, "SQL"):
		return LangSQL
	case WordIs(name, "PLPGSQL"):
		return LangPLpgSQL
	}
	return LangOther
}

// WordIs reports whether word is keyword (upper case), ignoring ASCII case,
// without allocating.
func WordIs(word []rune, keyword string) bool {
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

// BodyHead is what must be known of a statement to tell a body from a string
// when a dollar quote opens: `CREATE FUNCTION … AS $$` and `DO $$` open one;
// `DEFAULT $$x$$`, `COMMENT … IS $$x$$` and `SELECT $$x$$` do not.
type BodyHead struct {
	kind  stmtKind
	depth int      // of parentheses: an argument may be named language
	lang  BodyLang // the LANGUAGE clause's, LangUnset before one
	// afterAs and afterLanguage are set when that word was the last token.
	afterAs, afterLanguage bool
}

// Next is h after a token of the statement, text being its runes.
func (h BodyHead) Next(kind Kind, text []rune) BodyHead {
	switch kind {
	case KindComment, KindNewline:
		return h
	}
	afterLanguage := h.afterLanguage
	h.afterAs, h.afterLanguage = false, false
	if kind == KindPunct {
		switch text[0] {
		case ';':
			// Inside parentheses too: one left open while typing must not
			// take the rest of the script with it.
			return BodyHead{}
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
		h.lang = LanguageOf(text)
		return h
	}
	word := kind == KindWord
	switch h.kind {
	case stmtStart:
		switch {
		case word && WordIs(text, "CREATE"):
			h.kind = stmtCreate
		case word && WordIs(text, "DO"):
			h.kind = stmtDo
		default:
			h.kind = stmtOther
		}
	case stmtCreate:
		switch {
		case word && (WordIs(text, "FUNCTION") || WordIs(text, "PROCEDURE")):
			h.kind = stmtRoutine
		case word && (WordIs(text, "OR") || WordIs(text, "REPLACE")):
		default:
			h.kind = stmtOther
		}
	case stmtRoutine, stmtDo:
		h.afterLanguage = word && WordIs(text, "LANGUAGE")
		h.afterAs = h.kind == stmtRoutine && word && WordIs(text, "AS")
	}
	return h
}

// Body is the language of the dollar quote opening after h, LangOther when it
// is a string. A LANGUAGE clause after the body is not known yet when its
// lines are coloured, so without one before it the body is taken for PL/pgSQL,
// whose keywords include SQL's; pg_get_functiondef writes LANGUAGE first.
func (h BodyHead) Body() BodyLang {
	switch {
	case h.depth > 0 || h.kind != stmtDo && !(h.kind == stmtRoutine && h.afterAs):
		return LangOther
	case h.lang == LangUnset:
		return LangPLpgSQL
	}
	return h.lang
}

// BodyAt is the bounds [start, end) and the language of the routine's body
// holding offset at, in the statement buf[from:to] (StatementSpan's), its
// delimiters left out. ok is false outside one, in a dollar quote that is a
// string, and in a body that is neither SQL nor PL/pgSQL. Unlike the line
// states, it reads on past a closed body for its LANGUAGE.
func BodyAt(buf []rune, from, to, at int) (start, end int, lang BodyLang, ok bool) {
	var h BodyHead
	var st State
	for i := from; ; {
		var t Token
		t, st = Next(buf, i, to, st)
		if t.Kind == KindEnd || t.Start >= at {
			return 0, 0, LangUnset, false
		}
		i = t.End
		if t.Kind != KindDollarString || at >= t.End && st.Mode != ModeDollarString {
			h = h.Next(t.Kind, buf[t.Start:t.End])
			continue
		}
		tag := dollarTagLen(buf, t.Start, to)
		start, end, lang = t.Start+tag, t.End, h.Body()
		closed := st.Mode != ModeDollarString
		if closed {
			end -= tag
		}
		if at < start || at > end || lang == LangOther {
			return 0, 0, LangUnset, false
		}
		if closed && h.lang == LangUnset {
			for h.lang == LangUnset && t.Kind != KindEnd {
				h = h.Next(t.Kind, buf[t.Start:t.End])
				t, st = Next(buf, i, to, st)
				i = t.End
			}
			if h.lang != LangUnset {
				lang = h.lang
			}
		}
		if lang == LangOther {
			return 0, 0, LangUnset, false
		}
		return start, end, lang, true
	}
}
