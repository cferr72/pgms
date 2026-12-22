package tui

import (
	"io"
	"slices"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/tuikit/controls"
)

// What Object Explorer Details keeps, drops and refuses as the tree, the
// focus and the server move under it (gossms 8a3071a, 0b0fbee, 7fa6e0a,
// 5b38094, cc9674c, c59fbb7, b3b4501).

// A drill waiting for its folder's children is dropped once the user has
// moved on: the focus went to Object Explorer, a dialog or a menu opened, the
// cursor or the rows it came from changed, or the folder (or a node above
// it) was collapsed. The children stay loaded, and nothing is selected.
func TestAPendingDrillIsDroppedOnceTheUserMovesOn(t *testing.T) {
	for name, move := range map[string]func(a *App, pane *DetailBrowser, folder *explorerNode){
		"nothing": func(*App, *DetailBrowser, *explorerNode) {},
		"focus":   func(a *App, _ *DetailBrowser, _ *explorerNode) { a.focusExplorer() },
		"dialog":  func(a *App, _ *DetailBrowser, _ *explorerNode) { a.helpDialog().Show() },
		"menu": func(a *App, _ *DetailBrowser, _ *explorerNode) {
			a.contextMenu.Show(1, 1, []controls.MenuItem{{Label: "x"}})
		},
		"cursor":   func(_ *App, pane *DetailBrowser, _ *explorerNode) { pane.grid.SetSelectedCell(0, 0) },
		"rows":     func(_ *App, pane *DetailBrowser, _ *explorerNode) { pane.grid.SortByColumn(0) },
		"collapse": func(a *App, _ *DetailBrowser, f *explorerNode) { a.explorer.view.OnCollapse(f.ID()) },
		"collapse above": func(a *App, _ *DetailBrowser, f *explorerNode) {
			a.explorer.view.OnCollapse(f.Parent.ID())
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, pane, folder := drillTree(t, drillObjs(), false)
			a.panels.AddPanel(pane)
			a.focusPanels()
			before := a.explorer.Selected()
			folder.Expanded = true // its load is in flight
			doubleClickRow(pane, 2)
			if a.explorer.drill == nil {
				t.Fatal("fixture: no drill is pending")
			}
			move(a, pane, folder)
			a.explorer.SetChildren(folder, drillChildren(drillObjs()))
			got := a.explorer.Selected()
			if name == "nothing" {
				if got == nil || got.data.Name != "Gamma" {
					t.Fatalf("an undisturbed drill selected %v, want Gamma", got)
				}
				return
			}
			if got != before || a.explorer.drill != nil {
				t.Errorf("selected %v, drill %v: want the selection left alone", got, a.explorer.drill)
			}
			if !folder.Loaded || len(folder.Children) != 3 {
				t.Error("the children the drill waited for were thrown away")
			}
		})
	}
}

// Two objects whose labels read the same are told apart by their keys: a row
// that names its object opens that one, not the first with its label.
func TestADrillGoesByTheRowsObjectNotItsLabel(t *testing.T) {
	objs := []nodeData{
		{Type: NodeFunction, Schema: "app", Name: "f", Args: "integer"},
		{Type: NodeFunction, Schema: "app", Name: "f", Args: "text"},
	}
	a, pane, _ := drillTree(t, objs, true)
	pane.showRows([]string{"Name"}, [][]string{{"app.f"}, {"app.f"}}, objs)
	doubleClickRow(pane, 1)
	if got := a.explorer.Selected(); got == nil || got.data.Args != "text" {
		t.Errorf("selected %v, want the text overload", got)
	}
}

// An invalidation of a table's folder that did not reload the tree marks the
// tree's copy, and the next drill into it reads it again; the tree's own
// Refresh clears the mark.
func TestADrillReloadsAStaleFolder(t *testing.T) {
	a := newTestApp()
	a.detailBrowser = a.newDetailBrowser()
	sc := addTestConn(a, "srv")
	root := a.explorer.tree.Roots()[0]
	table := &explorerNode{label: "app.orders", data: nodeData{Type: NodeTable, DBName: "appdb", Schema: "app", Name: "orders", conn: sc}}
	a.explorer.SetChildren(root, []*explorerNode{table})
	columns := &explorerNode{label: "Columns", data: nodeData{Type: NodeColumns, DBName: "appdb", Schema: "app", Name: "orders", Relation: NodeTable, conn: sc}}
	a.explorer.SetChildren(table, []*explorerNode{columns})
	a.explorer.SetChildren(columns, nil)

	a.detailBrowser.InvalidateWhere(a, func(n *explorerNode) bool { return n.data.Type == NodeIndexes })
	if columns.detailsStale {
		t.Fatal("another folder's change marked Columns")
	}
	a.detailBrowser.InvalidateWhere(a, sameDetailNode(columns))
	if !columns.detailsStale {
		t.Fatal("the change did not mark the tree's Columns")
	}
	loads := 0
	a.explorer.tree.Load = func(*explorerNode) { loads++ }
	a.explorer.DrillInto(columns, func(*explorerNode) bool { return false })
	if columns.detailsStale || columns.Loaded || a.explorer.drill == nil {
		t.Errorf("the drill used the stale copy: stale %v, loaded %v", columns.detailsStale, columns.Loaded)
	}
	if loads == 0 {
		t.Error("the drill did not read the folder again")
	}

	a.explorer.SetChildren(columns, nil)
	columns.detailsStale = true
	a.explorer.Reload(columns)
	if columns.detailsStale {
		t.Error("a Refresh left the folder marked")
	}
}

