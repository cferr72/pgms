package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

func typeProfileName(d *ProfileDialog, s string) {
	for _, r := range s {
		d.HandleKey(tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone))
	}
}

func TestProfileAllowBindingAppliesOfferedIdentityAndCancelsDraft(t *testing.T) {
	d := withScreen(NewProfileDialog(), tuikittest.NewScreen(100, 30))
	var accepted []config.AllowClass
	show := func() {
		d.ShowProfile(config.Connection{Host: "s", Profile: "dev", MaxAllow: config.AllowRead},
			func(_ string, allow config.AllowClass) error {
				accepted = append(accepted, allow)
				return nil
			})
	}
	d.allowChoice.SetValues([]config.AllowClass{config.AllowAdmin, config.AllowRead})
	show()
	if d.allow() != config.AllowRead {
		t.Fatal("profile prefill selected an index from AllAllowClasses rather than the offered value")
	}
	d.HandleKey(key(tcell.KeyTab))
	d.HandleKey(key(tcell.KeyF4))
	d.HandleKey(key(tcell.KeyUp))
	if !d.ddAllow.OverlayActive() || d.allow() != config.AllowAdmin || len(accepted) != 0 {
		t.Fatal("allow browsing committed the draft or used the wrong option identity")
	}
	d.HandleKey(key(tcell.KeyEscape))
	d.HandleKey(key(tcell.KeyEscape))
	show()
	if d.allow() != config.AllowRead || len(accepted) != 0 {
		t.Fatal("cancelled allow draft leaked into the next showing")
	}
	d.allowChoice.Select(config.AllowAdmin)
	d.HandleKey(key(tcell.KeyEnter))
	if len(accepted) != 1 || accepted[0] != config.AllowAdmin || d.Visible() {
		t.Fatal("OK did not deliver the typed draft ceiling")
	}
}

// showProfileRoot gives Object Explorer a root connected as conn, with its
// Tables folder's (cached) details in the Details pane.
func showProfileRoot(a *App, conn config.Connection) (*DetailBrowser, *explorerNode, *detailResult) {
	sc := &dbconn.ServerConn{Opts: conn}
	a.connections = append(a.connections, sc)
	root := &explorerNode{label: sc.Label(), data: nodeData{Type: NodeServer, conn: sc}}
	node := &explorerNode{label: "Tables", explorerItem: explorerItem{Parent: root}, data: nodeData{Type: NodeTables}}
	result := &detailResult{cols: []string{"Name"}}
	a.detailBrowser.cache[root], a.detailBrowser.cache[node] = result, result
	a.explorer.tree.AddRoot(root)
	a.detailBrowser.ShowNodeDetails(a, node)
	return a.detailBrowser, node, result
}

// explorerShows reports whether Object Explorer paints text.
func explorerShows(a *App, text string) bool {
	a.explorer.Draw(a.screen)
	_, _, ok := a.screen.(frameScreen).Find(text)
	return ok
}

// openProfile selects History row i and presses Profile....
func openProfile(t *testing.T, d *ConnectDialog, i int) *ProfileDialog {
	t.Helper()
	d.history.SetSelected(i)
	d.applyHistory(i)
	d.ButtonGroup().SetFocusedID(connectBtnProfile)
	d.ButtonGroup().RunFocused()
	pd := d.app.profileDialog()
	if !pd.Visible() {
		t.Fatal("Profile... did not open the Profile dialog")
	}
	return pd
}

