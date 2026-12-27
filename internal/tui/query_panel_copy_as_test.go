package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
)

// copyAs runs the Copy As item label on qp and returns what it copied.
func copyAs(t *testing.T, qp *QueryPanel, label string) string {
	t.Helper()
	old := clipboardWriter
	got := make(chan string, 1)
	clipboardWriter = func(s string) bool { got <- s; return true }
	defer func() { clipboardWriter = old }()
	var item *controls.MenuItem
	for _, it := range qp.copyAsMenuItem().Sub {
		if it.Label == label {
			item = &it
		}
	}
	if item == nil {
		t.Fatalf("no %s item", label)
	}
	item.Action()
	var text string
	drainUntil(t, qp.app, func() bool {
		select {
		case text = <-got:
			return true
		default:
			return false
		}
	}, "the copy")
	return text
}

// The rows go in the order shown, whole for one cell or one column's block,
// with NULL apart from the string and numbers bare.
func TestCopyAsInsert(t *testing.T) {
	qp, _ := sortTestQueryPanel(t)
	qp.runText = `SELECT * FROM app."T" WHERE n > (SELECT 1 FROM app."T")`
	qp.setResultSort(1, false) // n ascending, NULL last
	qp.results.SetSelectedCell(0, 1)
	qp.results.HandleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModShift))
	want := `INSERT INTO app."T" (name, n, amount) VALUES
  ('beta', 9, 10.50),
  (NULL, 100, 2.00);
`
	if got := copyAs(t, qp, "INSERT Statements"); got != want {
		t.Errorf("copied\n%s\nwant\n%s", got, want)
	}
	// A block over several columns is those columns.
	qp.results.HandleKey(tcell.NewEventKey(tcell.KeyRight, "", tcell.ModShift))
	if got := copyAs(t, qp, "INSERT Statements"); !strings.Contains(got, `(n, amount) VALUES`) {
		t.Errorf("copied\n%s", got)
	}
}

func TestInsertTarget(t *testing.T) {
	for text, want := range map[string]string{
		"SELECT * FROM t":                    "t",
		`SELECT 1 FROM "S"."T x" a`:          `"S"."T x"`,
		"SELECT * FROM a JOIN b USING (id)":  insertTargetUnknown,
		"SELECT 1":                           insertTargetUnknown,
		"SELECT * FROM t; SELECT * FROM s.t": insertTargetUnknown,
	} {
		if got, ok := insertTarget(text); got != want || ok != (want != insertTargetUnknown) {
			t.Errorf("%s: %s, %v; want %s", text, got, ok, want)
		}
	}
}

func TestInsertStatementsBatch(t *testing.T) {
	c := copiedCells{set: query.ResultSet{Columns: []string{"a"}, ColumnOIDs: []uint32{23}}, cols: []int{0}}
	for i := range insertBatch + 1 {
		c.set.Rows, c.rows = append(c.set.Rows, []string{"1"}), append(c.rows, i)
	}
	got := insertStatements(c, "t")
	if n := strings.Count(got, "INSERT INTO"); n != 2 || strings.Count(got, ";\n") != 2 || !strings.HasSuffix(got, "VALUES\n  (1);\n") {
		t.Errorf("%d statements, ending %q", n, got[len(got)-40:])
	}
}

// Every literal reads back as its column's value.
func TestCopyAsLiterals(t *testing.T) {
	set := query.ResultSet{
		Columns:     []string{"b", "f", "m", "x", "s", "j"},
		ColumnOIDs:  []uint32{16, 701, 790, 28, 25, 3802},
		ColumnTypes: []string{"bool", "float8", "money", "xid", "text", "jsonb"},
		Rows:        [][]string{{"t", "NaN", "$1.00", "7", `a'\`, `{"k": 1}`}, {"f", "-1.5e+30", "NULL", "8", "NULL", "[]"}},
	}
	set.MarkNull(1, 2)
	c := copiedCells{set: set}
	for row, want := range [][]string{
		{"true", "'NaN'", "'$1.00'", "'7'", ` E'a''\\'`, `'{"k": 1}'`},
		{"false", "-1.5e+30", "NULL", "'8'", "'NULL'", "'[]'"},
	} {
		for col, w := range want {
			if got := c.literal(row, col); strings.TrimSpace(got) != strings.TrimSpace(w) {
				t.Errorf("row %d column %s: %s, want %s", row, set.Columns[col], got, w)
			}
		}
	}
}

func TestInListAndMarkdown(t *testing.T) {
	set := query.ResultSet{Columns: []string{"n", "a|b"}, ColumnOIDs: []uint32{23, 25},
		Rows: [][]string{{"3", "x|y\nz"}, {"1", "<b>"}, {"3", "NULL"}, {"NULL", ""}}}
	set.MarkNull(3, 0)
	c := copiedCells{set: set, rows: []int{0, 1, 2, 3}, cols: []int{0, 1}}
	if text, values, nulls := inList(c); text != "IN (3, 1)" || values != 2 || nulls != 1 {
		t.Errorf("%s, %d values, %d nulls", text, values, nulls)
	}
	reg := copiedCells{set: query.ResultSet{Columns: []string{"r"}, ColumnOIDs: []uint32{2205}, Rows: [][]string{{"pg_class"}}}, rows: []int{0}, cols: []int{0}}
	if text, _, _ := inList(reg); text != "IN ('pg_class'::regclass)" {
		t.Error(text)
	}
	for oid, want := range map[uint32]string{700: "IN ('0.1', 'NaN', '-1.5e+30')", 701: "IN (0.1, 'NaN', -1.5e+30)"} {
		float := copiedCells{set: query.ResultSet{Columns: []string{"f"}, ColumnOIDs: []uint32{oid},
			Rows: [][]string{{"0.1"}, {"NaN"}, {"0.1"}, {"-1.5e+30"}}}, rows: []int{0, 1, 2, 3}, cols: []int{0}}
		if text, values, _ := inList(float); text != want || values != 3 {
			t.Errorf("type %d: %s, %d values, want %s", oid, text, values, want)
		}
	}
	want := "| n | a\\|b |\n| ---: | --- |\n| 3 | x\\|y<br>z |\n| 1 | &lt;b&gt; |\n| 3 | NULL |\n| NULL |  |\n"
	if got := markdownTable(c); got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}
