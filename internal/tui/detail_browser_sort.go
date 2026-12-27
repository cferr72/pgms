package tui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/theme"
)

// detail_browser_sort.go binds the Object Explorer Details pane's rows to
// DataGrid's native view (gossms's detail_browser_sort.go at e87fac0): the
// grid sorts a list view by a header click (a second click on the same header
// reverses it) or its cell menu's Sort items, as text (a Version column by
// compareVersionText), keeping the cursor on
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
	if db.reload == nil || db.reload != db.currentNode {
		db.grid.SetData(nil, nil)
	}
	db.reload = nil
	db.base = detailRows{cols: cols, rows: rows, objs: objs}
	db.setRowObjects(rows, objs)
	if p := db.objectPane; p != nil && p.tabs != nil {
		// A composite's rows are its folder tabs, not the grid's.
		p.setFolderTabs()
		p.selectFolder()
		return
	}
	pv := isPropertyValueColumns(cols)
	node := db.currentNode
	db.grid.SetView(controls.GridData{
		Columns:  cols,
		Rows:     detailRowSource{SliceRowSource: rows, cols: cols, objs: objs, icons: &db.icons},
		RowKey:   func(row int) any { return detailRowIDOf(node, rows, objs, row) },
		Sortable: !pv, FillLastColumn: pv,
		Compare: func(col int) func(a, b string) int {
			if isVersionColumn(node, cols, col) {
				return compareVersionText
			}
			return nil
		},
	})
	// "1.13" reads as a number to listAutoAlign too. These lists have no
	// numeric column, so all of theirs stay left; nil hands back to it.
	var aligns []controls.ColumnAlign
	for col := range cols {
		if isVersionColumn(node, cols, col) {
			aligns = make([]controls.ColumnAlign, len(cols))
		}
	}
	db.grid.SetColumnAlignments(aligns)
}

// isVersionColumn reports a list's column of versions, which are neither
// decimals nor plain text: 1.13 comes after 1.5.
func isVersionColumn(node *explorerNode, cols []string, col int) bool {
	if node == nil || cols[col] != "Version" {
		return false
	}
	return node.data.Type == NodeExtensions || node.data.Type == NodeForeignServers
}

