package tui

import (
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/query"
)

// destructivePanel is a query window with the option on and text in its editor.
// Its session is closed, so a run only takes runText and reports that.
func destructivePanel(t *testing.T, text string) (*App, *QueryPanel) {
	t.Helper()
	a, qp := newQueryApp(t)
	a.cfg.ConfirmDestructive = true
	fakeSession(qp, query.TxIdle)
	qp.conn.Server = &pgmo.Server{}
	qp.session.Close()
	qp.editor.SetText(text)
	t.Cleanup(func() { drainUntil(t, a, func() bool { return !qp.executing }, "the run to finish") })
	return a, qp
}

func TestDestructiveQuestionDefaultsToNo(t *testing.T) {
	a, qp := destructivePanel(t, "SELECT 1;\nDELETE FROM app.t;\nDROP TABLE \"a\nb\";\nDROP SCHEMA s CASCADE")
	qp.Execute()
	if !a.confirmDialog().Visible() || qp.executing {
		t.Fatalf("visible = %v, executing = %v, want the question before the run", a.confirmDialog().Visible(), qp.executing)
	}
	msg := a.confirmDialog().Message()
	for _, want := range []string{"Line 2: DELETE app.t (no WHERE)\n", "Line 3: DROP TABLE \"a b\"\n",
		"Line 5: DROP SCHEMA s CASCADE\n", "Server: srv", "Database: app\n"} {
		if !strings.Contains(msg, want) {
			t.Errorf("question = %q, want %q in it", msg, want)
		}
	}
	answer(a, 0) // Enter straight through
	if qp.executing || qp.runText != "" || a.statusText != "Not executed" {
		t.Errorf("Enter on the opening question ran %q, status %q", qp.runText, a.statusText)
	}
}

// Yes runs the text asked about, whatever the editor holds by then.
func TestDestructiveYesRunsTheCapturedText(t *testing.T) {
	a, qp := destructivePanel(t, "DELETE FROM app.t")
	qp.Execute()
	qp.editor.SetText("DROP TABLE app.other")
	answer(a, 1)
	if qp.runText != "DELETE FROM app.t" {
		t.Errorf("ran %q, want the captured DELETE", qp.runText)
	}
}

func TestDestructiveYesRechecksThePanel(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*QueryPanel)
		status string
	}{
		{"disconnected", func(qp *QueryPanel) { qp.session = nil }, "onnect"},
		{"running", func(qp *QueryPanel) { qp.executing = true }, "already executing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, qp := destructivePanel(t, "DELETE FROM app.t")
			qp.Execute()
			c.change(qp)
			answer(a, 1)
			if qp.runText != "" || !strings.Contains(a.statusText, c.status) {
				t.Errorf("ran %q, status %q, want nothing run and %q", qp.runText, a.statusText, c.status)
			}
			qp.executing = false
		})
	}
}

// Nothing is asked with the option off (the default) or for a harmless script.
func TestDestructiveNotAsked(t *testing.T) {
	for _, c := range []struct {
		on   bool
		text string
	}{{false, "DELETE FROM app.t"}, {true, "DELETE FROM app.t WHERE id = 1"}} {
		a, qp := destructivePanel(t, c.text)
		a.cfg.ConfirmDestructive = c.on
		qp.Execute()
		if a.confirmDialog().Visible() || qp.runText != c.text {
			t.Errorf("option %v, %q: asked %v, ran %q; want it run unasked", c.on, c.text, a.confirmDialog().Visible(), qp.runText)
		}
	}
}

// Actual plans roll back what EXPLAIN takes, so only the rest is asked about; a
// Results To File run captures none and keeps everything. An estimated plan runs
// nothing.
func TestDestructiveUnderPlans(t *testing.T) {
	const script = "DELETE FROM t;\nEXPLAIN ANALYZE DELETE FROM u;\nTRUNCATE v"
	a, qp := destructivePanel(t, script)
	a.actualPlanEnabled = true
	qp.Execute()
	msg := a.confirmDialog().Message()
	if strings.Contains(msg, "Line 1:") || !strings.Contains(msg, "Line 2: DELETE u") || !strings.Contains(msg, "Line 3: TRUNCATE v") {
		t.Errorf("with actual plans on asked %q", msg)
	}
	answer(a, 1)
	if msg := a.confirmDialog().Message(); !a.confirmDialog().Visible() || !strings.Contains(msg, "rolled back") {
		t.Errorf("then asked %q, want the actual plan's own question", msg)
	}
	answer(a, 1)

	qp.resultsMode = ResultsModeFile
	qp.Execute()
	if msg := a.confirmDialog().Message(); !strings.Contains(msg, "Line 1: DELETE t") {
		t.Errorf("Results To File asked %q, want the DELETE it keeps", msg)
	}
	answer(a, 0)
	qp.ShowEstimatedPlan()
	if a.confirmDialog().Visible() {
		t.Error("an estimated plan asked")
	}
}

// A selection's lines are the editor's, and only a few statements are named.
func TestDestructiveQuestionNumbersTheSelection(t *testing.T) {
	a, qp := destructivePanel(t, "")
	qp.runQuery(strings.Repeat("DELETE FROM t;\n", 7), query.Origin{Line: 10})
	msg := a.confirmDialog().Message()
	if !strings.Contains(msg, "Line 11: DELETE t") || strings.Contains(msg, "Line 16:") || !strings.Contains(msg, "and 2 more") {
		t.Errorf("question = %q, want lines 11 to 15 and 2 more", msg)
	}
}
