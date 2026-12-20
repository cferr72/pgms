package tui

import (
	"slices"
	"testing"

	"github.com/radix29/pgms/internal/query"
)

// Ported from gossms 113b234 (DG02): Ctrl+C and Edit > Copy resolve a grid's
// Copy through tuikit's native contract (core.ClipboardCopyText /
// ClipboardCanCopy), and agree with each other on availability and text.
func TestGridCopyAndEditMenuUseNativeClipboardContract(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*QueryPanel)
		want  string
		ok    bool
	}{
		{"cell", func(*QueryPanel) {}, "cell", true},
		{"empty cell", func(p *QueryPanel) {
			p.results.SetData([]string{"c"}, [][]string{{""}})
		}, "", true},
		{"empty grid", func(p *QueryPanel) {
			p.results.SetData([]string{"c"}, nil)
		}, "", false},
		{"unselected viewer", func(p *QueryPanel) {
			p.results.ShowText("Preview", "viewer")
		}, "cell", true},
		{"selected viewer", func(p *QueryPanel) {
			p.results.ShowText("Preview", "viewer")
			p.results.SelectAll()
		}, "viewer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newFrameApp(100, 30)
			p := a.openQueryWithText(nil, "", "")
			p.setResult(&query.Result{Sets: []query.ResultSet{{
				Columns: []string{"c"}, ColumnOIDs: []uint32{25}, Rows: [][]string{{"cell"}},
			}}}, false)
			a.focusPanels()
			a.layoutAll()
			p.setResultsFocused(true)
			tc.setup(p)
			var writes []string
			a.clip().Go = func(_ string, fn func()) { fn() }
			a.clip().NativeWrite = func(text string) bool {
				writes = append(writes, text)
				return true
			}
			a.copySelection()
			found := false
			for _, m := range a.buildMenus() {
				for _, item := range m.Items {
					if item.Label != "Copy" {
						continue
					}
					found = true
					if item.Enabled() != tc.ok {
						t.Fatal("Edit > Copy availability disagrees with native Copy")
					}
					if tc.ok {
						item.Action()
					}
				}
			}
			want := []string(nil)
			if tc.ok {
				want = []string{tc.want, tc.want}
			}
			if !found || !slices.Equal(writes, want) {
				t.Fatalf("shortcut/menu writes = %q, want %q", writes, want)
			}
		})
	}
}

// The native contract must not weaken a password field's refusal to hand
// over its plaintext.
func TestNativeClipboardIntegrationPreservesProtectedFieldRefusal(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	d.fPassword.SetValue("protected test value")
	i := slices.Index(d.focusable, focusable(d.fPassword))
	if i < 0 {
		t.Fatal("password field is not reachable")
	}
	d.setFocus(i)
	d.fPassword.SelectAll()
	before := a.statusText
	a.clip().Go = func(_ string, fn func()) { fn() }
	a.clip().NativeWrite = func(string) bool {
		t.Fatal("protected text reached the clipboard")
		return true
	}
	a.copySelection()
	a.cutSelection()
	if a.clip().Copies() != 0 || a.statusText != before || d.fPassword.Value() != "protected test value" {
		t.Fatal("native Copy fallback weakened protected-field refusal")
	}
}

// An ordinary text target keeps its selection contract.
func TestNativeClipboardIntegrationKeepsOrdinaryTextSelection(t *testing.T) {
	a := newFrameApp(100, 30)
	p := a.openQueryWithText(nil, "", "")
	a.focusPanels()
	a.layoutAll()
	p.editor.SetText("selected text")
	p.editor.SelectAll()
	a.clip().Go = func(_ string, fn func()) { fn() }
	var copied string
	a.clip().NativeWrite = func(text string) bool { copied = text; return true }
	a.copySelection()
	if copied != "selected text" || a.clip().Copies() != 1 {
		t.Fatalf("copied %q (%d copies), want the editor's selection once", copied, a.clip().Copies())
	}
}
