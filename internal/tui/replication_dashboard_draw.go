package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// replication_dashboard_draw.go is the Replication Dashboard's layout,
// drawing and input (gossms's ag_dashboard_draw.go and the input half of
// ag_dashboard.go): the shared monitor header, a summary and a note line,
// three titled grids, a key hint row.

// rdHeaderRows is the monitor header (connection, refresh time), the
// summary line and the note line.
const rdHeaderRows = 3

// rdGridChrome is a DataGrid's non-data lines (header, separator, status
// bar); rdMinGrid the least a shown grid gets, one data row.
const (
	rdGridChrome = 3
	rdMinGrid    = rdGridChrome + 1
)

// SetBounds splits header, the three sections and the hint. Each section
// is sized to its rows when all fit (few, as gossms's replica grid); when
// not, a section wanting less than an even share gets its want and the
// others share the rest. Too short for every section, the later ones get
// none.
func (d *ReplicationDashboard) SetBounds(x, y, w, h int) {
	d.rect = core.Rect{X: x, Y: y, W: w, H: h}
	avail := h - rdHeaderRows - 1 // less the hint row
	wants := make([]int, rdSectionCount)
	for i, sec := range d.sections {
		wants[i] = max(len(sec.rows)+rdGridChrome, rdMinGrid)
	}
	heights := rdSplit(avail, wants)
	top := y + rdHeaderRows
	for i, sec := range d.sections {
		sec.rect = core.Rect{X: x, Y: top + 1, W: w} // below the section's bar
		if heights[i] > 0 {
			sec.rect.H = heights[i]
			top += 1 + heights[i]
		}
		sec.grid.SetBounds(sec.rect.X, sec.rect.Y, sec.rect.W, sec.rect.H)
	}
	if !rdGridHasDataSpace(d.sections[d.focus].rect) {
		d.FocusEntry(false)
	}
}

// rdSplit divides avail lines (each shown section also spending one on its
// bar) among sections wanting wants lines of grid, as SetBounds says.
func rdSplit(avail int, wants []int) []int {
	n := len(wants)
	heights := make([]int, n)
	// How many sections fit at all, each at its least.
	shown := min(n, max(0, avail/(1+rdMinGrid)))
	if shown == 0 {
		return heights
	}
	room := avail - shown // less the bars
	total := 0
	for _, w := range wants[:shown] {
		total += w
	}
	if total <= room {
		copy(heights, wants[:shown])
		heights[shown-1] += room - total
		return heights
	}
	// Water-filling: a section wanting no more than an even share of what
	// is left gets its want; the rest share evenly, the last taking the
	// remainder.
	pending := make([]int, shown)
	for i := range pending {
		pending[i] = i
	}
	for fixed := true; fixed; {
		fixed = false
		share := room / len(pending)
		for k, i := range pending {
			if wants[i] <= share {
				heights[i], room = wants[i], room-wants[i]
				pending = slices.Delete(pending, k, k+1)
				fixed = true
				break
			}
		}
	}
	share := room / len(pending)
	for _, i := range pending {
		heights[i] = share
	}
	heights[pending[len(pending)-1]] += room - share*len(pending)
	return heights
}

func (d *ReplicationDashboard) Draw(s tcell.Screen) {
	d.DrawContent(s)
	d.DrawOverlay(s)
}

func (d *ReplicationDashboard) DrawContent(s tcell.Screen) {
	core.FillRect(s, d.rect, ' ', theme.StylePanel())
	d.drawHeader(s)
	for i, sec := range d.sections {
		if sec.rect.H <= 0 {
			continue
		}
		d.drawSectionBar(s, sec.rect.Y-1, sec.title)
		sec.grid.Focus(d.active && d.focus == i)
		sec.grid.Draw(s)
	}
	d.drawHint(s)
}

func (d *ReplicationDashboard) DrawOverlay(s tcell.Screen) {
	// Overlays after every grid so a "Show Value" popup isn't painted over
	// by the next section bar.
	for _, sec := range d.sections {
		sec.grid.DrawOverlay(s)
	}
}

