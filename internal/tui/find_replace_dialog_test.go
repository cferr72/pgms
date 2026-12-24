package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls/editor"
)

// The dialog itself (modes, options, status line, rescope, drag latch) is
// tested in tuikit's dialogs package. These cover pgMS's routing: the target
// editor, the no-panel notice and the F3/Shift+F3/Ctrl+F3 entry points.

// newFindTestApp returns an App with one query panel holding text, plus the
// find dialog wired up for direct calls.
func newFindTestApp(t *testing.T, text string) (*App, *QueryPanel) {
	t.Helper()
	a := newTestApp()
	installDialog(a, withScreen(NewFindReplaceDialog(a), a.screen))
	qp := NewQueryPanel(a, "Query 1")
	qp.SetBounds(0, 0, 80, 24)
	a.panels.AddPanel(qp)
	qp.editor.SetText(text)
	return a, qp
}

func TestFindDialogNeedsAQueryPanel(t *testing.T) {
	a := newTestApp()
	installDialog(a, withScreen(NewFindReplaceDialog(a), a.screen))

	a.findDialog().ShowFind()
	if a.findDialog().Visible() {
		t.Fatal("Find dialog opened with no query panel to search")
	}
	if !strings.Contains(a.statusText, "No active query window") {
		t.Fatalf("status = %q, want a 'no active query window' notice", a.statusText)
	}

	a.findNextInEditor(1)
	if !strings.Contains(a.statusText, "No active query window") {
		t.Fatalf("F3 status = %q, want a 'no active query window' notice", a.statusText)
	}
}

// The dialog searches the active query panel's editor: it seeds from that
// editor's selection, and what it finds is selected there.
func TestFindDialogTargetsTheActiveQueryPanel(t *testing.T) {
	a, qp := newFindTestApp(t, "a bb a bb a")
	qp.editor.SelectRange(0, 2, 0, 4) // the first "bb"
	a.findDialog().ShowFind()
	if !a.findDialog().Visible() {
		t.Fatal("the dialog did not open over a query panel")
	}
	if got := a.findDialog().Fields().Query; got != "bb" {
		t.Fatalf("Find what = %q, want the panel's selection", got)
	}
	a.findDialog().HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if !qp.editor.HasSearch() || qp.editor.SelectedText() != "bb" {
		t.Fatalf("search not run in the panel's editor (has %v, selection %q)",
			qp.editor.HasSearch(), qp.editor.SelectedText())
	}
}

func TestFindDialogEscapeKeepsTheSearchForF3(t *testing.T) {
	a, qp := newFindTestApp(t, "a bb a bb a")
	qp.editor.SelectRange(0, 2, 0, 4)
	a.findDialog().ShowFind()
	a.findDialog().HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	before, _ := qp.editor.MatchPosition()

	a.findDialog().HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if a.findDialog().Visible() {
		t.Fatal("Escape did not close the dialog")
	}
	if !a.hasEditorSearch() {
		t.Fatal("hasEditorSearch is false, so Find Next/Previous would be disabled in the menu")
	}

	a.findNextInEditor(1)
	after, _ := qp.editor.MatchPosition()
	if after == before {
		t.Fatalf("F3 stayed on match %d — it restarted instead of stepping on", after)
	}
	if !strings.Contains(a.statusText, "of 2 — line 1") {
		t.Fatalf("status = %q after F3, want a match-position readout", a.statusText)
	}
}

func TestFindNextOpensTheDialogWhenNothingIsSearchedYet(t *testing.T) {
	a, _ := newFindTestApp(t, "abc")
	a.findNextInEditor(1)
	if !a.findDialog().Visible() {
		t.Fatal("F3 with no search set neither found anything nor opened the dialog")
	}
}

func TestFindWordAtCursorSearchesWholeWord(t *testing.T) {
	a, qp := newFindTestApp(t, "id identity\nid")
	// Cursor at the start of the first "id".
	a.findWordAtCursor()

	if got := qp.editor.SearchOpts(); got.Query != "id" || !got.WholeWord {
		t.Fatalf("search = %+v, want a whole-word search for \"id\"", got)
	}
	// Whole-word: "identity" must not be a hit, so only the two bare "id"s
	// count.
	if got, want := qp.editor.MatchCount(), 2; got != want {
		t.Fatalf("MatchCount = %d, want %d — 'identity' was matched too", got, want)
	}
	// The dialog's own fields track it, so opening it afterwards shows what
	// is actually being searched.
	if f := a.findDialog().Fields(); f.Query != "id" || !f.WholeWord {
		t.Fatalf("dialog fields = %+v, out of sync with the search it ran", f)
	}
}

