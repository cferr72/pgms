package sqlparse

import (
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
//
// StatementSpan lexes the script from the top on every keystroke to find the
// ';' before the cursor: 0.46 ms on a 1000-statement script, 2.4 ms on 5000,
// on the UI goroutine, per keystroke while the popup is open. This keeps
// every statement start (the offset just past a statement-ending ';', or past
// a psql meta-command's line) the
// previous passes crossed and restarts from the last one at or before both
// the cursor and the edit, making the pass O(statement) for ordinary typing.
// Sound because:
//
//   - Every start is where the lexer is in ModeNormal with a zero State and
//     the splitter has just reset (splitter.feed zeroes itself on the ';'
//     it reports), so resuming needs no saved state.
//   - A start before the edit keeps its offset and its meaning: lexing runs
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

	// scannedTo is the offset the passes reached; starts is every statement
	// start in (0, scannedTo], ascending.
	scannedTo int
	starts    []int
}

// Span is sqltext.StatementSpan(buf, at), answered from the cache where it
// can be. lines is the buffer buf flattens (FlattenLinesInto) and rev its
// revision. The result is exactly StatementSpan's (span_cache_test.go
// asserts that after every edit): a stale start is a silently *wrong*
// completion, not a slow one.
func (c *SpanCache) Span(lines [][]rune, buf []rune, at int, rev TextRevision) (start, end int) {
	validTo, keep := c.validPrefix(lines, rev)
	validTo = min(validTo, len(buf))
	// Everything past the valid prefix is stale or was never established.
	c.starts = c.starts[:keep]
	c.scannedTo = validTo
	if rev.Doc == nil {
		c.valid = false
	} else {
		c.doc, c.version, c.valid = rev.Doc, rev.Version, true
	}

	// The last start at or before the cursor, of those still good.
	i := sort.SearchInts(c.starts, at+1)
	if i > 0 {
		start = c.starts[i-1]
	}
	// From here on this is StatementSpan's loop, recording what it crosses.
	var sp sqltext.Splitter
	var st sqltext.State
	for pos := start; pos < len(buf); {
		fresh := st.Mode == sqltext.ModeNormal
		var t sqltext.Token
		t, st = sqltext.Next(buf, pos, len(buf), st)
		if t.Kind == sqltext.KindEnd {
			break
		}
		pos = t.End
		if fresh {
			if end, ok := sp.MetaEnd(buf, t); ok {
				if end == len(buf) {
					break
				}
				next := end + 1
				if n := len(c.starts); n == 0 || c.starts[n-1] < next {
					c.starts = append(c.starts, next)
				}
				c.scannedTo = max(c.scannedTo, next)
				if at <= end {
					return start, end
				}
				start, pos = next, next
				continue
			}
		}
		if fresh && sp.Feed(buf, t) {
			if n := len(c.starts); n == 0 || c.starts[n-1] < t.End {
				c.starts = append(c.starts, t.End)
			}
			c.scannedTo = max(c.scannedTo, t.End)
			if at <= t.Start {
				return start, t.Start
			}
			start = t.End
		}
	}
	c.scannedTo = len(buf)
	return start, len(buf)
}

// validPrefix is how much of the cached state rev's text still agrees with:
// the offset validTo below which nothing changed, and keep, the number of
// starts at or below it. (0, 0) when the cache cannot vouch for anything: a
// different or anonymous document, or a revision more than one version
// ahead (DirtyFrom describes one mutation only). Typing is a single setLine
// and so hits; a keystroke that first deletes a selection bumps the version
// twice and costs one cold scan.
func (c *SpanCache) validPrefix(lines [][]rune, rev TextRevision) (validTo, keep int) {
	if !c.valid || rev.Doc == nil || c.doc != rev.Doc {
		return 0, 0
	}
	// Nothing past the previous scan's reach was ever established.
	validTo = c.scannedTo
	switch {
	case c.version == rev.Version:
		// No mutation since: the cursor moved, or the same revision twice.
	case c.version+1 == rev.Version && rev.DirtyFrom > 0 && rev.DirtyFrom < len(lines):
		// Exactly one mutation, and it left every line above DirtyFrom alone.
		// That line's start offset is the same in both revisions because the
		// lines above it did not move, so it can be measured against the
		// *new* lines even when the edit changed the line count.
		validTo = min(validTo, OffsetForCursor(lines, rev.DirtyFrom, 0))
	default:
		return 0, 0
	}
	// An entry exactly at validTo is still good: the ';' that established it
	// lies strictly above, untouched.
	return validTo, sort.SearchInts(c.starts, validTo+1)
}
