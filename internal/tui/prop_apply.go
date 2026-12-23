package tui

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/propsheet"
)

// prop_apply.go is the Properties dialog's OK/Apply/Script Changes pipeline,
// ported from gossms 765e0891e2a3 (prop_apply.go). The dirty pages' apply
// closures run in page order on one goroutine; pgmo's statement observer tells
// which of them reached the server before one failed, so those pages reload and
// the others keep their edits. Script Changes runs the same closures under
// pgmo.WithScript.
//
// Not ported: watchBlocking (the spinner naming the session a write waits on —
// pgMS cannot yet tell its own backend from another pgMS's,
// docs/open-threads.md § P8.5a), the planned runs and the apply notes, and
// gossms's permission advice (PostgreSQL's refusal already names the object and
// the privilege; the gate is P8.6).

// applyRun is the stop switch for one in-flight OK/Apply/Script pipeline behind
// the sheet's live Cancel button (propsheet.PropertySheet.OnCancelApply). UI
// goroutine only, including the posted completion that reads cancelled.
type applyRun struct {
	stop      context.CancelFunc
	cancelled bool
}

// start derives the context one run executes under from parent, keeping
// parent's values (a WithScript collector stays in force).
func (r *applyRun) start(parent context.Context) context.Context {
	ctx, stop := context.WithCancel(parent)
	r.stop, r.cancelled = stop, false
	return ctx
}

// cancel is OnCancelApply: stop the run and remember the user did it. The
// driver's error for a cancelled statement need not wrap context.Canceled, so
// the flag, not the error, makes the completion say "cancelled".
func (r *applyRun) cancel() {
	if r.stop != nil {
		r.cancelled = true
		r.stop()
	}
}

// applyProgress is how far runApplySteps got, and which steps reached the
// server. A step is committed once a statement executed: a later failure leaves
// the server changed, and a page keeping its edits would re-send them.
type applyProgress struct {
	// completed counts the steps that ran to the end; nil steps don't count.
	completed int
	// stopped is the index in fns of the step that failed, or that a cancel
	// kept from starting; len(fns) when every step ran.
	stopped int
	// wrote reports that the step at stopped executed at least one statement
	// before it failed.
	wrote bool
	// rights reports that some statement that executed changed an owner or a
	// grant (changesRights).
	rights bool
	// scripted is a Script Changes run, where a completed step only collected
	// its statements and nothing reached the server.
	scripted bool
}

// committed reports whether fns[i] reached the server.
func (p applyProgress) committed(i int) bool {
	return !p.scripted && (i < p.stopped || i == p.stopped && p.wrote)
}

// runApplySteps runs fns in order against ctx, stopping at the first error, and
// reports how far it got. ctx is checked before every step as well as handed to
// it, since a step whose writes ignore ctx would otherwise run on after a
// cancel.
//
// Which steps reached the server comes from pgmo's statement observer, so a
// write on some other context is invisible to it. Under Script Changes nothing
// executes and no step counts as committed.
func runApplySteps(ctx context.Context, fns []propApply) (applyProgress, error) {
	var wrote, rights atomic.Bool
	ctx = pgmo.WithStatementObserver(ctx, func(e pgmo.ScriptEntry) {
		wrote.Store(true)
		if changesRights(e.SQL) {
			rights.Store(true)
		}
	})
	p := applyProgress{scripted: pgmo.Scripting(ctx)}
	for i, fn := range fns {
		if fn == nil {
			continue
		}
		p.stopped = i
		if err := ctx.Err(); err != nil {
			p.rights = rights.Load()
			return p, err
		}
		wrote.Store(false)
		if err := fn(ctx); err != nil {
			p.wrote, p.rights = wrote.Load(), rights.Load()
			return p, err
		}
		p.completed++
	}
	p.stopped, p.rights = len(fns), rights.Load()
	return p, nil
}

// changesRights reports whether sql, a statement as pgmo writes it, changes an
// owner or a grant. A quoted name holding the words reads as one: it costs a
// reload.
func changesRights(sql string) bool {
	return strings.HasPrefix(sql, "GRANT ") || strings.HasPrefix(sql, "REVOKE ") ||
		strings.HasPrefix(sql, "ALTER ") && strings.Contains(sql, " OWNER TO ")
}

// validateDirty runs every dirty page's validator, reporting the first failure
// via SetMessage/SelectPage: the preflight for runApply and runScript.
func (d *PropDialog) validateDirty() bool {
	if page, err := d.Validate(); err != nil {
		d.SelectPage(page)
		d.SetMessage(err.Error(), true)
		return false
	}
	return true
}