// A shown node that leaves the tree is let go at once, its folders' cached
// listings with it.
func TestForgetDetachesTheShownNode(t *testing.T) {
	a, db, node := showComposite(t, compositeFake(t), nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	drainUntil(t, a, func() bool { return db.cache[node] != nil }, "the metrics")
	if len(db.childCache) == 0 || db.embeddedFolders[node] == nil {
		t.Fatal("fixture: no folder was cached")
	}
	db.Forget([]*explorerNode{node})
	if db.currentNode != nil || db.objectPane != nil || db.title != detailTitlePrefix {
		t.Errorf("still showing %q", db.title)
	}
	if len(db.cache) != 0 || len(db.childCache) != 0 || len(db.embeddedFolders) != 0 {
		t.Error("the released node's results stayed cached")
	}
}

// A table left and come back to shows the folder read before from the cache;
// its Refresh meanwhile drops it, and a change to a folder drops the table's
// metrics.
func TestCompositeCacheOutlivesItsPane(t *testing.T) {
	f := compositeFake(t)
	a, db, node := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	drainUntil(t, a, func() bool { return db.cache[node] != nil }, "the metrics")
	columns := db.objectPane.child.currentNode
	db.ShowNodeDetails(a, nil)
	reads := len(f.Database("appdb").Queries())
	db.ShowNodeDetails(a, node)
	if c := db.objectPane.child; c.currentNode != columns || !c.run.Idle() || !db.run.Idle() {
		t.Error("coming back read the folder or the metrics again")
	}
	if got := len(f.Database("appdb").Queries()); got != reads {
		t.Errorf("coming back sent %d reads", got-reads)
	}

	db.ShowNodeDetails(a, nil)
	db.Invalidate(a, &explorerNode{Parent: node, data: columns.data})
	if db.cache[node] != nil || db.childCache[columns] != nil {
		t.Error("a folder's Refresh left its listing or its table's metrics cached")
	}
	db.childCache[columns] = &detailResult{}
	db.Invalidate(a, node)
	if db.childCache[columns] != nil {
		t.Error("the table's Refresh left its folder's listing cached")
	}
}

// A size read that fails for a transient reason shows N/A but is not cached,
// row by row or for the whole folder, nor is a database's record; a refusal
// is the answer and is cached (TestDatabasesFolderBackfillsSizes).
func TestRetryableSizesAreNotCached(t *testing.T) {
	lost := pgmotest.Fail(&pgconn.PgError{Code: "08006", Message: "connection failure"})
	t.Run("databases", func(t *testing.T) {
		f := pgmotest.New(t)
		f.On("pg_database_size", lost)
		f.On("FROM pg_catalog.pg_database d", rowsOf(databaseTypes, databaseRow("app", false, true, -1)))
		a, db, sc := detailsApp(f)
		folder := &explorerNode{label: "Databases", data: nodeData{Type: NodeDatabases, conn: sc}}
		db.ShowNodeDetails(a, folder)
		drainUntil(t, a, func() bool { return len(db.base.rows) == 2 && db.run.Idle() }, "the fill")
		if got := column(db, "Size"); !slices.Equal(got, []string{"", "N/A"}) {
			t.Errorf("Size = %q, want N/A", got)
		}
		if db.cache[folder] != nil {
			t.Error("a transient N/A was cached")
		}
	})
	t.Run("whole", func(t *testing.T) {
		for err, cached := range map[error]bool{io.ErrUnexpectedEOF: false, &pgconn.PgError{Code: "42501"}: true} {
			a, db, _ := backfillApp()
			r := &detailResult{cols: []string{"Name", "Size"}, rows: [][]string{{"t", "…"}}, objs: []nodeData{{Type: NodeTable, Name: "t"}}}
			db.runFill(a, t.Context(), 0, r, relationFillOf(err))
			if r.uncacheable == cached {
				t.Errorf("%v: uncacheable %v", err, r.uncacheable)
			}
		}
	})
	t.Run("record", func(t *testing.T) {
		f := pgmotest.New(t)
		other := f.Database("app")
		other.On("'main'", lost)
		other.On("n_live_tup", rowsOf([]uint32{pgtype.Int8OID, pgtype.Int8OID}, []any{int64(9), int64(1)}))
		f.On("pg_database_size", sizeOf(map[string]int64{"app": 7 << 20}))
		if r := databaseRecord(t, f); !r.uncacheable {
			t.Error("a record missing its space bar for a lost connection was cacheable")
		}
	})
}

// Rows replaced under an open cell menu close it, and a Delete taken from the
// old ones asks nothing; one already asked and answered late does nothing.
func TestARowActionDoesNotOutliveItsRows(t *testing.T) {
	a := newTestApp()
	sc, f := opFake(t)
	pane := newOpsPane(a, sc, paneTables())
	pane.grid.HandleKey(tcell.NewEventKey(tcell.KeyRune, " ", tcell.ModCtrl))
	if !pane.grid.OverlayActive() {
		t.Fatal("fixture: no cell menu")
	}
	_, _, _, run := paneDelete(t, a, pane)
	pane.showRows([]string{"Name"}, [][]string{{"sales.gamma"}}, paneTables()[2:])
	if pane.grid.OverlayActive() {
		t.Error("the cell menu stayed open over other rows")
	}
	run()
	if a.confirmDialog().Visible() {
		t.Fatal("a Delete of replaced rows still asked")
	}

	_, _, _, run = paneDelete(t, a, pane)
	run()
	pane.showRows([]string{"Name"}, [][]string{{"app.Alpha"}}, paneTables()[:1])
	answerConfirm(t, a, false)
	if got := writes(f); len(got) != 0 || a.progressDialog().Visible() {
		t.Errorf("a Delete answered after its rows changed sent %q", got)
	}
}