func TestConnectProfileNamesTheSelectedConnection(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "older", User: "u"},
		config.Connection{Host: "newer", User: "u"},
	)
	db, _, _ := showProfileRoot(d.app, config.Connection{Host: "older", User: "u"})
	// Row 1 is "older" (History is most recent first): not the first row, so a
	// dialog ignoring the selection fails.
	pd := openProfile(t, d, 1)
	if pd.connection.Text() != "older u" || pd.fName.Value() != "" || pd.allow() != config.AllowAdmin {
		t.Fatalf("dialog opened on %q, name %q, allow %q", pd.connection.Text(), pd.fName.Value(), pd.allow())
	}
	typeProfileName(pd, "dev")
	// F4 opens the list, as in the Connect dialog; Enter there picks the item
	// rather than pressing OK. Enter on the closed dropdown opens it again (the
	// widget gets Enter first: dialogs.FieldRingKey), so OK is pressed from the
	// name field.
	pd.HandleKey(key(tcell.KeyTab))
	pd.HandleKey(key(tcell.KeyF4))
	for range 3 {
		pd.HandleKey(key(tcell.KeyUp))
	}
	pd.HandleKey(key(tcell.KeyEnter))
	if !pd.Visible() || pd.allow() != config.AllowRead {
		t.Fatalf("Enter on the open list: visible %v, allow %q", pd.Visible(), pd.allow())
	}
	pd.HandleKey(key(tcell.KeyEnter))
	if !pd.Visible() || !pd.ddAllow.OverlayActive() {
		t.Fatalf("Enter on the closed dropdown: visible %v, list open %v", pd.Visible(), pd.ddAllow.OverlayActive())
	}
	pd.HandleKey(key(tcell.KeyEscape))
	pd.HandleKey(key(tcell.KeyBacktab))
	pd.HandleKey(key(tcell.KeyEnter))
	if pd.Visible() {
		t.Fatalf("OK left the dialog open: %q", pd.status.Text())
	}

	got, err := d.app.cfg.ProfileByName("dev")
	if err != nil || got.Host != "older" {
		t.Fatalf("ProfileByName(dev) = %+v, %v", got, err)
	}
	if got.MaxAllow != config.AllowRead {
		t.Errorf("ceiling %q, want read", got.MaxAllow)
	}
	if !explorerShows(d.app, "dev (older (u))") {
		t.Error("the Object Explorer root does not show the new profile name")
	}
	if db.title != "dev — Tables" {
		t.Errorf("Details caption = %q, want the new profile name", db.title)
	}
	// History shows the name first and keeps the highlight on the entry.
	if i := d.history.Selected(); d.historyConns[i].Host != "older" {
		t.Errorf("highlight moved to %q", d.historyConns[i].Host)
	}
	if label := matchLabel(d.historyConns[d.history.Selected()]); label != "[dev] older u" {
		t.Errorf("History label %q", label)
	}
	// Saved to disk: a fresh Load sees it.
	savesInFlight.Wait()
	if p, err := config.Load().ProfileByName("dev"); err != nil || p.Host != "older" {
		t.Errorf("not saved: %+v, %v", p, err)
	}
}

// Deleting a saved connection takes its profile name off the Object Explorer
// root it is connected as and off the Details caption.
func TestConnectDeleteProfileRetitlesWithoutReload(t *testing.T) {
	conn := config.Connection{Host: "pg.example.com", User: "u"}
	d := twoPaneConnectDialog(t, conn)
	if err := d.app.cfg.SetProfile(conn.GeneratedName(), "Daily", config.AllowRead); err != nil {
		t.Fatal(err)
	}
	d.reloadHistory()
	db, node, result := showProfileRoot(d.app, conn)
	if db.title != "Daily — Tables" {
		t.Fatalf("setup: Details caption = %q", db.title)
	}
	if !explorerShows(d.app, "Daily (pg.example.com (u))") {
		t.Fatal("setup: the root does not show its profile name")
	}
	d.history.SetSelected(0)
	d.deleteSelectedHistory()
	answerDelete(t, d.app, false)
	if explorerShows(d.app, "Daily") || !explorerShows(d.app, "pg.example.com (u)") {
		t.Error("the root still shows the deleted connection's profile name")
	}
	if db.title != "pg.example.com — Tables" {
		t.Errorf("Details caption after the delete = %q, want the address", db.title)
	}
	if db.cache[node] != result || db.currentNode != node {
		t.Error("deleting a profile reloaded the shown details; it must only retitle them")
	}
}

