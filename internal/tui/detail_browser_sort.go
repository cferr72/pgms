package tui

import (
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// detail_browser_sort.go binds the Object Explorer Details pane's rows to
// DataGrid's native view (gossms's detail_browser_sort.go at e87fac0): the
// grid sorts a list view by a header click (a second click on the same header
// reverses it) or its cell menu's Sort items, as text, keeping the cursor on
// its row; a Property/Value view is a record, not a list, and keeps the order
// its fields were given in. The rows are sorted in the pane, never by the
// query: P8.4c2's loaders fill cells in place after the first paint (the
// Tables and Databases folders' sizes). The per-node order preference and the
// rows' objects (rowObjs, in the loader's order, mapped through the grid's
// SourceRow) stay with the pane.

// detailRows is a list view as its loader handed it over, in the loader's
// order. rows' inner []string are the loader's own, so a backfill writing
// cells in place reaches the grid's view as well.
type detailRows struct {
	cols []string
	rows [][]string
	objs []nodeData
}

// showRows installs a loader's rows in the grid's native view, which sorts
// them by the order in force. Every path that puts a result on screen goes
// through it, so a Refresh or a progressive loader's first stage keeps the
// sort the user picked.
//
// The first rows a Refresh of the node on screen shows (db.reload) keep the
// cursor on the row it was on — by its detailRowID, the grid's RowKey — and
// the scroll and dragged column widths with it, when the columns are the same
// ones; everything else starts at the top. Index alone is not enough: the
// reload may add or drop rows above it, or reorder a sorted view.
func (db *DetailBrowser) showRows(cols []string, rows [][]string, objs []nodeData) {
	// A composite's selector shows its folder once every row is in, not
	// for each cursor move installing them makes.
	db.settingRows = true
	defer func() {
		db.settingRows = false
		if db.objectPane != nil {
			db.objectPane.selectFolder()
		}
	}()
	if db.reload == nil || db.reload != db.currentNode {
		db.grid.SetData(nil, nil)
	}
	db.reload = nil
	db.base = detailRows{cols: cols, rows: rows, objs: objs}
	db.setRowObjects(rows, objs)
	pv := isPropertyValueColumns(cols)
	db.grid.SetView(controls.GridData{
		Columns:  cols,
		Rows:     controls.SliceRowSource(rows),
		RowKey:   func(row int) any { return detailRowIDOf(rows, objs, row) },
		Sortable: !pv, FillLastColumn: pv,
	})
}

// detailRowID is what a list-view row stands for across a reload: its object,
// for a view whose rows are objects, otherwise its first cell (a name, or a
// Property/Value view's property).
type detailRowID struct {
	obj    nodeKey
	hasObj bool
	text   string
}

// detailRowIDOf is row i's detailRowID, objs being parallel to rows or nil.
func detailRowIDOf(rows [][]string, objs []nodeData, i int) detailRowID {
	if len(objs) == len(rows) {
		return detailRowID{obj: objs[i].key(), hasObj: true}
	}
	if len(rows[i]) == 0 {
		return detailRowID{}
	}
	return detailRowID{text: rows[i][0]}
}

// clearRows forgets the list view on screen, for every path that replaces it
// with something no header click may reorder (an error, the loading state).
func (db *DetailBrowser) clearRows() {
	db.base = detailRows{}
}

// nodeSortKey names a node for DetailBrowser.sorts: the same server object or
// folder on the same connection, whichever *explorerNode stands for it now.
type nodeSortKey struct {
	conn *dbconn.ServerConn
	node nodeKey
}

// sortKeyOf is n's nodeSortKey; the zero key for nil, which nothing is
// stored under.
func sortKeyOf(n *explorerNode) nodeSortKey {
	if n == nil {
		return nodeSortKey{}
	}
	return nodeSortKey{conn: resolveConn(n), node: n.data.key()}
}
