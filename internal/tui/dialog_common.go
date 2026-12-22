package tui

import (
	"github.com/radix29/tuikit/core"
)

// dialog_common.go holds the pgms-specific behaviours shared by the
// hand-rolled dialogs — the ones that lay out widgets directly and drive focus
// with a flat slice (dialogs.FieldRing), rather than delegating to
// propsheet.Form's rows: Back Up, Restore and Back Up Globals (Connect keeps a
// router of its own over the same alias). The generic operations over that focus ring are tuikit's, in
// dialogs/focus_ring.go and dialogs/field_ring.go.

// focusable is a dialog's focus-ring entry: any tuikit control that takes
// keyboard focus. Ask a ring entry for more through core's other control
// interfaces (core.Enabler, core.KeyHandler), not a switch over widget types.
type focusable = core.Focusable

// runProgressButton presses a progress view's button (gossms
// 1613e24866d7, dialog_common.go): Hide while the task runs, Cancel to ask
// it to stop, and Close — the one button left — once it has finished.
func runProgressButton(task *Task, btnFocus int, hide func()) {
	if task == nil || task.Done {
		hide()
		return
	}
	switch btnFocus {
	case 0:
		hide()
	case 1:
		task.Cancel()
	}
}
