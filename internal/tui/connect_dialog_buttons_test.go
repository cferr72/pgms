package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/tuikittest"
	"github.com/radix29/tuikit/widgets"
)

// Ported from gossms's connect_dialog_buttons_test.go at ebedb8c, over
// libpq's fields.

// drawnFieldText reads back the text a field actually painted into its box —
// what the user sees, as opposed to what Value() reports.
func drawnFieldText(f *widgets.InputField) string {
	s := tuikittest.NewScreen(200, 50)
	f.Draw(s)
	var b strings.Builder
	for x := f.InputX() + 1; x < f.InputX()+1+f.Width(); x++ {
		if r := s.RuneAt(x, f.Bounds().Y); r != 0 {
			b.WriteRune(r)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// twoPaneConnectDialog opens the dialog on a terminal wide enough for the
// History pane, with saved connections for it to list, drawn once.
func twoPaneConnectDialog(t *testing.T, saved ...config.Connection) *ConnectDialog {
	t.Helper()
	a, d := newConnectApp(t, saved...)
	d.Show()
	d.Draw(a.screen)
	if !d.twoPane {
		t.Fatal("a 140-column terminal did not get the History pane")
	}
	t.Cleanup(d.Hide)
	return d
}

// New clears the right pane back to the dialog's opening defaults, and
// leaves History alone: the saved connections are not what it clears.
func TestConnectNewClearsTheFormAndKeepsHistory(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "srv", Port: 5433, Database: "app", User: "u", Password: "p",
			RememberPassword: true, SSLRootCert: "/ca.pem"},
	)
	d.fExtraProps.SetText("search_path=app")
	d.setSSLMode(pgmo.SSLModeRequire)
	d.setService("pg18")

	d.ButtonGroup().Run(connectBtnNew)

	for name, got := range map[string]string{
		"Host":              d.fHost.Value(),
		"Port":              d.fPort.Value(),
		"Database":          d.fDatabase.Value(),
		"User Name":         d.fUser.Value(),
		"Password":          d.fPassword.Value(),
		"Root Certificate":  d.fRootCert.Value(),
		"Custom Properties": d.fExtraProps.Text(),
		"Service":           d.service(),
		"SSL Mode":          string(d.sslMode()),
	} {
		if got != "" {
			t.Errorf("%s = %q after New, want empty", name, got)
		}
	}
	if d.cbRemember.Checked() {
		t.Error("Remember Password stayed ticked after New")
	}
	if d.usingEntra() {
		t.Error("Authentication left on Entra after New")
	}
	if d.focusedWidget() != focusable(d.fHost) {
		t.Errorf("New focused %T, want Host", d.focusedWidget())
	}
	if len(d.historyConns) != 1 {
		t.Errorf("New changed History: %d rows, want 1", len(d.historyConns))
	}
	// An emptied form is what Show reads to pre-fill, so a reset dialog
	// reopens on the most recent connection rather than staying blank.
	d.Hide()
	d.Show()
	if d.fHost.Value() != "srv" {
		t.Errorf("reopening after New left Host %q, want the most recent connection", d.fHost.Value())
	}
}

// Delete asks before removing, and No leaves the saved connections alone.
func TestConnectDeleteAsksFirst(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "keep", User: "u"},
		config.Connection{Host: "drop", User: "u"},
	)
	d.ButtonGroup().Run(connectBtnDelete)
	if !d.app.confirmDialog().Visible() {
		t.Fatal("Delete removed the connection without asking")
	}
	// Enter on the opening focus answers No, and so does Escape.
	answerConfirm(t, d.app, false)
	if len(d.app.cfg.Connections) != 2 {
		t.Fatalf("Enter on the opening question deleted: %d connections left, want 2", len(d.app.cfg.Connections))
	}
	d.ButtonGroup().Run(connectBtnDelete)
	d.app.confirmDialog().HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if len(d.app.cfg.Connections) != 2 {
		t.Fatalf("answering No deleted anyway: %d connections left, want 2", len(d.app.cfg.Connections))
	}

	d.ButtonGroup().Run(connectBtnDelete)
	answerDelete(t, d.app, false)

	if len(d.app.cfg.Connections) != 1 || d.app.cfg.Connections[0].Host != "keep" {
		t.Fatalf("after Yes the saved connections are %+v, want only \"keep\"", d.app.cfg.Connections)
	}
	// The pane and the form both follow: the deleted row was the selected one.
	if len(d.historyConns) != 1 || d.historyConns[0].Host != "keep" {
		t.Errorf("History still lists %+v", d.historyConns)
	}
	if d.fHost.Value() != "keep" {
		t.Errorf("right pane shows %q after the delete, want the row that took its place", d.fHost.Value())
	}
	waitForSaves(t, d.app)
}

