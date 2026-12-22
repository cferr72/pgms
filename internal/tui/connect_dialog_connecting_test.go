package tui

import (
	"context"
	"testing"

	"github.com/gdamore/tcell/v3"
)

// Ported from gossms's connect_dialog_connecting_test.go at ebedb8c.

// connectingDialog is a shown ConnectDialog put into the state a pressed
// Connect leaves it in, without dialling anything: startConnect's own dial is
// what the state exists for, and no test may reach a server.
func connectingDialog(t *testing.T) *ConnectDialog {
	t.Helper()
	_, d := newConnectApp(t)
	d.Show()
	d.fHost.SetValue("srv")
	d.connecting = true
	d.ButtonGroup().SetFocusedID(connectBtnCancel)
	return d
}

func typeKey(d *ConnectDialog, r string) {
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
}

// An attempt in flight owns the dialog: the fields it is connecting with
// must not change under it, and Tab must not walk focus into a control that
// is drawn disabled.
func TestConnectingDisablesEveryControlButCancel(t *testing.T) {
	d := connectingDialog(t)
	idx := d.focusIdx

	typeKey(d, "x")
	if got := d.fHost.Value(); got != "srv" {
		t.Fatalf("host field = %q after typing during a connect attempt, want it unchanged (%q)", got, "srv")
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	if d.focusIdx != idx {
		t.Fatalf("focus moved to index %d on Tab during a connect attempt, want it pinned to %d", d.focusIdx, idx)
	}
	if d.ButtonGroup().FocusedID() != connectBtnCancel {
		t.Fatalf("button focus = %s during a connect attempt, want %s (Cancel)",
			d.ButtonGroup().FocusedID(), connectBtnCancel)
	}
	if d.FocusedClipboardTarget() != nil {
		t.Error("a field answers Copy/Paste mid-attempt")
	}
}

// Cancel closes the dialog and drops the attempt — connectAttempt going nil
// is what makes the dial's callback answer "not wanted" — and aborts the dial
// itself, so it does not run on to its timeout behind a closed dialog.
func TestEscapeCancelsAnAttemptInFlight(t *testing.T) {
	d := connectingDialog(t)
	d.connectAttempt = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	d.connectCancel = cancel

	d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if d.Visible() {
		t.Fatal("the dialog is still visible after Escape during a connect attempt, want it closed")
	}
	if d.connecting || d.connectAttempt != nil {
		t.Fatal("the attempt was not abandoned on Cancel — its callback would still act on the dialog")
	}
	if ctx.Err() == nil {
		t.Fatal("the dial's context is still live after Cancel — the attempt runs on to its timeout")
	}
}

// A failed attempt leaves the dialog open with the fields as typed, and
// editable again.
func TestFailedAttemptLeavesTheDialogOpen(t *testing.T) {
	d := connectingDialog(t)
	d.connectAttempt = make(chan struct{})
	d.focusWidget(d.fHost)

	// What connectServer's done callback does on a failure.
	d.stopConnecting()
	d.ButtonGroup().SetFocusedID(connectBtnConnect)

	if !d.Visible() {
		t.Fatal("the dialog closed on a failed attempt, want it left open with the typed values")
	}
	if d.connecting {
		t.Fatal("still in the connecting state after the attempt resolved — the spinner would never stop")
	}
	d.fHost.SetValue("srv")
	typeKey(d, "x")
	if got := d.fHost.Value(); got != "srvx" {
		t.Fatalf("host field = %q after typing once the attempt failed, want the field editable again", got)
	}
}

// An attempt moves the button focus to Cancel for its duration; one that is
// cancelled (or succeeds) closes the dialog with it still there. Reopened,
// Enter must reach Connect again.
func TestReopenedDialogEnterConnectsAgain(t *testing.T) {
	d := connectingDialog(t)
	d.connectAttempt = make(chan struct{})
	d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))

	d.Show()
	if d.ButtonGroup().FocusedID() != connectBtnConnect {
		t.Fatalf("button focus = %s on a reopened dialog, want %s (Connect)",
			d.ButtonGroup().FocusedID(), connectBtnConnect)
	}
	d.Hide()
}
