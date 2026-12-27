package tui

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/tuikittest"
)

func TestEntraProfileLabelsAndDatabasePicker(t *testing.T) {
	a, qp := newQueryApp(t)
	opts := config.Connection{
		Host: "fixture.horizondb.fabric.microsoft.com", User: "fixture-user", Profile: "saved-ordinary",
	}
	a.cfg.AddOrUpdate(opts)
	if a.profileOf(opts) != opts.Profile {
		t.Fatal("ordinary profile label changed")
	}
	opts.AuthMethod = config.AuthEntraMFA
	qp.conn = &db.ServerConn{Opts: opts}
	if a.profileOf(opts) != "" {
		t.Fatal("Entra inherited an equal-coordinate ordinary profile label")
	}
	items := qp.databaseMenuItems([]*pgmo.Database{
		{Name: "postgres", AllowConnections: true},
		{Name: "another", AllowConnections: true},
	})
	if !items[0].Enabled() || items[1].Enabled() {
		t.Fatal("Fabric database picker offered a database other than postgres")
	}
	qp.tx = query.TxActive
	qp.changeDatabase("another")
	if a.confirmDialog().Visible() || qp.connectingTo != "" || !strings.Contains(a.statusText, "only postgres") {
		t.Fatal("bypassed Fabric database choice prompted for a transaction or started a dial")
	}
}

// clickApp presses and releases Button1 at (x, y) through the app.
func clickApp(a *App, x, y int) {
	a.handleEvent(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
	a.handleEvent(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
}

// The database, the transaction state and the session cells share the title
// row without overlapping, whatever the width, and the editor starts under
// it. The badge outlasts the cells, which fold behind More, and the hint.
func TestSessionControlsShareTheHeaderRow(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxFailed)
	qp.settings = query.Settings{SearchPath: `"$user", public`, StatementTimeout: "0"}
	folded, whole, shortened := false, false, false
	for w := 160; w >= 0; w-- {
		qp.SetBounds(2, 3, w, 12)
		qp.Draw(a.screen)
		if r := qp.editor.Bounds(); r.Y != 4 || r.H != 11 {
			t.Fatalf("width %d: editor %+v, want it from row 4", w, r)
		}
		action := qp.connectionHeader.ActionRect()
		prev := action.Right()
		if r := qp.toolRect; r.W > 0 {
			strip := qp.connectionHeader.RightContent.(*sessionStrip)
			if strip.rect.X <= prev || strip.state != "" && r.X <= strip.rect.X+core.DisplayWidth(strip.state) || r.Right() > 2+w {
				t.Fatalf("width %d: cells %+v overlap the state %+v %q or the action %+v", w, r, strip.rect, strip.state, action)
			}
			folded = folded || !qp.sessionTools.More.Rect.IsZero()
			whole = whole || len(qp.sessionTools.Hidden) == 0
			shortened = shortened || strip.state == ""
		}
		// The badge is at the right edge: past the 120-column screen in a wider panel.
		if w >= 60 && w <= 118 && !strings.Contains(screenOf(a).Row(3), "TRAN FAILED") {
			t.Fatalf("width %d: row %q lost the transaction state", w, screenOf(a).Row(3))
		}
	}
	if !folded || !whole || !shortened {
		t.Errorf("cells folded behind More: %v, all shown: %v, state shortened for them: %v; want each at some width", folded, whole, shortened)
	}
}

// The cells carry the session's values; the gate withholds what needs an
// idle session, and the two settings inside a transaction block, saying
// why. Autocommit is the window's own and never withheld.
func TestSessionToolGate(t *testing.T) {
	_, qp := newQueryApp(t)
	if !strings.Contains(qp.databaseReason(), "Not connected") {
		t.Errorf("unconnected database: %q", qp.databaseReason())
	}
	for _, i := range []int{sessToolSearchPath, sessToolTimeout} {
		if !qp.sessionToolDisabled(i) || !strings.Contains(qp.sessionToolReason(i), "Not connected") {
			t.Errorf("unconnected cell %d: %q", i, qp.sessionToolReason(i))
		}
	}
	if qp.sessionToolDisabled(sessToolAutocommit) {
		t.Error("Autocommit withheld on an unconnected window")
	}

	fakeSession(qp, query.TxIdle)
	qp.settings = query.Settings{SearchPath: `"$user", public`, StatementTimeout: "0"}
	qp.refreshSessionLabels()
	c := qp.sessionTools.Cells
	for i, want := range []string{`search_path: "$user", public`, "Timeout: none", "Autocommit: On"} {
		if c[i].Label != want {
			t.Errorf("cell %d = %q, want %q", i, c[i].Label, want)
		}
		if qp.sessionToolDisabled(i) {
			t.Errorf("idle cell %d withheld: %q", i, qp.sessionToolReason(i))
		}
	}

	qp.tx = query.TxActive
	if qp.databaseReason() != "" {
		t.Error("the database picker is withheld in a transaction (it asks to commit instead)")
	}
	for _, i := range []int{sessToolSearchPath, sessToolTimeout} {
		if !strings.Contains(qp.sessionToolReason(i), "transaction") {
			t.Errorf("in a transaction, cell %d: %q", i, qp.sessionToolReason(i))
		}
	}
	qp.tx = query.TxIdle
	qp.executing = true
	if qp.databaseReason() == "" {
		t.Error("the picker is live while a query executes")
	}
}

// A click on the header's database runs the picker, and while a query runs
// says why it cannot.
func TestHeaderDatabaseClick(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxIdle)
	ran := 0
	qp.connectionHeader.OnAction = func() { ran++ }
	a.draw()
	r := qp.connectionHeader.ActionRect()
	clickApp(a, r.X, r.Y)
	if ran != 1 {
		t.Fatalf("the click ran the picker %d times, want once", ran)
	}
	qp.executing = true
	defer func() { qp.executing = false }()
	a.draw()
	clickApp(a, r.X, r.Y)
	if ran != 1 || a.statusText != qp.databaseReason() {
		t.Errorf("a click while executing: ran %d, status %q, want the reason", ran, a.statusText)
	}
}

