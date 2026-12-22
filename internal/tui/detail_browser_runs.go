package tui

import (
	"context"
	"errors"

	dbconn "github.com/radix29/pgms/internal/db"
)

// detail_browser_runs.go is the Details pane's fetch lifecycle (gossms's
// detail_browser_runs.go at 765e0891e2a3): which run's result is still
// wanted, the cache write every final stage shares, the dispatch to a node
// type's loader, and the progressive stages of a view with slow columns (a
// first paint, then the fill: detail_browser_backfill.go).

// detailRuns is the panel's latest plus the per-node bookkeeping latest does
// not model: pending holds, per node, the token of the most recent fetch
// dispatched for it.
//
// Reselecting a node mid-fetch dispatches a second fetch for the same
// pointer, and the first, though cancelled, can still land its result;
// without the token whichever finished last wins the cache write. An entry
// lives only while its fetch is in flight (the write that caches the result
// deletes it), so the map cannot accumulate one entry per node ever
// selected.
//
// Call stop and supersede, never the embedded Cancel and Abandon: those stop
// the run without evicting its pending entry, which the eviction exists to
// prevent (see stop).
type detailRuns struct {
	latest

	// node and token are the run begin last started, until it is stopped;
	// node is nil when nothing is in flight.
	node  *explorerNode
	token int

	pending map[*explorerNode]int
}

// begin supersedes whatever run is in flight (stopping it and evicting its
// pending entry) and starts a new one for node under parent, the owning
// connection's context.
func (r *detailRuns) begin(parent context.Context, node *explorerNode) (context.Context, int) {
	r.stop()
	ctx, token := r.latest.Begin(parent)
	r.node, r.token = node, token
	r.pending[node] = token
	return ctx, token
}

// stop cancels the run in flight, if any, so its reads stop taking pool
// connections from the one that replaces it.
//
// Its pending entry goes with it, which keeps a cancelled fetch out of the
// cache: its reads fail with "context canceled", yet the final stage would
// still find pending[node] == token and cache that error for good, making
// reselecting the node a permanent cache hit. The display half needs
// nothing: whoever stops a run supersedes it, or is about to.
func (r *detailRuns) stop() {
	if r.Idle() {
		return
	}
	r.evict(r.node, r.token)
	r.latest.Cancel()
	r.node = nil
}

// supersede is stop, plus discarding the stopped run's result: for a
// selection that ends without a new fetch to replace it.
func (r *detailRuns) supersede() {
	r.stop()
	r.latest.Abandon()
}

// end releases the context of the run dispatched at token once its final
// stage has landed, keeping its pending entry for the caller to claim.
// Without it the context stays registered under the connection's until the
// next selection cancels it. UI goroutine only.
func (r *detailRuns) end(token int) {
	if r.Idle() || r.token != token {
		return
	}
	r.latest.Cancel()
	r.node = nil
}

// evict drops node's pending entry if it still belongs to token, so a
// superseded fetch cannot drop a newer one's entry.
func (r *detailRuns) evict(node *explorerNode, token int) {
	if node != nil && r.pending[node] == token {
		delete(r.pending, node)
	}
}

// forget drops node's pending entry whatever run it belongs to: for a node
// leaving the tree or whose cache entry is being invalidated.
func (r *detailRuns) forget(node *explorerNode) { delete(r.pending, node) }

// fetch dispatches node to its loader on a background goroutine: an object
// view's definition (detail_browser_object_pane.go), a Group by Schema view
// (detail_browser_group_schema.go), else fetchNodeDetails.
//
// fetchCtx is the fetch's own, cancelled by detailRuns.stop on supersede;
// every read's timeout derives from it, never from sc.Server.Context(), or
// cancelling it would stop nothing.
//
// The fetch reads snapshots, never the live nodes (see
// explorerNode.snapshot): node itself stays as the identity postFinalResult
// and panicRepair key off, both on the UI goroutine.
func (db *DetailBrowser) fetch(fetchCtx context.Context, app *App, sc *dbconn.ServerConn, node *explorerNode, seq int) {
	if config, ok := objectDetailConfigFor(node.data.Type); ok && !db.embedded {
		db.loadObjectDetails(fetchCtx, app, sc, node, seq, config)
		return
	}
	var load func(ctx context.Context) *detailResult
	switch {
	case db.embedded && isSchemaDetailFolder(node):
		// Before Group by Schema: a schema's Tables tab is one schema's.
		snap := node.snapshot()
		load = func(ctx context.Context) *detailResult { return schemaFolderContents(ctx, sc, snap) }
	case app.groupBySchema && groupedFolderTypes[node.data.Type]:
		snap := node.snapshot()
		load = func(ctx context.Context) *detailResult { return groupedFolderDetails(ctx, sc, snap) }
	case node.data.Type == NodeSchemaGroup:
		folder, schema := schemaGroupFolder(node), node.data.Schema
		load = func(ctx context.Context) *detailResult { return schemaGroupDetails(ctx, sc, folder, schema) }
	default:
		snap, listing := node.snapshot(), detailListing(node)
		load = func(ctx context.Context) *detailResult { return fetchNodeDetails(ctx, sc, snap, listing) }
	}
	app.safegoRepair("loading Object Explorer details", db.panicRepair(node, seq), func() {
		ctx, cancel := context.WithTimeout(fetchCtx, childFetchTimeout)
		defer cancel()
		r := load(ctx)
		if usage := r.usage; usage != nil {
			// The folders and properties at once, the size and strip when
			// the server has read every file (gossms af66b15).
			r.usage = nil
			db.postPartial(app, seq, r)
			db.postUsage(app, node, seq, r, usage(ctx))
			return
		}
		if r.fill == nil {
			db.postFinalResult(app, node, seq, r)
			return
		}
		// Shown at once, filled as the slow cells land, cached last.
		fill := r.fill
		r.fill = nil
		db.postPartial(app, seq, r)
		db.runFill(app, fetchCtx, seq, r, fill)
		db.cacheOnly(app, node, seq, r)
	})
}

