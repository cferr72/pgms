package tui

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
)

// usedByRow is one edge of pgmo's Dependents read: the dependent object and
// the part of it holding the reference.
func usedByRow(catalog string, oid uint32, typ, identity, partType, part string, names []string, argTypes []uint32, argNames []string) []any {
	return []any{"app.x", catalog, oid, typ, identity, "n", false, partType, part, "", "", names, argTypes, argNames}
}

// noDependents is the read's one row for an object nothing depends on.
func noDependents() []any {
	return []any{"app.x", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil}
}

// usedByView is the view app.v reading the object through its _RETURN rule.
func usedByView() []any {
	return usedByRow("pg_class", 50001, "view", "app.v", "rule", `"_RETURN" on app.v`, []string{"app", "v"}, []uint32{}, []string{})
}

const usedByFunctionDef = "CREATE OR REPLACE FUNCTION app.f(a integer)\n RETURNS integer\n LANGUAGE sql\nAS $function$SELECT a$function$"

// usedByFake answers a function app.f(integer)'s definition and the view
// app.v's, and Dependents with whatever deps returns.
func usedByFake(t *testing.T, deps func(q pgmotest.Query) pgmotest.Result) *pgmotest.Fake {
	f := pgmotest.New(t)
	f.On("pg_catalog.has_database_privilege", rowsOf(
		[]uint32{pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID},
		[]any{"appdb", true, true, true, true, false}))
	d := f.Database("appdb")
	d.On("WHERE p.prokind IN ('f', 'w')", rowsOf(functionTypes, functionRow()))
	d.On("pg_catalog.pg_get_functiondef(p.oid)", rowsOf([]uint32{pgtype.TextOID, pgtype.TextOID}, []any{"SELECT a", usedByFunctionDef}))
	d.On("WHERE c.relkind = 'v'", rowsOf(viewTypes, viewRow(" SELECT 1 AS one;")))
	d.On("WITH RECURSIVE", deps)
	return f
}

// The folder lists one node per dependent object however many edges it has,
// each with the part that refers here; a view's rule is not named. Overloads,
// two operators, and a table and a function of one name, stay apart.
func TestUsedByListsDependents(t *testing.T) {
	f, l := fakeLoader(t)
	f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, tableRow("app", "orders", "", false)))
	none := []uint32{}
	f.On("WITH RECURSIVE", rowsOf(dependentTypes,
		usedByRow("pg_proc", 1, "function", "app.f(integer)", "", "", []string{"app", "f"}, []uint32{23}, []string{"integer"}),
		usedByRow("pg_proc", 2, "function", "app.f()", "", "", []string{"app", "f"}, none, []string{}),
		usedByRow("pg_class", 3, "table", "app.f", "table constraint", "fk_a on app.f", []string{"app", "f"}, none, []string{}),
		usedByRow("pg_class", 3, "table", "app.f", "table constraint", "fk_b on app.f", []string{"app", "f"}, none, []string{}),
		usedByView(), usedByView(),
		usedByRow("pg_publication_rel", 5, "publication relation", "app.orders in publication p", "", "", []string{}, none, []string{}),
		usedByRow("pg_publication_rel", 6, "publication relation", "app.orders in publication q", "", "", []string{}, none, []string{}),
		usedByRow("pg_operator", 7, "operator", "app.=(app.x,app.x)", "", "", []string{"app", "="}, none, []string{}),
		usedByRow("pg_operator", 8, "operator", "app.=(app.x,integer)", "", "", []string{"app", "="}, none, []string{})))
	folder := l.folder(NodeUsedBy, pgmotest.DefaultDatabase)
	folder.data.Schema, folder.data.Name, folder.data.Relation = "app", "orders", NodeTable
	r := folderDetails(l, folder)
	if r.err != nil {
		t.Fatal(r.err)
	}
	want := [][]string{
		{"app.f(integer)", "Function", ""},
		{"app.f()", "Function", ""},
		{"app.f", "Table", "table constraint fk_a, table constraint fk_b"},
		{"app.v", "View", ""},
		{"app.orders in publication p", "Publication relation", ""},
		{"app.orders in publication q", "Publication relation", ""},
		{"app.=(app.x,app.x)", "Operator", ""},
		{"app.=(app.x,integer)", "Operator", ""},
	}
	if !slices.EqualFunc(r.rows, want, slices.Equal) {
		t.Errorf("rows = %q\nwant %q", r.rows, want)
	}
	if r.note != usedByGap {
		t.Errorf("note = %q, want the gap named", r.note)
	}
	keys := map[nodeKey]bool{}
	for _, o := range r.objs {
		keys[o.key()] = true
		if o.Type != NodeUsedByObject || o.DBName != pgmotest.DefaultDatabase || hasChildren(o.Type) || objectOpFor(o) != nil {
			t.Errorf("%+v is not a read-only leaf of the database", o)
		}
	}
	if len(keys) != len(want) {
		t.Errorf("%d keys for %d objects", len(keys), len(want))
	}
}