// A click on Autocommit flips it; the next run is sent with it off.
func TestSessionAutocommitClick(t *testing.T) {
	a, qp := newQueryApp(t)
	a.draw()
	r := qp.sessionTools.Cells[sessToolAutocommit].Rect
	if r.W == 0 || r.Y != qp.frame.Bounds().Y {
		t.Fatalf("Autocommit cell at %+v, want it on the title row", r)
	}
	clickApp(a, r.X+1, r.Y)
	if !qp.manualCommit {
		t.Fatal("the click did not turn Autocommit off")
	}
	a.draw()
	if got := qp.sessionTools.Cells[sessToolAutocommit].Label; got != "Autocommit: Off" {
		t.Errorf("label %q", got)
	}
}

// The picker lists every database, the window's marked, one nobody may
// connect to withheld with its reason.
func TestDatabaseMenuItems(t *testing.T) {
	_, qp := newQueryApp(t)
	fakeSession(qp, query.TxIdle)
	items := qp.databaseMenuItems([]*pgmo.Database{
		{Name: "app", AllowConnections: true},
		{Name: "other", AllowConnections: true},
		{Name: "template0"},
	})
	if got, want := menuLabels(items), []string{controls.ChoiceMark + "app", "other", "template0"}; !slices.Equal(got, want) {
		t.Fatalf("items %q, want %q", got, want)
	}
	if !items[1].Enabled() || items[2].Enabled() || items[2].Note == "" {
		t.Errorf("gates: other %v, template0 %v (%q)", items[1].Enabled(), items[2].Enabled(), items[2].Note)
	}
}

