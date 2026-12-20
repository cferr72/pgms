package tui

// panel_frame_test.go checks the panels that draw their title row through
// layout.TitleFrame: the body bounds below the row, and the row's activation
// (gossms panel_frame_test.go at f3a2af3, for pgMS's panels).

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// checkTitledBodyBounds checks the rect a titled panel gives its body.
func checkTitledBodyBounds(t *testing.T, p layout.Panel, body func() core.Rect) {
	t.Helper()
	for _, tc := range []struct {
		name string
		w, h int
		want core.Rect
	}{
		{"normal", 40, 10, core.Rect{X: 3, Y: 6, W: 40, H: 9}},
		{"one row", 40, 1, core.Rect{X: 3, Y: 6, W: 40}},
		{"no rows", 40, 0, core.Rect{X: 3, Y: 5, W: 40}},
		{"no columns", 0, 10, core.Rect{X: 3, Y: 6, H: 9}},
		{"restored", 40, 10, core.Rect{X: 3, Y: 6, W: 40, H: 9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.SetBounds(3, 5, tc.w, tc.h)
			if got := body(); got != tc.want {
				t.Errorf("body bounds = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTitleFramedPanelsGiveBodiesNoNegativeSize(t *testing.T) {
	a := newTestApp()
	qp := NewQueryPanel(a, "Query")
	t.Cleanup(qp.Close)
	// The session toolbar is the body's first row, then the splitter.
	t.Run("query", func(t *testing.T) {
		checkTitledBodyBounds(t, qp, func() core.Rect {
			r, s := qp.toolRect, qp.splitter.Bounds()
			if s.Y != r.Y+r.H || s.W != r.W || s.H < 0 {
				t.Errorf("query splitter %+v does not follow its toolbar %+v", s, r)
			}
			r.H += s.H
			return r
		})
	})
	pp := NewPlanPanel(a, "Plan", mustParsePlan(t, comparePlanJSON("orders_pkey", 1, 8)))
	t.Run("plan", func(t *testing.T) { checkTitledBodyBounds(t, pp, pp.planView.Bounds) })
	pic := readyPicturePanel(t, a, 40, 10)
	t.Run("picture", func(t *testing.T) {
		checkTitledBodyBounds(t, pic, func() core.Rect {
			r := pic.toolRect
			if pic.viewRect.Y != r.Y+r.H || pic.viewRect.W != r.W || pic.viewRect.H < 0 {
				t.Errorf("picture view %+v does not follow its toolbar %+v", pic.viewRect, r)
			}
			r.H += pic.viewRect.H
			return r
		})
	})
	db := NewDetailBrowser()
	t.Run("details", func(t *testing.T) { checkTitledBodyBounds(t, db, db.grid.Bounds) })
	embedded := NewDetailBrowser()
	embedded.setEmbedded(true)
	for _, h := range []int{10, 1, 0} {
		embedded.SetBounds(3, 5, 40, h)
		if got, want := embedded.grid.Bounds(), (core.Rect{X: 3, Y: 5, W: 40, H: h}); got != want {
			t.Errorf("embedded details at height %d: grid %+v, want the whole panel %+v", h, got, want)
		}
	}
	if !embedded.refreshButton().IsZero() {
		t.Error("an embedded browser kept a refresh button")
	}
}

// The titles the panels draw through TitleFrame follow the workspace focus,
// and QueryPanel's follows only its editor.
func TestTitleFramedPanelsLightTitleWithPanelFocus(t *testing.T) {
	a := newFrameApp(140, 35)
	s := screenOf(a)
	qp := NewQueryPanel(a, "Query")
	t.Cleanup(qp.Close)
	for _, tc := range []struct {
		name  string
		p     layout.Panel
		frame *layout.TitleFrame
	}{
		{"query", qp, qp.frame},
		{"plan", nil, nil},
		{"picture", nil, nil},
		{"details", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			switch tc.name {
			case "plan":
				pp := NewPlanPanel(a, "Plan", mustParsePlan(t, comparePlanJSON("orders_pkey", 1, 8)))
				tc.p, tc.frame = pp, pp.frame
			case "picture":
				pp := readyPicturePanel(t, a, 40, 10)
				tc.p, tc.frame = pp, pp.frame
			case "details":
				db := a.newDetailBrowser()
				tc.p, tc.frame = db, db.frame
			}
			a.jumpToPanel(a.panels.AddPanel(tc.p))
			a.focusPanels()
			a.layoutAll()
			a.draw()
			r := tc.frame.Bounds()
			if s.StyleAt(r.X+1, r.Y) != theme.StyleTitleActive() {
				t.Fatalf("focused %s panel title is not active", tc.name)
			}
			if tc.p == qp {
				qp.resultsFocused = true
				a.draw()
				if s.StyleAt(r.X+1, r.Y) != theme.StyleTitleInactive() {
					t.Fatal("query title stayed active with the results focused")
				}
				qp.resultsFocused = false
			}
			a.focusExplorer()
			a.draw()
			if s.StyleAt(r.X+1, r.Y) != theme.StyleTitleInactive() {
				t.Fatalf("%s panel title stayed active with Explorer focused", tc.name)
			}
		})
	}
}

// The Details title's ⟳ belongs to its HeaderBar: a press runs OnRefresh
// once, a disabled one is still the panel's, and a press beside it reaches
// the grid.
func TestDetailRefreshHeaderOwnsItsClick(t *testing.T) {
	db := NewDetailBrowser()
	db.SetBounds(0, 0, 60, 12)
	press := func(x, y int) bool {
		claimed := db.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
		db.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
		return claimed
	}
	r := db.refreshButton()
	if r.IsZero() || r.Y != 0 {
		t.Fatalf("refresh button at %+v, want on the title row", r)
	}
	if !press(r.X, r.Y) {
		t.Fatal("a press on a disabled refresh escaped the panel")
	}
	runs := 0
	db.OnRefresh = func() { runs++ }
	if claimed := press(r.X, r.Y); !claimed || runs != 1 {
		t.Fatalf("a refresh press claimed=%v ran %d times, want claimed and once", claimed, runs)
	}
	db.setEmbedded(true)
	if !db.refreshButton().IsZero() {
		t.Fatal("an embedded browser kept its refresh button")
	}
	press(r.X, r.Y)
	if runs != 1 {
		t.Fatal("a press where the hidden button was ran refresh")
	}
}
