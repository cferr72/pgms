package tui

import (
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/layout"
)

// The status bar's right end is the active editor's caret, and a long message
// is cut short of it rather than run through it.
func TestStatusBarShowsTheCaretPosition(t *testing.T) {
	a, s := newStatusTestApp(t, 100, 25)
	status := func() string {
		a.layoutAll()
		a.draw()
		return strings.TrimRight(s.Row(a.statusRect.Y), " ")
	}
	if got := status(); strings.Contains(got, "Ln ") {
		t.Errorf("no query panel: status %q shows a position", got)
	}

	qp := a.openQueryWithText(nil, "", "")
	qp.editor.SetText("SELECT 1\n界 x")
	a.setStatus("Ready")
	if got := status(); !strings.Contains(got, "Ready") || !strings.HasSuffix(got, "  Ln 1, Col 1") {
		t.Errorf("status %q, want the message and Ln 1, Col 1", got)
	}
	qp.editor.SelectRange(1, 2, 1, 2)
	a.setStatus(strings.Repeat("long ", 40))
	if got := status(); !strings.HasSuffix(got, "…  Ln 2, Col 4") {
		t.Errorf("status %q, want the message cut before Ln 2, Col 4", got)
	}

	s.SetSize(30, 25)
	if got := status(); strings.Contains(got, "Ln ") {
		t.Errorf("30 columns: status %q, want the message only", got)
	}
}

// The status bar names the active query tab's connection beside the last
// message, which a tab change neither replaces nor repeats (gossms 67f8949).
func TestStatusBarFollowsTheActiveQuery(t *testing.T) {
	a, s := newStatusTestApp(t, 140, 25)
	first, second := a.openQueryWithText(nil, "", ""), a.openQueryWithText(nil, "", "")
	third, fourth := a.openQueryWithText(nil, "", ""), a.openQueryWithText(nil, "", "")
	fakeSession(first, query.TxIdle)
	first.profile, first.database = "Reports", "warehouse"
	fakeSession(second, query.TxIdle)
	third.connectingTo, third.connectingDB = "pg18", "app"
	a.connections = []*db.ServerConn{first.conn, second.conn}

	const message = "Query failed: previous error"
	a.setStatus(message)
	for _, tc := range []struct {
		qp   *QueryPanel
		want string
	}{
		{first, "Query: Reports / warehouse"},
		{second, "Query: srv / app"},
		{third, "Query: Connecting to pg18 / app"},
		{fourth, "Query: Not connected"},
	} {
		a.panels.SetActiveIndex(a.panels.FindIndex(func(p layout.Panel) bool { return p == tc.qp }))
		a.layoutAll()
		a.draw()
		got := strings.TrimSpace(s.Row(a.statusRect.Y))
		if want := tc.want + "  |  " + message + "  |  2 servers connected"; !strings.HasPrefix(got, want) {
			t.Errorf("status %q, want it to start with %q", got, want)
		}
	}
	a.panels.SetActiveIndex(a.panels.AddPanel(NewHealthPanel(a, nil, "db")))
	a.draw()
	if got := strings.TrimSpace(s.Row(a.statusRect.Y)); got != message+"  |  2 servers connected" {
		t.Errorf("non-query tab: status %q", got)
	}
}

func TestStatusBarPrioritizesTheMessageWhenSpaceIsTight(t *testing.T) {
	a, s := newStatusTestApp(t, 30, 25)
	qp := a.openQueryWithText(nil, "", "")
	fakeSession(qp, query.TxIdle)
	qp.profile, qp.database = "Reports", "warehouse"
	const failed = "Query failed: division by zero"
	for _, tc := range []struct {
		width         int
		message, want string
	}{
		{32, failed, failed},
		{30, "", "Query: Reports / warehouse"},
		{100, failed, "Query: Reports / warehouse  |  " + failed},
	} {
		s.SetSize(tc.width, 25)
		a.layoutAll()
		a.setStatus(tc.message)
		a.draw()
		if got := strings.TrimSpace(s.Row(a.statusRect.Y)); !strings.HasPrefix(got, tc.want) {
			t.Errorf("%d columns: status %q, want it to start with %q", tc.width, got, tc.want)
		}
	}
}
