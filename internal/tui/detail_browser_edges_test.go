package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"

	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// The Details grid reads the palette's trailing separator at draw time, so a
// live theme change applies without recreating the grid.
func TestDetailBrowserTrailingSeparatorFollowsLivePalette(t *testing.T) {
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })
	db := NewDetailBrowser()
	db.SetBounds(0, 0, 80, 10)
	db.grid.SetData([]string{"Name", "Value"}, [][]string{{"one", "first"}})
	for _, tc := range []struct {
		p        theme.Palette
		trailing bool
	}{{theme.Default, true}, {theme.MCRetro, false}, {theme.Default, true}} {
		theme.SetPalette(tc.p)
		s := tuikittest.NewScreen(80, 10)
		db.Draw(s)
		r := db.grid.Bounds()
		x := r.X + db.grid.ColumnWidth(0) + db.grid.ColumnWidth(1) - 1
		got, _, _ := s.Get(x, r.Y+2)
		if isBar := got != " "; isBar != tc.trailing {
			t.Errorf("trailing bar at x=%d = %q, want shown=%v", x, got, tc.trailing)
		}
	}
}

// The Details grid's trailing bar follows the live palette's
// ShowGridTrailingSeparator, read at draw time; the leading bar never draws,
// whatever the palette, since the grid is flush against the panel frame,
// whose border is its left edge (SetFrameEdges). Neither changes the copied
// cell or /.. navigation (gossms bab00df, as gossms main now tests it).
func TestDetailBrowserSeparatorsFollowLivePalette(t *testing.T) {
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })
	custom := theme.MCRetro
	custom.ShowGridLeadingSeparator, custom.ShowGridTrailingSeparator = true, true
	leadingOnly, trailingOnly := theme.Default, theme.Default
	leadingOnly.ShowGridTrailingSeparator = false
	trailingOnly.ShowGridLeadingSeparator = false
	for _, embedded := range []bool{false, true} {
		for _, cols := range [][]string{{"Name"}, {"Name", "Value"}} {
			db := NewDetailBrowser()
			db.setEmbedded(embedded)
			db.SetBounds(2, 1, 80, 10)
			row := []string{"one", "first"}
			db.grid.SetData(cols, [][]string{row[:len(cols)]})
			parents := 0
			db.grid.OnParentClick = func() { parents++ }
			for _, tc := range []struct {
				p        theme.Palette
				trailing bool
			}{
				{theme.Default, true}, {theme.Light, true},
				{theme.MC, true}, {theme.MCRetro, false},
				{custom, true}, {leadingOnly, false},
				{trailingOnly, true}, {theme.Default, true},
			} {
				theme.SetPalette(tc.p)
				s := tuikittest.NewScreen(90, 12)
				db.Draw(s)
				r := db.grid.Bounds()
				sep := "|"
				if tc.p.GridVerticalSeparatorRune != 0 {
					sep = string(tc.p.GridVerticalSeparatorRune)
				}
				for _, y := range []int{r.Y, r.Y + 2} {
					x := r.X
					if got, _, _ := s.Get(x, y); got != " " {
						t.Errorf("embedded=%v cols=%v: leading separator at (%d,%d) = %q, want none against the frame", embedded, cols, x, y, got)
					}
					for col := range cols {
						x += db.grid.ColumnWidth(col)
						want := sep
						if col == len(cols)-1 && !tc.trailing {
							want = " "
						}
						if got, _, _ := s.Get(x-1, y); got != want {
							t.Errorf("embedded=%v cols=%v: separator at (%d,%d) = %q, want %q", embedded, cols, x-1, y, got, want)
						}
					}
				}
				if tc.p.GridShowParentRow {
					if got, _, _ := s.Get(r.X, r.Y+1); got != " " {
						t.Fatal("parent row drew a leading separator against the frame")
					}
					before := parents
					db.HandleKey(tcell.NewEventKey(tcell.KeyUp, "", 0))
					db.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", 0))
					if parents != before+1 {
						t.Fatal("separator change broke parent navigation")
					}
					db.HandleKey(tcell.NewEventKey(tcell.KeyDown, "", 0))
				}
				db.grid.SetSelectedCell(0, 0)
				if got := db.grid.SelectedCellsText(); got != "one" {
					t.Errorf("separator changed the copied cell: %q", got)
				}
			}
		}
	}
}
