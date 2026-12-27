package sqlparse

import (
	"cmp"
	"sort"

	"github.com/radix29/pgms/internal/sqltext"
)

// TextRevision identifies the revision of the text a scan is made against, so
// SpanCache can tell whether it may resume from the previous one.
//
// It mirrors editor.TextRevision field for field; the completion provider
// converts at the one call site. A lexer over runes should not import a
// widget package to name a cache key.
type TextRevision struct {
	// Doc identifies the buffer. Compared, never dereferenced, so it must be
	// comparable — a pointer, in practice. A zero Doc means "no identity" and
	// never resumes.
	Doc any
	// Version is the buffer's mutation counter.
	Version uint64
	// DirtyFrom is the lowest line index the last mutation could have changed
	// the meaning of. Meaningful only when Version is exactly one ahead of the
	// cached one for the same Doc.
	DirtyFrom int
}

// SpanCache is sqltext.StatementSpan with its pass made incremental: the
// PostgreSQL counterpart of gossms's PrefixCache (sqlparse/prefix_cache.go at
// 1613e24866d7), without its "GO" boundaries, which PostgreSQL does not have, and its
// DML statement starts, which NarrowToDMLStatement finds in the span's tokens.
// Unlike gossms's it joins only the lines it reads, not the script (W116).
//
// StatementSpan lexes the script from the top on every keystroke to find the
// ';' before the cursor: 0.46 ms on a 1000-statement script, 2.4 ms on 5000,
// on the UI goroutine, per keystroke while the popup is open. This keeps
// every statement start (the position just past a statement-ending ';', or past
// a psql meta-command's line) the
// previous passes crossed and restarts from the last one at or before both
// the cursor and the edit, making the pass O(statement) for ordinary typing.
// Sound because:
//
//   - Every start is where the lexer is in ModeNormal with a zero State and
//     the splitter has just reset (splitter.feed zeroes itself on the ';'
//     it reports), so resuming needs no saved state.
//   - A start before the edit keeps its row, column and meaning: lexing runs
//     left to right and the ';' takes no lookahead (a meta-command none past
//     its line, and DirtyFrom is a line), so only text at or after
//     the edit point moves or changes. The resume needs only the unchanged
//     prefix DirtyFrom bounds, not where the edit ends.
//
// The zero value is an empty cache and Span falls back to a full scan when
// it cannot justify a resume, so a caller never resets it: a different
// document, or a revision more than one version ahead, costs one cold scan.
// That fallback is the kill switch: make validPrefix return (0, 0)
// unconditionally and this is StatementSpan again.
//
// Not safe for concurrent use; it belongs to the UI goroutine.
type SpanCache struct {
	// doc and version are the revision starts describes, valid only while
	// valid is set. A zero Doc is never stored as valid: the completion
	// provider's tests pass a zero TextRevision, and treating that as an
	// identity would let one test's text answer from another's starts.
	doc     any
	version uint64
	valid   bool

	// scannedTo is the position the passes reached; starts is every statement
	// start in (0:0, scannedTo], ascending. Rows and columns, not offsets in
	// the script: those cost a walk over every line above.
	scannedTo linePos
	starts    []linePos

	// buf backs the last StatementText, reused from call to call.
	buf []rune
}

// linePos is a position in the script. The one before a line's '\n' is
// (row, len(line)), the one after it (row+1, 0).
type linePos struct{ row, col int }

func (p linePos) compare(q linePos) int {
	return cmp.Or(cmp.Compare(p.row, q.row), cmp.Compare(p.col, q.col))
}

// StatementText is the lines around the cursor's statement joined by '\n',
// with the offsets in them completion works in.
type StatementText struct {
	// Buf starts at the start of a line. It holds the whole statement and the
	// rune after it, if the script has one; what follows may be cut off at a
	// line's end. It is valid until the next call that fills it.
	Buf []rune
	// Start and End bound the statement as sqltext.StatementSpan does.
	Start, End int
	// Row is the start of the cursor's line, At the cursor.
	Row, At int
}

// WholeText is the StatementText of lines read as one statement, for a text
// that is all one routine's body. It reuses dst as FlattenLinesInto does.
func WholeText(dst []rune, lines [][]rune, row, col int) StatementText {
	buf := FlattenLinesInto(dst, lines)
	return StatementText{Buf: buf, End: len(buf), Row: OffsetForCursor(lines, row, 0), At: OffsetForCursor(lines, row, col)}
}

// minWindow is how many runes Span joins at first, and then at least doubles:
// a token cut by the window's end is lexed again, so the pass stays linear.
const minWindow = 1024