// An empty list is a note, never an empty folder: the text of a PL/pgSQL
// function may still name the object, and nothing is recorded on initdb's.
func TestUsedByEmptyIsANote(t *testing.T) {
	for oid, want := range map[uint32]string{30001: usedByNone, 1259: usedByBuiltin} {
		f, l := fakeLoader(t)
		row := tableRow("app", "orders", "", false)
		row[0] = oid
		f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, row))
		f.On("WITH RECURSIVE", rowsOf(dependentTypes, noDependents()))
		folder := l.folder(NodeUsedBy, pgmotest.DefaultDatabase)
		folder.data.Schema, folder.data.Name, folder.data.Relation = "app", "orders", NodeTable
		got, err := loadUsedByChildren(l, folder)
		if err != nil || len(got) != 1 || got[0].label != want || got[0].data.Type != NodeError {
			t.Errorf("OID %d lists %v (%v), want the note %q", oid, labels(got), err, want)
		}
	}
}

// An overload's folder reads the dependents of that overload.
func TestUsedByReadsItsOwnOverload(t *testing.T) {
	f, l := fakeLoader(t)
	other := functionRow()
	other[0], other[4], other[5] = uint32(41002), []uint32{25}, "a text"
	other[11], other[12] = []uint32{25}, []string{"text"}
	f.On("WHERE p.prokind IN ('f', 'w')", rowsOf(functionTypes, functionRow(), other))
	var asked []any
	f.On("WITH RECURSIVE", func(q pgmotest.Query) pgmotest.Result {
		asked = append(asked, q.Arg(1))
		return pgmotest.Result{Types: dependentTypes, Rows: [][]any{noDependents()}}
	})
	for _, args := range []string{"integer", "text"} {
		fn := l.node("f", NodeFunction, "app", "f", pgmotest.DefaultDatabase)
		fn.data.Args = args
		folders, err := loadUsedByFolder(l, fn)
		if err != nil || len(folders) != 1 {
			t.Fatalf("folders %v, %v", labels(folders), err)
		}
		if _, err := loadUsedByChildren(l, folders[0]); err != nil {
			t.Fatal(err)
		}
	}
	if len(asked) != 2 || asked[0] == asked[1] {
		t.Errorf("asked for OIDs %v, want each overload's own", asked)
	}
}

// A reference with no definition of its own says so as SQL comments.
func TestUsedByDefinitionOfAnUnscriptedKind(t *testing.T) {
	_, l := fakeLoader(t)
	n := l.usedByNode("app", pgmo.Dependency{Type: "operator", Schema: "app", Name: "+"})
	got, err := usedByDefinitionText(t.Context(), l.sc, n)
	if err != nil || got != "-- No definition to show for this operator." {
		t.Errorf("definition = %q, %v", got, err)
	}
}

