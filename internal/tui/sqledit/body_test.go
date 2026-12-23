package sqledit

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/theme"
)

// scriptWords is the text of every run in script, line by line.
func scriptWords(hl editor.Highlighter, script string) [][]string {
	lines := runesOf(strings.Split(script, "\n")...)
	doc := docOf(lines)
	out := make([][]string, len(lines))
	for i, line := range lines {
		for _, r := range hl(doc, i) {
			out[i] = append(out[i], string(line[r.Start:r.Start+r.Len]))
		}
	}
	return out
}

// A function's body, as pg_get_functiondef writes it, is coloured as code:
// keywords, PL/pgSQL's own, strings, numbers and comments apart, each of the
// last two carried across lines. Its delimiters are strings, a dollar quote
// inside it is one, and the script goes on after it.
func TestHighlighterColoursARoutineBody(t *testing.T) {
	got := scriptWords(Highlighter(&theme.Default), strings.Join([]string{
		"CREATE OR REPLACE FUNCTION app.f(a integer)",
		" LANGUAGE plpgsql",
		"AS $function$",
		"DECLARE x int := 1; -- it's $$ fine",
		"BEGIN",
		"  /* open",
		"  LOOP */ LOOP x := 2;",
		"  RAISE NOTICE 'two",
		"  END', x;",
		"  EXECUTE $q$ SELECT 1 $q$;",
		"END $function$;",
		"SELECT loop",
	}, "\n"))
	want := [][]string{
		{"CREATE", "OR", "REPLACE", "FUNCTION", "integer"},
		{"LANGUAGE"},
		{"AS", "$function$"},
		{"DECLARE", "int", "1", "-- it's $$ fine"},
		{"BEGIN"},
		{"/* open"},
		{"  LOOP */", "LOOP", "2"},
		{"RAISE", "NOTICE", "'two"},
		{"  END'"},
		{"EXECUTE", "$q$ SELECT 1 $q$"},
		{"END", "$function$"},
		{"SELECT"},
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("line %d: runs = %q, want %q", i, got[i], want[i])
		}
	}
	str, _ := styleOf("'x'", 0)
	if open, _ := styleOf("DO $$BEGIN$$", len("DO ")); open.Style != str.Style || open.Len != 2 {
		t.Errorf("opening delimiter = %+v, want 2 runes in the string style", open)
	}
	kw, _ := styleOf("SELECT", 0)
	if word, _ := styleOf("DO $$BEGIN$$", len("DO $$")); word.Style != kw.Style {
		t.Errorf("BEGIN in a body = %+v, want the keyword style", word)
	}
}

// Which dollar quotes are bodies, and in which language.
func TestHighlighterTellsABodyFromAString(t *testing.T) {
	const code, sql, text = "code", "sql", "text"
	for _, tc := range []struct{ script, want string }{
		{"DO $$ SELECT LOOP $$", code},
		{"do language plpgsql $$ SELECT LOOP $$", code},
		{"DO LANGUAGE plperl $$ SELECT LOOP $$", text},
		{"CREATE FUNCTION f() RETURNS int AS $$ SELECT LOOP $$ LANGUAGE sql", code},
		{"CREATE PROCEDURE p() LANGUAGE sql AS $$ SELECT LOOP $$", sql},
		{"CREATE PROCEDURE p() LANGUAGE 'plpgsql' AS $$ SELECT LOOP $$", code},
		{`CREATE PROCEDURE p() LANGUAGE "sql" AS $$ SELECT LOOP $$`, sql},
		{"CREATE FUNCTION f() RETURNS int LANGUAGE plpython3u AS $$ SELECT LOOP $$", text},
		{"CREATE FUNCTION f(language text) RETURNS int AS $$ SELECT LOOP $$", code},
		{"CREATE FUNCTION f() RETURNS int AS /* c */ $$ SELECT LOOP $$", code},
		{"CREATE FUNCTION f(a text DEFAULT $$ SELECT LOOP $$)", text},
		{"SELECT 1 AS $$ SELECT LOOP $$", text},
		{"CREATE VIEW v AS $$ SELECT LOOP $$", text},
		{"INSERT INTO t ON CONFLICT DO $$ SELECT LOOP $$", text},
		{"SELECT (1; DO $$ SELECT LOOP $$", code},
		{"DO $$ x $$; SELECT $$ SELECT LOOP $$", text},
	} {
		runs := scriptWords(Highlighter(&theme.Default), tc.script)[0]
		got := text
		if !slices.Contains(runs, "$$ SELECT LOOP $$") {
			got = sql
			if slices.Contains(runs, "LOOP") {
				got = code
			}
		}
		if got != tc.want {
			t.Errorf("%s: body coloured as %s, want %s (runs %q)", tc.script, got, tc.want, runs)
		}
	}
}

// Colouring inside a body changes nothing of the state the rest of pgms
// reads: LineState is what the executor's lexer gives, line for line.
func TestLineStateIsTheScriptsInsideABody(t *testing.T) {
	lines := append(slices.Clone(memoCorpus[:14]), runesOf(
		`ident" FROM t;`, "DO $x$ BEGIN /* 'open", "$$ \" $x", "$x$; SELECT 1", "DO $$", "-- $$ SELECT 'a", "b'")...)
	doc := docOf(lines)
	var want sqltext.State
	for i, line := range lines {
		if got := LineState(doc, i); got != want {
			t.Errorf("line %d (%q): LineState = %+v, want %+v", i, string(line), got, want)
		}
		want = sqltext.LineEnd(line, want)
	}
}

// A body on its own is coloured in the language its picker shows, asked on
// each call.
func TestBodyHighlighterFollowsTheLanguage(t *testing.T) {
	lang := "plpgsql"
	hl := BodyHighlighter(&theme.Default, func() string { return lang })
	for _, tc := range []struct {
		lang string
		want []string
	}{
		{"plpgsql", []string{"WHILE", "SELECT", "1"}},
		{"sql", []string{"SELECT", "1"}},
		{"plperl", nil},
	} {
		lang = tc.lang
		if got := scriptWords(hl, "WHILE SELECT 1")[0]; !slices.Equal(got, tc.want) {
			t.Errorf("%s: runs = %q, want %q", tc.lang, got, tc.want)
		}
	}
}
