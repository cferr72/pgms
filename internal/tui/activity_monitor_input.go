package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
)

// hScrollStep is one horizontal scroll step; one column is too slow across a
// 150-column canvas.
const hScrollStep = 4

// HandleKey routes keys for the active tab: the group first (Tab cycles
// the tabs, an open grid popup takes everything, the page its own keys),
// then the panel's letter shortcuts. Unhandled keys return false, including
// a scroll key at its boundary, so the keyboard can always leave.
func (am *ActivityMonitor) HandleKey(ev *tcell.EventKey) bool {
	if am.tabBar().HandleKey(ev) {
		return true
	}
	if ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0 {
		return am.handleRune(core.EvRune(ev))
	}
	return false
}

// handleRune routes Refresh, the dashboards' Pause and rate keys, and a
// process tab's switches.
func (am *ActivityMonitor) handleRune(r rune) bool {
	if pt := am.procTab(); pt != nil {
		if i := pt.optionByKey(r); i >= 0 {
			pt.toggleOption(i)
			return true
		}
	}
	switch r {
	case 'p', 'P':
		if !am.tab.canvasTab() {
			return false
		}
		// Through the toolbar's Pause, so a stopped collector's Retry-only
		// toolbar leaves the key nothing to pause.
		am.tools.RunID("pause")
		return true
	case 'r', 'R':
		am.refreshTools.RunCell(0)
		return true
	case '+', '=':
		// Faster: a shorter interval, earlier in the list.
		return am.tab.canvasTab() && am.rateEnabled() && am.setRate(am.feed().rateIdx-1)
	case '-', '_':
		return am.tab.canvasTab() && am.rateEnabled() && am.setRate(am.feed().rateIdx+1)
	}
	return false
}

// HandleMouse delegates the header's refresh button, the strip, the tool
// row, the page and captured gestures to the group.
func (am *ActivityMonitor) HandleMouse(ev *tcell.EventMouse) bool {
	return am.tabBar().HandleMouse(ev)
}
