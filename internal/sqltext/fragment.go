package sqltext

// fragment.go judges a piece of SQL typed to be spliced into a statement: a
// condition or an ORDER BY list.

// OpenToken names what s leaves open at its end — a string, a quoted name, a
// dollar quote, a block comment — or "". A line comment closes at the line
// break the fragment is followed by.
func OpenToken(s string) string {
	buf := []rune(s)
	st := State{}
	for i := 0; i < len(buf); {
		var t Token
		t, st = Next(buf, i, len(buf), st)
		if t.Kind == KindEnd {
			break
		}
		i = t.End
	}
	switch st.Mode {
	case ModeString, ModeEscapeString, ModeBitString:
		return "a string literal"
	case ModeQuotedIdent:
		return "a quoted name"
	case ModeDollarString:
		return "a dollar quote"
	case ModeBlockComment:
		return "a /* comment"
	}
	return ""
}

// HasSemicolon reports a ';' in s outside literals, quoted names and
// comments.
func HasSemicolon(s string) bool {
	buf := []rune(s)
	st := State{}
	for i := 0; i < len(buf); {
		var t Token
		t, st = Next(buf, i, len(buf), st)
		if t.Kind == KindEnd {
			return false
		}
		if t.Kind == KindPunct && buf[t.Start] == ';' {
			return true
		}
		i = t.End
	}
	return false
}
