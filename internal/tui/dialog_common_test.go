package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/loop"
	"github.com/radix29/tuikit/widgets"
)

// lastTask is the newest Background Task, nil before the first.
func lastTask(a *App) *Task {
	all := a.tasks.All()
	if len(all) == 0 {
		return nil
	}
	return all[len(all)-1]
}

// lastTaskDone reports whether a run has started and finished.
func lastTaskDone(a *App) bool {
	task := lastTask(a)
	return task != nil && task.Done
}

// progressMessage is the message a dialog's progress view shows, its wrapped
// rows joined, and the style it is drawn in.
func progressMessage(t *testing.T, d interface {
	SetScreen(tcell.Screen)
	Relayout()
	Draw(tcell.Screen)
	InnerRect() core.Rect
	ButtonRowY() int
}) (string, tcell.Style) {
	t.Helper()
	s := showOn(d, 100, 40)
	top := s.RowOf(dialogs.Strings.TaskRemaining) + 2
	if top < 2 {
		t.Fatalf("no progress view:\n%s", s.Snapshot())
	}
	inner := d.InnerRect()
	var words []string
	for y := top; y < d.ButtonRowY()-1; y++ {
		words = append(words, strings.Fields(s.Text(inner.X+1, y, inner.W-2))...)
	}
	return strings.Join(words, " "), s.StyleAt(inner.X+1, top)
}

// Hide leaves a running task running; Cancel stops it and keeps the view up.
func TestProgressHideAndCancel(t *testing.T) {
	var reg loop.Tasks
	for _, tt := range []struct {
		btn               widgets.ButtonID
		cancelled, hidden bool
	}{{"progress-cancel", true, false}, {"progress-dismiss", false, true}} {
		for name, open := range progressViews {
			task, ctx := reg.Start(t.Context(), "fixture")
			_, modal := open(task)
			modal.ButtonGroup().Run(tt.btn)
			if (ctx.Err() != nil) != tt.cancelled || modal.Visible() == tt.hidden {
				t.Errorf("%s, %s: cancelled %v, visible %v", name, tt.btn, ctx.Err() != nil, modal.Visible())
			}
			task.Cancel()
		}
	}
}

type progressView interface {
	HandleKey(*tcell.EventKey) bool
	HandleMouse(*tcell.EventMouse) bool
	SetScreen(tcell.Screen)
	Relayout()
	Draw(tcell.Screen)
}

// progressViews opens each dialog on its progress view of a task.
var progressViews = map[string]func(*Task) (progressView, *dialogs.ModalDialog){
	"backup": func(task *Task) (progressView, *dialogs.ModalDialog) {
		d := NewBackupDialog(nil)
		d.FormDialog.Show()
		d.showProgress(task, "app", "Tar", "/b/app.tar", nil)
		return d, &d.ModalDialog
	},
	"globals": func(task *Task) (progressView, *dialogs.ModalDialog) {
		d := NewGlobalsDialog(nil)
		d.FormDialog.Show()
		d.showProgress(task, "pg", "Roles only", "/b/g.sql", nil)
		return d, &d.ModalDialog
	},
	"restore": func(task *Task) (progressView, *dialogs.ModalDialog) {
		d := NewRestoreDialog(nil)
		d.FormDialog.Show()
		d.showProgress(task, "app", "/b/app.dump", nil)
		return d, &d.ModalDialog
	},
}

// Each dialog's progress view: its header, bar, times, message and buttons,
// and none of the form's.
func TestProgressViewsDrawTheirHeader(t *testing.T) {
	for name, want := range map[string][]string{
		"backup":  {"Back Up Database - Progress", "Database : app", "Format   : Tar", "Target   : /b/app.tar", "Starting backup...", "[ Cancel Backup ]"},
		"globals": {"Back Up Globals - Progress", "Server   : pg", "Contents : Roles only", "Target   : /b/g.sql", "Starting backup...", "[ Cancel Backup ]"},
		"restore": {"Restore Database - Progress", "Database : app", "Source   : /b/app.dump", "Starting restore...", "[ Cancel Restore ]"},
	} {
		var reg loop.Tasks
		task, _ := reg.Start(t.Context(), "fixture")
		d, _ := progressViews[name](task)
		s := showOn(d, 80, 24)
		wantOnScreen(t, s, append(want, dialogs.Strings.TaskElapsed, "[ Hide ]")...)
		for _, gone := range []string{"[ Start", "[ Validate ]"} {
			if s.RowOf(gone) >= 0 {
				t.Errorf("%s: the form's %q is still drawn", name, gone)
			}
		}
		task.Cancel()
	}
}

// A task finishing under a focused Cancel makes the next Enter Close, in each
// of the three progress views.
func TestProgressCompletionRetiresTheSelectedCancelBeforeEnter(t *testing.T) {
	for name, open := range progressViews {
		t.Run(name, func(t *testing.T) {
			var reg loop.Tasks
			task, ctx := reg.Start(t.Context(), "fixture")
			d, modal := open(task)
			d.HandleKey(key(tcell.KeyRight))
			if modal.ButtonGroup().FocusedID() != "progress-cancel" {
				t.Fatal("Right did not reach the running task's Cancel")
			}
			task.Done = true
			d.HandleKey(key(tcell.KeyEnter))
			if modal.Visible() || ctx.Err() != nil {
				t.Fatal("a finished task's Enter pressed Cancel, not Close")
			}
		})
	}
}
