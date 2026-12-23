package sqlparse

import (
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/sqltext"
)

// SpanCache's safety argument is that it answers exactly what
// sqltext.StatementSpan answers, so every test here is differential against
// it rather than against a written-down expectation.

// cacheDoc is a buffer identity. TextRevision.Doc is compared and never
// dereferenced, so an empty struct pointer is all a test needs.
type cacheDoc struct{ _ int }

// spanScript hides a ';' everywhere psql's rule says it ends nothing: a
// literal, an E” escape, a dollar quote, a quoted identifier, both comment
// kinds (a nested block one), parentheses, and a BEGIN ATOMIC body.
const spanScript = `SELECT a FROM one;
SELECT 'x; y', E'\'; z' FROM two;
/* a /* nested ; */ comment
   ; still the comment */
SELECT "a;b" FROM three; -- ; trailing
DO $body$ BEGIN PERFORM 1; END $body$;
CREATE RULE r AS ON INSERT TO t DO ALSO (SELECT 1; SELECT 2);
CREATE OR REPLACE FUNCTION f() RETURNS int LANGUAGE sql
BEGIN ATOMIC
  SELECT CASE WHEN true THEN 1 END;
  SELECT 2;
END;
SELECT f FROM six; \d it's ; (
SELECT g FROM seven;
\echo "x`

func splitLines(s string) [][]rune {
	var lines [][]rune
	for l := range strings.SplitSeq(s, "\n") {
		lines = append(lines, []rune(l))
	}
	return lines
}

// checkSpanSweep asserts the cached span matches StatementSpan at every
// offset of lines, bottom to top: the first position after an edit is then
// the script's end, with the cache still holding every start below the edit
// (what invalidation must get right), and each step up leaves starts
// recorded past the cursor.
func checkSpanSweep(t *testing.T, c *SpanCache, lines [][]rune, rev TextRevision, label string) {
	t.Helper()
	buf := FlattenLinesInto(nil, lines)
	for at := len(buf); at >= 0; at-- {
		ws, we := sqltext.StatementSpan(buf, at)
		gs, ge := c.Span(lines, buf, at, rev)
		if ws != gs || we != ge {
			t.Fatalf("%s at %d: got [%d,%d), want [%d,%d)\n%s", label, at, gs, ge, ws, we, string(buf))
		}
	}
}

func TestSpanCacheMatchesStatementSpan(t *testing.T) {
	var c SpanCache
	doc := &cacheDoc{}
	lines := splitLines(spanScript)
	checkSpanSweep(t, &c, lines, TextRevision{Doc: doc, Version: 1}, "cold")
	// Cursor moves only: the same revision again.
	checkSpanSweep(t, &c, lines, TextRevision{Doc: doc, Version: 1}, "same revision")
	// No identity never resumes.
	checkSpanSweep(t, &c, lines, TextRevision{}, "anonymous")
}

// TestSpanCacheEdits opens and closes the constructs a stale start would
// misread: each edit on one line changes where every later statement starts.
func TestSpanCacheEdits(t *testing.T) {
	doc := &cacheDoc{}
	for _, tc := range []struct {
		name     string
		row      int
		from, to string
	}{
		{"open a literal", 0, "SELECT a FROM one;", "SELECT 'a FROM one;"},
		{"open a comment", 1, "SELECT 'x; y'", "/* SELECT 'x; y'"},
		{"close the comment early", 2, "/* a /* nested ; */ comment", "/* a */ comment ;"},
		{"drop a dollar tag", 5, "DO $body$ BEGIN", "DO BEGIN"},
		{"open a paren", 4, `SELECT "a;b"`, `SELECT ("a;b"`},
		{"make a routine", 12, "SELECT f FROM six;", "CREATE FUNCTION g() BEGIN ATOMIC SELECT 1;"},
		{"delete a ';'", 0, "one;", "one"},
		{"add a ';'", 13, "seven", "seven; SELECT 1; SELECT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c SpanCache
			lines := splitLines(spanScript)
			checkSpanSweep(t, &c, lines, TextRevision{Doc: doc, Version: 1}, "before")
			if !strings.Contains(string(lines[tc.row]), tc.from) {
				t.Fatalf("row %d has no %q", tc.row, tc.from)
			}
			lines[tc.row] = []rune(strings.Replace(string(lines[tc.row]), tc.from, tc.to, 1))
			checkSpanSweep(t, &c, lines, TextRevision{Doc: doc, Version: 2, DirtyFrom: tc.row}, "after")
		})
	}
}

// TestSpanCacheRandomEdits is the sweep over edits nobody chose: random
// insertions, deletions, line splits and joins, each a one-version step with
// its true DirtyFrom, now and then a multi-version jump or another document.
func TestSpanCacheRandomEdits(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	pieces := []string{";", "'", "\"", "$$", "$t$", "/*", "*/", "--", "(", ")", "BEGIN", "END", "CASE",
		"CREATE", "FUNCTION", "OR", "REPLACE", "E'\\'", " ", "x", "\n"}
	doc := &cacheDoc{}
	var c SpanCache
	lines := splitLines(spanScript)
	version := uint64(1)
	for step := range 400 {
		row := rng.Intn(len(lines))
		line := string(lines[row])
		col := rng.Intn(len(line) + 1)
		var text string
		if rng.Intn(3) == 0 && col < len(line) {
			text = line[:col] + line[col+1+rng.Intn(min(3, len(line)-col)):] // delete
		} else {
			text = line[:col] + pieces[rng.Intn(len(pieces))] + line[col:]
		}
		dirty := row
		if rng.Intn(10) == 0 && row+1 < len(lines) { // join with the next line
			text += string(lines[row+1])
			lines = slices.Delete(lines, row+1, row+2)
		}
		lines = slices.Replace(lines, row, row+1, splitLines(text)...)
		version++
		switch rng.Intn(20) {
		case 0:
			version++ // two mutations since the last look
		case 1:
			doc = &cacheDoc{}
		}
		rev := TextRevision{Doc: doc, Version: version, DirtyFrom: dirty}
		buf := FlattenLinesInto(nil, lines)
		// A few cursors per step, as typing asks, and now and then a full sweep.
		for range 4 {
			at := rng.Intn(len(buf) + 1)
			ws, we := sqltext.StatementSpan(buf, at)
			if gs, ge := c.Span(lines, buf, at, rev); ws != gs || we != ge {
				t.Fatalf("step %d at %d: got [%d,%d), want [%d,%d)\n%s", step, at, gs, ge, ws, we, string(buf))
			}
		}
		if step%25 == 0 {
			checkSpanSweep(t, &c, lines, rev, "sweep")
		}
	}
}
