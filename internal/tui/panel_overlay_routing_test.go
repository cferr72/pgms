package tui

import (
	"fmt"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/tuikittest"
)

// gossms f47631a: a panel's Show Value popup is drawn after the workspace
// frames are joined, so the explorer splitter's join no longer cuts through
// its border; closing it restores the screen beneath.
func TestPanelValuePopupComposesAfterWorkspaceFrames(t *testing.T) {
	for _, kind := range []string{"details", "query"} {
		for _, ratio := range []float64{0.2, 0.3} {
			t.Run(fmt.Sprintf("%s/%.1f", kind, ratio), func(t *testing.T) {
				const w, h = 100, 30
				a := newFrameApp(w, h)
				s := screenOf(a)
				a.explorerSplit.SetRatio(ratio)
				var grid *controls.DataGrid
				if kind == "query" {
					qp := a.openQueryWithText(nil, "", "")
					qp.setResult(&query.Result{Sets: []query.ResultSet{{
						Columns: []string{"Value"}, ColumnOIDs: []uint32{25},
						Rows: [][]string{{"┌│└─ popup value"}},
					}}}, false)
					grid = qp.results
				} else {
					db := a.detailBrowser
					a.panels.SetActiveIndex(0) // buildUI adds Details first
					grid = db.grid
					grid.SetData([]string{"Value"}, [][]string{{"┌│└─ popup value"}})
				}
				a.focusPanels()
				a.layoutAll()
				a.draw()
				all := core.Rect{W: w, H: h}
				baseline := tuikittest.NewScreen(w, h)
				s.Blit(baseline, all, all)
				expected := tuikittest.NewScreen(w, h)
				s.Blit(expected, all, all)
				grid.ShowValue()
				if !a.panels.OverlayActive() {
					t.Fatal("fixture did not open the Show Value popup")
				}
				grid.DrawOverlay(expected)
				a.draw()
				for y := range h {
					for x := range w {
						if s.RuneAt(x, y) != expected.RuneAt(x, y) || s.StyleAt(x, y) != expected.StyleAt(x, y) {
							t.Fatalf("popup composition at (%d,%d) = %q, want %q",
								x, y, s.RuneAt(x, y), expected.RuneAt(x, y))
						}
					}
				}
				a.handleKey(tcell.NewEventKey(tcell.KeyEscape, "", 0))
				a.draw()
				for y := range h {
					for x := range w {
						if s.RuneAt(x, y) != baseline.RuneAt(x, y) || s.StyleAt(x, y) != baseline.StyleAt(x, y) {
							t.Fatalf("dismissal did not restore the background at (%d,%d)", x, y)
						}
					}
				}
			})
		}
	}
}

// gossms f47631a: a panel's open popup takes the keys — F5 included — even
// while Object Explorer keeps the underlying focus.
func TestPanelPopupOwnsKeysAboveExplorerFocus(t *testing.T) {
	a := newFrameApp(100, 30)
	db := a.detailBrowser
	a.panels.SetActiveIndex(0) // buildUI adds Details first
	db.grid.SetData([]string{"Value"}, [][]string{{"x"}})
	a.draw()
	db.grid.ShowValue()
	a.focus = focusOnExplorer
	split := a.explorerSplit.SplitPos()
	for _, k := range []*tcell.EventKey{key(tcell.KeyRight, tcell.ModCtrl), key(tcell.KeyF5), key(tcell.KeyDown)} {
		a.handleKey(k)
		if !db.grid.OverlayActive() || a.explorerSplit.SplitPos() != split {
			t.Fatalf("%v reached Explorer behind the panel's popup", k.Name())
		}
	}
	a.handleKey(key(tcell.KeyEscape))
	if db.grid.OverlayActive() {
		t.Error("Escape left the popup open")
	}
}
