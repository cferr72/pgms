package tui

import (
	"errors"
	"slices"
	"testing"

	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
)

// A Properties dialog whose writes can change how the tree lists an object —
// its label, its dimming, its folder — reloads the folders listing it after an
// Apply, or the tree goes on naming the old one, and every menu action on the
// node with it (gossms's prop_dialog_reload_test.go, 2274b0c). The same folder
// type elsewhere is left alone. A dialog that reloads nothing says why its
// writes cannot; every dialog is one or the other.
func TestPropertiesApplyReloadsTheFolderListingTheObject(t *testing.T) {
	const dbName, other = pgmotest.DefaultDatabase, "otherdb"
	in := func(db string, types ...NodeType) []nodeData {
		var out []nodeData
		for _, typ := range types {
			out = append(out, nodeData{Type: typ, DBName: db})
		}
		return out
	}
	cases := []struct {
		pages string // the dialog's …PropPages constructor
		open  func(a *App, sc *dbconn.ServerConn)
		want  []nodeData // folders that must reload
		other []nodeData // folders that must not
		none  string     // why nothing reloads
	}{
		{pages: "cronJobPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showCronJobPropertiesFor(sc, dbName, 1, "job") },
			want: in(dbName, NodeCronJobs), other: in(other, NodeCronJobs)},
		{pages: "databasePropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showDatabasePropertiesFor(sc, dbName) },
			want: in("", NodeDatabases, NodeTemplateDatabases), other: in("", NodeLoginRoles)},
		{pages: "extensionPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showExtensionPropertiesFor(sc, dbName, "hstore") },
			want: in(dbName, NodeExtensions, NodeFunctions, NodeDataTypes, NodeTables, NodeSchemas), other: append(in(other, NodeFunctions), in(dbName, NodePublications)...)},
		{pages: "rolePropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showRolePropertiesFor(sc, "bob") },
			want: in("", NodeLoginRoles, NodeGroupRoles, NodeSystemRoles), other: in("", NodeDatabases)},
		{pages: "settingsPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showSettingsPropertiesFor(sc, "work_mem") },
			want: in("", NodeSettings), other: in("", NodeDatabases)},

		{pages: "indexPropPages", open: func(a *App, sc *dbconn.ServerConn) {
			a.showIndexPropertiesFor(indexRelation{sc: sc, dbName: dbName, schema: "app", rel: "t"}, "ix")
		}, none: "Apply writes the tablespace, options and comment; the label is name, method, unique and valid, and the Reindex button that can change valid reloads by itself"},
		{pages: "functionPropPages", open: func(a *App, sc *dbconn.ServerConn) {
			a.showFunctionPropertiesFor(routineKey{sc: sc, dbName: dbName, schema: "app", name: "f"})
		}, none: "no rename, move or argument change: the label is schema, name and arguments"},
		{pages: "procedurePropPages", open: func(a *App, sc *dbconn.ServerConn) {
			a.showProcedurePropertiesFor(routineKey{sc: sc, dbName: dbName, schema: "app", name: "p"})
		}, none: "as a function's"},
		{pages: "schemaPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showSchemaPropertiesFor(sc, dbName, "app") },
			none: "owner, privileges and comment; the label is the name"},
		{pages: "sequencePropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showSequencePropertiesFor(sc, dbName, "app", "s") },
			none: "no rename or move: the label is schema and name"},
		{pages: "tablePropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showTablePropertiesFor(sc, dbName, "app", "t") },
			none: "owner, row security, storage, privileges and comment; the label is schema and name"},
		{pages: "tablespacePropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showTablespacePropertiesFor(sc, "fast") },
			none: "owner, options, privileges and comment; the label is the name"},
		{pages: "viewPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showViewPropertiesFor(sc, dbName, "app", "v") },
			none: "owner, view options, privileges and comment; the label is schema and name"},
		{pages: "matviewPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showMatviewPropertiesFor(sc, dbName, "app", "m") },
			none: "owner, storage, privileges and comment; the label is schema and name"},
		{pages: "publicationPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showPublicationPropertiesFor(sc, dbName, "pub") },
			none: "read-only"},
		{pages: "subscriptionPropPages", open: func(a *App, sc *dbconn.ServerConn) { a.showSubscriptionPropertiesFor(sc, dbName, "sub") },
			none: "read-only"},
	}
	var covered []string
	for _, tc := range cases {
		covered = append(covered, tc.pages)
		t.Run(tc.pages, func(t *testing.T) {
			if (tc.none == "") != (len(tc.want) > 0) {
				t.Fatal("a case names the folders to reload, or why there are none")
			}
			f := pgmotest.New(t)
			a := newTestApp()
			sc := addTestConn(a, "srv")
			sc.Server = f.Server()
			f.OnFunc(func(pgmotest.Query) bool { return true }, pgmotest.Fail(errors.New("not scripted: the page load")))
			oe := a.explorer
			oe.tree.Load = func(*explorerNode) {}
			// Each folder holds one object, under a parent of its own, so the
			// search has to descend to find it.
			leafOf := map[*explorerNode]nodeData{}
			var parents []*explorerNode
			for _, d := range slices.Concat(tc.want, tc.other) {
				parents = append(parents, testFolder(sc, NodeReplication))
				d.conn = sc
				folder := &explorerNode{label: "folder", data: d}
				leaf := &explorerNode{label: "object", data: nodeData{Type: NodeError, conn: sc}}
				oe.SetChildren(parents[len(parents)-1], []*explorerNode{folder})
				oe.SetChildren(folder, []*explorerNode{leaf})
				leafOf[leaf] = d
			}
			oe.SetChildren(oe.tree.Roots()[0], parents)

			tc.open(a, sc)
			d := a.propDialog()
			// The first page's load runs on a goroutine: its reads all fail, and
			// the case waits for it so none is in flight when the fake closes.
			drainUntil(t, a, func() bool { return len(d.pageRuns) == 0 }, "the first page's load")
			if !d.Visible() {
				t.Fatal("the dialog did not open")
			}
			if tc.none != "" {
				if d.onSaved != nil {
					t.Error("reloads folders after a write: name them here")
				}
				return
			}
			if d.onSaved == nil {
				t.Fatal("reloads nothing after a write")
			}
			d.onSaved()
			for leaf, data := range leafOf {
				want := slices.ContainsFunc(tc.want, func(w nodeData) bool { return w.Type == data.Type && w.DBName == data.DBName })
				if leaf.Retired() != want {
					t.Errorf("folder %s of %q reloaded = %v, want %v", nodeTypeName(data.Type), data.DBName, leaf.Retired(), want)
				}
			}
		})
	}
	slices.Sort(covered)
	if want := propPageConstructors(t); !slices.Equal(covered, want) {
		t.Errorf("Properties dialogs:\n  covered     %v\n  constructed %v", covered, want)
	}
}