func TestConnectProfileRefusesBadAndDuplicateNames(t *testing.T) {
	a := config.Connection{Host: "a", User: "u"}
	d := twoPaneConnectDialog(t, a, config.Connection{Host: "b", User: "u"})
	if err := d.app.cfg.SetProfile(a.GeneratedName(), "dev", config.AllowRead); err != nil {
		t.Fatal(err)
	}
	d.reloadHistory()
	pd := openProfile(t, d, 0) // "b"
	for _, name := range []string{"DEV", "-x", "a b"} {
		pd.fName.SetValue(name)
		pd.HandleKey(key(tcell.KeyEnter))
		if !pd.Visible() || pd.status.Text() == "" {
			t.Errorf("%q: closed %v, status %q — want it refused in place", name, !pd.Visible(), pd.status.Text())
		}
	}
	if p, _ := d.app.cfg.ProfileByName("dev"); p.Host != "a" {
		t.Errorf("dev moved to %q", p.Host)
	}
	// Escape cancels with nothing applied.
	pd.HandleKey(key(tcell.KeyEscape))
	if pd.Visible() {
		t.Error("Escape left the dialog open")
	}
}

// Clearing the name turns the entry back into a plain recent connection.
func TestConnectProfileClears(t *testing.T) {
	a := config.Connection{Host: "a", User: "u"}
	d := twoPaneConnectDialog(t, a)
	if err := d.app.cfg.SetProfile(a.GeneratedName(), "dev", config.AllowWrite); err != nil {
		t.Fatal(err)
	}
	d.reloadHistory()
	pd := openProfile(t, d, 0)
	if pd.fName.Value() != "dev" || pd.allow() != config.AllowWrite {
		t.Fatalf("pre-fill %q/%q, want dev/write", pd.fName.Value(), pd.allow())
	}
	pd.fName.SetValue("")
	pd.HandleKey(key(tcell.KeyEnter))
	if c := d.app.cfg.Connections[0]; c.Profile != "" || c.MaxAllow != "" {
		t.Errorf("after clearing: %q/%q", c.Profile, c.MaxAllow)
	}
	if label := matchLabel(d.historyConns[0]); label != "a u" {
		t.Errorf("label %q", label)
	}
}

func TestConnectProfileIsGatedWithoutASelection(t *testing.T) {
	d := twoPaneConnectDialog(t)
	if d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Fatal("Profile... is live with no History row")
	}
	d.ButtonGroup().SetFocusedID(connectBtnProfile)
	d.ButtonGroup().RunFocused()
	if d.app.profileDialog().Visible() {
		t.Error("a gated Profile... opened the dialog")
	}
}

// The button row is reachable by Tab, past either end of the ring.
func TestProfileDialogButtonRowByKeyboard(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "a", User: "u"})
	pd := openProfile(t, d, 0)
	typeProfileName(pd, "x")
	pd.HandleKey(key(tcell.KeyTab))
	pd.HandleKey(key(tcell.KeyTab))
	if !pd.ButtonsFocused() || pd.FocusedButton() != 0 {
		t.Fatalf("two Tabs: onButtons %v btn %d, want OK", pd.ButtonsFocused(), pd.FocusedButton())
	}
	pd.HandleKey(key(tcell.KeyRight))
	pd.HandleKey(key(tcell.KeyEnter)) // Cancel
	if pd.Visible() || d.app.cfg.Connections[0].Profile != "" {
		t.Errorf("Cancel: visible %v, profile %q", pd.Visible(), d.app.cfg.Connections[0].Profile)
	}
}

// The Profile dialog takes text, so it hosts the clipboard; on a button it
// answers an explicit nil.
func TestProfileDialogClipboardTarget(t *testing.T) {
	pd := NewProfileDialog()
	pd.ShowProfile(config.Connection{Host: "a"}, nil)
	if pd.FocusedClipboardTarget() == nil {
		t.Error("no clipboard target on the name field")
	}
	pd.HandleKey(key(tcell.KeyBacktab))
	if pd.FocusedClipboardTarget() != nil {
		t.Error("a clipboard target on the button row")
	}
}

// showProfileOnScreen opens a Profile dialog drawn once on a screen, so its
// widgets have their bounds, and counts the accepts.
func showProfileOnScreen(t *testing.T) (*ProfileDialog, *tuikittest.Screen, *int) {
	t.Helper()
	pd := NewProfileDialog()
	scr := tuikittest.NewScreen(100, 40)
	pd.SetScreen(scr)
	accepts := 0
	pd.ShowProfile(config.Connection{Host: "a"}, func(string, config.AllowClass) error {
		accepts++
		return nil
	})
	pd.Draw(scr)
	return pd, scr, &accepts
}

