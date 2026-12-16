package tui

import (
	"slices"
	"testing"
)

// Select Top 1000 Rows is on every relation SELECT reads, below New Query,
// and on nothing else (gossms's tableMenuItems and viewMenuItems).
func TestSelectTopMenuItem(t *testing.T) {
	a := newTestApp()
	sc := addTestConn(a, "srv")
	for nt := range nodeTypeCount {
		n := &explorerNode{label: "x", data: nodeData{Type: nt, Schema: "app", Name: "x", conn: sc}}
		got := slices.Contains(menuLabels(a.contextMenuItemsForNode(n)), "Select Top 1000 Rows")
		want := nt == NodeTable || nt == NodeView || nt == NodeMaterializedView || nt == NodeForeignTable
		if got != want {
			t.Errorf("%s offers Select Top 1000 Rows = %v, want %v", nodeTypeName(nt), got, want)
		}
	}
}

// The name goes through pgsql.QuoteIdent: a mixed-case or keyword name is
// quoted, a plain one is not.
func TestSelectTopText(t *testing.T) {
	for _, tc := range []struct{ schema, name, want string }{
		{"app", "orders", "SELECT *\nFROM app.orders\nLIMIT 1000"},
		{"My Schema", "Order", "SELECT *\nFROM \"My Schema\".\"Order\"\nLIMIT 1000"},
		{"public", "select", "SELECT *\nFROM public.\"select\"\nLIMIT 1000"},
	} {
		if got := selectTopText(tc.schema, tc.name); got != tc.want {
			t.Errorf("selectTopText(%q, %q) = %q, want %q", tc.schema, tc.name, got, tc.want)
		}
	}
}

// A generated query runs only while the editor still holds it whole: an edit
// made while connecting is not run (gossms b7422a4). Disconnected, a run
// that starts leaves the not-connected notice, one that does not leaves none.
func TestExecuteGeneratedSkipsAnEdit(t *testing.T) {
	const sql = "SELECT *\nFROM app.t\nLIMIT 1000"
	for _, edit := range []bool{false, true} {
		_, qp := newQueryApp(t)
		qp.editor.SetText(sql)
		if edit {
			qp.editor.SetText("SELECT 42")
		}
		qp.executeGenerated(sql)
		if ran := qp.resultsNotice != ""; ran == edit {
			t.Errorf("edited = %v: ran = %v", edit, ran)
		}
	}
}