// Span is sqltext.StatementSpan at the cursor, answered from the cache where
// it can be, with the text it bounds. rev is lines' revision. The statement
// is exactly StatementSpan's (span_cache_test.go asserts that after every
// edit): a stale start is a silently *wrong* completion, not a slow one.
func (c *SpanCache) Span(lines [][]rune, row, col int, rev TextRevision) StatementText {
	validTo, keep := c.validPrefix(lines, rev)
	// Everything past the valid prefix is stale or was never established.
	c.starts = c.starts[:keep]
	c.scannedTo = validTo
	if rev.Doc == nil {
		c.valid = false
	} else {
		c.doc, c.version, c.valid = rev.Doc, rev.Version, true
	}
	c.buf = c.buf[:0]
	if len(lines) == 0 {
		return StatementText{Buf: c.buf}
	}
	row = min(max(row, 0), len(lines)-1)
	col = min(max(col, 0), len(lines[row]))

	// The last start at or before the cursor, of those still good.
	var from linePos
	if i := c.startsUpTo(linePos{row, col}); i > 0 {
		from = c.starts[i-1]
	}
	text := StatementText{Start: from.col}
	for _, l := range lines[from.row:row] {
		text.Row += len(l) + 1
	}
	text.At = text.Row + col

	next := from.row // the first line not in the window
	grow := func() bool {
		if next == len(lines) {
			return false
		}
		for want := max(minWindow, 2*len(c.buf)); next < len(lines) && len(c.buf) < want; next++ {
			c.buf = append(c.buf, lines[next]...)
			if next+1 < len(lines) {
				c.buf = append(c.buf, '\n')
			}
		}
		return true
	}
	// cross records the statement start at offset off. Offsets only grow, so
	// the line one is on is found walking down from the last one's.
	line, lineAt := from.row, 0
	cross := func(off int) {
		for off > lineAt+len(lines[line]) {
			lineAt += len(lines[line]) + 1
			line++
		}
		p := linePos{line, off - lineAt}
		if n := len(c.starts); n == 0 || c.starts[n-1].compare(p) < 0 {
			c.starts = append(c.starts, p)
		}
		if c.scannedTo.compare(p) < 0 {
			c.scannedTo = p
		}
		text.Start = off
	}

	// From here on this is StatementSpan's loop, recording what it crosses.
	// Every token is read whole, so each begins in ModeNormal; st still
	// carries what a literal continuing an E'x' needs, and is zero at a start.
	var sp sqltext.Splitter
	var st sqltext.State
	for pos := text.Start; pos < len(c.buf) || grow(); {
		t, after := sqltext.Next(c.buf, pos, len(c.buf), st)
		if t.End == len(c.buf) && t.Kind != sqltext.KindNewline && grow() {
			continue // the window's end may have cut it
		}
		if t.Kind == sqltext.KindEnd {
			break
		}
		pos, st = t.End, after
		if end, ok := sp.MetaEnd(c.buf, t); ok {
			if end == len(c.buf) {
				break // the script's last line: any other's '\n' is in the window
			}
			start := text.Start
			cross(end + 1)
			if text.At <= end {
				text.Buf, text.Start, text.End = c.buf, start, end
				return text
			}
			pos = end + 1
			continue
		}
		if sp.Feed(c.buf, t) {
			start := text.Start
			cross(t.End)
			if text.At <= t.Start {
				text.Buf, text.Start, text.End = c.buf, start, t.Start
				return text
			}
		}
	}
	c.scannedTo = linePos{len(lines) - 1, len(lines[len(lines)-1])}
	text.Buf, text.End = c.buf, len(c.buf)
	return text
}

// startsUpTo is how many of the starts are at or before p.
func (c *SpanCache) startsUpTo(p linePos) int {
	return sort.Search(len(c.starts), func(i int) bool { return c.starts[i].compare(p) > 0 })
}

// validPrefix is how much of the cached state rev's text still agrees with:
// the position validTo below which nothing changed, and keep, the number of
// starts at or below it. Zeros when the cache cannot vouch for anything: a
// different or anonymous document, or a revision more than one version
// ahead (DirtyFrom describes one mutation only). Typing is a single setLine
// and so hits; a keystroke that first deletes a selection bumps the version
// twice and costs one cold scan.
func (c *SpanCache) validPrefix(lines [][]rune, rev TextRevision) (validTo linePos, keep int) {
	if !c.valid || rev.Doc == nil || c.doc != rev.Doc {
		return linePos{}, 0
	}
	// Nothing past the previous scan's reach was ever established.
	validTo = c.scannedTo
	switch {
	case c.version == rev.Version:
		// No mutation since: the cursor moved, or the same revision twice.
	case c.version+1 == rev.Version && rev.DirtyFrom > 0 && rev.DirtyFrom < len(lines):
		// Exactly one mutation, and it left every line above DirtyFrom alone,
		// so positions there are the same in both revisions even when the edit
		// changed the line count.
		if dirty := (linePos{rev.DirtyFrom, 0}); dirty.compare(validTo) < 0 {
			validTo = dirty
		}
	default:
		return linePos{}, 0
	}
	// An entry exactly at validTo is still good: the ';' that established it
	// lies strictly above, untouched.
	return validTo, c.startsUpTo(validTo)
}
