package tui

import (
	"context"
	"slices"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/loop"
	"github.com/radix29/tuikit/widgets"
)

// A finished task leaves Close as the only outcome whichever button has
// focus: Cancel on a task that finished between the draw and the key press
// would cancel nothing while looking like it did something.
func TestRunProgressButtonHidesOnAFinishedOrAbsentTask(t *testing.T) {
	for _, tt := range []struct {
		name string
		task *Task
	}{
		{"no task", nil},
		{"finished task", &Task{}},
	} {
		for _, btn := range []widgets.ButtonID{"progress-dismiss", "progress-cancel"} {
			hidden := false
			if tt.task != nil {
				tt.task.Done = false
			}
			group := progressButtonGroup(tt.task, "Cancel", func() { hidden = true })
			if tt.task != nil {
				tt.task.Done = true
			}
			group.Run(btn)
			if !hidden {
				t.Errorf("%s, button %s: did not hide", tt.name, btn)
			}
		}
	}
}

// Hide leaves a running task running; Cancel stops it and keeps the view up.
func TestRunProgressButtonCancelsARunningTask(t *testing.T) {
	var reg loop.Tasks
	for _, tt := range []struct {
		btn               widgets.ButtonID
		cancelled, hidden bool
	}{{"progress-cancel", true, false}, {"progress-dismiss", false, true}} {
		task, ctx := reg.Start(context.Background(), "Backup")
		hidden := false
		progressButtonGroup(task, "Cancel", func() { hidden = true }).Run(tt.btn)
		if (ctx.Err() != nil) != tt.cancelled || hidden != tt.hidden {
			t.Errorf("%s: cancelled %v, hidden %v", tt.btn, ctx.Err() != nil, hidden)
		}
	}
}

// A task finishing under a focused Cancel makes the next Enter Close, in each
// of the three progress views.
func TestProgressCompletionRetiresTheSelectedCancelBeforeEnter(t *testing.T) {
	type view interface {
		HandleKey(*tcell.EventKey) bool
	}
	for name, open := range map[string]func(*Task) (view, *dialogs.ModalDialog){
		"backup": func(task *Task) (view, *dialogs.ModalDialog) {
			d := NewBackupDialog(nil)
			d.mode, d.task = backupModeProgress, task
			return d, &d.ModalDialog
		},
		"globals": func(task *Task) (view, *dialogs.ModalDialog) {
			d := NewGlobalsDialog(nil)
			d.mode, d.task = backupModeProgress, task
			return d, &d.ModalDialog
		},
		"restore": func(task *Task) (view, *dialogs.ModalDialog) {
			d := NewRestoreDialog(nil)
			d.task = task
			d.setMode(restoreModeProgress)
			return d, &d.ModalDialog
		},
	} {
		t.Run(name, func(t *testing.T) {
			var reg loop.Tasks
			task, ctx := reg.Start(context.Background(), "fixture")
			d, modal := open(task)
			modal.Show()
			d.HandleKey(key(tcell.KeyRight))
			if modal.ButtonGroup().FocusedID() != "progress-cancel" {
				t.Fatal("Right did not reach the running task's Cancel")
			}
			task.Done = true
			d.HandleKey(key(tcell.KeyEnter))
			if modal.Visible() || ctx.Err() != nil {
				t.Fatal("a finished task's Enter pressed Cancel, not Close")
			}
			if got := modal.ButtonGroup().Labels(); !slices.Equal(got, []string{"Close"}) {
				t.Errorf("buttons %v, want Close alone", got)
			}
		})
	}
}
