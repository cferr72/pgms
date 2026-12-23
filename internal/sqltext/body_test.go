package sqltext

import (
	"strings"
	"testing"
)

// The body holding the cursor ('|'), its language wherever the LANGUAGE is, and
// nothing on or outside its delimiters.
func TestBodyAt(t *testing.T) {
	for _, tc := range []struct {
		text, body string
		lang       BodyLang
	}{
		{"DO $$a| b$$", "a b", LangPLpgSQL},
		{"DO $$|a$$", "a", LangPLpgSQL},
		{"DO $x$a|$x$", "a", LangPLpgSQL},
		{"DO $x|$a$x$", "", LangUnset},
		{"DO $x$a$|x$", "", LangUnset},
		{"DO $x$a$x$|", "", LangUnset},
		{"D|O $x$a$x$", "", LangUnset},
		{"DO $x$a; $$ b|", "a; $$ b", LangPLpgSQL},
		{"CREATE FUNCTION f() AS $$a|$$ LANGUAGE sql", "a", LangSQL},
		{"CREATE FUNCTION f() AS $$a|$$ /* LANGUAGE c */ STABLE LANGUAGE 'plpgsql'", "a", LangPLpgSQL},
		{"CREATE FUNCTION f() LANGUAGE sql AS $$a|$$", "a", LangSQL},
		{"DO $$a|$$ LANGUAGE plperl", "", LangUnset},
		{"DO LANGUAGE plperl $$a|$$", "", LangUnset},
		{"SELECT $$a|$$", "", LangUnset},
		{"CREATE FUNCTION f(a text DEFAULT $$x$$) LANGUAGE sql AS $$a|$$", "a", LangSQL},
	} {
		at := len([]rune(tc.text[:strings.IndexByte(tc.text, '|')]))
		buf := []rune(strings.Replace(tc.text, "|", "", 1))
		start, end, lang, ok := BodyAt(buf, 0, len(buf), at)
		if got := string(buf[start:end]); got != tc.body || lang != tc.lang && ok || ok != (tc.lang != LangUnset) {
			t.Errorf("%s: %q, language %d, %v; want %q, %d", tc.text, got, lang, ok, tc.body, tc.lang)
		}
	}
}
