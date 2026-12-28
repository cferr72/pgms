package scripting

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// Every family from Database to the last has a row: a constant without one
// would be a family the command line names and then cannot script.
func TestEveryFamilyHasVerbs(t *testing.T) {
	for f := Database; f <= lastFamily; f++ {
		vs := Verbs(f)
		if len(vs) == 0 {
			t.Errorf("family %d has no verbs", f)
		}
		if !slices.IsSorted(vs) || len(slices.Compact(slices.Clone(vs))) != len(vs) {
			t.Errorf("family %d's verbs %v are not in the Verb order", f, vs)
		}
		for _, v := range vs {
			if For(f, v) == nil {
				t.Errorf("family %d lists verb %d without a generator", f, v)
			}
		}
	}
	if Verbs(0) != nil || Verbs(lastFamily+1) != nil {
		t.Error("a value outside the families has verbs")
	}
}

// SSMS's order, CREATE, ALTER, DROP, DROP And CREATE, then the templates and
// the maintenance statements; ALTER only where PostgreSQL has CREATE OR
// REPLACE.
func TestVerbOrder(t *testing.T) {
	ddl := []Verb{Create, Drop, DropAndCreate}
	ddlAlter := []Verb{Create, Alter, Drop, DropAndCreate}
	rows := []Verb{Select, Insert, Update, Delete}
	for _, c := range []struct {
		f    Family
		want []Verb
	}{
		{Database, ddl},
		{Schema, ddl},
		{Table, slices.Concat(ddl, rows, []Verb{Vacuum, Analyze, Reindex})},
		{View, slices.Concat(ddlAlter, rows)},
		{MaterializedView, slices.Concat(ddl, []Verb{Select, Refresh, Vacuum, Analyze, Reindex})},
		{ForeignTable, slices.Concat(ddl, rows)},
		{Function, slices.Concat(ddlAlter, []Verb{Select})},
		{Procedure, slices.Concat(ddlAlter, []Verb{Execute})},
		{Aggregate, ddlAlter},
		{Sequence, ddl},
		{ForeignServer, ddl},
		{UserMapping, ddl},
		{Role, ddl},
		{Tablespace, ddl},
		{Constraint, ddl},
		{Index, slices.Concat(ddl, []Verb{Reindex, Cluster})},
		{Trigger, ddlAlter},
		{Rule, ddlAlter},
		{Statistic, ddl},
	} {
		if got := Verbs(c.f); !slices.Equal(got, c.want) {
			t.Errorf("Verbs(%d) = %v, want %v", c.f, got, c.want)
		}
	}
}

// A verb the family lacks is refused before anything is read: srv is nil,
// so reaching a generator would panic.
func TestScriptRefusesAVerbTheFamilyLacks(t *testing.T) {
	_, err := Script(context.Background(), nil, Table, Alter, Target{Schema: "app", Name: "t"})
	if !errors.Is(err, ErrNotOffered) {
		t.Errorf("Script(Table, Alter) = %v, want ErrNotOffered", err)
	}
}

// A system object is offered its SELECT or CALL template alone; a family
// with neither is not offered at all; a system database is offered whole.
func TestOfferedVerbs(t *testing.T) {
	for _, c := range []struct {
		f        Family
		isSystem bool
		want     []Verb
	}{
		{Table, false, Verbs(Table)},
		{Table, true, []Verb{Select}},
		{View, true, []Verb{Select}},
		{MaterializedView, true, []Verb{Select}},
		{Function, true, []Verb{Select}},
		{Procedure, true, []Verb{Execute}},
		{Aggregate, true, nil},
		{Schema, true, nil},
		{Role, true, nil},
		{Tablespace, true, nil},
		{Database, true, Verbs(Database)},
		{0, false, nil},
	} {
		got := OfferedVerbs(c.f, c.isSystem)
		if !slices.Equal(got, c.want) {
			t.Errorf("OfferedVerbs(%d, %v) = %v, want %v", c.f, c.isSystem, got, c.want)
		}
		if Offered(c.f, c.isSystem) != (len(c.want) > 0) {
			t.Errorf("Offered(%d, %v) = %v", c.f, c.isSystem, !(len(c.want) > 0))
		}
	}
	// OfferedVerbs must not narrow the table's own slice.
	if got := Verbs(Table); len(got) != 10 {
		t.Errorf("Verbs(Table) after OfferedVerbs = %v", got)
	}
}