// drawSectionBar draws a section title strip, the one the Activity Monitor
// draws.
func (d *ReplicationDashboard) drawSectionBar(s tcell.Screen, y int, title string) {
	if y < d.rect.Y || y >= d.rect.Bottom() {
		return
	}
	charts.DrawSectionBar(s, core.Rect{X: d.rect.X, Y: y, W: d.rect.W, H: charts.SectionBarHeight}, title, nil)
}

// drawHeader is the Activity Monitor's connection header (gossms 597bb9f
// shares it with Replication Monitor), then the summary and the note.
func (d *ReplicationDashboard) drawHeader(s tcell.Screen) {
	if d.rect.H < rdHeaderRows {
		clip := core.NewClipScreen(s)
		clip.SetClip(d.rect)
		s = clip
	}
	h := connectionHeader(d.app, d.conn)
	h.SampleAt, h.Paused = d.snap.at, d.paused.Load()
	dashboard.DrawMonitorHeader(s, core.Rect{X: d.rect.X, Y: d.rect.Y, W: d.rect.W, H: 1}, h)

	pal := theme.Active()
	base := theme.StylePanel()
	w := d.rect.W - 2
	if w <= 0 {
		return
	}
	left, top := d.rect.X+1, d.rect.Y+1
	summary := "Reading..."
	if d.snap.ok() {
		summary = rdRoleSummary(d.snap)
	}
	// The summary stops short of the rate at its right end rather than
	// running under it.
	state := d.refreshState()
	sw := w
	if state != "" {
		sw = max(0, w-core.DisplayWidth(state)-3)
	}
	core.DrawTextClipped(s, left, top, sw, base.Bold(true), summary)
	core.DrawTextRight(s, left, top, w, base.Foreground(pal.TextDim), state)
	style := base.Foreground(pal.TextDim)
	if d.err != nil {
		style = base.Foreground(pal.Error)
	}
	core.DrawTextClipped(s, left, top+1, w, style, d.note())
}

// refreshState is the summary line's right end: the reading's age, once
// stale enough to matter (the header has its time, the hint the rate).
func (d *ReplicationDashboard) refreshState() string {
	if d.paused.Load() || !d.snap.ok() {
		return ""
	}
	if age := time.Since(d.snap.at); age > 2*d.rate() {
		return fmt.Sprintf("(%ds old)", int(age.Seconds()))
	}
	return ""
}

// note is the header's third line: the last refresh error, else what the
// server withheld, else what Enter does.
func (d *ReplicationDashboard) note() string {
	switch {
	case d.err != nil && d.snap.ok():
		return "Last refresh failed, showing the previous reading: " + displayError(d.err).Error()
	case d.err != nil:
		return displayError(d.err).Error()
	case !d.snap.ok():
		return ""
	case rdDetailsHidden(d.snap):
		return "The server shows WAL sender and receiver details only to roles with pg_read_all_stats."
	case d.snap.receiver == nil && len(d.snap.senders) == 0 && len(d.snap.slots) == 0 && len(d.snap.subs) == 0:
		return "Nothing replicates from or to this server: no WAL sender, slot or subscription."
	}
	return "Enter on a sender or a subscription goes to its slot; on a slot, to the sender using it."
}

func (d *ReplicationDashboard) drawHint(s tcell.Screen) {
	y := d.rect.Bottom() - 1
	if y <= d.rect.Y || d.rect.W <= 2 {
		return
	}
	pal := theme.Active()
	style := theme.StyleMenuBar()
	core.FillRect(s, core.Rect{X: d.rect.X, Y: y, W: d.rect.W, H: 1}, ' ', style)
	resume := "P Pause"
	if d.paused.Load() {
		resume = "P Resume"
	}
	hint := strings.Join([]string{"F5 Refresh", resume, "+/- Rate: " + rdRateLabels[d.rateIdx.Load()], "Enter Go to slot/sender", "Tab Switch grid", "Ctrl+C Copy"}, "   ")
	core.DrawTextClipped(s, d.rect.X+1, y, d.rect.W-2, style.Foreground(pal.TextDim), hint)
}

// -- input ---------------------------------------------------------------------

func rdGridHasDataSpace(r core.Rect) bool { return r.W > 0 && r.H > rdGridChrome }