// compareVersionText orders two versions of any shape (an extension's version
// is free text): runs of ASCII digits by value and ahead of text, the text
// between them case-insensitively, and a version before its own extension
// ("1.0", "1.0-1"). Not compareVersions, which reads pgMS's semver tags.
func compareVersionText(a, b string) int {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	for a != "" && b != "" {
		runA, numA := versionRun(a)
		runB, numB := versionRun(b)
		a, b = a[len(runA):], b[len(runB):]
		var c int
		switch {
		case numA && numB:
			// By length first: a run may be too long for an integer.
			runA, runB = strings.TrimLeft(runA, "0"), strings.TrimLeft(runB, "0")
			c = cmp.Or(cmp.Compare(len(runA), len(runB)), strings.Compare(runA, runB))
		case numA:
			c = -1
		case numB:
			c = 1
		default:
			c = strings.Compare(runA, runB)
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// versionRun is the leading run of s, not empty, that is all ASCII digits or
// has none, and which of the two it is.
func versionRun(s string) (run string, digits bool) {
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	digits = isDigit(s[0])
	end := 1
	for end < len(s) && isDigit(s[end]) == digits {
		end++
	}
	return s[:end], digits
}

// detailRowSource is a Details view's rows as the grid draws them: the
// loader's rows, decorated without being changed (gossms 8032d32). A fixed
// folder's name takes the palette's GridFolderPrefix (MC Retro's "/") and
// the grid's own text colour, every other row the item colour, as
// Midnight Commander tells directories from files. Where the palette shows
// item icons (Classic, as SSMS 2012's list), a row's name takes its Object
// Explorer glyph instead. Sorting, copying, Show Value and the rows' objects
// read the undecorated cells.
type detailRowSource struct {
	controls.SliceRowSource
	cols []string
	objs []nodeData
	// icons points at the owning browser's DetailBrowser.icons, read at draw
	// time so an Options change reaches rows already on screen; nil is none.
	icons *config.IconStyle
}

// CellPrefix implements controls.CellPrefixSource: an object row takes its
// Object Explorer glyph and a fixed folder the folder glyph when the icon
// style is on; otherwise a fixed folder takes the palette's folder prefix.
// Rows standing for no object (a Property/Value record) get no icon.
func (s detailRowSource) CellPrefix(row, col int) string {
	if col != 0 {
		return ""
	}
	folder := s.isFixedFolder(row)
	if style := s.iconStyle(); style != config.IconStyleNone {
		var icon rune
		switch {
		case len(s.objs) == s.Len():
			icon = nodeIcon(s.objs[row], style, false)
		case folder:
			icon = folderIcon(style, false)
		}
		if icon != 0 {
			text := nodeIconText(icon, style)
			if text == "" {
				text = string(icon)
			}
			return text + " "
		}
	}
	if folder {
		return theme.Active().GridFolderPrefix
	}
	return ""
}

func (s detailRowSource) iconStyle() config.IconStyle {
	if s.icons == nil {
		return config.IconStyleNone
	}
	return *s.icons
}

// CellForeground implements controls.CellForegroundSource.
func (s detailRowSource) CellForeground(row, _ int) tcell.Color {
	if s.isFixedFolder(row) {
		return tcell.ColorDefault
	}
	return theme.StyleGridItem().GetForeground()
}

// isFixedFolder reports a row standing for one of the tree's fixed folders:
// a row object that is one, or a Property/Value row marked "Folder" (a
// childFolderRows listing) naming a fixed folder kind.
func (s detailRowSource) isFixedFolder(row int) bool {
	if len(s.objs) == s.Len() {
		return isFixedExplorerFolder(s.objs[row].Type)
	}
	cells := s.Row(row)
	if !isPropertyValueColumns(s.cols) || len(cells) < 2 || cells[1] != detailFolderValue {
		return false
	}
	for t, kind := range nodeKinds {
		if isFixedExplorerFolder(NodeType(t)) && kind.name == cells[0] {
			return true
		}
	}
	return false
}

var (
	_ controls.CellPrefixSource     = detailRowSource{}
	_ controls.CellForegroundSource = detailRowSource{}
)

// detailRowID is what a list-view row stands for across a reload: its object,
// for a view whose rows are objects, a read-only list's composite key, or its
// first cell (a name, or a Property/Value view's property).
type detailRowID struct {
	obj    nodeKey
	hasObj bool
	text   string
}

// detailRowIDOf is row i's detailRowID, objs being parallel to rows or nil.
// node is the one the rows are of: its type says which columns identify a row
// of a list without objects, never one a reload may change.
func detailRowIDOf(node *explorerNode, rows [][]string, objs []nodeData, i int) detailRowID {
	if len(objs) == len(rows) {
		return detailRowID{obj: objs[i].key(), hasObj: true}
	}
	row := rows[i]
	if node != nil {
		fields := 0
		switch node.data.Type {
		case NodeRolePrivileges:
			fields = 7 // Database to grantor; Grantable may change.
		case NodeRoleOwnership:
			fields = 3 // Database, type and object.
		case NodeSchemaPrivileges:
			fields = 3 // Grantee, privilege and grantor; Grantable may change.
		case NodeRoleMembers, NodeRoleMemberOf:
			fields = 2 // Role and grantor; the options may change.
		case NodeCronJobHistory:
			if len(row) >= 2 {
				return detailRowID{text: row[1]} // The run ID; a job has many runs.
			}
		}
		if fields > 0 && len(row) >= fields {
			return detailRowID{text: fmt.Sprintf("%q", row[:fields])}
		}
	}
	if len(row) == 0 {
		return detailRowID{}
	}
	return detailRowID{text: row[0]}
}

// clearRows forgets the list view on screen, for every path that replaces it
// with something no header click may reorder (an error, the loading state).
func (db *DetailBrowser) clearRows() {
	db.dismissRowMenu()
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

// dismissRowMenu runs before the grid's rows are replaced or reordered
// (DataGrid.OnSourceChanging): it dates what was taken from them
// (rowRevision), gives up a press still held on one, and closes the grid's
// menu or viewer, whose items name the old rows (gossms 8a3071a).
func (db *DetailBrowser) dismissRowMenu() {
	db.rowRevision++
	if _, held := db.dragZone.Owner(); held {
		db.discardMouseGesture = true
	}
	if db.grid.OverlayActive() {
		db.grid.DismissOverlay()
		db.grid.ResetParentClickPair()
	}
}
