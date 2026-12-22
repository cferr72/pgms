package tui

import (
	"fmt"
	"strings"

	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// detail_browser_ops.go is the Object Explorer Details pane's write path
// (gossms ffa8e8b6afc7, detail_browser_ops.go): the Delete its grid's context
// menu offers over whatever rows the selection covers. It lives here because
// the tree has a single selection, so SSMS's multi-object Delete can come
// only from the pane. Rename and Move to Schema stay the tree's: neither means
// anything applied to a set.

// selectedRowObjects is the object each selected row describes, in row order,
// or nil when this view's rows are not objects, the selection runs past them,
// or the objects were installed for another node than the current one
// (detailMenuItems pairs them with currentNode's connection).
//
// DataGrid.SelectedRows, never a rectangle: Ctrl+click builds a selection no
// rectangle describes.
func (db *DetailBrowser) selectedRowObjects() []nodeData {
	// A composite's folders are tabs, not grid rows (gossms 8953d7ef).
	if db.objectPane != nil || len(db.rowObjs) == 0 || db.rowObjsNode != db.currentNode {
		return nil
	}
	rows := db.grid.SelectedRows()
	objs := make([]nodeData, 0, len(rows))
	for _, r := range rows {
		obj, ok := db.rowObject(r)
		if !ok {
			return nil
		}
		objs = append(objs, obj)
	}
	if len(objs) == 0 {
		return nil
	}
	return objs
}

// detailMenuItems is the pane's contribution to the grid's context menu,
// rebuilt each time the menu opens so it describes the selection in force.
func (a *App) detailMenuItems(db *DetailBrowser) []controls.MenuItem {
	objs := db.selectedRowObjects()
	if len(objs) == 0 || !db.sourceLive() {
		return nil
	}
	sc := resolveConn(db.currentNode)
	// Every selected object has to be deletable, not just the first: a batch
	// that dropped what it could and skipped the rest would be a partial
	// delete nobody asked for.
	for _, n := range objs {
		if op := objectOpFor(n); op == nil || op.drop == nil {
			return nil
		}
	}
	// A type deleted on its own (a database, a role) is offered as a withheld
	// item naming the row to keep, not left out: a Delete that vanishes when a
	// second row is selected reads as the pane having none.
	if len(objs) > 1 {
		for _, n := range objs {
			if op := objectOpFor(n); deletedAlone(op) {
				return []controls.MenuItem{{
					Label:   deleteItemLabel(objs),
					Enabled: func() bool { return false },
					Note:    soloDeleteReason(op, n),
				}}
			}
		}
	}
	// The folder, not the rows: the objects are gone, and it is the folder's
	// listing that has to be read again. A schema group's is its folder's.
	shown, revision := db.currentNode, db.rowRevision
	valid := func() bool {
		return db.currentNode == shown && db.rowRevision == revision && db.sourceLive()
	}
	node := shown
	if node.data.Type == NodeSchemaGroup && node.Parent != nil {
		node = node.Parent
	}
	item := controls.MenuItem{
		Label: deleteItemLabel(objs),
		Action: func() {
			a.confirmDeleteObjectsWhen(sc, objs, func() { a.reloadDetailSource(sc, node) }, valid)
		},
	}
	return []controls.MenuItem{gateDeleteSelection(item, sc, objs)}
}

// sourceLive reports whether the node on screen and every one above it are
// still the tree's, and its connection open: rows are acted on only then.
func (db *DetailBrowser) sourceLive() bool {
	if db.currentNode == nil {
		return false
	}
	for n := db.currentNode; n != nil; n = n.Parent {
		if n.Retired() {
			return false
		}
	}
	return isConnected(resolveConn(db.currentNode))
}

// reloadDetailSource reads folder again after a write to its objects: the
// tree's, and with it the pane (ReloadFolders). A folder of an object view
// the pane has left meanwhile, and the tree never loaded, is matched by
// nothing on screen: its object's cached summary goes too.
func (a *App) reloadDetailSource(sc *dbconn.ServerConn, folder *explorerNode) {
	match := sameFolderAs(folder)
	if isSchemaDetailFolder(folder) {
		// A schema's tab is the pane's: the tree's is its database's folder,
		// whose reload reaches every schema's tab (schemaDetailDependsOn).
		tree := schemaDetailTreeFolder(folder.data).key()
		match = func(d nodeData) bool { return d.key() == tree }
	}
	a.detailBrowser.batchInvalidations(a, func() {
		a.explorer.ReloadFolders(sc, match)
		switch folder.data.Type {
		case NodeColumns, NodeIndexes, NodeConstraints:
			a.detailBrowser.InvalidateWhere(a, func(n *explorerNode) bool {
				return resolveConn(n) == sc && schemaDetailDependsOn(n, folder.data)
			})
		}
		if owner := folder.Parent; owner != nil && objectDetailEnabled(owner.data.Type) && a.detailBrowser.currentNode != owner {
			a.detailBrowser.InvalidateWhere(a, sameDetailNode(owner))
		}
	})
}

// sameDetailNode matches the nodes standing for what node does: the same
// connection and key.
func sameDetailNode(node *explorerNode) func(*explorerNode) bool {
	sc, key := resolveConn(node), node.data.key()
	return func(n *explorerNode) bool { return resolveConn(n) == sc && n.data.key() == key }
}

// deleteItemLabel names what the item deletes: the plain verb for one object,
// the count and the shared noun for a selection of one kind, a bare count for
// a mixed one.
func deleteItemLabel(objs []nodeData) string {
	if len(objs) == 1 {
		return "Delete..."
	}
	noun := objectOpFor(objs[0]).noun
	for _, n := range objs[1:] {
		if objectOpFor(n).noun != noun {
			return fmt.Sprintf("Delete %d Objects...", len(objs))
		}
	}
	return fmt.Sprintf("Delete %d %s...", len(objs), pluralNoun(noun))
}

// pluralNoun pluralises an objectOp noun: "Index" and "Statistics Object"
// aside, the table's nouns take -s ("Policy" -ies).
// TestEveryObjectOpNounPluralises keeps that true as the table grows.
func pluralNoun(noun string) string {
	switch {
	case strings.HasSuffix(noun, "x") || strings.HasSuffix(noun, "s"):
		return noun + "es"
	case strings.HasSuffix(noun, "y") && !strings.ContainsAny(noun[len(noun)-2:len(noun)-1], "aeiou"):
		return noun[:len(noun)-1] + "ies"
	}
	return noun + "s"
}

// gateDeleteSelection withholds Delete unless every selected object may be
// deleted — asked per object, as the tree's item asks for one (owners differ
// row by row) — with a note naming the first that may not: "needs ownership"
// on a forty-row selection does not say which row to deselect.
func gateDeleteSelection(item controls.MenuItem, sc *dbconn.ServerConn, objs []nodeData) controls.MenuItem {
	for _, n := range objs {
		if objectAllowed(sc, n, actionDelete) {
			continue
		}
		why := objectWithheld(sc, n, actionDelete)
		if why == "" {
			probe := gatedObjectItem(controls.MenuItem{}, sc, n, actionDelete)
			why = probe.Note
		}
		item.Enabled = func() bool { return false }
		item.Note = objectDataName(n) + ": " + why
		return item
	}
	return item
}
