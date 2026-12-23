package sqlparse

import (
	"strings"
	"testing"
)

// Completion reads a statement at every word as it is typed, on the UI
// goroutine: none may panic, the name not typed yet included.
func TestStatementsReadAtEveryWord(t *testing.T) {
	for _, s := range []string{
		"ALTER ROLE r IN DATABASE d SET a.b TO 1",
		"ALTER USER ALL IN DATABASE d RESET ALL",
		"ALTER DATABASE d SET TIME ZONE LOCAL",
		"ALTER SYSTEM SET a = 1",
		"SET SESSION AUTHORIZATION r",
		"SET LOCAL TIME ZONE DEFAULT",
		"SHOW TIME ZONE",
		"RESET SESSION AUTHORIZATION",
		"WITH RECURSIVE s ( f ) AS ( SELECT 1 ) SEARCH DEPTH FIRST BY f , g SET o CYCLE f SET c TO 1 DEFAULT 0 USING p SELECT 1",
	} {
		words := strings.Fields(s)
		for n := range len(words) + 1 {
			text := strings.Join(words[:n], " ") + " "
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%q: %v", text, r)
					}
				}()
				buf := []rune(text)
				tokens := Tokenize(buf, 0, len(buf)).Tokens
				SettingAt(tokens)
				DDLAt(tokens)
				NamesType(tokens)
				ScopeAt(tokens, len(buf))
			}()
		}
	}
	// A role still to be named takes no parameter yet.
	buf := []rune("ALTER ROLE ")
	if s, ok := SettingAt(Tokenize(buf, 0, len(buf)).Tokens); ok {
		t.Errorf("ALTER ROLE: %+v", s)
	}
}
