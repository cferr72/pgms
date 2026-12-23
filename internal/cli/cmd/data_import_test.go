package cmd

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"

	"github.com/radix29/pgms/internal/cli/output"
)

func readRows(f importFile) (rows [][]any, lines []int, err error) {
	for {
		cells, isNull, line, err := f.Next()
		if err == io.EOF {
			return rows, lines, nil
		}
		if err != nil {
			return rows, lines, err
		}
		row := make([]any, len(cells))
		for i, c := range cells {
			if !isNull[i] {
				row[i] = c
			}
		}
		rows, lines = append(rows, row), append(lines, line)
	}
}

// An empty field is NULL, "" the empty string; a quoted line break moves the
// later rows' file lines.
func TestCSVImport(t *testing.T) {
	f, err := newCSVImport(strings.NewReader("a,b\n\"\",\n\"x\ny\",NULL\n1,2\n\n"), ',')
	if err != nil {
		t.Fatal(err)
	}
	rows, lines, err := readRows(f)
	want := [][]any{{"", nil}, {"x\ny", "NULL"}, {"1", "2"}}
	if err != nil || !slices.EqualFunc(rows, want, slices.Equal) || !slices.Equal(lines, []int{2, 3, 5}) {
		t.Errorf("rows %q, lines %v, %v", rows, lines, err)
	}
	for text, part := range map[string]string{
		"a,b\n1\n":        "1 fields",
		"a\n1\n\nb\n2\n":  "second result set",
		"a,\n":            "header field 2 is empty",
		"":                "the file is empty",
		"a\n\"unclosed\n": "line",
	} {
		f, err := newCSVImport(strings.NewReader(text), ',')
		if err == nil {
			_, _, err = readRows(f)
		}
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("%q: %v, want %q", text, err, part)
		}
	}
}

// A json column takes its cell's JSON text; any other takes a string's
// value, a number as written and a bool by name.
func TestJSONLImport(t *testing.T) {
	f, err := newJSONLImport(strings.NewReader(
		`{"_resultSet":{"columns":[{"name":"t","key":"t"},{"name":"j","key":"j"}]}}
{"t":"x","j":"str"}
{"t":1.50,"j":{"k":[1]}}
{"t":true,"j":null}
{"_summary":{}}
`))
	if err != nil {
		t.Fatal(err)
	}
	f.jsonCols[1] = true
	rows, _, err := readRows(f)
	want := [][]any{{"x", `"str"`}, {"1.50", `{"k":[1]}`}, {"true", nil}}
	if err != nil || !slices.EqualFunc(rows, want, slices.Equal) {
		t.Errorf("rows %q, %v", rows, err)
	}
}

// A file pgms wrote with rows or text missing is refused, not loaded in part.
func TestJSONLImportRefusesACutFile(t *testing.T) {
	const head = `{"_resultSet":{"columns":[{"name":"t","key":"t"}]}}` + "\n"
	const row = `{"t":"x"}` + "\n"
	for text, part := range map[string]string{
		row + `{"_summary":{"status":"ok","resultSets":[{"rowCount":1,"totalRowCount":9,"truncated":true,"truncatedBy":"max-rows"}]}}`: "line 3: the file holds 1 of 9 rows, cut by --max-rows",
		row + `{"_summary":{"status":"error","resultSets":[{"rowCount":1,"totalRowCount":1,"truncated":false}]}}`:                      "status error",
		`{"t":"xxx…[+1,234 chars]"}`: "line 2, column t: the text ends in …[+1,234 chars]",
		row + `{"_summary":{"status":"ok","resultSets":[{"rowCount":1,"totalRowCount":1,"truncated":false,"truncatedBy":null}]}}`: "",
		`{"t":"a…[+1 chars] b"}`: "",
	} {
		f, err := newJSONLImport(strings.NewReader(head + text))
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = readRows(f)
		if part == "" && err != nil || part != "" && (err == nil || !strings.Contains(err.Error(), part)) {
			t.Errorf("%s: %v, want %q", text, err, part)
		}
	}
}

func TestPlanImport(t *testing.T) {
	cols := []*pgmo.Column{
		{Name: "id", Type: "integer", Identity: pgmo.IdentityAlways},
		{Name: "Name", Type: "text"},
		{Name: "g", Type: "integer", Generated: pgmo.GeneratedStored},
		{Name: "d", Type: "date"},
	}
	p, err := planImport([]string{"g", "Name", "id"}, cols, "app.t")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.loadColumns(); !slices.Equal(got, []string{"Name", "id"}) || len(p.defaults) != 1 || p.defaults[0].Name != "d" {
		t.Errorf("load %v, defaults %v", got, p.defaults)
	}
	if w := strings.Join(p.warnings(), "\n"); !strings.Contains(w, "g (generated)") || !strings.Contains(w, "Identity column id") {
		t.Errorf("warnings %q", w)
	}
	// Names match exactly: no case-insensitive fallback.
	for _, names := range [][]string{{"name"}, {"id", "id"}, {"g"}} {
		if _, err := planImport(names, cols, "app.t"); err == nil {
			t.Errorf("%v: no error", names)
		}
	}
}

// A domain over jsonb is exported as JSON, so its cells are read as JSON.
func TestJSONColumns(t *testing.T) {
	got := jsonColumns([]pgmo.CopyColumn{
		{Name: "a", Type: "json", BaseTypeOID: pgtype.JSONOID},
		{Name: "b", Type: "app.settings", BaseTypeOID: pgtype.JSONBOID},
		{Name: "c", Type: "jsonb[]", BaseTypeOID: pgtype.JSONBArrayOID},
		{Name: "d", Type: "text", BaseTypeOID: pgtype.TextOID},
	})
	if want := []bool{true, true, false, false}; !slices.Equal(got, want) {
		t.Errorf("jsonColumns %v, want %v", got, want)
	}
}

func TestImportLoadError(t *testing.T) {
	var lines rowLines
	for row, line := range []int64{2, 3, 6, 7} {
		lines.add(int64(row+1), line)
	}
	if got := []int64{lines.line(1), lines.line(2), lines.line(3), lines.line(4)}; !slices.Equal(got, []int64{2, 3, 6, 7}) {
		t.Fatalf("lines %v", got)
	}
	in := importInput{path: "f.csv", format: importCSV}
	pgErr := func(code, where string) error {
		return &pgconn.PgError{Code: code, Severity: "ERROR", Message: "refused", Where: where}
	}
	for _, c := range []struct {
		err       error
		code      output.Code
		msg, hint string
	}{
		{pgErr("22P02", `COPY t, line 3, column n: "abc"`), output.CodeUsageError, `line 6, column n: refused`, "Fix the file"},
		{pgErr("23514", `COPY t, line 4: "1"`), output.CodeSQLError, "refused", "line 7 of the file"},
		{pgErr("42501", ""), output.CodePermissionDenied, "refused", "needs INSERT"},
		{&pgmo.CopyValueError{Row: 3, Column: "n", Reason: "bad"}, output.CodeUsageError, "line 6, column n: bad", "Fix"},
		{errors.Join(fileErrorf(9, "torn")), output.CodeUsageError, "line 9: torn", "Fix"},
	} {
		e := importLoadError(in, c.err, lines, "app.t")
		if e.Code != c.code || !strings.Contains(e.Message, c.msg) || !strings.Contains(e.Hint, c.hint) {
			t.Errorf("%v: %s %q, hint %q", c.err, e.Code, e.Message, e.Hint)
		}
	}
}
