package explain

import (
	"fmt"
	"strings"
	"testing"
)

// planNode is one node of a plan written for a test: 1000 rows planned unless
// keys says otherwise.
func planNode(typ, rel string, rows any, loops int, keys string, children ...string) string {
	if !strings.Contains(keys, `"Plan Rows"`) {
		keys += `, "Plan Rows": 1000`
	}
	return fmt.Sprintf(`{"Node Type": %q, "Parent Relationship": %q, "Startup Cost": 0, "Total Cost": 100, "Plan Width": 8,
		"Actual Rows": %v, "Actual Loops": %d%s, "Plans": [%s]}`, typ, rel, rows, loops, keys, strings.Join(children, ","))
}

// A node a join or an EXISTS stopped reading has no estimate verdict; one read
// to its end keeps it.
func TestEstimateOfANodeCutShort(t *testing.T) {
	scan := func(rel string, rows any, loops int) string {
		return planNode("Seq Scan", rel, rows, loops, `, "Alias": "x"`)
	}
	other := func(rel string, rows any) string { return planNode("Seq Scan", rel, rows, 1, "") }
	join := func(typ, kind string, rows any, keys string, children ...string) string {
		return planNode(typ, "", rows, 1, fmt.Sprintf(`, "Join Type": %q%s`, kind, keys), children...)
	}
	hash := func(rows any) string { return planNode("Hash", "Inner", rows, 1, "", other("Outer", rows)) }
	sub := func(kind, name string, rows any, loops int, filter string) string {
		return planNode("Seq Scan", "", 1000, 1, fmt.Sprintf(`, "Filter": %q`, filter),
			planNode("Seq Scan", kind, rows, loops, fmt.Sprintf(`, "Alias": "x", "Subplan Name": %q`, name)))
	}
	for _, c := range []struct {
		name string
		cut  bool
		plan string
	}{
		{"merge join, outer", true, join("Merge Join", "Inner", 1, "", scan("Outer", 2, 1), other("Inner", 1000))},
		{"merge join, inner", true, join("Merge Join", "Semi", 1, "", other("Outer", 1000), scan("Inner", 2, 1))},
		{"full merge join", false, join("Merge Join", "Full", 1, "", scan("Outer", 2, 1), other("Inner", 1000))},
		{"left merge join, outer", false, join("Merge Join", "Left", 1, "", scan("Outer", 2, 1), other("Inner", 1000))},
		{"left merge join, inner", true, join("Merge Join", "Left", 1, "", other("Outer", 1000), scan("Inner", 2, 1))},
		{"right merge join, inner", false, join("Merge Join", "Right", 1, "", other("Outer", 1000), scan("Inner", 2, 1))},
		{"merge join over a sort", false, join("Merge Join", "Inner", 1, "",
			planNode("Sort", "Outer", 2, 1, "", scan("Outer", 2, 1)), other("Inner", 1000))},
		{"merge join over an append", true, join("Merge Join", "Inner", 1, "",
			planNode("Append", "Outer", 2, 1, "", scan("Member", 2, 1)), other("Inner", 1000))},
		{"hash join, empty hash", true, join("Hash Join", "Inner", 0, "", scan("Outer", 1, 1), hash(0))},
		{"left hash join, empty hash", false, join("Hash Join", "Left", 1, "", scan("Outer", 1, 1), hash(0))},
		{"hash join", false, join("Hash Join", "Inner", 1, "", scan("Outer", 1, 1), hash(5))},
		{"semi join, matched", true, join("Nested Loop", "Semi", 5, "", other("Outer", 1000), scan("Inner", 1, 1000))},
		{"semi join, no match", false, join("Nested Loop", "Semi", 0, "", other("Outer", 1000), scan("Inner", 0, 1000))},
		{"anti join, matched", true, join("Nested Loop", "Anti", 5, "", other("Outer", 1000), scan("Inner", 1, 1000))},
		{"anti join, no match", false, join("Nested Loop", "Anti", 1000, "", other("Outer", 1000), scan("Inner", 0, 1000))},
		{"unique inner", true, join("Nested Loop", "Inner", 5, `, "Inner Unique": true`, other("Outer", 1000), scan("Inner", 1, 1000))},
		{"inner not unique", false, join("Nested Loop", "Inner", 5, `, "Inner Unique": false`, other("Outer", 1000), scan("Inner", 1, 1000))},
		{"EXISTS", true, sub("SubPlan", "SubPlan 1", "1.00", 10, "EXISTS(SubPlan 1)")},
		{"EXISTS, a mean of 0 before 18", true, sub("SubPlan", "SubPlan 1", "0", 10, "(SubPlan 1)")},
		{"EXISTS, no row on 18", false, sub("SubPlan", "SubPlan 1", "0.00", 10, "EXISTS(SubPlan 1)")},
		{"InitPlan", true, sub("InitPlan", "InitPlan 1 (returns $0)", 1, 1, "$0")},
		{"subplan of several rows", false, sub("SubPlan", "SubPlan 1", 2, 10, "(SubPlan 1)")},
		{"hashed subplan", false, sub("SubPlan", "SubPlan 1", 1, 1, "(hashed SubPlan 1)")},
		{"hashed subplan 10", true, sub("SubPlan", "SubPlan 1", 1, 1, "((SubPlan 1) OR (hashed SubPlan 10))")},
		{"CTE", false, sub("InitPlan", "CTE q", 1, 1, "true")},
	} {
		p, err := Parse([]byte(`[{"Plan": ` + c.plan + `}]`))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, n := range p.Statements[0].Nodes() {
			if n.Alias != "x" {
				continue
			}
			if _, ok := n.EstimateRatio(); ok == c.cut {
				t.Errorf("%s: has a verdict %v, want %v", c.name, ok, !c.cut)
			}
		}
	}
}
