package sqlparse

import (
	"fmt"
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
SELECT E'a' -- ;
'\'; z' FROM eight; SELECT 'a'
'\'; SELECT 9;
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
		checkSpan(t, c, lines, buf, at, rev, label)
	}
}

// checkSpan asserts the cached statement at offset at of buf, lines joined, is
// StatementSpan's: its bounds, and a text that is buf's from a line's start
// through at least the rune after the statement.
func checkSpan(t *testing.T, c *SpanCache, lines [][]rune, buf []rune, at int, rev TextRevision, label string) StatementText {
	t.Helper()
	row, col := 0, at
	for col > len(lines[row]) {
		col -= len(lines[row]) + 1
		row++
	}
	ws, we := sqltext.StatementSpan(buf, at)
	got := c.Span(lines, row, col, rev)
	base := at - got.At // where the text starts in buf
	if base < 0 || base > 0 && buf[base-1] != '\n' || base+len(got.Buf) > len(buf) ||
		!slices.Equal(got.Buf, buf[base:base+len(got.Buf)]) {
		t.Fatalf("%s at %d: the text %q is not the script's at %d\n%s", label, at, string(got.Buf), base, string(buf))
	}
	if gs, ge := base+got.Start, base+got.End; ws != gs || we != ge {
		t.Fatalf("%s at %d: got [%d,%d), want [%d,%d)\n%s", label, at, gs, ge, ws, we, string(buf))
	}
	if base+len(got.Buf) < min(we+1, len(buf)) {
		t.Fatalf("%s at %d: the text ends at %d, the statement at %d\n%s", label, at, base+len(got.Buf), we, string(buf))
	}
	if got.Row != got.At-col {
		t.Fatalf("%s at %d: the cursor's line starts at %d, want %d", label, at, got.Row, got.At-col)
	}
	return got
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
		{"continue no E'x'", 13, "E'a'", "'a'"},
		{"delete a ';'", 0, "one;", "one"},
		{"add a ';'", 16, "seven", "seven; SELECT 1; SELECT"},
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
		"CREATE", "FUNCTION", "OR", "REPLACE", "E'\\'", "E''\n", "\\", " ", "x", "\n"}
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
			checkSpan(t, &c, lines, buf, rng.Intn(len(buf)+1), rev, fmt.Sprintf("step %d", step))
		}
		if step%25 == 0 {
			checkSpanSweep(t, &c, lines, rev, "sweep")
		}
	}
}

// TestSpanCacheWindow puts every construct across the ends of the windows Span
// grows through, by padding ahead of it, and starts warm and cold.
func TestSpanCacheWindow(t *testing.T) {
	long := "SELECT '" + strings.Repeat("a;\n", 3*minWindow) + "' /* " + strings.Repeat(";\n", 3*minWindow) + "*/, 1;\nSELECT 2;"
	for _, script := range []string{spanScript, long} {
		for pad := minWindow - 40; pad < minWindow+5; pad += 3 {
			lines := splitLines("SELECT 0;\n" + strings.Repeat("-", pad) + "\n" + script)
			buf := FlattenLinesInto(nil, lines)
			var c SpanCache
			rev := TextRevision{Doc: &cacheDoc{}, Version: 1}
			step := 1 + len(buf)/60
			for at := len(buf); at >= 0; at -= step {
				checkSpan(t, &c, lines, buf, at, rev, "warm")
				checkSpan(t, &SpanCache{}, lines, buf, at, TextRevision{}, "cold")
			}
		}
	}
}

// TestSpanCacheReadsOnlyTheStatement: typing in a long script joins the lines
// around the cursor, not the script (W116).
func TestSpanCacheReadsOnlyTheStatement(t *testing.T) {
	lines := splitLines(strings.Repeat("SELECT a, b FROM t;\n", 20000))
	var c SpanCache
	doc := &cacheDoc{}
	const row = 10000
	c.Span(lines, row, 8, TextRevision{Doc: doc, Version: 1})
	for v := range uint64(5) {
		lines[row] = []rune("SELECT a" + strings.Repeat("x", int(v)) + ", b FROM t;")
		got := c.Span(lines, row, 8, TextRevision{Doc: doc, Version: 2 + v, DirtyFrom: row})
		if len(got.Buf) > 2*minWindow {
			t.Fatalf("version %d: joined %d runes for one statement", 2+v, len(got.Buf))
		}
	}
}

// BenchmarkSpanCacheTyping is one keystroke in the middle of a script of n
// one-line statements: the same at any n.
func BenchmarkSpanCacheTyping(b *testing.B) {
	for _, n := range []int{1000, 20000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			lines := splitLines(strings.Repeat("SELECT a, b FROM t;\n", n))
			var c SpanCache
			rev := TextRevision{Doc: &cacheDoc{}, DirtyFrom: n / 2}
			for b.Loop() {
				rev.Version++
				c.Span(lines, n/2, 8, rev)
			}
		})
	}
}
