package tui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/core"
)

// backup_common.go holds what the Backup (backup_dialog.go) and Restore
// (restore_dialog.go) dialogs share (gossms 1613e24866d7, backup_common.go):
// the status line's wrapping, the progress view's wording (the view is
// dialogs.DrawTaskProgress), and the throttle on a client tool's progress
// lines; and the local backup history (P13.6) they write and read.

// wrapMessage lays text out over at most maxLines lines of w columns,
// clipping the last one with "…" when even that isn't enough. pg_dump's and
// libpq's errors run long ("connection to server at … failed: … Is the
// server running on that host and accepting TCP/IP connections?"): drawn on
// one clipped line, the part saying what went wrong is cut off.
func wrapMessage(text string, w, maxLines int) []string {
	return core.WrapTextLimit(text, w, maxLines)
}

// taskProgressMessage is the progress views' wording
// (dialogs.TaskProgressView.Message): the operation's name in it, and done,
// when set, the success message in place of "<verb> completed
// successfully.".
func taskProgressMessage(verb string, done func(*Task) string) func(*Task) (string, bool) {
	return func(t *Task) (string, bool) {
		switch {
		case t.Done && t.Cancelled:
			return verb + " cancelled.", true
		case t.Done && t.Err != nil:
			return "Failed: " + t.Err.Error(), true
		case t.Done && done != nil:
			return done(t), false
		case t.Done:
			return verb + " completed successfully.", false
		case t.Message == "":
			return "Starting " + strings.ToLower(verb) + "...", false
		}
		return t.Message, false
	}
}

// progressThrottle is the least time between two of a run's progress
// posts: pg_dump and pg_restore write a verbose line per object, thousands
// on a large database, and each post is a redraw.
const progressThrottle = 100 * time.Millisecond

// throttledProgress posts a run's progress lines at most once per
// progressThrottle — the tool writes one per object, thousands on a large
// database, and each post is a redraw — but never drops the latest: a line
// held back is posted when the interval ends, so a tool gone quiet (waiting
// on a lock) shows what it is waiting at. Safe from any goroutine.
type throttledProgress struct {
	post func(msg string)

	mu      sync.Mutex
	last    time.Time // when the last post went
	msg     string    // the latest line
	pending bool      // a post of msg is scheduled
	stopped bool      // the run is over: nothing more is posted
}

// report takes the run's latest line.
func (p *throttledProgress) report(msg string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.msg = msg
	if p.pending || p.stopped {
		return
	}
	wait := progressThrottle - time.Since(p.last)
	if wait <= 0 {
		p.last = time.Now()
		p.post(msg)
		return
	}
	p.pending = true
	time.AfterFunc(wait, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.pending = false
		if !p.stopped {
			p.last = time.Now()
			p.post(p.msg)
		}
	})
}

// stop ends the posts once the run has returned: its finish says the rest.
func (p *throttledProgress) stop() {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
}

// recordBackup adds a backup that succeeded to the local history
// (config.Backups, beside config.json) and saves it: PostgreSQL keeps none of
// pg_dump's runs. Called on the run's goroutine, off the UI's; a failure to
// save is logged, the backup itself being done.
func (a *App) recordBackup(r config.BackupRecord) {
	if abs, err := filepath.Abs(r.Path); err == nil {
		r.Path = abs
	}
	h := config.Backups()
	err := h.Record(r)
	if err == nil {
		err = h.Save()
	}
	if err != nil {
		a.logStatus("backup history: %v", err)
	}
}

// backupDir is the folder a generated destination goes in: the session's
// last backup started of the dialog's kind, else the history's newest of
// that kind, else the home directory.
func backupDir(sessionDir, kind string) string {
	if sessionDir != "" {
		return sessionDir
	}
	if dir := config.Backups().LastDir(kind); dir != "" {
		return dir
	}
	dir, _ := os.UserHomeDir()
	return dir
}