// errDetailFetchPanicked is what the panel shows when a detail loader
// panicked. The stack is already logged (see reportPanic).
var errDetailFetchPanicked = errors.New("loading failed unexpectedly — see the log for details")

// panicRepair builds the safegoRepair step every fetch shares: the panel is
// latched at "Loading..." and only postFinalResult clears it, which a panic
// never reaches.
//
// Nothing is cached: a panic says nothing about this node's details, so
// dropping the pending entry lets the next selection retry (unlike
// postFinalResult, which caches an ordinary error because the server
// answered). postFinalResult's two guards are kept: pending is cleared only
// if this fetch is still the newest for the node, and the grid touched only
// if its node is still selected.
func (db *DetailBrowser) panicRepair(node *explorerNode, seq int) func() {
	return func() {
		db.run.end(seq)
		db.run.evict(node, seq)
		if !db.run.Current(seq) {
			return
		}
		db.applyResult(&detailResult{err: errDetailFetchPanicked})
	}
}

// postPartial displays r at once if seq is still current, without caching:
// a view's rows before its slow cells have landed.
func (db *DetailBrowser) postPartial(app *App, seq int, r *detailResult) {
	// Fix the read time before handoff, so the producer's later final result
	// keeps it. The shallow snapshot isolates scalar fields while the rows
	// remain shared for progressive updates posted to the UI goroutine.
	r.stamp()
	r = r.snapshot()
	app.postAndWake(func() {
		if !db.run.Current(seq) {
			return
		}
		db.applyResult(r)
	})
}

// postUsage completes the database record r, on screen since postPartial,
// with its size and chart strip, and caches it. The size is written into the
// row the grid is showing, on the UI goroutine, as runFill's cells are:
// applyResult would close an open cell menu and move the cursor.
func (db *DetailBrowser) postUsage(app *App, node *explorerNode, seq int, r *detailResult, u databaseUsage) {
	r = r.snapshot()
	r.charts, r.uncacheable = u.charts, u.uncacheable
	app.postAndWake(func() {
		r.rows[len(r.rows)-1][1] = u.size
		db.cacheIfCurrent(node, seq, r)
		if db.run.Current(seq) {
			db.grid.RefreshColumnWidths()
			db.setCharts(r.charts)
			// The strip takes the grid's bottom rows: the cursor may have
			// been moved onto one while the size was read.
			if row, col := db.grid.SelectedCell(); row >= 0 && db.grid.SelectedRowCount() <= 1 {
				db.grid.SetCursorCell(row, col)
			}
		}
	})
}

// cacheOnly caches the completed r without touching the grid: the last
// stage of a filled view, whose cells were written in place, where
// applyResult's SetData would reset the scroll. Gated by pending as
// postFinalResult is. A sorted view is re-sorted, as its figures have only
// now landed and the order it was sorted into was the placeholders'.
func (db *DetailBrowser) cacheOnly(app *App, node *explorerNode, seq int, r *detailResult) {
	r = r.snapshot()
	app.postAndWake(func() {
		db.cacheIfCurrent(node, seq, r)
		if db.run.Current(seq) && db.base.cols != nil && db.grid.Sort().Column != "" {
			db.grid.SetSort(db.grid.Sort())
		}
	})
}

// postFinalResult caches the completed result for node, unless a newer fetch
// has been dispatched since, and displays it if still current. Called once
// per fetch.
func (db *DetailBrowser) postFinalResult(app *App, node *explorerNode, seq int, result *detailResult) {
	result = result.snapshot()
	app.postAndWake(func() {
		db.cacheIfCurrent(node, seq, result)
		if !db.run.Current(seq) {
			return
		}
		db.applyResult(result)
	})
}

// cacheIfCurrent caches result for node if seq is still the newest fetch
// dispatched for it, and ends that fetch's pending entry. UI goroutine only.
// A fetch stopped by detailRuns.stop has no pending entry left, so nothing
// it produced is cached; nor is a result cut short (uncacheable, a retryable
// error), which would otherwise answer every revisit until a Refresh.
func (db *DetailBrowser) cacheIfCurrent(node *explorerNode, seq int, result *detailResult) {
	db.run.end(seq)
	if db.run.pending[node] != seq {
		return
	}
	if !result.uncacheable && !summaryRetryable(result.err) {
		db.cache[node] = result
	}
	db.run.forget(node)
}