func mouseAt(d interface{ HandleMouse(*tcell.EventMouse) bool }, x, y int, b tcell.ButtonMask) bool {
	return d.HandleMouse(tcell.NewEventMouse(x, y, b, tcell.ModNone))
}

// A click on Allowed Operations opens its list and leaves it open. The click
// opened it and then focused the drop-down, and focusing blurred every entry
// first, the target too: DropDown.Focus(false) closed the list again.
func TestProfileDialogClickOpensTheAllowedOperationsList(t *testing.T) {
	pd, _, _ := showProfileOnScreen(t)
	b := pd.ddAllow.Bounds()
	mouseAt(pd, b.Right()-2, b.Y, tcell.Button1)
	mouseAt(pd, b.Right()-2, b.Y, tcell.ButtonNone)
	if !pd.ddAllow.OverlayActive() {
		t.Fatal("a click on the drop-down did not leave its list open")
	}
	if !pd.ddAllow.Focused() || pd.fName.Focused() {
		t.Error("the click did not focus the drop-down")
	}
}

// The list owns its press through release, even when dragged onto OK.
func TestProfileDialogDragFromAListPickDoesNotPressOK(t *testing.T) {
	pd, scr, accepts := showProfileOnScreen(t)
	b := pd.ddAllow.Bounds()
	mouseAt(pd, b.Right()-2, b.Y, tcell.Button1)
	mouseAt(pd, b.Right()-2, b.Y, tcell.ButtonNone)
	pd.Draw(scr)
	mouseAt(pd, b.Right()-3, b.Y+1, tcell.Button1) // the first item
	if pd.ddAllow.OverlayActive() {
		t.Fatal("the pick did not land — test premise is wrong")
	}
	okX, by := pd.ButtonRowStartX(profileButtons)+2, pd.ButtonRowY()
	mouseAt(pd, okX, by, tcell.Button1)
	if *accepts != 0 || !pd.Visible() {
		t.Fatal("a drag from a list pick pressed OK")
	}
	mouseAt(pd, okX, by, tcell.ButtonNone)
	typeProfileName(pd, "x")
	mouseAt(pd, okX, by, tcell.Button1)
	if *accepts != 1 {
		t.Error("a fresh click on OK did not accept — the test's button position is wrong")
	}
}

func TestProfileDialogDragOutOfTheNameFieldDoesNotPressOK(t *testing.T) {
	pd, _, accepts := showProfileOnScreen(t)
	typeProfileName(pd, "prod")
	r, by := pd.Rect(), pd.ButtonRowY()
	if got := dragOutOf(t, pd, pd.fName, r.Right()-2, by); got != "prod" {
		t.Errorf("selected %q, want %q — the selection froze when the drag left the field", got, "prod")
	}
	for mx := r.X; mx < r.Right(); mx++ {
		mouseAt(pd, mx, by, tcell.Button1)
	}
	if *accepts != 0 || !pd.Visible() {
		t.Error("a selection drag across the button row pressed a button")
	}
}

func TestProfileDialogKeepsTheWheelInsideTheModal(t *testing.T) {
	pd, _, _ := showProfileOnScreen(t)
	b := pd.fName.Bounds()
	if !mouseAt(pd, b.X+1, b.Y, tcell.WheelDown) {
		t.Error("a wheel tick inside the form leaked to the host")
	}
	if !mouseAt(pd, 0, 0, tcell.WheelDown) {
		t.Error("a wheel tick outside the modal box leaked")
	}
}