// shownSections is the indexes of the sections with room for data, in
// order: the ones Tab visits.
func (d *ReplicationDashboard) shownSections() []int {
	var out []int
	for i, sec := range d.sections {
		if rdGridHasDataSpace(sec.rect) {
			out = append(out, i)
		}
	}
	return out
}

// FocusEntry implements core.FocusEntrant: it lands focus on the first shown
// section (Tab from Object Explorer), or the last when reverse (Shift+Tab).
func (d *ReplicationDashboard) FocusEntry(reverse bool) {
	shown := d.shownSections()
	switch {
	case len(shown) == 0:
		d.focus = 0
	case reverse:
		d.focus = shown[len(shown)-1]
	default:
		d.focus = shown[0]
	}
}

// grid is the focused section's grid, or nil when it has no room.
func (d *ReplicationDashboard) grid() *controls.DataGrid {
	sec := d.sections[d.focus]
	if !rdGridHasDataSpace(sec.rect) {
		return nil
	}
	return sec.grid
}

// overlayGrid returns the grid whose cell menu or value popup is open, or
// nil. The overlay is drawn last and gets first refusal of every event.
func (d *ReplicationDashboard) overlayGrid() *controls.DataGrid {
	grids := make([]*controls.DataGrid, len(d.sections))
	for i, sec := range d.sections {
		grids[i] = sec.grid
	}
	g, _ := core.OpenOverlay(grids...)
	return g
}

// OverlayActive implements layout.OverlayPanel.
func (d *ReplicationDashboard) OverlayActive() bool { return d.overlayGrid() != nil }

// overlayRouted hands an event's outcome back, installing a deferred
// reading once its overlay and grid gesture have finished.
func (d *ReplicationDashboard) overlayRouted(handled bool) bool {
	if d.deferred != nil && d.overlayGrid() == nil {
		if _, held := d.dragZone.Owner(); !held {
			r := d.deferred
			d.apply(r.snap, r.err)
		}
	}
	return handled
}

// HandleKey handles panel keys and passes the rest to the focused grid,
// returning its answer so app accelerators aren't swallowed.
func (d *ReplicationDashboard) HandleKey(ev *tcell.EventKey) bool {
	// An open cell menu takes Enter for its item, not a drill-down.
	if g := d.overlayGrid(); g != nil {
		return d.overlayRouted(g.HandleKey(ev))
	}
	switch ev.Key() {
	case tcell.KeyF5:
		d.forceRefresh()
		return true
	case tcell.KeyEnter:
		if d.drill() {
			return true
		}
	case tcell.KeyTab, tcell.KeyBacktab:
		return d.tab(ev.Key() == tcell.KeyBacktab || ev.Modifiers()&tcell.ModShift != 0)
	case tcell.KeyRune:
		if ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) != 0 {
			return false
		}
		switch core.EvRune(ev) {
		case 'p', 'P':
			d.paused.Store(!d.paused.Load())
			return true
		case '+', '=':
			// Faster: a shorter interval, earlier in the list.
			return d.setRate(int(d.rateIdx.Load()) - 1)
		case '-', '_':
			return d.setRate(int(d.rateIdx.Load()) + 1)
		}
	}
	if g := d.grid(); g != nil {
		return g.HandleKey(ev)
	}
	return false
}

// tab moves focus to the next shown section, or the previous when
// reverse. Tab past the last leaves the panel (false), landing back on the
// first next time; Shift+Tab before the first leaves too, but wraps to the
// last with Object Explorer hidden (gossms's rule).
func (d *ReplicationDashboard) tab(reverse bool) bool {
	shown := d.shownSections()
	pos := -1
	for i, s := range shown {
		if s == d.focus {
			pos = i
		}
	}
	switch {
	case len(shown) == 0:
		return false
	case reverse && pos > 0:
		d.focus = shown[pos-1]
		return true
	case reverse && d.app.explorerHidden():
		d.focus = shown[len(shown)-1]
		return true
	case reverse:
		return false
	case pos >= 0 && pos < len(shown)-1:
		d.focus = shown[pos+1]
		return true
	}
	d.focus = shown[0]
	return false
}