// The count leaves out the entries restating a part of another object and
// every noted entry; the notes name each noted one.
func TestCountScriptedLeavesOutPartialAndNotedEntries(t *testing.T) {
	objs := []pgmo.ScriptedObject{
		{Kind: pgmo.ScriptedSchema, Name: "app", Label: "schema app"},
		{Kind: pgmo.ScriptedShellType, Schema: "app", Name: "b", Label: "type app.b"},
		{Kind: pgmo.ScriptedType, Schema: "app", Name: "b", Label: "type app.b"},
		{Kind: pgmo.ScriptedDummyView, Schema: "app", Name: "v", Label: "dummy view app.v"},
		{Kind: pgmo.ScriptedSequence, Schema: "app", Name: "s", Label: "sequence app.s"},
		{Kind: pgmo.ScriptedTable, Schema: "app", Name: "t", Label: "table app.t"},
		{Kind: pgmo.ScriptedSequenceOwnedBy, Schema: "app", Name: "s", Label: "sequence app.s"},
		{Kind: pgmo.ScriptedDefault, Schema: "app", Name: "t", Label: "default app.t.a"},
		{Kind: pgmo.ScriptedOperator, Schema: "app", Name: "===", Label: "operator app.===(integer, integer)",
			Note: "needs transform for integer language sql, which pgmo does not script"},
		{Kind: pgmo.ScriptedOperatorFamilyMembers, Schema: "app", Name: "f", Label: "members of operator family app.f USING btree"},
		{Kind: pgmo.ScriptedForeignKey, Schema: "app", Name: "fk", Table: "t", Label: "constraint fk on app.t"},
		{Kind: pgmo.ScriptedDefaultPrivileges, Label: "default privileges"},
	}
	n, notes := countScripted(objs)
	if n != 5 {
		t.Errorf("objects = %d, want 5 (schema, type, sequence, table, foreign key)", n)
	}
	if !slices.Equal(notes, []string{"operator app.===(integer, integer): needs transform for integer language sql, which pgmo does not script"}) {
		t.Errorf("notes = %q", notes)
	}
}

// TestDatabaseObjectsStatusSuffix: the status message names the first note
// and counts the warnings, which are otherwise only in the script's header.
func TestDatabaseObjectsStatusSuffix(t *testing.T) {
	for _, tc := range []struct {
		notes, warnings []string
		want            string
	}{
		{nil, nil, ""},
		{[]string{"function app.f(): x", "function app.g(): y"}, nil, " (2 not scripted: function app.f(): x)"},
		{nil, []string{"w"}, " (1 warning: see the script header)"},
		{[]string{"function app.f(): x"}, []string{"w1", "w2"},
			" (1 not scripted: function app.f(): x; 2 warnings: see the script header)"},
	} {
		r := &DatabaseObjectsResult{Notes: tc.notes, Warnings: tc.warnings}
		if got := r.StatusSuffix(); got != tc.want {
			t.Errorf("notes %q, warnings %q: %q, want %q", tc.notes, tc.warnings, got, tc.want)
		}
	}
}

// An empty database scripts as the header and pgmo's preamble alone, read
// through the database's own pool; progress hears of the empty list.
func TestDatabaseObjectsOfAnEmptyDatabase(t *testing.T) {
	f := pgmotest.New(t)
	appdb := f.Database("appdb")
	appdb.On("", pgmotest.Rows()) // every catalog read empty
	var calls [][2]int
	res, err := DatabaseObjects(t.Context(), f.Server(), "appdb", DatabaseObjectsOptions{Progress: func(done, total int) {
		calls = append(calls, [2]int{done, total})
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Text, DatabaseObjectsHeader+"SET check_function_bodies = false;\n") {
		t.Errorf("text =\n%s", res.Text)
	}
	if res.Objects != 0 || res.Notes != nil || res.Warnings != nil || res.StatusSuffix() != "" {
		t.Errorf("result = %+v", res)
	}
	if !slices.Equal(calls, [][2]int{{0, 0}}) {
		t.Errorf("progress = %v, want one call (0, 0)", calls)
	}
	if len(appdb.Queries()) == 0 {
		t.Error("nothing was read on appdb's pool")
	}
}
