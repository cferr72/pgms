package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// amBenchWidth keeps the History canvas at its fixed width, as on a normal
// terminal.
const amBenchWidth = 120

// A cache hit must equal a fresh render; any difference is an unnoticeable
// stale dashboard.
func TestActivityMonitorCachedCanvasMatchesAFreshRender(t *testing.T) {
	am := newTestActivityMonitor(amBenchWidth, 40)
	amWithSamples(am, 900)

	cached := am.canvas().Render()
	if am.canvas().Render() != cached {
		t.Fatal("a second draw with nothing changed re-rendered the canvas")
	}
	am.canvas().Invalidate()
	if !slices.Equal(am.canvas().Render().Rows(), cached.Rows()) {
		t.Fatal("the cached canvas differs from a fresh render")
	}
}

// The cache must not outlive its data.
func TestActivityMonitorCanvasCacheInvalidation(t *testing.T) {
	am := newTestActivityMonitor(amBenchWidth, 40)
	amWithSamples(am, 30)
	before := am.canvas().Render().Rows()

	s := amSample(30)
	s.Databases.CommitsSec = 4000
	am.store.Append(s)
	am.rebuild()
	if slices.Equal(before, am.canvas().Render().Rows()) {
		t.Error("a new sample left the cached canvas in place")
	}

	// The time scale is drawn from the rate, so it redraws without a sample.
	rated := am.canvas().Render()
	am.setRate(3)
	if am.canvas().Render() == rated {
		t.Error("a new rate left the cached canvas in place")
	}
	paused := am.canvas().Render()
	am.setPaused(true)
	if am.canvas().Render() == paused {
		t.Error("pausing left the cached canvas in place")
	}
}

// Every canvas cell must carry a background: a colourless one shows the
// screen's default ground, and DimArea skips it behind a dialog.
func TestActivityMonitorCanvasLeavesNoCellColourless(t *testing.T) {
	for _, tab := range []amTab{amTabHistory, amTabSample} {
		am := newTestActivityMonitor(amBenchWidth, 40)
		amWithSamples(am, 30)
		am.setTab(tab)
		cw, ch := am.canvas().CanvasSize()
		c := am.canvas().Render()
		for y := range ch {
			for x := range cw {
				if _, st, _ := c.Get(x, y); !st.GetBackground().Valid() {
					t.Fatalf("tab %v: cell (%d,%d) has no background", tab, x, y)
				}
			}
		}
	}
}

// A theme switch must re-render: a paused monitor gets no new sample to do it.
func TestActivityMonitorCanvasFollowsAPaletteSwitch(t *testing.T) {
	saved := *theme.Active()
	defer theme.SetPalette(saved)

	theme.SetPalette(theme.Default)
	am := newTestActivityMonitor(amBenchWidth, 40)
	amWithSamples(am, 30)
	before := am.canvas().Render()
	theme.SetPalette(theme.Light)
	if am.canvas().Render() == before {
		t.Error("switching to Light left the cached canvas in place")
	}
}

// A scrollbar drag is a pan: the pin would point at what was scrolled away.
func TestActivityMonitorScrollbarDragDismissesTheTooltip(t *testing.T) {
	am := newTestActivityMonitor(150, 40)
	amWithSamples(am, 30)
	amRender(am, 150, 40)
	hit, view := am.canvas().PlotHits()[0], am.viewport().View
	amClick(am, view.X+hit.Plot.Right()-1-am.viewport().X, view.Y+hit.Plot.Y)
	if am.tooltip == nil {
		t.Fatal("no tooltip to test with")
	}
	amClick(am, view.Right(), view.Bottom()-1)
	if am.viewport().Y == 0 || am.tooltip != nil {
		t.Errorf("after the drag: scrolled to %d, tooltip %v", am.viewport().Y, am.tooltip)
	}
}