// WordAtCursor takes Unicode letters, so the whole-word search it starts must
// too: wrapped in RE2's ASCII \b, "Société" had no boundary after its "é" and
// Ctrl+F3 reported no match for the word under the caret.
func TestFindWordAtCursorOnANonASCIIWord(t *testing.T) {
	a, qp := newFindTestApp(t, "Société Sociétés\nx = Société")
	a.findWordAtCursor()

	if got, want := qp.editor.MatchCount(), 2; got != want {
		t.Fatalf("MatchCount = %d, want %d", got, want)
	}
	if line, col, ok := qp.editor.CurrentMatchPos(); !ok || line != 1 || col != 1 {
		t.Fatalf("current match = %d:%d (ok %v), want the word under the caret at 1:1", line, col, ok)
	}
	a.findNextInEditor(1)
	if line, col, ok := qp.editor.CurrentMatchPos(); !ok || line != 2 || col != 5 {
		t.Fatalf("after F3, current match = %d:%d (ok %v), want the next occurrence at 2:5", line, col, ok)
	}
}

func TestFindWordAtCursorOnWhitespace(t *testing.T) {
	a, qp := newFindTestApp(t, "   ")
	a.findWordAtCursor()
	if qp.editor.HasSearch() {
		t.Fatal("Ctrl+F3 on whitespace started a search anyway")
	}
	if !strings.Contains(a.statusText, "No word at the cursor") {
		t.Fatalf("status = %q, want a 'no word' notice", a.statusText)
	}
}

// Ctrl+F3 compiles a search without opening the dialog, so it has to leave
// the dialog describing that search and no other — Match case and "in
// selection only" included — while keeping the user's replacement text.
// (That AdoptSearch leaves Find Next nothing to recompile is tuikit's test.)
func TestFindWordAtCursorSyncsEveryDialogField(t *testing.T) {
	// SetText leaves the caret at the start, so the first word is the one
	// under it — no cursor movement needed to make this deterministic.
	a, qp := newFindTestApp(t, "Total from public.orders")
	d := a.findDialog()

	// Leave every option set the way a previous search would have.
	d.AdoptSearch(editor.SearchOptions{
		Query: "x", Replace: "Amount",
		MatchCase: true, Regexp: true, InSelection: true,
	})

	a.findWordAtCursor()

	opts := qp.editor.SearchOpts()
	if opts.Query != "Total" || !opts.WholeWord {
		t.Fatalf("editor search = %+v, want a whole-word search for Total", opts)
	}
	if got := d.Fields(); got != opts {
		t.Errorf("dialog fields = %+v, editor search = %+v", got, opts)
	}
	if got := d.Fields().Replace; got != "Amount" {
		t.Errorf("Replace with = %q, want the user's text kept", got)
	}
}

// Ctrl+F3 with the caret inside (or just past) a word selects that word — the
// search's first match — rather than its next occurrence: FindNext searches
// from the caret, so it skipped the word Ctrl+F3 was pressed on.
func TestFindWordAtCursorSelectsTheWordUnderTheCaret(t *testing.T) {
	for _, col := range []int{8, 10} { // mid-word, just past it
		a, qp := newFindTestApp(t, "select foo, bar from t where foo = 1")
		qp.editor.SelectRange(0, col, 0, col)
		a.findWordAtCursor()
		if line, c, ok := qp.editor.CurrentMatchPos(); !ok || line != 1 || c != 8 {
			t.Errorf("caret at col %d: current match = %d:%d (ok %v), want the word under it at 1:8", col, line, c, ok)
		}
		if !strings.Contains(a.statusText, "Match 1 of 2") {
			t.Errorf("caret at col %d: status = %q, want match 1 of 2", col, a.statusText)
		}
	}
}

// A search with no match says so, moves nothing, and stays set for F3.
func TestFindWithNoMatchSaysSo(t *testing.T) {
	a, qp := newFindTestApp(t, "select 1")
	if err := qp.editor.SetSearch(editor.SearchOptions{Query: "absent"}); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []int{1, -1} {
		a.statusText = ""
		a.findNextInEditor(dir)
		if !strings.Contains(a.statusText, "absent") || qp.editor.HasSelection() || a.findDialog().Visible() {
			t.Fatalf("dir %d: status %q, selection %q, dialog open %v; want only a no-match notice",
				dir, a.statusText, qp.editor.SelectedText(), a.findDialog().Visible())
		}
	}
}