// A database node offers Use Database above New Query, enabled for another
// database on the active window's identity, and Object Explorer emphasises
// the window's own database.
func TestUseDatabaseMenuItem(t *testing.T) {
	a, qp := newQueryApp(t)
	sc := addTestConn(a, "srv")
	fakeSession(qp, query.TxIdle)
	qp.conn.Opts = sc.Opts
	other := &explorerNode{label: "other", data: nodeData{Type: NodeDatabase, Name: "other", DBName: "other", conn: sc}}
	own := &explorerNode{label: "app", data: nodeData{Type: NodeDatabase, Name: "app", DBName: "app", conn: sc}}
	items := a.contextMenuItemsForNode(other)
	if got := menuLabels(items[:3]); !slices.Equal(got, []string{"Use Database", "New Query", "-"}) {
		t.Fatalf("database menu leads with %q", got)
	}
	if !items[0].Enabled() {
		t.Error("Use Database withheld for another database")
	}
	if a.contextMenuItemsForNode(own)[0].Enabled() {
		t.Error("Use Database enabled for the window's own database")
	}
	if !activeDatabase(qp, sc, "app") || activeDatabase(qp, sc, "other") {
		t.Error("the window's database is not the one emphasised")
	}
	if !a.explorer.row(own, 1).Emphasis || a.explorer.row(other, 1).Emphasis {
		t.Error("Object Explorer row emphasis wrong")
	}
	stranger := &db.ServerConn{Opts: config.Connection{Host: "elsewhere"}}
	if qp.onExplorerConnection(stranger) {
		t.Error("another server's node counts as the window's")
	}
	other.data.Disabled = true
	if items[0].Enabled() {
		t.Error("Use Database enabled on a database nobody may connect to")
	}
}

// The emphasis on the active window's database follows the window in the
// event loop's post-step, not in a frame: a database change, a tab switch to
// a disconnected tab and back (gossms 660bbca).
func TestExplorerActiveDatabaseFollowsWindow(t *testing.T) {
	a, qp := newQueryApp(t)
	sc := addTestConn(a, "srv")
	fakeSession(qp, query.TxIdle)
	qp.conn.Opts = sc.Opts
	root := a.explorer.tree.Roots()[0]
	root.Expanded = true
	app := &explorerNode{label: "app", data: nodeData{Type: NodeDatabase, Name: "app", DBName: "app", conn: sc}}
	other := &explorerNode{label: "other", data: nodeData{Type: NodeDatabase, Name: "other", DBName: "other", conn: sc}}
	// Loads and selections are inert: there is no server behind sc.
	a.explorer.tree.Load = func(*explorerNode) {}
	a.explorer.tree.OnSelect = func(*explorerNode) {}
	a.explorer.tree.OnReselect = func(_, _ *explorerNode) {}
	a.explorer.SetChildren(root, []*explorerNode{app, other})
	marked := func(n *explorerNode) bool {
		a.explorer.tree.Select(n)
		return a.explorer.view.SelectedNode().Emphasis
	}
	settle := func() { a.handleEvent(tcell.NewEventInterrupt(nil)) }
	settle()
	if !marked(app) || marked(other) {
		t.Fatal("the window's database is not marked")
	}
	qp.database = "other"
	a.explorer.Draw(a.screen)
	if !marked(app) {
		t.Fatal("Draw alone moved the marker")
	}
	settle()
	if marked(app) || !marked(other) {
		t.Fatal("a database change did not move the marker")
	}
	back := a.panels.ActiveIndex()
	a.openQueryWithText(nil, "", "")
	settle()
	if marked(app) || marked(other) {
		t.Fatal("a disconnected active tab left a database marked")
	}
	a.panels.SetActiveIndex(back)
	settle()
	if !marked(other) {
		t.Fatal("returning to the connected tab did not restore its marker")
	}
}

// IntelliSense resolves through the window's own session path once read,
// the catalog's before.
func TestCompletionUsesSessionPath(t *testing.T) {
	_, qp := newQueryApp(t)
	c := &sqlCompletion{path: qp.sessionPath}
	inv := &completionInventory{catalog: &pgmo.Catalog{SearchPath: []string{"pg_catalog", "public"}}}
	if got := c.searchPath(inv); !slices.Equal(got, []string{"pg_catalog", "public"}) {
		t.Errorf("unconnected: %q", got)
	}
	fakeSession(qp, query.TxIdle)
	qp.settings.Schemas = []string{"pg_catalog", "app"}
	if got := c.searchPath(inv); !slices.Equal(got, []string{"pg_catalog", "app"}) {
		t.Errorf("session path: %q", got)
	}
}

// A pinned setting replaces an earlier pin of the same name, in place.
func TestSessionPins(t *testing.T) {
	_, qp := newQueryApp(t)
	qp.pin(query.SettingStatementTimeout, "1s")
	qp.pin(query.SettingSearchPath, "app")
	qp.pin(query.SettingStatementTimeout, "2s")
	want := []sessionPin{{query.SettingStatementTimeout, "2s"}, {query.SettingSearchPath, "app"}}
	if !slices.Equal(qp.pins, want) {
		t.Errorf("pins %+v, want %+v", qp.pins, want)
	}
}

