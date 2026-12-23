package tui

import (
	"context"
	"errors"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// showReloadingRights and ReloadListing (W77): the node a sheet's object has in
// the tree carries the owner and grants its menus are gated on.

// An owner changed in a sheet is the node's at once, and its menu's gate
// answers for the new one; a comment reloads nothing.
func TestAChangedOwnerRegatesTheMenus(t *testing.T) {
	a := newTestApp()
	sc := probedConn(t, pgmo.PostgreSQL18)
	a.explorer.AddRoot(sc)
	const dbName = pgmotest.DefaultDatabase
	owner := "app"
	schema := func() *explorerNode {
		return &explorerNode{label: "s", data: nodeData{Type: NodeSchema, DBName: dbName, Name: "s", Owner: owner, conn: sc}}
	}
	folder := &explorerNode{label: "Schemas", explorerItem: explorerItem{Expanded: true},
		data: nodeData{Type: NodeSchemas, DBName: dbName, conn: sc}}
	oe := a.explorer
	oe.tree.Load = func(n *explorerNode) {
		if n == folder {
			oe.SetChildren(n, []*explorerNode{schema()})
		}
	}
	oe.SetChildren(oe.tree.Roots()[0], []*explorerNode{folder})
	oe.SetChildren(folder, []*explorerNode{schema()})
	before := folder.Children[0]
	if on, _ := itemState(t, a.objectOpsMenuItems(before), "Delete..."); !on {
		t.Fatal("setup: the owner may not delete")
	}

	ref := sc.Server.DatabaseRef(dbName).SchemaRef("s")
	p := &testPage{title: "a", write: commentOn(sc, "s")}
	d := a.propDialog()
	d.showReloadingRights(sc, dbName, "T", "l", "r", func() []propPage { return []propPage{p.page()} }, before.data.key(), NodeSchemas)
	apply := func(text string) {
		t.Helper()
		drainUntil(t, a, func() bool { return d.PageState(0) == propsheet.PageReady && !d.Dirty() }, "the load")
		p.row.Edit(text)
		a.statusText = ""
		d.runApply(false)
		drainUntil(t, a, func() bool { return !d.Applying() && a.statusText == "Properties saved" }, "the apply")
	}
	apply("a comment")
	if folder.Children[0] != before {
		t.Error("a comment reloaded the folder")
	}
	p.write = func(ctx context.Context, text string) error {
		owner = text
		return ref.SetOwner(ctx, text)
	}
	apply("other")
	after := folder.Children[0]
	if after == before || after.data.Owner != "other" {
		t.Fatalf("the node's owner is %q, want other", after.data.Owner)
	}
	if on, note := itemState(t, a.objectOpsMenuItems(after), "Delete..."); on || note == "" {
		t.Errorf("Delete enabled %v, note %q: gated on the old owner", on, note)
	}
	// The last run's answer is not the next one's.
	p.write = commentOn(sc, "s")
	apply("another comment")
	if folder.Children[0] != after {
		t.Error("a comment after an owner change reloaded the folder")
	}
}

// What the run tells the dialog: an owner or grant that landed, whatever
// failed after it; not one that failed itself.
func TestRunApplyStepsSeesChangedRights(t *testing.T) {
	f := pgmotest.New(t)
	sc := &dbconn.ServerConn{Server: f.Server()}
	d := sc.Server.DatabaseRef(pgmotest.DefaultDatabase)
	boom := errors.New("boom")
	comment := func(ctx context.Context) error { return d.TableRef("app", "t").SetComment(ctx, "GRANT x OWNER TO y") }
	owner := func(ctx context.Context) error { return d.TableRef("app", "t").SetOwner(ctx, "bob") }
	grant := func(action pgmo.PrivilegeAction) propApply {
		return func(ctx context.Context) error {
			return d.ApplyPrivileges(ctx, d.TableRef("app", "t").Securable(), pgmo.PrivilegeChange{
				Action: action, Privileges: []pgmo.Privilege{pgmo.PrivilegeSelect}, Grantees: []string{"bob"}})
		}
	}
	fail := func(context.Context) error { return boom }
	for _, c := range []struct {
		name string
		fns  []propApply
		want bool
	}{
		{"comment", []propApply{comment}, false},
		{"row security", []propApply{func(ctx context.Context) error { return d.TableRef("app", "t").SetRowSecurity(ctx, true) }}, false},
		{"owner", []propApply{owner, comment}, true},
		{"tablespace owner", []propApply{func(ctx context.Context) error { return sc.Server.TablespaceRef("x").SetOwner(ctx, "bob") }}, true},
		{"grant", []propApply{grant(pgmo.ActionGrant)}, true},
		{"revoke", []propApply{grant(pgmo.ActionRevoke)}, true},
		{"owner, then a failure", []propApply{owner, fail}, true},
		{"a failure before the owner", []propApply{fail, owner}, false},
	} {
		if p, _ := runApplySteps(t.Context(), c.fns); p.rights != c.want {
			t.Errorf("%s: rights %v, want %v", c.name, p.rights, c.want)
		}
	}
	ctx, _ := pgmo.WithScript(t.Context())
	if p, _ := runApplySteps(ctx, []propApply{owner}); p.rights {
		t.Error("Script Changes changed rights")
	}
}

// A cancelled run may have changed the owner without the observer seeing it.
func TestACancelledApplyReloadsAsIfRightsChanged(t *testing.T) {
	started := make(chan struct{})
	p := &testPage{title: "a", write: func(ctx context.Context, _ string) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	a, d, _ := openPages(t, p)
	reloads := 0
	d.onSaved = func() {
		if d.rightsWritten {
			reloads++
		}
	}
	d.runApply(false)
	<-started
	d.run.cancel()
	drainUntil(t, a, func() bool { return !d.Applying() }, "the cancel")
	if reloads != 1 {
		t.Errorf("reloaded %d times, want 1", reloads)
	}
}

// ReloadListing reloads the one folder that lists the object: a partition's
// Partitions folder and not the Tables folder above it, a grouped folder
// through its schema group, a folder whose listing is still on its way.
func TestReloadListing(t *testing.T) {
	tables := folderOf("db1", NodeTables, NodeSystemTables, NodePartitions)
	a := newTestApp()
	parent, plain := obj(NodeTable, "app", "orders"), obj(NodeTable, "app", "plain")
	folder := groupTree(t, a, NodeTables, parent, plain)
	sc := resolveConn(folder)
	partitions, others := subFolder(NodePartitions), subFolder(NodePartitions)
	part := obj(NodeTable, "app", "orders_2025")
	a.explorer.SetChildren(parent, []*explorerNode{partitions})
	a.explorer.SetChildren(partitions, []*explorerNode{part})
	a.explorer.SetChildren(plain, []*explorerNode{others})
	a.explorer.SetChildren(others, []*explorerNode{obj(NodeTable, "app", "plain_1")})
	other := others.Children[0]

	a.explorer.ReloadListing(sc, nodeKey{Type: NodeTable, DBName: "db1", Schema: "app", Name: "gone"}, tables)
	if part.Retired() || parent.Retired() || other.Retired() {
		t.Error("an object the tree does not list reloaded a folder")
	}
	a.explorer.ReloadListing(sc, part.data.key(), tables)
	if !part.Retired() || parent.Retired() || other.Retired() {
		t.Errorf("partition: retired %v, its parent %v, another table's %v; want only the first",
			part.Retired(), parent.Retired(), other.Retired())
	}

	a.toggleGroupBySchema()
	if parent.Parent.data.Type != NodeSchemaGroup {
		t.Fatal("setup: not grouped")
	}
	a.explorer.ReloadListing(sc, parent.data.key(), tables)
	if !parent.Retired() || folder.Loaded {
		t.Error("grouped: the folder was not reloaded")
	}

	// Its listing in flight, which may predate the write, is read again.
	loads := 0
	a.explorer.tree.Load = func(n *explorerNode) {
		if n == folder {
			loads++
		}
	}
	a.explorer.ReloadListing(sc, parent.data.key(), tables)
	if loads != 1 {
		t.Errorf("in flight: %d loads, want 1", loads)
	}
}
