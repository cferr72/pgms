package sqltext

import (
	"strings"
	"testing"
)

func TestFirstKeyword(t *testing.T) {
	for in, want := range map[string]string{
		"select 1":                    "SELECT",
		"-- note\n  /* x */ with a":   "WITH",
		"/* a /* b */ c */ table t":   "TABLE",
		"(select 1) union select 2":   "(",
		"create_x":                    "CREATE_X",
		"update1 set":                 "UPDATE1",
		"select$1":                    "SELECT$1",
		"":                            "",
		"-- only a comment":           "",
		";":                           "",
		"  vacuum analyze t":          "VACUUM",
		"insert into t values ($1)":   "INSERT",
		"'lit'":                       "",
		`"select" 1`:                  "",
		"$1":                          "",
		"$$select$$":                  "",
		"1 select":                    "",
		"EXECUTE p($1)":               "EXECUTE",
		"\tDECLARE c CURSOR FOR …":    "DECLARE",
		"merge into t using s on …":   "MERGE",
		"values ($1), ($2)":           "VALUES",
		"refresh materialized view x": "REFRESH",
		// Names to the server, though strings.ToUpper makes them keywords.
		"\u0131nsert into t": "\u0131NSERT",
		"\u017felect 1":      "\u017fELECT",
	} {
		if got := FirstKeyword(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestHasWord(t *testing.T) {
	for _, c := range []struct {
		text, word string
		want       bool
	}{
		{"CREATE TABLE x as select 1", "AS", true},
		{"select 1 Into t", "INTO", true},
		{"select a.into", "INTO", true},
		{"with x as(delete from t returning 1) table x", "DELETE", true},
		{"select e'x'into t", "INTO", true},
		{`CREATE TABLE t ("as" int, b text) -- as`, "AS", false},
		{"select 'into' /* into */, $$into$$, $into$into$into$", "INTO", false},
		{"create table alias (a int)", "AS", false},
		// Digits and '$' continue a word.
		{"select x2into from t", "INTO", false},
		{"select a$into from t", "INTO", false},
		{"select * from update1", "UPDATE", false},
		{"create table t1as (a int)", "AS", false},
		{"select into2", "INTO", false},
		// Non-ASCII letters fold to nothing.
		{"select \u0131nto from t", "INTO", false},
		{"with x as (select 1) \u017felect", "\u017fELECT", true},
		{"\u017felect 1", "SELECT", false},
	} {
		if got := HasWord(c.text, c.word); got != c.want {
			t.Errorf("HasWord(%q, %q) = %v", c.text, c.word, got)
		}
	}
}

func TestObjectType(t *testing.T) {
	for _, c := range []struct {
		text, verb, typ string
		next            int
	}{
		{"CREATE TABLE t (a int)", "CREATE", "TABLE", 2},
		{"create or replace /* x */ function f()", "CREATE", "FUNCTION", 4},
		{"CREATE GLOBAL TEMP TABLE t", "CREATE", "TABLE", 4},
		{"CREATE OR REPLACE TEMP RECURSIVE VIEW v", "CREATE", "VIEW", 6},
		{"CREATE MATERIALIZED VIEW v AS SELECT 1", "CREATE", "MATERIALIZED VIEW", 3},
		{"DROP FOREIGN DATA WRAPPER w", "DROP", "FOREIGN DATA WRAPPER", 4},
		{"ALTER TEXT SEARCH CONFIGURATION c", "ALTER", "TEXT SEARCH CONFIGURATION", 4},
		{"ALTER DEFAULT PRIVILEGES GRANT SELECT", "ALTER", "DEFAULT PRIVILEGES", 3},
		{`CREATE "TABLE" t`, "CREATE", "", 1},
		{`ALTER FOREIGN "TABLE"`, "ALTER", "FOREIGN", 2},
		{"DROP", "DROP", "", 1},
		{"CREATE OR", "CREATE", "OR", 2},
		{"CREATE TEMP", "CREATE", "", 2},
	} {
		buf := []rune(c.text)
		var words []string
		for tk := range codeTokens(buf) {
			w := ""
			if tk.Kind == KindWord {
				w = UpperASCII(string(buf[tk.Start:tk.End]))
			}
			words = append(words, w)
		}
		verb, typ, next := ObjectType(func(i int) string {
			if i < len(words) {
				return words[i]
			}
			return ""
		})
		if verb != c.verb || typ != c.typ || next != c.next {
			t.Errorf("%q: %q %q %d, want %q %q %d", c.text, verb, typ, next, c.verb, c.typ, c.next)
		}
	}
	for w := range objectWords {
		// A phrase is reached only through its prefixes.
		if i := strings.LastIndexByte(w, ' '); strings.Contains(w[:i], " ") && !objectWords[w[:i]] {
			t.Errorf("objectWords has %q without %q", w, w[:i])
		}
	}
}