// HandleMouse routes a press to the grid under it and moves focus with it,
// so wheel and keys act on the same grid; the rest of the gesture follows
// the press (dragZone).
func (d *ReplicationDashboard) HandleMouse(ev *tcell.EventMouse) bool {
	if ev.Buttons() == tcell.ButtonNone {
		// The release ends the gesture wherever the pointer is, so every
		// grid sees it (ARCHITECTURE.md § The mouseDragging idiom).
		for _, sec := range d.sections {
			sec.grid.HandleMouse(ev)
		}
		d.dragZone.Release()
		return d.overlayRouted(false)
	}
	if g := d.overlayGrid(); g != nil {
		return d.overlayRouted(g.HandleMouse(ev))
	}
	// The owning grid takes every button mid-gesture, the wheel included.
	if zone, held := d.dragZone.Owner(); held {
		if zone < rdSectionCount {
			return d.sections[zone].grid.HandleMouse(ev)
		}
		return true
	}
	x, y := ev.Position()
	for i, sec := range d.sections {
		if sec.rect.Contains(x, y) {
			d.focus = i
			d.dragZone.Arm(ev, i)
			return sec.grid.HandleMouse(ev)
		}
	}
	if d.rect.Contains(x, y) {
		d.dragZone.Arm(ev, rdSectionCount)
	}
	return false
}

// FocusedClipboardTarget implements core.ClipboardHost: the focused grid
// while it holds a selection, else nothing (as TopQueriesPanel's).
func (d *ReplicationDashboard) FocusedClipboardTarget() core.ClipboardTarget {
	if g := d.grid(); g != nil && g.HasSelection() {
		return g
	}
	return nil
}

// -- drill-down ----------------------------------------------------------------

// drill is Enter: from a sender or a subscription to its slot, from a slot
// to the sender (its active PID) using it. False when the panel is too short
// to show the focused row (gossms 8a9690e) or the row has nothing to go to, so the grid gets the key; a target that is not listed
// says why on the status bar.
func (d *ReplicationDashboard) drill() bool {
	g := d.grid()
	if g == nil || !d.snap.ok() {
		return false
	}
	row := g.SelectedRow()
	if row < 0 {
		return false
	}
	switch d.focus {
	case rdSenders:
		if row >= len(d.snap.senders) || d.snap.senders[row].SlotName == "" {
			return false
		}
		return d.goToSlot(d.snap.senders[row].SlotName, "")
	case rdSubscriptions:
		if row >= len(d.snap.subs) {
			return false
		}
		sub := d.snap.subs[row].sub
		if sub == nil || sub.SlotName == "" {
			return false
		}
		return d.goToSlot(sub.SlotName, "on its publisher")
	case rdSlots:
		if row >= len(d.snap.slots) || d.snap.slots[row].ActivePID == 0 {
			return false
		}
		pid := d.snap.slots[row].ActivePID
		for i, w := range d.snap.senders {
			if w.PID == pid {
				d.goTo(rdSenders, i)
				return true
			}
		}
		// A temporary slot's creating session, not a WAL sender.
		d.app.setStatus(fmt.Sprintf("Slot %s is used by process %d, which is not a WAL sender", d.snap.slots[row].Name, pid))
		return true
	}
	return false
}

// goToSlot focuses the slots grid on name; absent, the status bar says so,
// where elsewhere names where it might be instead.
func (d *ReplicationDashboard) goToSlot(name, elsewhere string) bool {
	for i, s := range d.snap.slots {
		if s.Name == name {
			d.goTo(rdSlots, i)
			return true
		}
	}
	msg := "Slot " + name + " is not on this server"
	if elsewhere != "" {
		msg += " — it is " + elsewhere
	}
	d.app.setStatus(msg)
	return true
}

// goTo focuses section sec on row, when the section has room to show it.
func (d *ReplicationDashboard) goTo(sec, row int) {
	if !rdGridHasDataSpace(d.sections[sec].rect) {
		d.app.setStatus("Enlarge the panel to show " + strings.ToLower(d.sections[sec].title))
		return
	}
	d.focus = sec
	d.sections[sec].grid.SetSelectedRow(row)
}