// The Query menu reaches every cell from the keyboard; Autocommit is
// checked while on.
func TestQueryMenuSessionItems(t *testing.T) {
	a, qp := newQueryApp(t)
	items := a.queryMenu().Items
	var auto *controls.MenuItem
	for i := range items {
		if items[i].Label == "Autocommit" {
			auto = &items[i]
		}
	}
	for _, l := range []string{"Change Database...", "Set search_path...", "Set statement_timeout...", "Autocommit"} {
		if !slices.Contains(menuLabels(items), l) {
			t.Errorf("Query menu lacks %q", l)
		}
	}
	if auto == nil || !auto.Checked() {
		t.Fatal("Autocommit not checked by default")
	}
	auto.Action()
	if !qp.manualCommit || auto.Checked() {
		t.Error("the menu item did not turn Autocommit off")
	}
}

// openTabList raises qp and opens the tab bar's drop-down with the mouse,
// returning the arrow's row.
func openTabList(t *testing.T, a *App, qp *QueryPanel) int {
	t.Helper()
	a.panels.SetActiveIndex(a.panels.FindIndex(func(p layout.Panel) bool { return p == qp }))
	a.focusPanels()
	a.draw()
	x, y, ok := screenOf(a).Find("[v]")
	if !ok {
		t.Fatal("setup: the tab list arrow is not drawn")
	}
	clickApp(a, x+1, y)
	a.draw()
	return y
}

// "Q4" alone picks nothing out of the tab drop-down: its row names the
// backend and the profile, shortened, and hovering it previews the query's
// first ten lines (gossms 983324c).
func TestTabDropDownNamesTheSessionAndPreviewsTheQuery(t *testing.T) {
	a, qp := newQueryApp(t)
	s := screenOf(a)
	if qp.ListTitle() != "" {
		t.Errorf("unconnected label %q, want the tab title alone", qp.ListTitle())
	}
	fakeSession(qp, query.TxIdle)
	qp.profile = "Production-Warehouse-East"
	qp.editor.SetText("SELECT relname\nFROM pg_catalog.pg_class\n3\n4\n5\n6\n7\n8\n9\ntenth line\neleventh line")
	openTabList(t, a, qp)
	label := qp.Title() + " (4242) Production-Warehou..."
	x, y, ok := s.Find(label)
	if !ok {
		t.Fatalf("the drop-down lacks %q:\n%s", label, s.Snapshot())
	}
	before := strings.Count(s.Snapshot(), "tenth line")
	a.handleEvent(tuikittest.Mouse(x+1, y, tcell.ButtonNone))
	a.draw()
	shot := s.Snapshot()
	if !strings.Contains(s.Row(y), "SELECT relname") || !strings.Contains(s.Row(y+1), "FROM pg_catalog.pg_class") {
		t.Errorf("the hovered row previews nothing beside it:\n%s", shot)
	}
	if got := strings.Count(shot, "tenth line"); got != before+1 {
		t.Errorf("the tenth line shows %d times, want %d", got, before+1)
	}
	if strings.Contains(qp.ListPreview(), "eleventh") {
		t.Error("the preview goes past ten lines")
	}
}

// Two clusters on one host, and two hosts of one network, differ in the list:
// the port is never what a long name loses.
func TestTabDropDownTellsClustersApart(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxIdle)
	other := a.openQueryWithText(nil, "", "")
	fakeSession(other, query.TxIdle)
	other.title = qp.title // only the server is left to tell them apart
	for _, tc := range [][2]config.Connection{
		{{Host: "ubusql1", Port: 5417}, {Host: "ubusql1", Port: 5418}},
		{{Host: "database-server.example.com", Port: 5417}, {Host: "database-server.example.com", Port: 5418}},
		{{Host: "database-server.example.com"}, {Host: "database-server.example.com", Port: 5433}},
		{{Host: "192.168.178.197", Port: 15418}, {Host: "192.168.178.198", Port: 15418}},
	} {
		qp.conn.Opts, other.conn.Opts = tc[0], tc[1]
		one, two := qp.ListTitle(), other.ListTitle()
		if one == two {
			t.Errorf("%s:%d and %s:%d are both %q", tc[0].Host, tc[0].Port, tc[1].Host, tc[1].Port, one)
		}
		for _, p := range []*QueryPanel{qp, other} {
			if w := core.DisplayWidth(p.headerServerName(listNameMax)); w > listNameMax {
				t.Errorf("%q is %d columns", p.headerServerName(listNameMax), w)
			}
		}
		y := openTabList(t, a, qp)
		for _, want := range []string{one, two} {
			if screenOf(a).RowOf(want) <= y {
				t.Errorf("the drop-down lacks %q:\n%s", want, screenOf(a).Snapshot())
			}
		}
		a.handleEvent(key(tcell.KeyEscape))
	}
}