// dirtyApplyFns returns the apply closures for every dirty page in page order.
// pages[i] is the page fns[i] belongs to.
func (d *PropDialog) dirtyApplyFns() (pages []int, fns []propApply) {
	for _, page := range d.DirtyPages() {
		if fn := d.applyFn[page]; fn != nil {
			pages, fns = append(pages, page), append(fns, fn)
		}
	}
	return pages, fns
}

// runPipeline is the shared shape behind runApply and runScript: validate dirty
// pages, run their closures sequentially against runCtx on a background
// goroutine, report back on the UI goroutine. noChanges runs on the UI goroutine
// when nothing was dirty; onSuccess once every closure succeeded.
func (d *PropDialog) runPipeline(runCtx context.Context, noChanges, onSuccess func()) {
	if !d.validateDirty() {
		return
	}
	pages, fns := d.dirtyApplyFns()
	if len(fns) == 0 {
		noChanges()
		return
	}
	d.app.runApplyPipeline(applyHost{
		sheet:    d.PropertySheet,
		run:      &d.run,
		spinner:  "animating the properties spinner",
		work:     "applying property changes",
		panicked: d.applyPanicked,
	}, runCtx, fns, func(runCtx context.Context, progress applyProgress, runErr error) {
		// A cancelled statement may have committed unobserved (applyFailed).
		d.rightsWritten = progress.rights || d.run.cancelled
		if runErr != nil {
			d.applyFailed(runCtx, runErr, progress, pages)
			return
		}
		onSuccess()
	})
}

// applyHost is what runApplyPipeline needs of the dialog running it: the sheet
// whose spinner and message it drives, the dialog's Cancel switch, the log
// labels for the spinner and the goroutine, and the panic handler that releases
// the applying latch.
type applyHost struct {
	sheet    *propsheet.PropertySheet
	run      *applyRun
	spinner  string
	work     string
	panicked func()
}

// runApplyPipeline starts the spinner, runs fns in order under runCtx on a
// background goroutine (runApplySteps), and reports back on the UI goroutine.
// onDone gets the run's own context (for pgmo.Scripting), how far it got and its
// error. The spinner is already cleared when onDone runs.
func (a *App) runApplyPipeline(h applyHost, runCtx context.Context, fns []propApply,
	onDone func(runCtx context.Context, progress applyProgress, err error)) {
	h.sheet.StartApplying(pipelineLabel(runCtx))
	h.sheet.SetMessage("", false)
	runCtx = h.run.start(runCtx)
	stop := h.run.stop

	done := make(chan struct{})
	a.animateUntil(h.spinner, propsheet.ApplyingSpinner.Period, done)
	a.safegoRepair(h.work, h.panicked, func() {
		defer close(done)
		defer stop()
		progress, runErr := runApplySteps(runCtx, fns)
		a.postAndWake(func() {
			h.sheet.SetApplying(false)
			onDone(runCtx, progress, runErr)
		})
	})
}

// applyFailed reports a pipeline that stopped at runErr and reloads every page
// whose statements reached the server (pages[i] is fns[i]'s page); keeping their
// edits would re-send them next Apply. Other pages keep their edits so the user
// can fix the failed one and retry.
func (d *PropDialog) applyFailed(runCtx context.Context, runErr error, progress applyProgress, pages []int) {
	if d.run.cancelled {
		d.SetMessage(propCancelledMessage(runCtx, progress.completed, len(pages)), false)
	} else {
		d.SetMessage(runErr.Error(), true)
	}
	var landed []int
	for i, page := range pages {
		if progress.committed(i) {
			landed = append(landed, page)
		}
	}
	// After the message, not before: the reload leaves it standing, and it is the
	// only account of what went wrong.
	if len(landed) == 0 {
		if d.run.cancelled && !pgmo.Scripting(runCtx) {
			// A cancelled Exec may have committed without notifying the observer.
			d.saved()
		}
		return
	}
	d.InvalidatePages(landed)
	if !pgmo.Scripting(runCtx) {
		d.saved()
	}
}

// propCancelledMessage is the message line after a user-cancelled run. A
// cancelled statement is rolled back, but a page's apply can be several
// statements and the cancel may land between them or after the last committed,
// so a real run never claims nothing changed. Pages that ran to completion
// before the cancel are counted.
func propCancelledMessage(runCtx context.Context, completed, total int) string {
	if pgmo.Scripting(runCtx) {
		return "Script Changes cancelled."
	}
	if completed == 0 {
		return "Apply cancelled. Part of it may already have been saved — F5 reloads a page from the server."
	}
	return fmt.Sprintf("Apply cancelled after %d of %d pages were saved — F5 reloads a page from the server.", completed, total)
}