// Deleting the last saved connection empties the form rather than leaving it
// showing a connection that no longer exists.
func TestConnectDeleteOfTheLastRowClearsTheForm(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "only", User: "u"})
	d.ButtonGroup().Run(connectBtnDelete)
	answerDelete(t, d.app, false)

	if len(d.historyConns) != 0 {
		t.Fatalf("History still holds %d rows", len(d.historyConns))
	}
	if d.fHost.Value() != "" {
		t.Errorf("Host = %q after deleting the last connection, want empty", d.fHost.Value())
	}
	if d.history.Selected() >= 0 {
		t.Errorf("History selection = %d on an empty list, want -1", d.history.Selected())
	}
	if d.ButtonGroup().Enabled(connectBtnDelete) || d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Error("Delete or Profile... is still live with nothing left to act on")
	}
	waitForSaves(t, d.app)
}

// A gated button refuses to act — otherwise a greyed button quietly works
// anyway, which is worse than a dead one. Connect is never gated on the
// fields: libpq's defaults are a connection.
func TestConnectGatedButtonsDoNothing(t *testing.T) {
	d := twoPaneConnectDialog(t)
	if !d.ButtonGroup().Enabled(connectBtnConnect) {
		t.Fatal("Connect is gated on an empty form")
	}
	d.ButtonGroup().Run(connectBtnDelete)
	if d.app.confirmDialog().Visible() {
		t.Error("Delete asked about a connection that isn't there")
	}
	d.ButtonGroup().Run(connectBtnProfile)
	if d.app.profileDialog().Visible() {
		t.Error("Profile... opened with no History row")
	}
}

// The button row is the Tab stop past either end of the ring, crossed with
// Left/Right.
func TestConnectTabReachesTheButtonRow(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv1", User: "u"})
	key := func(k tcell.Key) { d.HandleKey(tcell.NewEventKey(k, "", tcell.ModNone)) }

	// Backtab from History, the ring's first stop.
	if d.focusedWidget() != focusable(d.history) {
		t.Fatal("setup: the dialog did not open on History")
	}
	key(tcell.KeyBacktab)
	if !d.onButtons() || d.ButtonGroup().FocusedID() != connectBtnConnect {
		t.Fatalf("Backtab from History: onButtons=%v button=%s, want the row on Connect", d.onButtons(), d.ButtonGroup().FocusedID())
	}
	if d.FocusedClipboardTarget() != nil {
		t.Error("a field still answers Copy/Paste while the buttons have focus")
	}
	host := d.fHost.Value()
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "x", tcell.ModNone))
	if d.fHost.Value() != host {
		t.Error("a letter typed on the button row edited a field")
	}

	seen := map[widgets.ButtonID]bool{d.ButtonGroup().FocusedID(): true}
	for range d.ButtonGroup().Len() {
		key(tcell.KeyLeft)
		seen[d.ButtonGroup().FocusedID()] = true
	}
	if d.ButtonGroup().FocusedID() != connectBtnDelete {
		t.Errorf("Left stopped on button %s, want Delete at the left end", d.ButtonGroup().FocusedID())
	}
	for range d.ButtonGroup().Len() {
		key(tcell.KeyRight)
		seen[d.ButtonGroup().FocusedID()] = true
	}
	if d.ButtonGroup().FocusedID() != connectBtnCancel || len(seen) != d.ButtonGroup().Len() {
		t.Errorf("Right ended on %s having reached %d of %d buttons", d.ButtonGroup().FocusedID(), len(seen), d.ButtonGroup().Len())
	}

	// Tab off the row lands on the ring's first stop, with Connect — what Enter
	// in a field fires — highlighted again.
	key(tcell.KeyTab)
	if d.onButtons() || d.focusedWidget() != focusable(d.history) || d.ButtonGroup().FocusedID() != connectBtnConnect {
		t.Errorf("Tab off the row: onButtons=%v focused=%T button=%s", d.onButtons(), d.focusedWidget(), d.ButtonGroup().FocusedID())
	}

	// F1 does not move the highlight.
	key(tcell.KeyF1)
	if d.ButtonGroup().FocusedID() != connectBtnConnect || d.onButtons() {
		t.Errorf("F1 moved the button focus to %s", d.ButtonGroup().FocusedID())
	}
}

