package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
)

// runData runs argv as JSON over newObjectFake, with h's session, counting
// the dials in h.dialled.
func runData(t *testing.T, h *queryHarness, argv ...string) (runResult, map[string]any) {
	t.Helper()
	d := newObjectFake().deps(t, h)
	dial := d.Connect
	d.Connect = func(ctx context.Context, c config.Connection, r db.Role) (*db.ServerConn, error) {
		h.dialled++
		return dial(ctx, c, r)
	}
	r := runTree(t, context.Background(), newCommandTree(d), append(argv, "-o", "json")...)
	return r, envelope(t, r.stdout)
}

func TestDataTop(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.sets = [][][]string{{{"1", "x"}, {"2", "NULL"}}}
	r, env := runData(t, h, "data", "top", "-p", "dev", `app."Orders"`, "--rows", "5",
		"--where", "a > 0 -- note", "--order-by", "a DESC")
	if r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	want := "SELECT *\nFROM app.\"Orders\"\nWHERE (a > 0 -- note\n)\nORDER BY a DESC\nLIMIT 5"
	if len(h.sess.sent) != 1 || h.sess.sent[0] != want {
		t.Errorf("sent %q, want %q", h.sess.sent, want)
	}
	data := env["data"].(map[string]any)
	if data["object"] != `app."Orders"` || data["type"] != "table" || data["sql"] != want {
		t.Errorf("data %v", data)
	}
	if got := setRows(t, env); len(got) != 2 || got[1] != "[2 <nil>]" {
		t.Errorf("rows %v", got)
	}
}

func TestDataSample(t *testing.T) {
	h := newQueryHarness(t)
	if r, _ := runData(t, h, "data", "sample", "-p", "dev", `app."Orders"`, "--rows", "3"); r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	if want := "SELECT *\nFROM app.\"Orders\"\nORDER BY random()\nLIMIT 3"; len(h.sess.sent) != 1 || h.sess.sent[0] != want {
		t.Errorf("sent %q", h.sess.sent)
	}
}

func TestDataCount(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.execSets = []query.ResultSet{{Columns: []string{"rows"}, Rows: [][]string{{"42"}}}}
	h.sess.result = query.Result{Messages: []query.Message{{Text: "SELECT 1", Tag: "SELECT 1"}}}
	r, env := runData(t, h, "data", "count", "-p", "dev", `app."Orders"`, "--where", "a = 1")
	if r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	data := env["data"].(map[string]any)
	if data["rows"] != "42" || data["method"] != "exact" ||
		data["sql"] != "SELECT count(*) AS rows\nFROM app.\"Orders\"\nWHERE (a = 1\n)" {
		t.Errorf("data %v", data)
	}
	// The count is the record's: its SELECT tag describes nothing shown.
	if msgs := env["messages"].([]any); len(msgs) != 0 {
		t.Errorf("messages %v", msgs)
	}
}

// TestDataRefusals: what is refused before connecting, and what is refused
// once the object is resolved.
func TestDataRefusals(t *testing.T) {
	for _, tc := range []struct {
		args      []string
		exit      int
		msg       string
		connected bool
	}{
		{[]string{"data", "top", "x", "--where", "1=1); DELETE FROM t WHERE (true"}, 7, "a ';' ends the SELECT", false},
		{[]string{"data", "top", "x", "--order-by", "a FOR UPDATE"}, 7, "FOR UPDATE", false},
		{[]string{"data", "top", "x", "--where", "nextval('s') > 0"}, 7, "nextval", false},
		{[]string{"data", "top", "x", "--where", "public.f() > 0"}, 7, "not a read", false},
		{[]string{"data", "top", "x", "--where", "a = 'open"}, 2, "string literal is not closed", false},
		{[]string{"data", "top", "x", "--where", "a = $$open"}, 2, "dollar quote is not closed", false},
		{[]string{"data", "top", "x", "--where", "a /* open"}, 2, "comment is not closed", false},
		{[]string{"data", "top", "x", "--where", "  "}, 2, "--where: empty", false},
		{[]string{"data", "top", "x", "--rows", "-1"}, 2, "negative", false},
		{[]string{"data", "top", "x", "--columns", "a,,b"}, 2, "--columns", false},
		{[]string{"data", "count", "x", "--approximate", "--where", "a=1"}, 2, "both given", false},
		{[]string{"data", "export", "x"}, 2, "needs --out-file", false},
		{[]string{"data", "profile", "x", "--top-values", "-2"}, 2, "negative", false},
		// Resolved, then refused.
		{[]string{"data", "top", "seq"}, 2, "app.seq is a sequence", true},
		{[]string{"data", "top", "nosuch"}, 8, "no table or view nosuch", true},
	} {
		h := newQueryHarness(t)
		r, env := runData(t, h, append(tc.args, "-p", "dev")...)
		e := env["errors"].([]any)
		if r.exit != tc.exit || len(e) == 0 || !strings.Contains(e[0].(map[string]any)["message"].(string), tc.msg) {
			t.Errorf("%v: exit %d, errors %v; want %d %q", tc.args, r.exit, e, tc.exit, tc.msg)
		}
		if connected := h.dialled > 0; connected != tc.connected {
			t.Errorf("%v: connected %v, want %v", tc.args, connected, tc.connected)
		}
		if len(h.sess.sent) > 0 {
			t.Errorf("%v: sent %q", tc.args, h.sess.sent)
		}
	}
}

func TestDataExportScriptHeldAtRead(t *testing.T) {
	h := newQueryHarness(t)
	out := t.TempDir() + "/x.csv"
	r, env := runData(t, h, "data", "export", "-p", "dev", "--sql", "DELETE FROM t", "--out-file", out)
	if r.exit != 7 || len(h.sess.sent) != 0 {
		t.Fatalf("exit %d, sent %q\n%s", r.exit, h.sess.sent, r.stdout)
	}
	if hint := env["errors"].([]any)[0].(map[string]any)["hint"].(string); !strings.Contains(hint, "query run --allow write") {
		t.Errorf("hint %q", hint)
	}
	r, _ = runData(t, h, "data", "export", "-p", "dev", `app."Orders"`, "--sql", "SELECT 1", "--out-file", out)
	if r.exit != 2 || !strings.Contains(r.stdout, "both given") {
		t.Errorf("object and --sql: exit %d\n%s", r.exit, r.stdout)
	}
	r, _ = runData(t, h, "data", "export", "-p", "dev", "--sql", "SELECT 1", "--where", "a=1", "--out-file", out)
	if r.exit != 2 || !strings.Contains(r.stdout, "only with an object") {
		t.Errorf("--where without an object: exit %d\n%s", r.exit, r.stdout)
	}
}
