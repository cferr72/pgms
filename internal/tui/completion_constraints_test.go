package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
)

// constraintInventory is ddlInventory with constraints: every kind on x_table,
// inherited ones on x_part as a partition has them, one on app's hidden x_table
// and on sales' x_leads.
func constraintInventory() *completionInventory {
	inv := ddlInventory()
	on := func(schema, name string, cs ...pgmo.CatalogConstraint) []pgmo.CatalogConstraint {
		for i := range cs {
			cs[i].Table = pgmo.ObjectName{Schema: schema, Name: name}
		}
		return cs
	}
	inv.setConstraints(slices.Concat(
		on("app", "x_table", pgmo.CatalogConstraint{Name: "app_pk", Kind: pgmo.ConstraintPrimaryKey}),
		on("public", "x_part",
			pgmo.CatalogConstraint{Name: "p_ck", Kind: pgmo.ConstraintCheck, Inherited: true},
			pgmo.CatalogConstraint{Name: "p_fk", Kind: pgmo.ConstraintForeignKey, Inherited: true},
			pgmo.CatalogConstraint{Name: "p_nn", Kind: pgmo.ConstraintNotNull, Inherited: true},
			pgmo.CatalogConstraint{Name: "p_pk", Kind: pgmo.ConstraintPrimaryKey, Inherited: true}),
		on("public", "x_table",
			pgmo.CatalogConstraint{Name: "T ck", Kind: pgmo.ConstraintCheck},
			pgmo.CatalogConstraint{Name: "t_fk", Kind: pgmo.ConstraintForeignKey},
			pgmo.CatalogConstraint{Name: "t_late", Kind: pgmo.ConstraintUnique, Deferrable: true},
			pgmo.CatalogConstraint{Name: "t_nn", Kind: pgmo.ConstraintNotNull},
			pgmo.CatalogConstraint{Name: "t_pk", Kind: pgmo.ConstraintPrimaryKey},
			pgmo.CatalogConstraint{Name: "t_uq", Kind: pgmo.ConstraintUnique},
			pgmo.CatalogConstraint{Name: "t_x", Kind: pgmo.ConstraintExclusion}),
		on("sales", "x_leads", pgmo.CatalogConstraint{Name: "s_pk", Kind: pgmo.ConstraintPrimaryKey})))
	return inv
}

// Each case is what the popup holds, exactly: a constraint the server refuses
// there is the bug, as is another table's.
func TestCompletionConstraints(t *testing.T) {
	const (
		all     = "T_ck t_fk t_late t_nn t_pk t_uq t_x"
		arbiter = "t_pk t_uq t_x"
	)
	for _, tc := range []struct{ text, want string }{
		{"ALTER TABLE x_table DROP CONSTRAINT |", all},
		{"ALTER TABLE ONLY public.x_table DROP CONSTRAINT IF EXISTS |", all},
		{"ALTER TABLE x_table DROP CONSTRAINT t_u|", "t_uq"},
		{"ALTER TABLE x_table DROP CONSTRAINT T_U|", "t_uq"},
		{"ALTER TABLE x_table DROP CONSTRAINT \"t_u|", "t_uq"},
		{"ALTER TABLE x_table DROP COLUMN id, DROP CONSTRAINT |", all},
		{"ALTER TABLE app.x_table DROP CONSTRAINT |", "app_pk"},
		{"ALTER TABLE sales.x_leads DROP CONSTRAINT |", "s_pk"},
		{"ALTER TABLE x_leads DROP CONSTRAINT |", ""}, // not on the path
		{"ALTER TABLE x_table DROP CONSTRAINT t.|", ""},
		{"ALTER TABLE x_table DROP |", "id Note"}, // a bare name is a column's
		{"ALTER TABLE x_table DROP CONSTRAINT t_uq |", ""},
		{"ALTER TABLE x_part DROP CONSTRAINT |", ""},
		{"ALTER TABLE x_part RENAME CONSTRAINT |", "p_fk p_pk"},
		{"ALTER TABLE x_table RENAME CONSTRAINT |", all},
		{"ALTER TABLE x_table RENAME CONSTRAINT t_uq TO |", ""},
		{"ALTER TABLE x_table VALIDATE CONSTRAINT |", "T_ck t_fk t_nn"},
		{"ALTER TABLE x_part VALIDATE CONSTRAINT |", "p_ck p_fk p_nn"},
		{"ALTER TABLE x_table ALTER CONSTRAINT |", "t_fk t_nn"},
		{"ALTER TABLE x_part ALTER CONSTRAINT |", ""},
		{"ALTER TABLE x_table ADD CONSTRAINT |", ""}, // a new name
		{"COMMENT ON CONSTRAINT | ON x_table IS 'x'", all},
		{"COMMENT ON CONSTRAINT t_u|\nON public.x_table", "t_uq"},
		{"COMMENT ON CONSTRAINT | ON x_part", "p_ck p_fk p_nn p_pk"},
		{"COMMENT ON CONSTRAINT |", ""},
		{"COMMENT ON CONSTRAINT | ON DOMAIN x_table", ""},
		{"INSERT INTO x_table VALUES (1) ON CONFLICT ON CONSTRAINT |", arbiter},
		{"INSERT INTO x_table AS a (id) VALUES (1) ON CONFLICT ON CONSTRAINT | DO NOTHING", arbiter},
		{"INSERT INTO x_table VALUES (1) ON CONFLICT ON CONSTRAINT t_u|", "t_uq"},
		{"INSERT INTO x_table SELECT a.id FROM x_part a JOIN app.x_table b ON true ON CONFLICT ON CONSTRAINT |", arbiter},
		{"WITH c AS (SELECT 1) INSERT INTO app.x_table SELECT * FROM c ON CONFLICT ON CONSTRAINT |", "app_pk"},
		{"WITH c AS (INSERT INTO x_table VALUES (1) ON CONFLICT ON CONSTRAINT |", arbiter},
		{"INSERT INTO x_part VALUES (1) ON CONFLICT ON CONSTRAINT |", "p_pk"},
		{"INSERT INTO x_view VALUES (1) ON CONFLICT ON CONSTRAINT |", ""},
		{"DO $$ BEGIN INSERT INTO x_table VALUES (1) ON CONFLICT ON CONSTRAINT |; END $$", arbiter},
		{"DO $$ BEGIN ALTER TABLE x_table DROP CONSTRAINT |; END $$", all},
	} {
		items, _ := completeIn(t, constraintInventory(), tc.text)
		var got []string
		for _, it := range items {
			if it.Detail != detailKeyword {
				got = append(got, strings.ReplaceAll(it.Label, " ", "_"))
			}
		}
		if want := strings.Fields(tc.want); !slices.Equal(got, want) {
			t.Errorf("%s\n got %q\nwant %q", tc.text, got, want)
		}
	}
}

