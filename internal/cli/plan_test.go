package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/radix29/pgms/internal/query"
)

// readPlan is an EXPLAIN (FORMAT JSON) document of internal/explain's
// fixtures, captured from the lab.
func readPlan(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "explain", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// resultSet is the set of env named name; nil when there is none.
func resultSet(env map[string]any, name string) map[string]any {
	sets, _ := env["resultSets"].([]any)
	for _, s := range sets {
		if m := s.(map[string]any); m["name"] == name {
			return m
		}
	}
	return nil
}

// column is the index of the column named name in set, -1 when none is.
func column(set map[string]any, name string) int {
	for i, c := range set["columns"].([]any) {
		if c.(map[string]any)["name"] == name {
			return i
		}
	}
	return -1
}

func TestQueryParse(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.parse = query.Result{Statements: 3, Messages: []query.Message{
		{Text: "syntax error", IsError: true, Line: 2, Err: &pgconn.PgError{Code: "42601", Message: `syntax error at or near "SELEC"`}},
		{Text: "missing", IsError: true, Line: 3, Err: &pgconn.PgError{Code: "42P01", Message: `relation "t2" does not exist`}},
	}}
	// A write parses without --allow: nothing runs.
	script := "DELETE FROM t;\nSELEC 1;\nSELECT * FROM t2"
	r := h.run(t, "", "query", "parse", "-p", "dev", "--sql", script, "-o", "json")
	if r.exit != 5 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	env := envelope(t, r.stdout)
	data := env["data"].(map[string]any)
	if fmt.Sprint(data["valid"]) != "false" || data["statementCount"] != "3" || data["detectedClass"] != "write" {
		t.Errorf("data %v", data)
	}
	errs := env["errors"].([]any)
	if len(errs) != 2 || !strings.Contains(fmt.Sprint(errs[1]), "Nothing runs under query parse") {
		t.Errorf("errors %v", errs)
	}
	if len(h.sess.sent) != 1 || h.sess.sent[0] != script {
		t.Errorf("sent %q", h.sess.sent)
	}

	h = newQueryHarness(t)
	h.sess.parse = query.Result{Statements: 1}
	if r := h.run(t, "", "query", "parse", "-p", "dev", "--sql", "SELECT 1"); r.exit != 0 ||
		!strings.Contains(r.stdout, "VALID: true") {
		t.Errorf("exit %d\n%s", r.exit, r.stdout)
	}
}

func TestPlanEstimatedSummary(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.plan = readPlan(t, "pg18_estimated.json")
	// Nothing runs, so a DELETE needs no --allow.
	r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "DELETE FROM t", "-o", "json")
	if r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	env := envelope(t, r.stdout)
	data := env["data"].(map[string]any)
	if data["planType"] != "estimated" || data["detectedClass"] != "write" || data["statementCount"] != "1" {
		t.Errorf("data %v", data)
	}
	st, ops, warn := resultSet(env, "statements"), resultSet(env, "operators"), resultSet(env, "warnings")
	if st == nil || ops == nil || warn == nil || resultSet(env, "result_sets") != nil {
		t.Fatalf("sets %v", env["resultSets"])
	}
	if row := st["rows"].([]any)[0].([]any); fmt.Sprint(row[2]) != "5849.33" || row[column(st, "actual_rows")] != nil {
		t.Errorf("statement %v", row)
	}
	// Ranked by own cost, every node; nothing ran, so no actual figures.
	rows := ops["rows"].([]any)
	if len(rows) < 3 {
		t.Fatalf("operators %v", rows)
	}
	pct, actual := column(ops, "cost_pct"), column(ops, "actual_rows")
	var prev float64 = 101
	for _, row := range rows {
		var p float64
		fmt.Sscan(fmt.Sprint(row.([]any)[pct]), &p)
		if p > prev {
			t.Errorf("operators not by cost: %v", rows)
		}
		prev = p
		if row.([]any)[actual] != nil || row.([]any)[column(ops, "misestimate")] != nil {
			t.Errorf("an estimated plan has actual figures: %v", row)
		}
	}
	if h.sess.sent[0] != "DELETE FROM t" || h.sess.opts != 0 {
		t.Errorf("sent %q with %d options", h.sess.sent, h.sess.opts)
	}

	r = h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--top", "2", "-o", "json")
	if ops := resultSet(envelope(t, r.stdout), "operators"); r.exit != 0 || len(ops["rows"].([]any)) != 2 {
		t.Errorf("--top 2: exit %d\n%s", r.exit, r.stdout)
	}
	if r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--top", "-1"); r.exit != 2 {
		t.Errorf("--top -1: exit %d", r.exit)
	}
}

