package sqltext

import (
	"strings"
	"testing"
)

// statementAt is StatementAt over text split at '\n', with the cursor at the
// '|' in it, returning the selected text ("" for none).
func statementAt(text string) string { return spanAt(StatementAt, text) }

// spanAt is statementAt for either finder.
func spanAt(at func([][]rune, int, int) (int, int, int, int, bool), text string) string {
	i := strings.IndexByte(text, '|')
	text = text[:i] + text[i+1:]
	before := strings.Split(text[:i], "\n")
	row, col := len(before)-1, len([]rune(before[len(before)-1]))
	var lines [][]rune
	for l := range strings.SplitSeq(text, "\n") {
		lines = append(lines, []rune(l))
	}
	sr, sc, er, ec, ok := at(lines, row, col)
	if !ok {
		return ""
	}
	if sr == er {
		return string(lines[sr][sc:ec])
	}
	parts := []string{string(lines[sr][sc:])}
	for r := sr + 1; r < er; r++ {
		parts = append(parts, string(lines[r]))
	}
	return strings.Join(append(parts, string(lines[er][:ec])), "\n")
}

func TestStatementAt(t *testing.T) {
	tests := []struct {
		text, want string
	}{
		{"|", ""},
		{"sel|ect 1", "select 1"},
		{"|select 1;\nselect 2;", "select 1;"},
		{"select 1|;\nselect 2;", "select 1;"},
		// Right after the ';' is still the statement it ends.
		{"select 1;|\nselect 2;", "select 1;"},
		// So is the rest of its row, if that holds no code.
		{"select 1; |\nselect 2;", "select 1;"},
		{"select 1;  | ", "select 1;"},
		{"select 1; -- o|ne", "select 1;"},
		{"select 1; -- one|\ndelete from t;", "select 1;"},
		{"select 1; /* a */ -- b|\nselect 2;", "select 1;"},
		{"select 1; /* a|\n b */ select 2;", "select 1;"},
		{"select 1; /* a\n b| */ select 2;", "/* a\n b */ select 2;"},
		{"select 1; /* a| */ select 2;", "/* a */ select 2;"},
		{"select 1; | select 2;", "select 2;"},
		// White space on later rows belongs to the next statement.
		{"select 1;\n|\nselect 2;", "select 2;"},
		{"select 1;\nselect| 2;", "select 2;"},
		// A shared point picks the statement beginning there.
		{"select 1;|select 2;", "select 2;"},
		{"select 1;\n|", ""},
		{"select 1;\n\n  |  ", ""},
		{"select 1;\nselect\n  a|,\n  b\nfrom t;\nselect 3;", "select\n  a,\n  b\nfrom t;"},
		// A comment before the statement is part of its span.
		{"select 1;\n-- next\nselect |2;", "-- next\nselect 2;"},
		// No verb-based cut: two statements with no ';' are one.
		{"select 1\nselect |2", "select 1\nselect 2"},
		// ';' inside literals, dollar quotes, comments and parentheses.
		{"select ';' |;", "select ';' ;"},
		{"do $$\nbegin\n  perform 1;|\nend\n$$;\nselect 2;", "do $$\nbegin\n  perform 1;\nend\n$$;"},
		{"select 1 /* ;\n; */ |+ 1;", "select 1 /* ;\n; */ + 1;"},
		{"create rule r as on insert to t do also (select 1;| select 2);", "create rule r as on insert to t do also (select 1; select 2);"},
		{"create function f() returns int language sql\nbegin atomic\n  select 1;|\nend;\nselect 2;",
			"create function f() returns int language sql\nbegin atomic\n  select 1;\nend;"},
		// A non-ASCII space is a word rune, not trimmed.
		{"select 1;\n |", " "},
	}
	for _, tt := range tests {
		if got := statementAt(tt.text); got != tt.want {
			t.Errorf("StatementAt(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestClickedStatementAt(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"sel|ect 1;\nselect 2;", "select 1;"},
		{"select 1;\n|\nselect 2;", ""},
		{"select 1;\n \t| \nselect 2;", ""},
		{"select 1;\n|    select 2;", "select 2;"},
		// Its indentation is the row's first word, not a gap before the ';'.
		{"select 1\n|  ; select 2;", "select 1\n  ;"},
		{"select 1; -- o|ne\nselect 2;", "select 1;"},
		{"select\n|  a\nfrom t;", "select\n  a\nfrom t;"},
	} {
		if got := spanAt(ClickedStatementAt, tt.text); got != tt.want {
			t.Errorf("ClickedStatementAt(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
	for _, row := range []int{-1, 1} {
		if _, _, _, _, ok := ClickedStatementAt([][]rune{[]rune("select 1")}, row, 0); ok {
			t.Errorf("row %d, outside the text, picked a statement", row)
		}
	}
}

// What Ctrl+Enter selects F5 runs as one statement: SplitStatements over the
// selection gives back a single statement, the selection less any leading
// line comment.
func TestStatementAtSelectsWhatSplitStatementsRuns(t *testing.T) {
	text := "select 1; select 2;\n-- c\ncreate function f() returns int language sql begin atomic select 1; end;\n" +
		"do $$ begin perform 1; end $$; \\echo it's; (\nselect (1;\n2);"
	for i := range text {
		got := statementAt(text[:i] + "|" + text[i:])
		if got == "" {
			continue
		}
		stmts := SplitStatements(got)
		if len(stmts) != 1 || !strings.HasSuffix(got, stmts[0].Text) {
			t.Errorf("cursor at %d selects %q, which splits into %+v", i, got, stmts)
		}
	}
}

func TestStatementSpan(t *testing.T) {
	buf := []rune("SELECT 1; SELECT (1;2) FROM t;\nCREATE FUNCTION f() BEGIN ATOMIC SELECT 1; END; x")
	for _, c := range []struct {
		at, start, end int
	}{
		{0, 0, 8},
		{8, 0, 8},   // on the ';' that ends it
		{9, 9, 29},  // just past it: the next statement
		{20, 9, 29}, // a ';' in parentheses ends nothing
		{45, 30, 77},
		{len(buf), 78, len(buf)},
	} {
		if s, e := StatementSpan(buf, c.at); s != c.start || e != c.end {
			t.Errorf("StatementSpan(%d) = %d, %d, want %d, %d", c.at, s, e, c.start, c.end)
		}
	}
	meta := []rune("\\d it's;\nSELECT 1; \\x")
	for _, c := range []struct{ at, start, end int }{{0, 0, 8}, {8, 0, 8}, {9, 9, 17}, {len(meta), 18, len(meta)}} {
		if s, e := StatementSpan(meta, c.at); s != c.start || e != c.end {
			t.Errorf("meta-command: StatementSpan(%d) = %d, %d, want %d, %d", c.at, s, e, c.start, c.end)
		}
	}
	if s, e := StatementSpan([]rune("SELECT ';' -- ;\n"), 3); s != 0 || e != 16 {
		t.Errorf("a ';' in a literal or comment: got %d, %d, want 0, 16", s, e)
	}
}