func TestCompletionConstraintRows(t *testing.T) {
	items, _ := completeIn(t, constraintInventory(), "ALTER TABLE x_table DROP CONSTRAINT |")
	want := []string{"T ck|check constraint", "t_fk|foreign key constraint", "t_late|unique constraint", "t_nn|not null constraint",
		"t_pk|primary key", "t_uq|unique constraint", "t_x|exclusion constraint"}
	if got := itemRows(items); !slices.Equal(got, want) {
		t.Errorf("rows = %q\nwant %q", got, want)
	}
	if it, _ := hasLabel(items, "T ck"); it.Text != `"T ck"` {
		t.Errorf("T ck inserts %q", it.Text)
	}
	for _, tc := range []struct{ text, want string }{
		{"ALTER TABLE x_table DROP CONSTRAINT i|", "IF EXISTS"},
		{"ALTER TABLE x_table DROP CONSTRAINT t_uq c|", "CASCADE"},
		{"ALTER TABLE x_table RENAME CONSTRAINT t_uq t|", "TO"},
		{"ALTER TABLE x_table VALIDATE c|", "CONSTRAINT"},
		{"ALTER TABLE x_table ALTER CONSTRAINT t_fk n|", "NOT DEFERRABLE"},
	} {
		items, _ := completeIn(t, constraintInventory(), tc.text)
		if got := itemRows(items); !slices.Equal(got, []string{tc.want + "|" + detailKeyword}) {
			t.Errorf("%s = %q, want %s", tc.text, got, tc.want)
		}
	}
}

// Without the constraints, their read having failed, everything else answers.
func TestCompletionConstraintsUnread(t *testing.T) {
	inv := ddlInventory()
	inv.setConstraints(nil)
	if items, _ := completeIn(t, inv, "ALTER TABLE x_table DROP CONSTRAINT |"); len(items) > 0 {
		t.Errorf("constraints = %q", itemRows(items))
	}
	if items, _ := completeIn(t, inv, "ALTER TABLE x_table DROP COLUMN n|"); len(items) != 1 {
		t.Errorf("columns = %q", itemRows(items))
	}
	inv = &completionInventory{loading: true}
	for _, text := range []string{"ALTER TABLE t DROP CONSTRAINT |", "INSERT INTO t VALUES (1) ON CONFLICT ON CONSTRAINT |"} {
		if items, _ := completeIn(t, inv, text); len(items) != 1 || !items[0].Placeholder {
			t.Errorf("%s while loading = %q", text, itemRows(items))
		}
	}
}
