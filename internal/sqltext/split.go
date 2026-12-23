package sqltext

import "strings"

// Statement is one statement of a script, as SplitStatements cuts it.
type Statement struct {
	// Text is a verbatim slice of the script, script[Start:Start+len(Text)]:
	// from the statement's first token that is not a "--" comment through
	// its ';', or through its last token when no ';' ends it. A leading
	// block comment stays, as psql keeps it (a pg_hint_plan hint lives
	// there). Line ends, and those inside its literals, reach the server as
	// written.
	Text string

	// Start is the byte offset of Text in the script.
	Start int

	// Line and Col are where Text starts: the 0-based script line, a CRLF, a
	// lone CR and an LF each ending one line as an editor shows them, and the
	// 0-based rune column on it. A server error's position counts characters
	// from the start of the text sent, so adding it to these gives the
	// editor position.
	Line, Col int
}

// SplitStatements splits script into its statements, by the rule psql sends
// them by (splitter): a ';' ends a statement only outside any parentheses and
// outside a CREATE FUNCTION/PROCEDURE ... BEGIN ATOMIC body. Next lexes the
// script, so a ';' inside a comment, literal, dollar quote or quoted
// identifier is none. A statement with nothing but comments and ';' is
// dropped, so ";;" and a trailing comment send nothing. A psql meta-command
// (\d, \i) is a statement of its own, ended by its line as psql ends it, so it
// takes nothing of the next statement with it. An unterminated
// literal or comment runs to the end of the script, which goes to the server
// as one statement for it to reject.
//
// Lines are decoded into one reused buffer, so a large script costs its
// longest line rather than a []rune copy of the whole.
func SplitStatements(script string) []Statement {
	var out []Statement
	var sp splitter
	var st State
	var line []rune
	var offs []int // the script byte offset of each rune of line, then of its end

	start := -1 // byte offset of the pending statement's first token; -1 for none yet
	var end, startLine, startCol int
	code := false // the pending statement has a token other than a comment or ';'
	flush := func() {
		if start >= 0 && code {
			out = append(out, Statement{Text: script[start:end], Start: start, Line: startLine, Col: startCol})
		}
		start, code = -1, false
	}

	for pos, lineNo := 0, 0; pos < len(script); lineNo++ {
		eol, next := lineBounds(script, pos)
		line, offs = line[:0], offs[:0]
		for i, r := range script[pos:eol] {
			line = append(line, r)
			offs = append(offs, pos+i)
		}
		offs = append(offs, eol)
		for i := 0; ; {
			fresh := st.Mode == ModeNormal
			var t Token
			t, st = Next(line, i, len(line), st)
			if t.Kind == KindEnd {
				break
			}
			i = t.End
			if !fresh {
				// The rest of a token the line above left open: it belongs
				// to the pending statement, which it began or followed.
				end = offs[t.End]
				continue
			}
			if start < 0 {
				if t.Kind == KindComment && line[t.Start] == '-' {
					continue
				}
				start, startLine, startCol = offs[t.Start], lineNo, t.Start
			}
			if metaEnd, ok := sp.metaEnd(line, t); ok {
				i = metaEnd
				for metaEnd > t.End && isSpace(line[metaEnd-1]) {
					metaEnd--
				}
				end, code = offs[metaEnd], true
				flush()
				continue
			}
			end = offs[t.End]
			if t.Kind != KindComment && !isSemicolon(line, t) {
				code = true
			}
			if sp.feed(line, t) {
				flush()
			}
		}
		st = st.NextLine()
		pos = next
	}
	flush()
	return out
}

// lineBounds returns the end of the line starting at byte pos of script and
// where the next line starts: past a CRLF, a lone CR or an LF.
func lineBounds(script string, pos int) (eol, next int) {
	end := strings.IndexAny(script[pos:], "\r\n")
	if end < 0 {
		return len(script), len(script)
	}
	eol = pos + end
	next = eol + 1
	if script[eol] == '\r' && next < len(script) && script[next] == '\n' {
		next++
	}
	return eol, next
}

func isSemicolon(buf []rune, t Token) bool {
	return t.Kind == KindPunct && buf[t.Start] == ';'
}