// Moving inside the form puts Enter back on Connect, never on a destructive
// button the row was left on.
func TestConnectInnerFormNavigationRestoresDefaultButton(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "saved", User: "fixture"})
	d.setFocus(len(d.focusable))
	for range d.ButtonGroup().Len() {
		d.HandleKey(tcell.NewEventKey(tcell.KeyLeft, "", 0))
	}
	if d.ButtonGroup().FocusedID() != connectBtnDelete {
		t.Fatal("fixture did not select Delete on the button row")
	}
	x, y := d.fHost.InputX()+1, d.fHost.Bounds().Y
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", 0))
	if d.focusedWidget() != focusable(d.fPort) || d.ButtonGroup().FocusedID() != connectBtnConnect {
		t.Fatalf("after Tab from Host: focus %T, button %s", d.focusedWidget(), d.ButtonGroup().FocusedID())
	}
}

// Left/Right step over a gated button, so the highlight never rests on one
// Enter would refuse.
func TestConnectButtonRowSkipsGatedButtons(t *testing.T) {
	d := twoPaneConnectDialog(t) // no history: Delete and Profile... are gated
	if d.ButtonGroup().Enabled(connectBtnDelete) {
		t.Fatal("setup: Delete is live with nothing to delete")
	}
	d.setFocus(0)
	d.moveFocus(-1) // back past the first stop is the row
	if !d.onButtons() {
		t.Fatal("Backtab from the first stop did not reach the button row")
	}
	d.ButtonGroup().SetFocusedID(connectBtnNew)
	d.HandleKey(tcell.NewEventKey(tcell.KeyLeft, "", tcell.ModNone))
	if d.ButtonGroup().FocusedID() != connectBtnNew {
		t.Errorf("Left from New moved to %s, onto a gated button", d.ButtonGroup().FocusedID())
	}
}

// The highlighted History row and the right pane must agree on a reopened
// dialog: the list survives Hide, and a connection made in between renumbers
// every row.
func TestConnectHistoryHighlightFollowsTheForm(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "oldest", User: "u"},
		config.Connection{Host: "middle", User: "u"},
		config.Connection{Host: "newest", User: "u"},
	)
	// Row 2 is "oldest"; pick it, then reopen with the form still on it.
	d.history.SetSelected(2)
	d.applyHistory(2)
	d.Hide()
	d.Show()
	if got := d.history.Selected(); got != 2 {
		t.Errorf("History highlight = row %d, want the row the form shows (2)", got)
	}
	if d.fHost.Value() != "oldest" {
		t.Errorf("right pane = %q, want oldest", d.fHost.Value())
	}
}

// A connection picked from History is identified by the head of its host
// name, so the pre-filled fields read from their first column — SetValue alone
// leaves a value longer than the box showing its tail.
func TestConnectPreFillReadsFromTheStart(t *testing.T) {
	long := "a-very-long-host-name.lab.example.com.internal"
	d := twoPaneConnectDialog(t, config.Connection{Host: long, User: "u", Database: "app"})
	if got := drawnFieldText(d.fHost); got == "" || !strings.HasPrefix(long, got) {
		t.Errorf("Host shows %q, want the start of %q", got, long)
	}
	if d.fHost.Value() != long {
		t.Errorf("Host value = %q, want %q", d.fHost.Value(), long)
	}
}