// A utility statement a rule adds is a row without a plan's figures.
func TestPlanUtilityStatement(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.plan = []byte(
		`["Notify", {"Query Text": "UPDATE t SET a = 1", "Plan": {"Node Type": "ModifyTable", "Operation": "Update", "Total Cost": 2.5, "Plan Rows": 3}}]`)
	r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "UPDATE t SET a = 1", "-o", "json")
	if r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	set := resultSet(envelope(t, r.stdout), "statements")
	rows := set["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows %v", rows)
	}
	utility, update := rows[0].([]any), rows[1].([]any)
	if utility[column(set, "leader")] != "NOTIFY" || utility[column(set, "est_rows")] != nil ||
		update[column(set, "leader")] != "UPDATE" || update[column(set, "est_rows")] == nil {
		t.Errorf("rows %v", rows)
	}
}

func TestPlanFormats(t *testing.T) {
	doc := readPlan(t, "pg18_estimated.json")
	h := newQueryHarness(t)
	h.sess.plan = doc

	r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--plan-format", "json", "-o", "json")
	env := envelope(t, r.stdout)
	if got := env["data"].(map[string]any)["planJson"]; r.exit != 0 || got != string(doc) || len(env["resultSets"].([]any)) != 0 {
		t.Errorf("json: exit %d, planJson %.80q", r.exit, got)
	}

	r = h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--plan-format", "text")
	if r.exit != 0 || !strings.Contains(r.stdout, "Limit  (cost=5849.31..5849.33 rows=10 width=37)") {
		t.Errorf("text: exit %d\n%s", r.exit, r.stdout)
	}

	r = h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--plan-format", "tree", "-o", "json")
	tree := resultSet(envelope(t, r.stdout), "tree")
	if r.exit != 0 || tree == nil {
		t.Fatalf("tree: exit %d\n%s", r.exit, r.stdout)
	}
	rows := tree["rows"].([]any)
	depth, parent := column(tree, "depth"), column(tree, "parent")
	for i, row := range rows {
		row := row.([]any)
		if fmt.Sprint(row[1]) != fmt.Sprint(i) || (i == 0) != (row[parent] == nil) || (i == 0) != (fmt.Sprint(row[depth]) == "0") {
			t.Errorf("tree row %d: %v", i, row)
		}
	}
}

func TestPlanNoPlan(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.result = query.Result{Messages: []query.Message{{Text: "Statement 1 (SET) was not planned"}}}
	r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SET x = 1", "--plan-file", filepath.Join(t.TempDir(), "p.json"))
	if r.exit != 0 || !strings.Contains(r.stdout, "STATEMENT_COUNT: 0") || !strings.Contains(r.stdout, "no statement EXPLAIN takes") ||
		!strings.Contains(r.stdout, "was not written: there is no plan") {
		t.Errorf("exit %d\n%s", r.exit, r.stdout)
	}
}

// A script rules rewrite to nothing has no plan and is no error: the
// warning names the cause beside a statement EXPLAIN does not take.
func TestPlanRewrittenToNothing(t *testing.T) {
	h := newQueryHarness(t)
	note := "Statement 1 (DELETE) has no plan: a rule rewrites it to nothing (DO INSTEAD NOTHING)."
	h.sess.result = query.Result{Messages: []query.Message{{Text: note}}}
	for _, argv := range [][]string{{"plan", "estimated"}, {"plan", "actual", "--allow", "write"}} {
		r := h.run(t, "", append(argv, "-p", "dev", "--sql", "DELETE FROM t")...)
		if r.exit != 0 || !strings.Contains(r.stdout, "STATEMENT_COUNT: 0") || !strings.Contains(r.stdout, note) ||
			!strings.Contains(r.stdout, "or rules rewrite them to nothing") {
			t.Errorf("%v: exit %d\n%s", argv, r.exit, r.stdout)
		}
	}
}

