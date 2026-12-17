package cmd

import (
	"slices"
	"testing"

	"github.com/radix29/pgms/internal/scripting"
)

// TestScriptVerbNames: every verb a family script object or script db
// covers offers has an --as name, so none is offered by the TUI and missing
// here; and --as offers none no such family has.
func TestScriptVerbNames(t *testing.T) {
	families := []scripting.Family{scripting.Database}
	for _, f := range objectFamilies {
		families = append(families, f)
	}
	for _, f := range families {
		vs := scripting.Verbs(f)
		if len(vs) == 0 || vs[0] != scripting.Create {
			t.Errorf("family %d: verbs %v, want CREATE first", f, vs)
		}
		if names := scriptVerbNames(vs); len(names) != len(vs) {
			t.Errorf("family %d: --as names %v for verbs %v", f, names, vs)
		}
	}
	all := scriptVerbNames(scriptVerbsAll())
	if slices.Contains(all, "cluster") || !slices.Contains(all, "refresh") || all[0] != "create" {
		t.Errorf("--as enum %v", all)
	}
	for _, k := range objectFamilyKinds() {
		if !slices.Contains(objectKinds, k) {
			t.Errorf("kind %q is not an object kind", k)
		}
	}
	if len(objectFamilyKinds()) != len(objectFamilies) {
		t.Errorf("objectFamilies has a kind objectKinds lacks: %v", objectFamilyKinds())
	}
}