// A one-line script of 1 MB is not copied whole on every frame of a hover.
func TestTabPreviewReadsOnlyTheStartOfALine(t *testing.T) {
	_, qp := newQueryApp(t)
	qp.editor.SetText(strings.Repeat("\u00e9", 1<<20))
	if got := qp.ListPreview(); got != strings.Repeat("\u00e9", 200) {
		t.Errorf("the preview is %d bytes, want 200 characters", len(got))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_ = qp.ListPreview()
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 256<<10 { // the whole line is 2 MB and more
		t.Errorf("a preview allocates %d bytes", n)
	}
}

// Long names and wide text are cut, never spill: a long file title (kept whole
// ahead of the backend and profile), a long profile and a query of wide, tabbed
// lines keep the drop-down and its preview inside the workspace frame, at a
// roomy and at a cramped terminal size.
func TestTabDropDownLongNamesKeepTheLayout(t *testing.T) {
	for _, size := range []struct{ w, h int }{{120, 30}, {60, 16}, {40, 12}} {
		a, s := newStatusTestApp(t, size.w, size.h)
		qp := a.openQueryWithText(nil, "", "")
		fakeSession(qp, query.TxIdle)
		qp.filePath = filepath.Join(t.TempDir(), "quarterly revenue by region and product line.sql")
		qp.profile = strings.Repeat("very-long-profile-name-", 4)
		qp.editor.SetText(strings.Repeat("\u6570\u636e\u5e93\t", 40) + "\n" + strings.Repeat("x", 500) + "\n\n\n" + strings.Repeat("y\n", 30))
		y := openTabList(t, a, qp)
		name := "quarterly revenue by"
		if size.w >= 120 { // room for the list to widen to the whole name
			name = "quarterly revenue by region and product line.sql (4242)"
		}
		_, rowY, ok := s.Find(name)
		if !ok {
			t.Fatalf("%dx%d: the drop-down lacks %q:\n%s", size.w, size.h, name, s.Snapshot())
		}
		r := a.panels.Bounds()
		// Where the row clips the name, hovering it shows the whole name:
		// files differing only near the end stay distinguishable.
		a.handleEvent(tuikittest.Mouse(r.Right()-6, rowY, tcell.ButtonNone))
		a.draw()
		if _, _, ok := s.Find("line.sql (4242)"); !ok {
			t.Fatalf("%dx%d: hovering the file's row does not show its whole name:\n%s", size.w, size.h, s.Snapshot())
		}
		for row := y + 1; row < r.Bottom()-1; row++ {
			a.handleEvent(tuikittest.Mouse(r.Right()-6, row, tcell.ButtonNone))
			a.draw()
			if _, ty, ok := s.Find("[v]"); !ok || ty != y {
				t.Fatalf("%dx%d: hovering row %d covered the tab row", size.w, size.h, row)
			}
			for fy := y + 1; fy < r.Bottom()-1; fy++ {
				if s.RuneAt(r.Right()-1, fy) != '\u2502' || s.RuneAt(r.X, fy) != '\u2502' {
					t.Fatalf("%dx%d: hovering row %d broke the frame at row %d: %q", size.w, size.h, row, fy, s.Row(fy))
				}
			}
			if s.RuneAt(r.X, r.Bottom()-1) == ' ' || s.RuneAt(r.Right()-1, r.Bottom()-1) != '\u2518' {
				t.Fatalf("%dx%d: hovering row %d broke the frame's bottom: %q", size.w, size.h, row, s.Row(r.Bottom()-1))
			}
		}
	}
}