// applyPanicked releases the applying latch after a panic in runPipeline's
// goroutine. While applying, PropertySheet ignores every button, so without
// this the whole dialog, Cancel included, is inert.
func (d *PropDialog) applyPanicked() {
	d.SetApplying(false)
	d.SetMessage("Apply stopped unexpectedly — see the log for details.", true)
}

// runApply validates and applies every dirty page for real. hideOnSuccess
// distinguishes Apply (stay open) from OK (close on success); on error neither
// closes, so the edits and message stay visible.
//
// Every page's commit hook (propsheet.Form.SetCommit) runs first on the UI
// goroutine. A page whose edits carry a consequence registers a warning
// (propsheet.Form.SetApplyConfirm); nothing is written until accepted. Script
// Changes does not ask: it writes nothing and the script shows the consequence.
func (d *PropDialog) runApply(hideOnSuccess bool) {
	d.Commit()
	warnings := d.ApplyConfirmations()
	if len(warnings) == 0 {
		d.applyNow(hideOnSuccess)
		return
	}
	// Validation first, so a Yes is never followed by a refusal the user could
	// have been told about before being asked.
	if !d.validateDirty() {
		return
	}
	d.app.confirmDialog().ShowConfirm("Apply Changes", strings.Join(warnings, " ")+" Continue?",
		func(confirmed bool) {
			if confirmed {
				d.applyNow(hideOnSuccess)
			}
		})
}

// applyNow is runApply once every warning has been accepted.
func (d *PropDialog) applyNow(hideOnSuccess bool) {
	hide := func() {
		if hideOnSuccess {
			d.Dismiss()
		}
	}
	d.runPipeline(d.ctx, hide, func() {
		d.app.setStatus("Properties saved")
		// Only a dialog that stays open reloads: InvalidateAll dispatches the current
		// page's fetch at once, and OK would close over it.
		if !hideOnSuccess {
			d.InvalidateAll()
		}
		d.saved()
		hide()
	})
}

// saved is what follows a write that reached the server: the Details pane's
// stale view goes, and the folders of a showReloading or showReloadingRights
// dialog reload.
func (d *PropDialog) saved() {
	d.staleDetails()
	if d.onSaved != nil {
		d.onSaved()
	}
}

// staleDetails drops the Details pane's cached view of what this dialog wrote:
// the node it opened over, its parent folder (whose list may carry the edited
// columns) and its cached children (the edited object, when opened from a row of
// the folder's list). The one on screen refetches.
func (d *PropDialog) staleDetails() {
	node := d.detailNode
	if node == nil {
		return
	}
	sc := resolveConn(node)
	var targetKey, listingKey nodeKey
	target := d.detailTarget
	if target != nil {
		targetKey = target.data.key()
		listingKey = schemaDetailTreeFolder(target.Parent.data).key()
	}
	d.app.detailBrowser.InvalidateWhere(d.app, func(n *explorerNode) bool {
		// Schema Properties can also open from a row in the Schemas list.
		// The row's Privileges tab is cached under the schema, not the list.
		return n == node || (node.Parent != nil && n == node.Parent) || n.Parent == node ||
			n.data.Type == NodeSchemaPrivileges && isSchemaDetailFolder(n) && n.Parent.Parent == node ||
			resolveConn(n) == sc && (schemaDetailDependsOn(n, node.data) ||
				target != nil && (n.data.key() == targetKey || n.data.key() == listingKey ||
					n.data.Type == NodeSchemaGroup && n.data.GroupOf == listingKey.Type &&
						n.data.DBName == targetKey.DBName && n.data.Schema == targetKey.Schema ||
					schemaDetailDependsOn(n, target.data)))
	})
}

// runScript validates like Apply, then re-runs the apply closures under
// pgmo.WithScript: the code a real save uses, with every write captured as SQL
// text. The result opens in a new query window scoped to this dialog's
// connection/database. Reads still hit the server; only writes are intercepted.
func (d *PropDialog) runScript() {
	d.Commit()
	scriptCtx, script := pgmo.WithScript(d.ctx)
	sc, database := d.sc, d.database
	noChanges := func() { d.SetMessage("No changes to script.", false) }
	d.runPipeline(scriptCtx, noChanges, func() {
		if script.Len() == 0 {
			noChanges()
			return
		}
		d.app.openQueryWithText(sc, database, script.String())
	})
}
