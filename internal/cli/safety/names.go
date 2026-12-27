package safety

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/radix29/pgms/internal/sqltext"
)

// maxName is the most bytes a name has (NAMEDATALEN - 1): the server cuts the
// rest off, so two longer names can be one.
const maxName = 63

// name is t, a word or a quoted identifier, as the server stores it: a word's
// A-Z lowered, a quoted name as it is, either cut to maxName bytes.
func (t token) name() string {
	s := t.word
	if t.kind == sqltext.KindWord {
		s = sqltext.LowerASCII(t.raw)
	}
	if len(s) <= maxName {
		return s
	}
	n := maxName
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// isLiteral reports whether t is a string literal of any form.
func (t token) isLiteral() bool {
	return t.kind == sqltext.KindString || t.kind == sqltext.KindDollarString
}

// decode sets a quoted identifier's or a string literal's word from its raw
// text, esc being its U& escape character. unread is set when the text cannot
// be told: a wrong U& escape, a backslash in an E'…' or in a literal
// continuing one, a bit string.
func (t *token) decode(esc rune) {
	raw := t.raw
	if t.kind == sqltext.KindDollarString {
		tag := raw[:strings.IndexByte(raw[1:], '$')+2]
		t.word = strings.TrimSuffix(raw[len(tag):], tag)
		return
	}
	q := `"`
	if t.kind == sqltext.KindString {
		q = `'`
	}
	prefix, body, _ := strings.Cut(raw, q)
	body = strings.ReplaceAll(strings.TrimSuffix(body, q), q+q, q)
	t.word, t.unread = body, false
	switch prefix {
	case "U&", "u&":
		s, ok := unescape(body, esc)
		if ok {
			t.word = s
		}
		t.unread = !ok
	case "E", "e":
		t.unread = strings.Contains(body, `\`)
	case "": // a 'x' that continues an E'x' has its escapes
		t.unread = t.escapes && strings.Contains(body, `\`)
	case "B", "b", "X", "x":
		t.unread = true
	}
}

// joinUescape folds the UESCAPE 'c' that ends out into the U&"…" or U&'…'
// before it, as the server's lexer does: the three are one token, so U&"f"
// UESCAPE '!' (1) is a call of f.
func joinUescape(out []token) []token {
	n := len(out)
	if n < 3 || !out[n-1].isLiteral() || !out[n-2].is("UESCAPE") {
		return out
	}
	t, esc := &out[n-3], out[n-1]
	if t.kind != sqltext.KindQuotedIdent && t.kind != sqltext.KindString ||
		!strings.HasPrefix(t.raw, "U&") && !strings.HasPrefix(t.raw, "u&") {
		return out
	}
	c, size := utf8.DecodeRuneInString(esc.word)
	if esc.unread || size == 0 || size != len(esc.word) {
		t.unread = true
	} else {
		t.decode(c)
	}
	t.raw += " UESCAPE " + esc.raw
	return out[:n-2]
}

// unescape undoes s's Unicode escapes: \XXXX, \+XXXXXX and \\, with esc for
// the backslash. ok is false for one the server refuses.
func unescape(s string, esc rune) (string, bool) {
	var b strings.Builder
	var high rune // a surrogate pair's first half
	rs := []rune(s)
	for i := 0; i < len(rs); {
		r, n := rs[i], 1
		if r == esc {
			switch {
			case i+1 < len(rs) && rs[i+1] == esc:
				n = 2
			default:
				start, digits := i+1, 4
				if start < len(rs) && rs[start] == '+' {
					start, digits = start+1, 6
				}
				if start+digits > len(rs) {
					return "", false
				}
				v, err := strconv.ParseUint(string(rs[start:start+digits]), 16, 32)
				if err != nil || v == 0 || v > utf8.MaxRune {
					return "", false
				}
				r, n = rune(v), start+digits-i
			}
		}
		i += n
		switch {
		case high != 0:
			if r = utf16.DecodeRune(high, r); r == utf8.RuneError {
				return "", false
			}
			high = 0
		case utf16.IsSurrogate(r):
			high = r
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), high == 0
}
