package format

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	kit "github.com/radix29/gokit/format"
	"github.com/radix29/pgms/internal/sqltext"
)

// formatSQL lays src out in the Standard style (sql_layout.go): a layout
// pass over sqltext's tokens with a small paren stack, not a parser. Only
// whitespace between tokens changes, plus keyword case (sql_text.go);
// comments, literals, dollar quotes (a function body among them) and quoted
// identifiers come through byte for byte (a "--" comment loses trailing
// blanks, which are no part of it to the server).
//
// An unterminated literal, dollar quote, quoted identifier or block comment,
// an unbalanced parenthesis or invalid UTF-8 is a *SyntaxError: the layout
// would have to guess where the code resumes. So is a psql script's
// backslash (checkBackslash). Leading blank lines and
// trailing whitespace are dropped and one final newline kept iff src ended
// with one.
func formatSQL(ctx context.Context, src string, o Options) (string, *sqlLexed, error) {
	if !utf8.ValidString(src) {
		// The lexer works on runes, which would turn a stray byte into U+FFFD
		// unnoticed by a guard comparing runes.
		bad := 0
		for bad < len(src) {
			r, n := utf8.DecodeRuneInString(src[bad:])
			if r == utf8.RuneError && n == 1 {
				break
			}
			bad += n
		}
		line, col := kit.Position(src, bad)
		return "", nil, &SyntaxError{Lang: LangSQL.String(), Line: line, Col: col, Msg: "invalid UTF-8"}
	}
	lx, err := lexSQL(ctx, src)
	if err != nil {
		return "", nil, err
	}
	if err := checkBackslash(src, lx.toks); err != nil {
		return "", nil, err
	}
	if err := checkParens(src, lx.toks); err != nil {
		return "", nil, err
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	l := newSQLLayout(lx, o)
	out, err := l.run(ctx)
	if err != nil {
		return "", nil, err
	}
	if strings.HasSuffix(src, "\n") && out != "" {
		out += "\n"
	}
	return out, lx, nil
}

// sqlTok is one token of a script as the layout sees it. Whitespace is not a
// token: nl and sp record what stood before one.
type sqlTok struct {
	kind sqltext.Kind // KindWord, KindNumber, KindString, KindDollarString, KindQuotedIdent, KindParam, KindComment or KindPunct
	text string       // the source spelling; an operator (<>, ->>, ::) spans its lexer tokens
	up   string       // text upper-cased, for words
	nl   int          // newlines in the whitespace before it
	sp   bool         // any whitespace before it
	pos  int          // byte offset in the source, for errors
	r0   int          // its runes: sqlLexed.buf[r0:r1]
	r1   int
}

// sqlLexed is a lexed script: the layout tokens.
type sqlLexed struct {
	buf  []rune
	toks []sqlTok
}

func (t *sqlTok) isPunct(s string) bool { return t.kind == sqltext.KindPunct && t.text == s }
func (t *sqlTok) isWord(s string) bool  { return t.kind == sqltext.KindWord && t.up == s }
func (t *sqlTok) comment() bool         { return t.kind == sqltext.KindComment }
func (t *sqlTok) lineComment() bool     { return t.comment() && strings.HasPrefix(t.text, "--") }

// opRune reports whether r is one of the runes a PostgreSQL operator is
// spelled with (scan.l's op_chars).
func opRune(r rune) bool { return strings.ContainsRune("+-*/<>=~!@#%^&|`?", r) }

// lexSQL tokenizes src with sqltext.Next, joining what the server reads as
// one token but the lexer returns a rune at a time: an operator's runes
// written touching (<>, ->>, @>, ||) and the "::" and ":=" pairs. Runes
// written apart stay apart: "< >" is two tokens to the server too. ctx is
// checked at every line break; once it ends, its error is returned.
func lexSQL(ctx context.Context, src string) (*sqlLexed, error) {
	buf := []rune(src)
	// A lone CR is a line break — to the server, and to the lexer, which ends
	// a -- comment there — so it is lexed as an LF. Only buf changes, rune for
	// rune, so positions hold and token text (sliced from src) keeps the
	// source's own bytes.
	for k, r := range buf {
		if r == '\r' && (k+1 == len(buf) || buf[k+1] != '\n') {
			buf[k] = '\n'
		}
	}
	lx := &sqlLexed{buf: buf, toks: make([]sqlTok, 0, len(buf)/3+16)}
	// byteAt maps a rune offset back to a byte offset, for positions. Calls
	// come in increasing order, so it walks forward from the last.
	ri, bi := 0, 0
	byteAt := func(r int) int {
		for ; ri < r; ri++ {
			bi += utf8.RuneLen(buf[ri])
		}
		return bi
	}
	nl, sp := 0, false
	var st sqltext.State
	for i := 0; i < len(buf); {
		t, nst := sqltext.Next(buf, i, len(buf), st)
		if t.Kind == sqltext.KindEnd {
			break
		}
		if t.Start > i {
			sp = true
		}
		i = t.End
		if t.Kind == sqltext.KindNewline {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			nl++
			sp, st = true, nst
			continue
		}
		if nst.Mode != sqltext.ModeNormal && nst.Mode != sqltext.ModeLineComment {
			line, col := kit.Position(src, byteAt(t.Start))
			return nil, &SyntaxError{Lang: LangSQL.String(), Line: line, Col: col, Msg: unterminated(nst.Mode)}
		}
		st = nst // a -- comment left open here is at the text's end
		at := byteAt(t.Start)
		text := src[at:byteAt(t.End)]
		if t.Kind == sqltext.KindComment && strings.HasPrefix(text, "--") {
			text = strings.TrimRight(text, " \t\r\f\v")
		}
		tok := sqlTok{kind: t.Kind, text: text, nl: nl, sp: sp, pos: at, r0: t.Start, r1: t.End}
		if t.Kind == sqltext.KindWord {
			// PostgreSQL folds keywords in ASCII only: "ın" (dotless ı) or
			// "ſelect" (long s) is an identifier, though strings.ToUpper makes
			// it IN or SELECT — found by FuzzFormatSQL. A word with a
			// non-ASCII rune is never a keyword, so it keeps its own text.
			tok.up = text
			if isASCII(text) {
				tok.up = strings.ToUpper(text)
			}
		}
		nl, sp = 0, false
		if n := len(lx.toks); n > 0 && !tok.sp && joins(&lx.toks[n-1], &tok) {
			lx.toks[n-1].text += tok.text
			lx.toks[n-1].r1 = tok.r1
			continue
		}
		lx.toks = append(lx.toks, tok)
	}
	return lx, nil
}

// joins reports whether b, lexed right after a with nothing between, is part
// of the same layout token: an operator's next rune, or the second rune of
// "::" or ":=".
func joins(a, b *sqlTok) bool {
	if a.kind != sqltext.KindPunct || b.kind != sqltext.KindPunct {
		return false
	}
	r, _ := utf8.DecodeRuneInString(b.text)
	switch {
	case a.text == ":":
		return r == ':' || r == '='
	case opRune(r):
		first, _ := utf8.DecodeRuneInString(a.text)
		return opRune(first)
	}
	return false
}

func unterminated(m sqltext.Mode) string {
	switch m {
	case sqltext.ModeString, sqltext.ModeEscapeString, sqltext.ModeBitString:
		return "unterminated string literal"
	case sqltext.ModeDollarString:
		return "unterminated dollar-quoted string"
	case sqltext.ModeQuotedIdent:
		return "unterminated quoted identifier"
	}
	return "unterminated block comment"
}

// checkBackslash rejects a psql script that is more than SQL: a meta-command
// (\connect data, a dump's \restrict) or the rows after COPY … FROM STDIN,
// which end at a "\." line. psql reads both as written, so a re-cased word or
// a tab turned into a space would change them, and the guard, which sees
// tokens, would not notice. No SQL has a backslash outside a literal.
func checkBackslash(src string, toks []sqlTok) error {
	for _, t := range toks {
		if t.isPunct("\\") {
			line, col := kit.Position(src, t.pos)
			return &SyntaxError{Lang: LangSQL.String(), Line: line, Col: col, Msg: "psql meta-commands and COPY data are not SQL"}
		}
	}
	return nil
}

// checkParens rejects an unbalanced script: the layout indents by paren
// depth, and a stray ")" or unclosed "(" has no right place to go. Brackets
// are not checked: they never indent.
func checkParens(src string, toks []sqlTok) error {
	var open []int
	for _, t := range toks {
		switch {
		case t.isPunct("("):
			open = append(open, t.pos)
		case t.isPunct(")"):
			if len(open) == 0 {
				line, col := kit.Position(src, t.pos)
				return &SyntaxError{Lang: LangSQL.String(), Line: line, Col: col, Msg: `")" has no matching "("`}
			}
			open = open[:len(open)-1]
		}
	}
	if len(open) > 0 {
		line, col := kit.Position(src, open[len(open)-1])
		return &SyntaxError{Lang: LangSQL.String(), Line: line, Col: col, Msg: `"(" is never closed`}
	}
	return nil
}

// continued reports whether token i is a string constant on a later line than
// the one right before it: the server reads the two as one constant, which it
// does not when they share a line ('a' 'b' is a syntax error).
func continued(toks []sqlTok, i int) bool {
	return i > 0 && toks[i].nl > 0 && toks[i].kind == sqltext.KindString && toks[i-1].kind == sqltext.KindString
}

// sqlSameTokens is the SQL guard's comparison: in and out lexed, every
// layout token compared by kind and spelling — a keyword case-insensitively,
// so a re-cased keyword passes while a re-cased name does not, a "--"
// comment without its trailing blanks (lexSQL trims them). Layout tokens
// rather than the lexer's, so an operator split or merged ("<>" against
// "< >") is a difference, and so is a line break lost or gained between two
// string constants (continued). It reports how many tokens agreed before the
// first difference. a is in already lexed by lexSQL, or nil to lex it here.
func sqlSameTokens(ctx context.Context, in string, a *sqlLexed, out string) (int, bool, error) {
	if a == nil {
		var err error
		if a, err = lexSQL(ctx, in); err != nil {
			return 0, false, err
		}
	}
	b, err := lexSQL(ctx, out)
	if err != nil {
		return 0, false, err
	}
	n := 0
	for ; n < len(a.toks) && n < len(b.toks); n++ {
		if n%checkEvery == 0 {
			if err := ctx.Err(); err != nil {
				return n, false, err
			}
		}
		if !sameTok(&a.toks[n], &b.toks[n]) || continued(a.toks, n) != continued(b.toks, n) {
			return n, false, nil
		}
	}
	return n, len(a.toks) == len(b.toks), nil
}

func sameTok(x, y *sqlTok) bool {
	if x.kind != y.kind {
		return false
	}
	if x.text == y.text {
		return true
	}
	// Only a keyword may differ, and then only in (ASCII) case.
	return x.kind == sqltext.KindWord && x.up == y.up && sqlKeywords[x.up] &&
		strings.EqualFold(x.text, y.text) && isASCII(x.text) && isASCII(y.text)
}

func isASCII(s string) bool {
	return !slices.ContainsFunc([]byte(s), func(c byte) bool { return c >= utf8.RuneSelf })
}