// Every key goes through App.handleKey: Ctrl+F by its menu item, F3 and its
// variants by handleGlobalKey.
func TestFindKeys(t *testing.T) {
	a := newFrameApp(120, 40)
	a.handleKey(key(tcell.KeyCtrlF, tcell.ModCtrl))
	if a.findDialog().Visible() || a.statusText != "Find is not available" {
		t.Fatalf("Ctrl+F with no query panel: open %v, status %q", a.findDialog().Visible(), a.statusText)
	}
	a.newQueryPanel()
	qp := a.activeQueryPanel()
	qp.editor.SetText("id x id x id")

	a.handleKey(key(tcell.KeyF3))
	if !a.findDialog().Visible() {
		t.Fatal("F3 with no search set did not open the dialog")
	}
	a.handleKey(key(tcell.KeyEscape))
	a.handleKey(key(tcell.KeyCtrlF, tcell.ModCtrl))
	if !a.findDialog().Visible() {
		t.Fatal("Ctrl+F did not open the dialog")
	}
	a.handleKey(key(tcell.KeyEscape))

	for _, step := range []struct {
		mod  tcell.ModMask
		want int
	}{{tcell.ModCtrl, 1}, {tcell.ModNone, 2}, {tcell.ModNone, 3}, {tcell.ModShift, 2}} {
		a.handleKey(key(tcell.KeyF3, step.mod))
		if got, n := qp.editor.MatchPosition(); got != step.want || n != 3 {
			t.Fatalf("F3 with modifiers %v: match %d of %d, want %d of 3", step.mod, got, n, step.want)
		}
	}
}

// A results popup owns F3, as it does F5: the editor behind it must not move.
func TestResultsPopupOwnsF3(t *testing.T) {
	a := newFrameApp(120, 40)
	a.newQueryPanel()
	qp := a.activeQueryPanel()
	qp.editor.SetText("id x id")
	qp.setResult(&query.Result{Sets: []query.ResultSet{{
		Columns: []string{"Value"}, ColumnOIDs: []uint32{25}, Rows: [][]string{{"x"}},
	}}}, false)
	a.layoutAll()
	a.draw()
	qp.results.ShowValue()
	if !a.panels.OverlayActive() {
		t.Fatal("fixture did not open the Show Value popup")
	}
	a.handleKey(key(tcell.KeyF3, tcell.ModCtrl))
	if qp.editor.HasSearch() {
		t.Fatal("Ctrl+F3 searched the editor behind an open results popup")
	}
}

// Edit > Replace..., Replace All: every match changes, and one Undo restores
// the text.
func TestReplaceAllIsOneUndo(t *testing.T) {
	const src = "select a from t\nwhere a = 1 or a = 2"
	a := newFrameApp(120, 40)
	a.newQueryPanel()
	qp := a.activeQueryPanel()
	qp.editor.SetText(src)
	d := a.findDialog()
	d.AdoptSearch(editor.SearchOptions{Query: "a", Replace: "bb", WholeWord: true})
	d.ShowReplace()
	a.modals.Sync()
	a.draw()
	x, y, ok := screenOf(a).Find("Replace All")
	if !ok {
		t.Fatal("no Replace All button on screen")
	}
	a.handleMouse(tcell.NewEventMouse(x+1, y, tcell.Button1, tcell.ModNone))
	a.handleMouse(tcell.NewEventMouse(x+1, y, tcell.ButtonNone, tcell.ModNone))
	if got, want := qp.editor.Text(), "select bb from t\nwhere bb = 1 or bb = 2"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if msg, isErr := d.Status(); isErr || !strings.Contains(msg, "3") {
		t.Errorf("status = %q (error %v), want 3 replaced", msg, isErr)
	}
	qp.editor.Undo()
	if got := qp.editor.Text(); got != src {
		t.Fatalf("after one Undo text = %q, want %q", got, src)
	}
}

// The editor's completion does not hold F3 back: the find runs and closes it.
func TestF3PassesTheCompletionPopup(t *testing.T) {
	a := newFrameApp(120, 40)
	a.newQueryPanel()
	qp := a.activeQueryPanel()
	qp.editor.SetCompletionProvider(func(editor.CompletionRequest) ([]editor.CompletionItem, int) {
		return []editor.CompletionItem{{Text: "select", Label: "select"}}, 0
	})
	qp.HandleKey(tcell.NewEventKey(tcell.KeyRune, "s", tcell.ModNone))
	if !qp.editor.OverlayActive() {
		t.Fatal("completion popup did not open")
	}
	a.handleKey(key(tcell.KeyF3, tcell.ModCtrl))
	if qp.editor.OverlayActive() || qp.editor.SelectedText() != "s" {
		t.Fatalf("popup open %v, selection %q; want the word found and the popup closed",
			qp.editor.OverlayActive(), qp.editor.SelectedText())
	}
}