// splitter is psql's statement-end rule (src/fe_utils/psqlscan.l), fed one
// token at a time: a ';' ends the statement when no parenthesis is open and
// no BEGIN ATOMIC body is. A body is tracked as psql does, by heuristic
// rather than parse: in a statement whose words begin CREATE [OR REPLACE]
// FUNCTION or PROCEDURE, a top-level BEGIN opens a level, a CASE inside one
// opens another, and END closes one. So
//
//	CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; END;
//	CREATE RULE r AS ON INSERT TO t DO ALSO (SELECT 1; SELECT 2);
//
// are one statement each, as psql sends them; a transaction's BEGIN; is not
// tracked. A PL/pgSQL body is a dollar quote, one token, and needs none of
// this. An unclosed '(' runs the statement to the end of the script.
//
// A '\' where a statement would begin opens a psql meta-command, which its line
// ends whatever is on it (metaEnd). One inside a statement (SELECT 1 \gx) is
// left to it, for the server to refuse.
type splitter struct {
	code           bool // a token other than a comment was fed in this statement
	parens, begins int
	words          int     // the words fed in this statement (psql's identifier_count)
	head           [4]byte // the lower-cased initial of each of the first four words that is CREATE, OR, REPLACE, FUNCTION or PROCEDURE; 0 for another
}

// Splitter is splitter for a caller walking the tokens itself (Format
// Document marks statement starts by it), so every statement boundary pgms
// draws is psql's. The zero value is ready.
type Splitter struct{ s splitter }

// Feed takes t, a token Next began in ModeNormal in buf, and reports whether
// it is the ';' that ends the statement.
func (s *Splitter) Feed(buf []rune, t Token) bool { return s.s.feed(buf, t) }

// MetaEnd is metaEnd for a Splitter; ask it before Feed.
func (s *Splitter) MetaEnd(buf []rune, t Token) (end int, ok bool) { return s.s.metaEnd(buf, t) }

// metaEnd reports whether t, a token Next began in ModeNormal in buf, opens a
// psql meta-command, and where that ends: at the end of its line. The caller
// goes on lexing there, in the zero State and with a new statement, and does
// not feed t: a quote on the line is no SQL literal (\echo it's). psql's '\\',
// after which SQL may follow on the line, is not told apart: nothing after a
// meta-command is sent anyway.
func (s *splitter) metaEnd(buf []rune, t Token) (end int, ok bool) {
	if s.code || t.Kind != KindPunct || buf[t.Start] != '\\' {
		return 0, false
	}
	*s = splitter{}
	for end = t.End; end < len(buf) && buf[end] != '\n' && buf[end] != '\r'; end++ {
	}
	return end, true
}

// feed takes t, a token Next began in ModeNormal in buf, and reports whether
// it is the ';' that ends the statement, which also resets the splitter.
func (s *splitter) feed(buf []rune, t Token) bool {
	s.code = s.code || (t.Kind != KindComment && t.Kind != KindNewline)
	switch t.Kind {
	case KindPunct:
		switch buf[t.Start] {
		case '(':
			s.parens++
		case ')':
			if s.parens > 0 {
				s.parens--
			}
		case ';':
			if s.parens == 0 && s.begins == 0 {
				*s = splitter{}
				return true
			}
		}
	case KindWord:
		w := buf[t.Start:t.End]
		if s.words < len(s.head) && oneOfFold(w, "create", "or", "replace", "function", "procedure") {
			s.head[s.words] = byte(w[0] | 0x20)
		}
		s.words++
		h := s.head
		routine := h[0] == 'c' && (h[1] == 'f' || h[1] == 'p' ||
			(h[1] == 'o' && h[2] == 'r' && (h[3] == 'f' || h[3] == 'p')))
		if routine && s.parens == 0 {
			switch {
			case equalFold(w, "begin"):
				s.begins++
			case equalFold(w, "case"):
				if s.begins > 0 {
					s.begins++
				}
			case equalFold(w, "end"):
				if s.begins > 0 {
					s.begins--
				}
			}
		}
	}
	return false
}

func oneOfFold(w []rune, words ...string) bool {
	for _, k := range words {
		if equalFold(w, k) {
			return true
		}
	}
	return false
}

// equalFold is EqualFoldASCII on a word still in runes, as psql's
// pg_strcasecmp compares it.
func equalFold(w []rune, k string) bool {
	return len(w) == len(k) && EqualFoldASCII(string(w), k)
}