// A function's Details is its definition over a Used by tab. The tab stays
// when nothing is recorded, with the note; a dependent that appears shows on
// F5, and Enter on it opens its definition, reading again the tree folder
// that had loaded without it. So does Enter with no F5, when it was the
// tree's own read that had failed.
func TestFunctionDetailsComposite(t *testing.T) {
	for _, before := range []string{"empty", "failed"} {
		t.Run(before, func(t *testing.T) {
			empty := pgmotest.Result{Types: dependentTypes, Rows: [][]any{noDependents()}}
			used := pgmotest.Result{Types: dependentTypes, Rows: [][]any{usedByView()}}
			result := empty
			f := usedByFake(t, func(pgmotest.Query) pgmotest.Result { return result })
			a, db, sc := detailsApp(f)
			a.connections = append(a.connections, sc)
			a.explorer.AddRoot(sc)
			root := a.explorer.tree.Roots()[0]
			fn := &explorerNode{label: "app.f(a integer)", data: nodeData{Type: NodeFunction, DBName: "appdb", Schema: "app", Name: "f", Args: "integer", conn: sc}}
			a.explorer.SetChildren(root, []*explorerNode{fn})
			root.Expanded = true
			a.explorer.SetChildren(fn, a.fetchChildren(t.Context(), fn.snapshot()))
			folder := fn.Children[0]
			if folder.data.Type != NodeUsedBy {
				t.Fatalf("the function's folder is %+v", folder.data)
			}
			if before == "failed" {
				result = pgmotest.Result{Err: errors.New("server busy")}
			}
			a.explorer.SetChildren(folder, a.fetchChildren(t.Context(), folder.snapshot()))
			if result = empty; before == "failed" {
				result = used
			}

			db.SetBounds(0, 0, 100, 30)
			db.SetActive(true)
			db.ShowNodeDetails(a, fn)
			waitComposite(t, a, db)
			p := db.objectPane
			if !slices.Equal(p.tabs.Labels, []string{"Used by"}) || p.definition.Text() != usedByFunctionDef {
				t.Fatalf("tabs %q over %q, want the definition over Used by", p.tabs.Labels, p.definition.Text())
			}
			if !strings.Contains(p.child.grid.Status(), usedByGap) {
				t.Errorf("status %q does not name the gap", p.child.grid.Status())
			}
			assertDrawsInside(t, db)
			if before == "empty" {
				if got := column(p.child, "Name"); !slices.Equal(got, []string{usedByNone}) {
					t.Errorf("an unused function lists %q, want the note", got)
				}
				result = used
				db.HandleKey(paneKey(tcell.KeyF5))
				waitComposite(t, a, db)
			}
			if got := column(p.child, "Name"); !slices.Equal(got, []string{"app.v"}) {
				t.Fatalf("the tab lists %q, want app.v", got)
			}
			db.HandleKey(paneKey(tcell.KeyTab))
			if p.focusGroup.Selected() != objectChild {
				t.Fatal("Tab did not reach the list")
			}
			if !a.enterDetailRow(p.child, 0) {
				t.Fatal("the row opened nothing")
			}
			drainUntil(t, a, func() bool {
				_, known := sc.CachedDatabasePrivileges("appdb")
				return known && db.currentNode != nil && db.currentNode.data.Type == NodeUsedByObject && db.run.Idle()
			}, "the reference's definition")
			if sel := a.explorer.Selected(); sel.Parent != folder || sel.data.Name != "v" {
				t.Errorf("selected %+v, want app.v under the function's Used by", sel.data)
			}
			if got := db.objectPane.definition.Text(); got != "CREATE VIEW app.v AS\nSELECT 1 AS one;" || db.objectPane.tabs != nil {
				t.Errorf("the reference shows %q", got)
			}
		})
	}
}

// A write pgMS makes reads the Used by lists again, in the tree and in
// Details, wherever the object written was listed; another connection's stay.
func TestWriteReloadsUsedBy(t *testing.T) {
	result := pgmotest.Result{Types: dependentTypes, Rows: [][]any{usedByView()}}
	var reads atomic.Int32 // the tree and Details read at once
	f := usedByFake(t, func(pgmotest.Query) pgmotest.Result { reads.Add(1); return result })
	a, db, sc := detailsApp(f)
	a.connections = append(a.connections, sc)
	a.explorer.AddRoot(sc)
	root := a.explorer.tree.Roots()[0]
	fn := &explorerNode{label: "app.f(a integer)", data: nodeData{Type: NodeFunction, DBName: "appdb", Schema: "app", Name: "f", Args: "integer", conn: sc}}
	a.explorer.SetChildren(root, []*explorerNode{fn})
	root.Expanded, fn.Expanded = true, true
	a.explorer.SetChildren(fn, a.fetchChildren(t.Context(), fn.snapshot()))
	folder := fn.Children[0]
	folder.Expanded = true
	a.explorer.SetChildren(folder, a.fetchChildren(t.Context(), folder.snapshot()))
	db.SetBounds(0, 0, 100, 30)
	db.ShowNodeDetails(a, fn)
	waitComposite(t, a, db)
	child := db.objectPane.child
	if got := column(child, "Name"); !slices.Equal(got, []string{"app.v"}) || !slices.Equal(labels(folder.Children), got) {
		t.Fatalf("fixture lists %q and %q, want app.v", got, labels(folder.Children))
	}

	other := &dbconn.ServerConn{Server: sc.Server}
	before := reads.Load()
	a.explorer.ReloadFolders(other, folderOf("appdb", NodeViews))
	settleDetails(a)
	if reads.Load() != before {
		t.Error("another connection's write read this one's lists")
	}

	result = pgmotest.Result{Types: dependentTypes, Rows: [][]any{noDependents()}}
	a.explorer.ReloadFolders(sc, folderOf("appdb", NodeViews)) // as after dropping app.v
	drainUntil(t, a, func() bool {
		return folder.Loaded && folder.load.Idle() && db.run.Idle() && child.run.Idle() &&
			slices.Equal(labels(folder.Children), []string{usedByNone}) &&
			slices.Equal(column(child, "Name"), []string{usedByNone})
	}, "both lists without app.v")
}
