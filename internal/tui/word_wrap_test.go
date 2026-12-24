package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
)

// Alt+Z (and Alt+Shift+Z) toggles Word Wrap app-wide: every open query editor
// follows, a panel opened afterwards inherits the setting, and the Edit menu's
// check shows it. Plain 'z' is text, and Ctrl+Alt+Z (AltGr on many layouts)
// must not toggle either.
func TestAltZTogglesWordWrapForEveryQueryPanel(t *testing.T) {
	a := newFrameApp(100, 30)
	// Built once: the item's Checked reads the state at draw time.
	menus := a.buildMenus()
	checked := func() bool {
		t.Helper()
		for _, m := range menus {
			for _, it := range m.Items {
				if m.Label == "Edit" && it.Label == "Word Wrap" && it.Shortcut == "Alt+Z" && it.Checked != nil {
					return it.Checked()
				}
			}
		}
		t.Fatal("no Word Wrap toggle (Alt+Z) in the Edit menu")
		return false
	}
	first := a.openQueryWithText(nil, "", "")
	second := a.openQueryWithText(nil, "", "")
	check := func(step string, on bool, panels ...*QueryPanel) {
		t.Helper()
		if a.wordWrap != on || checked() != on {
			t.Fatalf("%s: wordWrap=%v checked=%v, want %v", step, a.wordWrap, checked(), on)
		}
		for _, qp := range panels {
			if qp.editor.WrapMode() != on {
				t.Fatalf("%s: %s wraps=%v, want %v", step, qp.title, !on, on)
			}
		}
	}

	check("startup", false, first, second)
	a.handleEvent(tcell.NewEventKey(tcell.KeyRune, "z", tcell.ModAlt))
	check("Alt+Z", true, first, second)
	if a.statusText != "Word Wrap: on" {
		t.Errorf("status = %q", a.statusText)
	}

	third := a.openQueryWithText(nil, "", "")
	check("a panel opened with Word Wrap on", true, third)

	for _, ev := range []*tcell.EventKey{
		tcell.NewEventKey(tcell.KeyRune, "z", tcell.ModNone),
		tcell.NewEventKey(tcell.KeyRune, "z", tcell.ModAlt|tcell.ModCtrl),
	} {
		a.handleEvent(ev)
		check(ev.Name(), true, first, second, third)
	}

	a.handleEvent(tcell.NewEventKey(tcell.KeyRune, "Z", tcell.ModAlt|tcell.ModShift))
	check("Alt+Shift+Z", false, first, second, third)
	if got := third.editor.Text(); got != "z" {
		t.Fatalf("editor text = %q, want only the plain 'z' typed", got)
	}
}

// Details' definition follows the toggle, its editor and text kept; one built
// with Word Wrap on starts wrapped, and a table's metrics have no editor to
// wrap.
func TestWordWrapUpdatesTheDefinitionInDetails(t *testing.T) {
	a := newTestApp()
	db := a.newDetailBrowser()
	a.detailBrowser = db
	defer db.close()
	node := func(typ NodeType, name string) *explorerNode {
		return &explorerNode{label: "app." + name, data: nodeData{Type: typ, DBName: "appdb", Schema: "app", Name: name}}
	}
	db.prepareObjectPane(a, node(NodeView, "v"))
	definition := db.objectPane.definition
	const body = "CREATE VIEW app.v AS SELECT 1 AS id;"
	definition.SetText(body)
	for range 3 {
		a.toggleWordWrap()
		if definition.WrapMode() != a.wordWrap || db.objectPane.definition != definition || definition.Text() != body {
			t.Fatalf("wordWrap=%v: definition wraps=%v, text %q", a.wordWrap, definition.WrapMode(), definition.Text())
		}
	}

	db.prepareObjectPane(a, node(NodeFunction, "f"))
	if d := db.objectPane.definition; d == definition || !d.WrapMode() {
		t.Error("a definition opened with Word Wrap on did not inherit it")
	}
	db.prepareObjectPane(a, node(NodeTable, "t"))
	a.toggleWordWrap()
	if a.wordWrap {
		t.Error("Word Wrap did not turn off over a table's Details")
	}
}
