package tui

import (
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/widgets"
)

// dialog_common.go holds the pgms-specific behaviours shared by dialogs: the
// focusable alias of Connect's own router, and the buttons of a progress view
// (Back Up, Restore, Back Up Globals), which need a *Task. The generic
// operations over a focus ring are tuikit's, in dialogs/focus_ring.go.

// focusable is a dialog's focus-ring entry: any tuikit control that takes
// keyboard focus. Ask a ring entry for more through core's other control
// interfaces (core.Enabler, core.KeyHandler), not a switch over widget types.
type focusable = core.Focusable

// progressActions are a progress view's buttons (gossms daa66e5,
// dialog_common.go): Hide while the task runs, cancelLabel to ask it to stop,
// and Close — the one button left — once it has finished. A Cancel pressed on
// a task that finished since the last draw closes too.
func progressActions(task *Task, cancelLabel string, hide func()) []widgets.ButtonAction {
	label := "Hide"
	if task != nil && task.Done {
		label = "Close"
	}
	actions := []widgets.ButtonAction{{ID: "progress-dismiss", Label: label, Run: hide}}
	if task == nil || !task.Done {
		actions = append(actions, widgets.ButtonAction{
			ID: "progress-cancel", Label: cancelLabel, Run: func() {
				if task == nil || task.Done {
					hide()
				} else {
					task.Cancel()
				}
			},
		})
	}
	return actions
}

func progressButtonGroup(task *Task, cancelLabel string, hide func()) *widgets.ButtonGroup {
	group := widgets.NewButtonGroup(progressActions(task, cancelLabel, hide))
	group.SetOptions(dialogs.ModalButtonOptions("progress-dismiss", hide, nil))
	return group
}

// syncProgressButtons gives modal the progress view's buttons and drops
// Cancel once the task is done; called before each draw, key and mouse event.
func syncProgressButtons(modal *dialogs.ModalDialog, task *Task, cancelLabel string, hide func()) {
	group := modal.ButtonGroup()
	if group.DefaultID() != "progress-dismiss" {
		modal.SetButtonGroup(progressButtonGroup(task, cancelLabel, hide))
	} else if task != nil && task.Done && group.Len() != 1 {
		group.SetActions(progressActions(task, cancelLabel, hide))
	}
}
