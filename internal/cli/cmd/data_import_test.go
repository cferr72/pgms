package cmd

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/dataload"
)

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
	if got := p.LoadColumns(); !slices.Equal(got, []string{"Name", "id"}) || len(p.Defaults) != 1 || p.Defaults[0].Name != "d" {
		t.Errorf("load %v, defaults %v", got, p.Defaults)
	}
	if w := strings.Join(planWarnings(p), "\n"); !strings.Contains(w, "g (generated)") || !strings.Contains(w, "Identity column id") {
		t.Errorf("warnings %q", w)
	}
	// Names match exactly: no case-insensitive fallback.
	for _, names := range [][]string{{"name"}, {"id", "id"}, {"g"}} {
		if _, err := planImport(names, cols, "app.t"); err == nil {
			t.Errorf("%v: no error", names)
		}
	}
}

// Without a header row the file's columns are the table's by position, or those
// --columns names.
func TestPlanHeaderless(t *testing.T) {
	cols := []*pgmo.Column{{Name: "id", Type: "integer"}, {Name: "g", Type: "integer", Generated: pgmo.GeneratedStored}, {Name: "d", Type: "date"}}
	file := []string{"column1", "column2"}
	p, err := planHeaderless(file, nil, cols, "app.t")
	if err != nil || !slices.Equal(p.LoadColumns(), []string{"id", "d"}) || len(p.Defaults) != 1 {
		t.Errorf("by position: %+v, %v", p, err)
	}
	p, err = planHeaderless(file, []string{"d", "id"}, cols, "app.t")
	if err != nil || !slices.Equal(p.LoadColumns(), []string{"d", "id"}) {
		t.Errorf("named: %+v, %v", p, err)
	}
	for _, named := range [][]string{{"id"}, {"id", "nope"}, {"id", "id"}} {
		if _, err := planHeaderless(file, named, cols, "app.t"); err == nil {
			t.Errorf("--columns %v: no error", named)
		}
	}
	if _, err := planHeaderless(file[:1], nil, cols, "app.t"); err == nil {
		t.Error("a file narrower than the table: no error")
	}
}

func TestImportLoadError(t *testing.T) {
	var lines dataload.RowLines
	for row, line := range []int64{2, 3, 6, 7} {
		lines.Add(int64(row+1), line)
	}
	in := importInput{path: "f.csv", format: dataload.CSV}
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
		{pgErr("23514", `COPY t, line 4: "Main St, line 1"`), output.CodeSQLError, "refused", "line 7 of the file"},
		{pgErr("42501", ""), output.CodePermissionDenied, "refused", "TRUNCATE on app.t."},
		{&pgmo.CopyValueError{Row: 3, Column: "n", Reason: "bad"}, output.CodeUsageError, "line 6, column n: bad", "Fix"},
		{errors.Join(&dataload.FileError{Line: 9, Err: errors.New("torn")}), output.CodeUsageError, "line 9: torn", "Fix"},
	} {
		e := importLoadError(in, c.err, lines, pgmo.CopyTarget{Schema: "app", Table: "t"})
		if e.Code != c.code || !strings.Contains(e.Message, c.msg) || !strings.Contains(e.Hint, c.hint) {
			t.Errorf("%v: %s %q, hint %q", c.err, e.Code, e.Message, e.Hint)
		}
	}
}
