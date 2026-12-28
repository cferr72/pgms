package tui

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/loop"
)

// generate_scripts_run.go runs Generate Scripts (gossms 0b3f3c51,
// generate_scripts_run.go): a Background Task with progress and Cancel, under
// no timeout, that writes to a file or opens a query window.
//
// The schema is at least one round trip per object, so a large database takes
// minutes (gossms learned that a 30 s timeout threw large databases' work
// away). Data has no bound at all, so it goes to a file and is streamed.

// scriptResult is what a finished run reports: the status line's text, and
// its tail when the script went to a file.
type scriptResult struct {
	msg, suffix string
}

// scriptWriter writes a script to w, reporting progress; pct is -1 when not
// known.
type scriptWriter func(ctx context.Context, w io.Writer, progress func(pct int, what string)) (scriptResult, error)

// runScriptTask runs write as a Background Task into path, or into a query
// window on dbName for "". A file is replaced only by a finished script: an
// error or a cancel leaves what was there.
func (a *App) runScriptTask(sc *db.ServerConn, dbName, path, what string, write scriptWriter) {
	// Parented on the connection, so a disconnect cancels it.
	task, ctx := a.tasks.Start(sc.Server.Context(), "Generate Scripts: "+dbName)
	task.Progress, task.Message = -1, what
	a.setStatus(task.Label + " started — Tools > Background Tasks to follow or cancel it")
	// Whole-percent steps only: one postAndWake per object would queue
	// thousands of redraws on a large database.
	last := -1
	progress := func(pct int, what string) {
		if pct != last {
			last = pct
			a.tasks.Progress(task, pct, what)
		}
	}
	// safegoRepair: only the posted tasks.Finish finishes the task, and a
	// panic past it would leave one the status bar counts as running forever.
	a.safegoRepair("generating scripts", func() { a.tasks.Finish(task, loop.ErrTaskPanicked) }, func() {
		var r scriptResult
		var text strings.Builder
		var err error
		if path != "" {
			r, err = writeScriptFile(ctx, path, progress, write)
		} else {
			r, err = write(ctx, &text, progress)
		}
		a.postAndWake(func() {
			a.tasks.Finish(task, err)
			if err != nil || sc.IsEntra() && !sc.EntraActive() {
				return
			}
			if path != "" {
				a.setStatus(fmt.Sprintf("%s to %s%s", r.msg, path, r.suffix))
				return
			}
			a.openQueryWithTextThen(sc, dbName, text.String(), func() { a.setStatus(r.msg + r.suffix) })
		})
	})
}

// writeScriptFile streams write into path through a temp file beside it.
func writeScriptFile(ctx context.Context, path string, progress func(int, string), write scriptWriter) (scriptResult, error) {
	f, err := fileutil.CreateStream(path, 0o644)
	if err != nil {
		return scriptResult{}, err
	}
	defer f.Abort() // nothing after Commit
	r, err := write(ctx, f, progress)
	if err == nil {
		err = ctx.Err() // cancelled with the last row
	}
	if err != nil {
		return scriptResult{}, err
	}
	return r, f.Commit()
}
