package tui

import (
	"testing"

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