func TestPlanFile(t *testing.T) {
	doc := readPlan(t, "pg18_estimated.json")
	path := filepath.Join(t.TempDir(), "plan.json")
	h := newQueryHarness(t)
	h.sess.plan = doc
	argv := []string{"plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--plan-file", path}
	if r := h.run(t, "", argv...); r.exit != 0 || !strings.Contains(r.stdout, "PLAN_FILE: "+path) {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string(doc) {
		t.Errorf("file %.80q %v", b, err)
	}
	// An existing file needs --force, checked before connecting.
	h.dialled = 0
	if r := h.run(t, "", argv...); r.exit != 2 || !strings.Contains(r.stdout, "the file exists") || h.dialled != 0 {
		t.Errorf("existing: exit %d, dialled %d\n%s", r.exit, h.dialled, r.stdout)
	}
	if r := h.run(t, "", append(argv, "--force")...); r.exit != 0 {
		t.Errorf("--force: exit %d\n%s", r.exit, r.stdout)
	}
	r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--force")
	if r.exit != 2 || !strings.Contains(r.stdout, "--force: only with --out-file or --plan-file") {
		t.Errorf("--force alone: exit %d\n%s", r.exit, r.stdout)
	}
}

func TestPlanActual(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.plan = readPlan(t, "pg18_analyze_buffers.json")
	// A write is refused before connecting, as query run refuses it.
	if r := h.run(t, "", "plan", "actual", "-p", "dev", "--sql", "UPDATE t SET x = 1"); r.exit != 7 || h.dialled != 0 {
		t.Fatalf("exit %d, dialled %d\n%s", r.exit, h.dialled, r.stdout)
	}
	h.sess.execSets = []query.ResultSet{{Columns: []string{"a", "b"}, Rows: [][]string{{"1", "x"}, {"2", "y"}}}}
	script := "UPDATE t SET x = 1; SHOW work_mem"
	r := h.run(t, "", "plan", "actual", "-p", "dev", "--sql", script, "--allow", "write", "--transaction", "rollback", "-o", "json")
	if r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	if len(h.sess.sent) != 2 || h.sess.sent[0] != "BEGIN" || h.sess.sent[1] != script || len(h.sess.ended) != 1 || h.sess.ended[0] {
		t.Errorf("sent %q, ended %v", h.sess.sent, h.sess.ended)
	}
	env := envelope(t, r.stdout)
	data := env["data"].(map[string]any)
	if data["planType"] != "actual" || data["transaction"] != "rolled-back" || data["statementCount"] != "1" {
		t.Errorf("data %v", data)
	}
	if !strings.Contains(r.stdout, `"planType": "actual",
    "detectedClass": "write",
    "statementCount": "1",
    "transaction": "rolled-back"`) {
		t.Errorf("fields out of order:\n%s", r.stdout)
	}
	st := resultSet(env, "statements")
	if row := st["rows"].([]any)[0].([]any); fmt.Sprint(row[column(st, "actual_rows")]) != "10" ||
		row[column(st, "execution_ms")] == nil || row[column(st, "planning_ms")] == nil {
		t.Errorf("statement %v", row)
	}
	ops := resultSet(env, "operators")
	for _, row := range ops["rows"].([]any) {
		row := row.([]any)
		// The Limit returned the 10 rows planned.
		if fmt.Sprint(row[1]) == "0" && fmt.Sprint(row[column(ops, "misestimate")]) != "false" {
			t.Errorf("root misestimated: %v", row)
		}
		if row[column(ops, "loops")] == nil || row[column(ops, "own_ms")] == nil || row[column(ops, "misestimate")] == nil {
			t.Errorf("an analyzed node without its figures: %v", row)
		}
	}
	rs := resultSet(env, "result_sets")
	if rs == nil || fmt.Sprint(rs["rows"]) != "[[1 2 a, b]]" {
		t.Errorf("result_sets %v", rs)
	}
}
