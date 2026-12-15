package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// amCanvasPage is a dashboard tab (History, Sample) as a page of the
// panel's TabGroup (gossms's activity_monitor_canvas.go at e87fac0): the
// group owns page selection, geometry, focus and input routing; the page
// owns its viewport, the canvas blit and the pinned tooltip.
type amCanvasPage struct {
	am    *ActivityMonitor
	tab   amTab
	rect  core.Rect
	press core.PressLatch
}

// Bounds implements controls.TabContent.
func (p *amCanvasPage) Bounds() core.Rect { return p.rect }

// SetBounds places the page; the showing one also sets the panel's content
// and viewport rects, which the canvas size and the tooltip read.
func (p *amCanvasPage) SetBounds(x, y, w, h int) {
	p.rect = core.Rect{X: x, Y: y, W: w, H: h}
	if p.tab == p.am.tab {
		p.am.contentRect = p.rect
		// Scrollbars are always present: bars appearing on overflow change
		// the viewport, which changes overflow, oscillating at certain sizes.
		p.am.viewRect = core.Rect{X: x, Y: y, W: max(w-1, 0), H: max(h-1, 0)}
	}
}

// Draw blits the visible window of the dashboard's fixed-size off-screen
// canvas, then the scrollbars and the pinned tooltip. Panel proportions
// never depend on the viewport.
func (p *amCanvasPage) Draw(s tcell.Screen) {
	am := p.am
	core.FillRect(s, p.rect, ' ', theme.StylePanel())
	if am.viewRect.W <= 0 || am.viewRect.H <= 0 {
		return
	}
	cw, ch := am.canvasSize()
	c := am.dashboardCanvas(cw, ch)
	// Clamped here too: a resize can shrink the canvas under an older scroll
	// offset.
	vp := am.viewport()
	am.panned(vp.Clamp())
	c.Blit(s, core.Rect{X: vp.X, Y: vp.Y, W: am.viewRect.W, H: am.viewRect.H}, am.viewRect)
	pal := theme.Active()
	track := tcell.StyleDefault.Background(pal.GridHeader).Foreground(pal.Border)
	vp.DrawScrollbars(s, track, theme.StyleScrollThumb())
	// Last, so the tooltip sits on top. Re-resolved against the freshly
	// rebuilt hit map, moving it onto its sample's current column.
	am.refreshTooltip()
	am.drawTooltip(s, c)
}

// HandleKey scrolls the canvas: arrows, PgUp/PgDn, Home and End (column
// kept). A scroll key at its boundary returns false, so the keyboard can
// always leave.
func (p *amCanvasPage) HandleKey(ev *tcell.EventKey) bool {
	_, moved := p.am.viewport().ScrollKey(ev, hScrollStep)
	return p.am.panned(moved)
}

// HandleMouse scrolls by wheel and scrollbar drag, and pins (or dismisses)
// the tooltip on a click in the plot.
func (p *amCanvasPage) HandleMouse(ev *tcell.EventMouse) bool {
	am := p.am
	if p.press.Release(ev) {
		am.vp[p.tab].Release()
		return false
	}
	vp := am.viewport()
	mx, my := ev.Position()
	if _, _, wheel := core.WheelDelta(ev, hScrollStep, 1); wheel {
		if p.press.Held() || !am.viewRect.Contains(mx, my) {
			return false
		}
		_, moved := vp.Wheel(ev, hScrollStep, 1)
		return am.panned(moved)
	}
	fresh := p.press.Fresh(ev)
	x, y := vp.X, vp.Y
	// core.Viewport's latch keeps control once the pointer leaves the bar;
	// any event the bars took is theirs, moved or not.
	if vp.HandleScrollbars(ev, fresh) {
		am.panned(vp.X != x || vp.Y != y)
		return true
	}
	if !fresh {
		return false
	}
	if am.viewRect.Contains(mx, my) {
		// A showing tooltip is dismissed by the next click, which does
		// nothing else, so one click never closes one box and opens another.
		if am.tooltip != nil {
			am.tooltip = nil
		} else {
			am.tooltip = am.pinTooltip(mx, my)
		}
		return true
	}
	return false
}
