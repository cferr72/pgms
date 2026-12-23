package sqlparse

import (
	"strings"
	"testing"
)

// The statement of a body at the cursor ('|') and the block it is in.
func TestPLStatementAt(t *testing.T) {
	for _, tc := range []struct {
		text, want string
		block      PLBlock
	}{
		{"|DECLARE v int; BEGIN END", "", PLNoBlock},
		{"DECLARE v| int; BEGIN END", " v int", PLDeclare},
		{"DECLARE v int BEGIN a := |1; END", " a := 1", PLBegin},
		{"BEGIN |\n v := 2; END", " \n ", PLBegin},
		{"BEGIN SELECT |\nEND", " SELECT \n", PLBegin},
		{"BEGIN SELECT CASE WHEN a THEN 1 ELSE 2 END, |; END", " SELECT CASE WHEN a THEN 1 ELSE 2 END, ", PLBegin},
		{"BEGIN SELECT 1 AS end, |; END", " SELECT 1 AS end, ", PLBegin},
		{"BEGIN IF a| THEN b := 1; END IF; END", " IF a ", PLBegin},
		{"BEGIN IF a THEN b := |1 ELSE c := 1; END IF; END", " b := 1 ", PLIf},
		{"BEGIN IF a THEN|", " IF a THEN", PLBegin},
		{"BEGIN CASE a WHEN 1 THEN b(|); END CASE; END", " b()", PLCase},
		{"BEGIN <<l>> WHILE a LOOP b(|); END LOOP; END", " b()", PLLoop},
		{"BEGIN LOOP END LOOP; b(|); END", " b()", PLBegin},
		{"BEGIN BEGIN a; EXCEPTION WHEN b THEN c(|); END; END", " c()", PLHandlers},
		{"BEGIN BEGIN a; EXCEPTION WHEN b THEN c; END; d(|); END", " d()", PLBegin},
	} {
		at := len([]rune(tc.text[:strings.IndexByte(tc.text, '|')]))
		buf := []rune(strings.Replace(tc.text, "|", "", 1))
		s := PLStatementAt(buf, 0, len(buf), at)
		if got := string(buf[s.Start:s.End]); got != tc.want || s.Block != tc.block {
			t.Errorf("%s: %q in block %d, want %q in %d", tc.text, got, s.Block, tc.want, tc.block)
		}
	}
}