func TestProfileDialogClearsRefusalOnEveryNameEdit(t *testing.T) {
	for _, edit := range []string{"key", "cut", "paste"} {
		t.Run(edit, func(t *testing.T) {
			pd := withScreen(NewProfileDialog(), tuikittest.NewScreen(100, 40))
			pd.ShowProfile(config.Connection{Host: "a", Profile: "dev"}, func(string, config.AllowClass) error {
				return errors.New("refused")
			})
			pd.HandleKey(key(tcell.KeyEnter))
			if !pd.Visible() || pd.status.Text() == "" {
				t.Fatal("fixture did not refuse the name")
			}
			target := pd.FocusedClipboardTarget()
			if target != pd.fName {
				t.Fatal("name field lost focus on refusal")
			}
			target.SelectAll()
			switch edit {
			case "key":
				typeProfileName(pd, "new")
			case "cut":
				target.Cut()
			case "paste":
				target.Paste("new")
			}
			if pd.status.Text() != "" || pd.fName.Value() == "dev" {
				t.Fatal("editing the name left a stale refusal")
			}
		})
	}
}

func TestProfileDialogNativeRowsRetainLayoutAndLiveErrorStyle(t *testing.T) {
	pd, scr, _ := showProfileOnScreen(t)
	inner := pd.InnerRect()
	if name, allow := pd.fName.Bounds(), pd.ddAllow.Bounds(); name.X != inner.X+1 ||
		name.Y != inner.Y+3 || allow.X != name.X || allow.Y != name.Y+1 {
		t.Fatalf("field positions changed: name=%+v allow=%+v", name, allow)
	}
	if !strings.Contains(scr.Row(inner.Y+6), "pgms profile test <name>") ||
		!strings.Contains(scr.Row(inner.Y+7), "An empty name") {
		t.Fatal("native form lost the profile guidance")
	}
	pd.fName.SetValue("-invalid")
	pd.HandleKey(key(tcell.KeyEnter))
	palette := *theme.Active()
	defer theme.SetPalette(palette)
	for _, p := range []theme.Palette{theme.Default, theme.MCRetro, theme.Light} {
		theme.SetPalette(p)
		pd.Draw(scr)
		x, y, ok := scr.Find(pd.status.Text())
		if !ok || y != pd.ButtonRowY()-3 {
			t.Fatal("native form lost or moved the validation error")
		}
		if scr.StyleAt(x, y).GetForeground() != theme.Active().DialogError {
			t.Fatal("validation error did not follow the live palette")
		}
	}
}

func TestProfileDialogRetiresNameDragOnResizeAndHidesClipboard(t *testing.T) {
	pd, scr, accepts := showProfileOnScreen(t)
	typeProfileName(pd, "prod")
	b := pd.fName.Bounds()
	mouseAt(pd, pd.fName.InputX()+1, b.Y, tcell.Button1)
	scr.SetSize(60, 18)
	pd.Relayout()
	pd.Draw(scr)
	x, y := pd.ButtonRowStartX(profileButtons)+2, pd.ButtonRowY()
	mouseAt(pd, x, y, tcell.Button1)
	if *accepts != 0 || !pd.Visible() {
		t.Fatal("resized field drag activated OK")
	}
	mouseAt(pd, x, y, tcell.ButtonNone)
	mouseAt(pd, x, y, tcell.Button1)
	if *accepts != 1 || pd.Visible() {
		t.Fatal("fresh press after resize did not accept")
	}
	if pd.FocusedClipboardTarget() != nil ||
		pd.FocusClipboardTargetAt(pd.fName.InputX()+1, pd.fName.Bounds().Y) {
		t.Fatal("hidden profile retained a clipboard target")
	}
}

// A refusal wrapped to two lines fits without scrolling the connection off.
func TestProfileDialogWrappedRefusalKeepsTheConnectionVisible(t *testing.T) {
	pd, scr, _ := showProfileOnScreen(t)
	pd.fName.SetValue("a b")
	pd.HandleKey(key(tcell.KeyEnter))
	pd.Draw(scr)
	inner := pd.InnerRect()
	if h := pd.status.Height(inner.W - 2); h != 2 {
		t.Fatalf("the refusal takes %d lines — test premise is wrong", h)
	}
	if !strings.Contains(scr.Row(inner.Y+1), pd.connection.Text()) || pd.fName.Bounds().Y != inner.Y+3 {
		t.Error("a two-line refusal scrolled the form")
	}
}

