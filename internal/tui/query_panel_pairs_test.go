package tui

import (
	"slices"
	"testing"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// SQL's pairs are marked only while the panel holds SQL: an XML or JSON
// document's parentheses are plain text.
func TestQueryPanelMarksPairsOnlyInSQL(t *testing.T) {
	p := NewQueryPanel(&App{cfg: &config.Config{}}, "Q")
	p.editor.SetGutterVisible(false)
	p.editor.SetBounds(0, 0, 10, 3)
	p.editor.SetText("(1)")
	p.editor.Focus(true)
	marked := func() bool {
		s := tuikittest.NewScreen(10, 3)
		p.editor.Draw(s)
		return s.StyleAt(0, 0) == theme.StyleEditorPair() && s.StyleAt(2, 0) == theme.StyleEditorPair()
	}
	if !marked() {
		t.Error("a new panel does not mark the pair at the caret")
	}
	for _, c := range []struct {
		lang format.Language
		want bool
	}{{format.LangXML, false}, {format.LangJSON, false}, {format.LangSQL, true}} {
		p.setLanguage(c.lang)
		if got := marked(); got != c.want {
			t.Errorf("language %v: pair marked = %v, want %v", c.lang, got, c.want)
		}
	}
}

// New Function's body editor marks what its language pairs, at once when that
// changes with the caret where it was.
func TestRoutineBodyPairsFollowTheLanguage(t *testing.T) {
	d := newTestApp().newFunctionDialog()
	buildNew(&d.newObjectDialog, unprobed(t), routinePrefetch())
	language := formRow[*propsheet.SelectRow](t, d.forms[0], "Language")
	ed := formRow[*propsheet.EditorRow](t, d.forms[2], "Body").Editor()
	ed.SetBounds(0, 0, 20, 3)
	ed.SetText("BEGIN END")
	ed.Focus(true)
	for _, c := range []struct {
		lang string
		want bool
	}{{"plpgsql", true}, {"sql", false}, {"plpgsql", true}} {
		i := slices.Index(language.Items(), c.lang)
		if i < 0 {
			t.Fatalf("no %s in %q", c.lang, language.Items())
		}
		language.Edit(i)
		s := tuikittest.NewScreen(20, 3)
		ed.Draw(s)
		if got := s.StyleAt(0, 0) == theme.StyleEditorPair() && s.StyleAt(6, 0) == theme.StyleEditorPair(); got != c.want {
			t.Errorf("%s: pair marked = %v, want %v", c.lang, got, c.want)
		}
	}
}
