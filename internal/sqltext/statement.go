package sqltext

import "slices"

// StatementAt returns the trimmed [startRow,startCol]-[endRow,endCol] span of
// the statement containing (row, col): what Ctrl+Enter selects, and so what
// the next F5 runs. ok is false when that statement is only white space, e.g.
// a blank line after the script's last ';'.
//
// Statements end where SplitStatements ends them, by psql's ';' rule
// (splitter), so what Ctrl+Enter selects F5 runs as one statement. Unlike
// gossms there is no verb-based cut: PostgreSQL needs a ';' between
// statements, so two with none between are one syntax error either way.
// Next lexes the lines, so a ';' inside a literal, dollar quote, quoted
// identifier or comment is none. A psql meta-command is one by itself, to the
// end of its line.
//
// The span runs from the first non-space rune after the previous statement's
// ';' (a comment before the statement included) through its own ';'. A
// cursor anywhere on that span, its ';' and the point after it included,
// picks it: "SELECT 1;|" is SELECT 1, not the statement on the next line. So
// does one after the ';' with only white space or comments left on its row
// ("SELECT 1; -- o|ne"): the caret is still at the statement the ';' closes. A
// cursor anywhere else between two statements picks the one after it; where
// one statement ends and the next begins at the same point
// ("SELECT 1;|SELECT 2"), the one beginning there.
func StatementAt(lines [][]rune, row, col int) (startRow, startCol, endRow, endCol int, ok bool) {
	type pos struct{ r, c int }
	type span struct{ s, e pos }
	before := func(a, b pos) bool { return a.r < b.r || (a.r == b.r && a.c < b.c) }

	var segments []span // the raw segments, each ending after its ';'
	cur := pos{}
	var sp splitter
	var st State
	for r, line := range lines {
		for c := 0; ; {
			fresh := st.Mode == ModeNormal
			var t Token
			t, st = Next(line, c, len(line), st)
			if t.Kind == KindEnd {
				break
			}
			c = t.End
			if fresh {
				if end, ok := sp.metaEnd(line, t); ok {
					c = end
					segments = append(segments, span{cur, pos{r, end}})
					cur = pos{r, end}
					continue
				}
			}
			if fresh && sp.feed(line, t) {
				segments = append(segments, span{cur, pos{r, t.End}})
				cur = pos{r, t.End}
			}
		}
		st = st.NextLine()
	}
	if len(lines) == 0 {
		return 0, 0, 0, 0, false
	}
	last := len(lines) - 1
	segments = append(segments, span{cur, pos{last, len(lines[last])}})

	at := pos{row, col}
	// The rest of a row after a ';' holding no code is the closed statement's,
	// ahead of the next one, whose span a comment there begins.
	for i := len(segments) - 1; i > 0; i-- {
		if s := segments[i].s; s.r == row && s.c <= col && noCodeFrom(lines[row], s.c) {
			prev := segments[i-1]
			return trimStatementRange(lines, prev.s.r, prev.s.c, prev.e.r, prev.e.c)
		}
	}
	// The trimmed span the cursor is on; the later one on a shared point.
	for i := len(segments) - 1; i >= 0; i-- {
		sr, sc, er, ec, ok := trimStatementRange(lines, segments[i].s.r, segments[i].s.c, segments[i].e.r, segments[i].e.c)
		if ok && !before(at, pos{sr, sc}) && !before(pos{er, ec}, at) {
			return sr, sc, er, ec, true
		}
	}
	// Otherwise the white space the cursor is in belongs to the segment it
	// falls in, whose statement follows it.
	for i := len(segments) - 1; i >= 0; i-- {
		if sg := segments[i]; !before(at, sg.s) && !before(sg.e, at) {
			return trimStatementRange(lines, sg.s.r, sg.s.c, sg.e.r, sg.e.c)
		}
	}
	return 0, 0, 0, 0, false
}

// ClickedStatementAt is StatementAt for a mouse pick of the statement on a
// row (a triple-click, or a double-click on a line number), where the user
// points at the row rather than at a caret position between statements: a row
// of only white space picks nothing. A click in the row's indentation needs no
// rule of its own: StatementAt gives that gap to the statement it leads to.
func ClickedStatementAt(lines [][]rune, row, col int) (startRow, startCol, endRow, endCol int, ok bool) {
	if row < 0 || row >= len(lines) || !slices.ContainsFunc(lines[row], func(r rune) bool { return !isSpace(r) }) {
		return 0, 0, 0, 0, false
	}
	return StatementAt(lines, row, col)
}

// noCodeFrom reports whether line, in normal state at col, holds only white
// space and comments from there on.
func noCodeFrom(line []rune, col int) bool {
	var st State
	for {
		var t Token
		t, st = Next(line, col, len(line), st)
		if t.Kind == KindEnd {
			return true
		}
		if t.Kind != KindComment {
			return false
		}
		col = t.End
	}
}

// trimStatementRange trims leading and trailing white space (blank lines
// included) from [sr,sc]-[er,ec], so the selection wraps the statement's text
// rather than the white space next to it. ok is false if nothing but white
// space remains. White space is the server's (isSpace, '\n'): a non-ASCII
// space is a word rune and stays.
func trimStatementRange(lines [][]rune, sr, sc, er, ec int) (int, int, int, int, bool) {
	for {
		if sr > er || (sr == er && sc >= ec) {
			return 0, 0, 0, 0, false
		}
		if sc >= len(lines[sr]) {
			sr++
			sc = 0
			continue
		}
		if isSpace(lines[sr][sc]) || lines[sr][sc] == '\n' {
			sc++
			continue
		}
		break
	}
	for {
		if sr > er || (sr == er && sc >= ec) {
			return 0, 0, 0, 0, false
		}
		if ec == 0 {
			er--
			ec = len(lines[er])
			continue
		}
		if isSpace(lines[er][ec-1]) || lines[er][ec-1] == '\n' {
			ec--
			continue
		}
		break
	}
	return sr, sc, er, ec, true
}

// StatementSpan returns the raw bounds [start, end) in buf of the statement
// holding offset at, cut by the same psql ';' rule as SplitStatements and
// StatementAt: start is just past the previous statement's ';' (or 0), end
// is the offset of the statement's own ';' (or len(buf) when none ends it).
// Nothing is trimmed. An offset on a ';' belongs to the statement it ends and
// one just past it to the next, so completion right after "SELECT 1;" reads a
// new statement. buf is a whole script, '\n' between lines.
//
// It lexes from the start of buf up to the end of the statement, so its cost
// is the prefix's length, not the script's.
func StatementSpan(buf []rune, at int) (start, end int) {
	var sp splitter
	var st State
	for i := 0; i < len(buf); {
		fresh := st.Mode == ModeNormal
		var t Token
		t, st = Next(buf, i, len(buf), st)
		if t.Kind == KindEnd {
			break
		}
		i = t.End
		if fresh {
			if end, ok := sp.metaEnd(buf, t); ok {
				if at <= end {
					return start, end
				}
				start, i = end+1, end+1 // past the line's end, which is the meta-command's
				continue
			}
		}
		if fresh && sp.feed(buf, t) {
			if at <= t.Start {
				return start, t.Start
			}
			start = t.End
		}
	}
	return start, len(buf)
}