// New then Profile... names the connection being typed, never the saved one
// that was highlighted: it once renamed that one (gossms d6ec21d: localhost's
// profile became the name meant for 127.0.0.1). The name is saved with the
// connection once it succeeds, and choosing a saved row leaves New.
func TestConnectProfileAfterNewNamesTheNewConnection(t *testing.T) {
	scratchConfigHome(t)
	d := twoPaneConnectDialog(t, config.Connection{Host: "localhost", User: "app"})
	if err := d.app.cfg.SetProfile(d.historyConns[0].GeneratedName(), "Local", config.AllowAdmin); err != nil {
		t.Fatal(err)
	}
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("127.0.0.1")
	d.fUser.SetValue("app")
	d.ButtonGroup().Run(connectBtnProfile)
	pd := d.app.profileDialog()
	if pd.connection.Text() != "127.0.0.1 app" || pd.fName.Value() != "" {
		t.Fatalf("Profile... opened on %q named %q, want the new connection, unnamed", pd.connection.Text(), pd.fName.Value())
	}
	typeProfileName(pd, "local")
	pd.HandleKey(key(tcell.KeyEnter))
	if !pd.Visible() || !strings.Contains(pd.status.Text(), "already used") {
		t.Fatalf("a name the saved connection has was taken: visible %v, %q", pd.Visible(), pd.status.Text())
	}
	pd.fName.SetValue("Loopback")
	pd.HandleKey(key(tcell.KeyEnter))
	if pd.Visible() || !d.newRow(d.history.Selected()) {
		t.Fatalf("OK: visible %v, selected row %d", pd.Visible(), d.history.Selected())
	}
	if l := d.historyItems[0]; l != "[Loopback]" {
		t.Errorf("[NEW] row reads %q, want the profile name alone", l)
	}
	opts, _ := d.connectOptions()
	d.newAttemptFailed(opts) // what a failed Connect reports
	if l := d.historyItems[0]; l != "[Loopback] 127.0.0.1 app" || !d.isNew {
		t.Errorf("after a failed Connect the row reads %q (isNew %v), want the name then the connection", l, d.isNew)
	}
	if c := d.app.cfg.Connections[0]; c.Profile != "Local" {
		t.Fatalf("the saved connection was renamed to %q", c.Profile)
	}
	d.app.rememberConnection(opts) // what a successful Connect saves
	if got, err := d.app.cfg.ProfileByName("Loopback"); err != nil || got.Host != "127.0.0.1" {
		t.Fatalf("ProfileByName(Loopback) = %+v, %v", got, err)
	}
	if got, err := d.app.cfg.ProfileByName("Local"); err != nil || got.Host != "localhost" {
		t.Fatalf("ProfileByName(Local) = %+v, %v", got, err)
	}

	d.reloadHistory()
	d.history.SetSelected(2)
	d.applyHistory(2)
	if d.isNew || d.fHost.Value() != "localhost" || d.historyConns[d.history.Selected()].Profile != "Local" {
		t.Fatalf("choosing a saved row: isNew %v, form %q, highlight %+v", d.isNew, d.fHost.Value(), d.historyConns[d.history.Selected()])
	}
}

// Naming a bare saved connection (libpq's defaults, no field) keeps the
// highlight on it while [NEW] is listed: [NEW]'s zero Connection has the same
// key, and the highlight once jumped onto it.
func TestConnectProfileOfABareConnectionBesideNewKeepsItsRow(t *testing.T) {
	scratchConfigHome(t)
	d := twoPaneConnectDialog(t, config.Connection{})
	d.ButtonGroup().Run(connectBtnNew)
	d.history.SetSelected(1)
	d.applyHistory(1)
	d.ButtonGroup().Run(connectBtnProfile)
	pd := d.app.profileDialog()
	pd.fName.SetValue("Bare")
	pd.accept()
	if pd.Visible() {
		t.Fatalf("Profile OK refused: %s", pd.status.Text())
	}
	if i := d.history.Selected(); d.newRow(i) || d.historyConns[i].Profile != "Bare" {
		t.Errorf("after naming the bare row the highlight is on row %d (%q)", i, d.historyItems[i])
	}
}