// A click in a monitor narrower or shorter than the readout still shows it,
// fitted: Pin.Draw alone drew nothing, and the next click only dismissed the
// box nobody saw. One that fits is placed as Pin.Draw places it.
func TestActivityMonitorReadoutFitsASmallPanel(t *testing.T) {
	for _, c := range []struct {
		name string
		w, h int
	}{{"roomy", 150, 40}, {"narrow", 34, 40}, {"short", 60, 10}} {
		t.Run(c.name, func(t *testing.T) {
			am := newTestActivityMonitor(c.w, c.h)
			amWithSamples(am, 30)
			amRender(am, c.w, c.h)
			hit, vp := am.canvas().PlotHits()[0], am.viewport()
			vp.X = max(0, hit.Plot.Right()-vp.View.W)
			vp.Y = max(0, hit.TimeRow.Y-vp.View.H+1)
			x, y := vp.ToScreen(hit.Plot.Right()-1, hit.Plot.Bottom()-1)
			if am.tooltip = am.pinTooltip(x, y); am.tooltip == nil {
				t.Fatal("setup: the click pinned nothing")
			}
			w, h := charts.ReadoutSize(am.tooltip.Time, am.tooltip.Rows)
			fits := w <= vp.View.W && h <= vp.View.H
			if fits != (c.name == "roomy") {
				t.Fatalf("setup: a %dx%d box in a %dx%d view", w, h, vp.View.W, vp.View.H)
			}
			canvas := am.canvas().Render()
			got, plain := tuikittest.NewScreen(c.w, c.h), tuikittest.NewScreen(c.w, c.h)
			am.drawTooltip(got, canvas)
			am.tooltip.Draw(plain, canvas, vp)
			if fits {
				if !slices.Equal(got.Rows(), plain.Rows()) {
					t.Error("a readout that fits was not placed as Pin.Draw places it")
				}
				return
			}
			if value := am.tooltip.Rows[0].Value; !strings.Contains(strings.Join(got.Rows(), "\n"), value+" │") {
				t.Errorf("the fitted readout does not show %q:\n%s", value, strings.Join(got.Rows(), "\n"))
			}
		})
	}
}

// The rate cells follow the accepted rate silently, and one captured before
// its tab or panel lost the feed acts no more (gossms 20534d0).
func TestActivityChoicesRefreshSilentlyAndRetireOnRoundTrip(t *testing.T) {
	am := newTestActivityMonitor(240, 30)
	am.SetActive(true)
	amRender(am, 240, 30)
	action := am.tools.Cells[0].Action
	am.act.rateIdx = 2
	amRender(am, 240, 30)
	if !am.tools.Cells[2].Selected || am.tools.Cells[0].Selected {
		t.Fatal("the cells do not follow the accepted rate")
	}
	action()
	if am.act.rateIdx != 0 {
		t.Fatal("an ordinary draw retired a cell of the same feed")
	}
	for name, leave := range map[string]func(){
		"tab":   func() { am.setTab(amTabProcesses); am.setTab(amTabHistory) },
		"panel": func() { am.SetActive(false); am.SetActive(true) },
	} {
		am.setRate(2)
		amRender(am, 240, 30)
		old := am.tools.Cells[0].Action
		leave()
		old()
		if am.act.rateIdx != 2 {
			t.Fatalf("an action survived the %s round trip", name)
		}
		amRender(am, 240, 30)
		cell := am.tools.Cells[0].Rect
		amClick(am, cell.X+1, cell.Y)
		if am.act.rateIdx != 0 {
			t.Fatalf("a fresh rate click failed after the %s round trip", name)
		}
	}
}

// BenchmarkActivityMonitorDraw is a frame from cache: blit, scrollbars, chrome
// — the per-keystroke cost.
func BenchmarkActivityMonitorDraw(b *testing.B) {
	am := newTestActivityMonitor(amBenchWidth, 40)
	amWithSamples(am, 900)
	s := core.NewBuffer(amBenchWidth, 40)
	for b.Loop() {
		am.Draw(s)
	}
}

// A click on a stopped collector's rates, or +/-, changes nothing.
func TestActivityMonitorStoppedCollectorRatesAreGreyed(t *testing.T) {
	am := newTestActivityMonitor(240, 30)
	am.act.started, am.act.collecting = true, false
	am.buildTools()
	amRender(am, 240, 30)
	cell := am.tools.Cells[2].Rect
	am.HandleMouse(tcell.NewEventMouse(cell.X+1, cell.Y, tcell.Button1, 0))
	am.HandleMouse(tcell.NewEventMouse(cell.X+1, cell.Y, tcell.ButtonNone, 0))
	if am.act.rateIdx != defaultRateIdx || amRune(am, '-') {
		t.Error("a stopped collector's rate changed")
	}
}
