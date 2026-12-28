package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/propsheet"
)

func TestEntraGenerateScriptsNeverDiscoversOrRunsExternalTools(t *testing.T) {
	for _, withClient := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-client-no-fallback", true: "forced-client"}[withClient], func(t *testing.T) {
			sc, fake := opFake(t)
			sc.Opts.AuthMethod = config.AuthEntraMFA
			a := newTestApp()
			d := NewGenerateScriptsDialog(a)
			var discoveries, runs atomic.Int32
			d.findPgDump = func(context.Context, string) (*dump.Client, error) {
				discoveries.Add(1)
				return &dump.Client{}, nil
			}
			d.runPgDump = func(context.Context, *dump.Client, *db.ServerConn, string, dump.ScriptOptions, io.Writer) ([]string, error) {
				runs.Add(1)
				return nil, nil
			}
			d.show(sc, pgmotest.DefaultDatabase)
			drainUntil(t, a, func() bool { return d.engine != nil }, "Entra General page")
			if discoveries.Load() != 0 || d.pgDump != nil || d.engine.OptionEnabled(genScriptsPgDump) || !d.engine.OptionEnabled(genScriptsPgMS) {
				t.Fatal("Entra discovered a tool, offered pg_dump, or disabled the in-process engine")
			}
			if notes := strings.Join(formText(d.PageForm(genScriptsGeneralPage)), "\n"); !strings.Contains(notes, entraUnsupportedMessage) {
				t.Fatal("disabled external engine has no shared unsupported-action reason")
			}
			d.engine.SetOptionEnabled(genScriptsPgDump, true)
			d.engine.SetSelected(genScriptsPgDump)
			if withClient {
				d.pgDump = &dump.Client{Path: "must-not-execute"}
			}
			before := len(fake.Queries())
			d.script()
			if len(a.tasks.All()) != 0 || runs.Load() != 0 || discoveries.Load() != 0 || len(fake.Queries()) != before || !d.Visible() {
				t.Fatal("bypassed external selection executed, discovered or fell back to in-process SQL")
			}
			d.engine.SetSelected(genScriptsPgMS)
			d.script()
			if len(a.tasks.All()) != 0 || len(fake.Queries()) != before {
				t.Fatal("an Entra marker without an owner read the catalog")
			}
			var text strings.Builder
			_, err := runPgDump(context.Background(), nil, &db.ServerConn{Opts: sc.Opts}, "postgres", dump.ScriptOptions{}, &text)
			if text.Len() != 0 || err == nil || err.Error() != entraUnsupportedMessage {
				t.Fatal("direct external execution did not reject before client/connection access")
			}
			d.Dismiss()
		})
	}
}

// Generate Scripts (P10.3, gossms generate_scripts_dialog.go): the menu
// item, the two pages, the two engines and the Background Task each run is.

// genScriptsFixture is a dialog on a fake connection whose General page has
// built, pg_dump found (or not, by findErr).
func genScriptsFixture(t *testing.T, findErr error) (*App, *GenerateScriptsDialog, *pgmotest.Fake, *db.ServerConn) {
	t.Helper()
	sc, f := opFake(t)
	a := newTestApp()
	d := NewGenerateScriptsDialog(a)
	d.findPgDump = func(context.Context, string) (*dump.Client, error) {
		if findErr != nil {
			return nil, findErr
		}
		return &dump.Client{Path: "/fake/pg_dump", Major: 99, Version: "99.1"}, nil
	}
	d.show(sc, pgmotest.DefaultDatabase)
	drainUntil(t, a, func() bool { return d.engine != nil }, "the General page")
	return a, d, f, sc
}

// The database menu offers Generate Scripts..., ungated, after Script
// Database as.
func TestDatabaseMenuOffersGenerateScripts(t *testing.T) {
	sc, _ := opFake(t)
	a := newTestApp()
	node := &explorerNode{label: "appdb", data: nodeData{Type: NodeDatabase, DBName: "appdb", Name: "appdb", conn: sc}}
	labels := menuLabels(a.contextMenuItemsForNode(node))
	i := slices.Index(labels, "Generate Scripts...")
	if i < 0 || i == 0 || labels[i-1] != "Script Database as" {
		t.Fatalf("menu = %v, want Generate Scripts... after Script Database as", labels)
	}
	for _, it := range a.contextMenuItemsForNode(node) {
		if it.Label == "Generate Scripts..." && it.Enabled != nil {
			t.Error("Generate Scripts... is gated; it only reads the catalog")
		}
	}
}

// The defaults: the pgMS engine, the schema, no privileges, a new query
// window, pg_dump offered when found and data only with it.
func TestGenerateScriptsDefaults(t *testing.T) {
	_, d, _, _ := genScriptsFixture(t, nil)
	if d.engine.Selected() != genScriptsPgMS || d.perms.Checked() || d.output.Selected() != genScriptsToQuery ||
		d.content.Selected() != genScriptsSchema {
		t.Error("defaults are not pgMS, the schema, no privileges, new query window")
	}
	if !d.engine.OptionEnabled(genScriptsPgDump) || d.engine.Options()[genScriptsPgDump] != "pg_dump 99.1" {
		t.Errorf("pg_dump option = %q enabled %v", d.engine.Options()[genScriptsPgDump], d.engine.OptionEnabled(genScriptsPgDump))
	}
	if d.content.OptionEnabled(genScriptsData) || d.content.OptionEnabled(genScriptsBoth) {
		t.Error("the pgMS engine offers data")
	}
	if r, missing := d.request(); missing != "" || r.objects != nil || r.dump.Data {
		t.Errorf("an unvisited Objects page: %+v %q", r, missing)
	}
}

// No usable pg_dump: its option is greyed and the page says why.
func TestGenerateScriptsWithoutPgDump(t *testing.T) {
	_, d, _, _ := genScriptsFixture(t, &dump.NotFoundError{Tool: dump.PgDump})
	if d.engine.OptionEnabled(genScriptsPgDump) {
		t.Error("pg_dump offered though none was found")
	}
	if d.pgDump != nil {
		t.Error("a client was kept")
	}
	found := false
	for _, line := range formText(d.PageForm(genScriptsGeneralPage)) {
		found = found || strings.Contains(line, "pg_dump was not found on PATH")
	}
	if !found {
		t.Error("the page does not say why pg_dump is not offered")
	}
}

// formText is the text of each of f's notes.
func formText(f *propsheet.Form) []string {
	var out []string
	for _, r := range f.Rows() {
		if n, ok := r.(*propsheet.NoteRow); ok {
			out = append(out, n.Text())
		}
	}
	return out
}

// Data is pg_dump's: it goes to a file, and switching back to the pgMS
// engine returns to the schema and the user's output.
func TestGenerateScriptsDataNeedsPgDumpAndAFile(t *testing.T) {
	_, d, _, _ := genScriptsFixture(t, nil)
	d.engine.Edit(genScriptsPgDump)
	d.content.Edit(genScriptsBoth)
	if d.output.Selected() != genScriptsToFile || d.output.OptionEnabled(genScriptsToQuery) {
		t.Error("data is not forced into a file")
	}
	d.content.Edit(genScriptsData)
	if d.perms.Enabled() {
		t.Error("privileges offered for data alone")
	}
	d.engine.Edit(genScriptsPgMS)
	if d.content.Selected() != genScriptsSchema || d.output.Selected() != genScriptsToQuery ||
		!d.output.OptionEnabled(genScriptsToQuery) {
		t.Errorf("content %d, output %d", d.content.Selected(), d.output.Selected())
	}
}

// The Objects page: everything ticked is no selection; the pgMS engine takes
// any pick, pg_dump tables, views and sequences alone.
func TestGenerateScriptsObjectsPick(t *testing.T) {
	a, d, _, _ := genScriptsFixture(t, nil)
	d.objects = newGenScriptsObjects([]pgmo.ScriptedObject{
		{Kind: pgmo.ScriptedSchema, Name: "s", Label: "schema s"},
		{Kind: pgmo.ScriptedType, Schema: "s", Name: "mood", Label: "type s.mood"},
		{Kind: pgmo.ScriptedTable, Schema: "s", Name: "T", Label: `table s."T"`},
		{Kind: pgmo.ScriptedView, Schema: "s", Name: "v", Label: "view s.v"},
	})
	tick := func(on ...int) {
		for i, o := range d.objects.items {
			o.ticked = slices.Contains(on, i)
		}
	}
	if r, missing := d.request(); missing != "" || r.objects != nil || r.dump.Tables != nil {
		t.Fatalf("all ticked: %+v %q", r, missing)
	}

	tick()
	d.script()
	if !d.Visible() || len(a.tasks.All()) != 0 {
		t.Error("an empty selection ran")
	}

	tick(2)
	r, missing := d.request()
	if missing != "" || r.objects == nil || !r.objects(pgmo.ScriptedObject{Kind: pgmo.ScriptedSchema, Name: "s", Label: "schema s"}) ||
		r.objects(pgmo.ScriptedObject{Kind: pgmo.ScriptedView, Schema: "s", Name: "v", Label: "view s.v"}) {
		t.Errorf("pgMS pick: %+v %q", r, missing)
	}

	d.engine.Edit(genScriptsPgDump)
	if r, missing = d.request(); missing != "" || !slices.Equal(r.dump.Tables, []string{`"s"."T"`}) {
		t.Errorf("pg_dump pick: %q %q", r.dump.Tables, missing)
	}
	tick(1, 2)
	d.script()
	if !d.Visible() || len(a.tasks.All()) != 0 {
		t.Error("pg_dump ran with a type picked")
	}
	d.content.Edit(genScriptsData)
	if r, missing = d.request(); missing != "" || !slices.Equal(r.dump.Tables, []string{`"s"."T"`}) {
		t.Errorf("data of a pick with a type: %q %q", r.dump.Tables, missing)
	}
	tick(3)
	if _, missing = d.request(); missing != "Tick a table under Objects." {
		t.Errorf("data with no table ticked: %q", missing)
	}
}

// A script to a file is streamed there, and replaces it only when finished.
func TestGenerateScriptsDataToAFile(t *testing.T) {
	a, d, _, sc := genScriptsFixture(t, nil)
	path := filepath.Join(t.TempDir(), "x.sql")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	fail := true
	d.runPgDump = func(_ context.Context, _ *dump.Client, _ *db.ServerConn, _ string, o dump.ScriptOptions, w io.Writer) ([]string, error) {
		if !o.Data || !o.Schema {
			t.Errorf("options %+v", o)
		}
		io.WriteString(w, "\\restrict k\nINSERT 1;\n")
		if fail {
			return nil, errors.New("pg_dump broke")
		}
		return []string{"circular"}, nil
	}
	d.engine.Edit(genScriptsPgDump)
	d.content.Edit(genScriptsBoth)
	r, missing := d.request()
	if missing != "" {
		t.Fatal(missing)
	}
	for _, want := range []string{"old", "\\restrict k\nINSERT 1;\n"} {
		n := len(a.tasks.All())
		d.run(sc, pgmotest.DefaultDatabase, r, path)
		task := a.tasks.All()[n]
		drainUntil(t, a, func() bool { return task.Done }, "the task to finish")
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Errorf("file = %q %v, want %q", got, err, want)
		}
		fail = false
	}
	if !strings.HasSuffix(a.statusText, " to "+path+" (1 warnings: circular)") {
		t.Errorf("status = %q", a.statusText)
	}
}

// Script closes the dialog and runs as a Background Task; on a failed read
// the task fails, the status line says so and no window opens.
func TestGenerateScriptsReportsAFailedRead(t *testing.T) {
	a, d, f, _ := genScriptsFixture(t, nil)
	f.On("", pgmotest.Fail(errors.New("catalog read refused")))
	d.script()
	if d.Visible() {
		t.Error("Script left the dialog open")
	}
	if len(a.tasks.All()) != 1 || a.tasks.All()[0].Label != "Generate Scripts: "+pgmotest.DefaultDatabase {
		t.Fatalf("tasks = %v", a.tasks.All())
	}
	task := a.tasks.All()[0]
	drainUntil(t, a, func() bool { return task.Done }, "the task to finish")
	if task.Err == nil || !strings.Contains(task.Err.Error(), "catalog read refused") || task.Cancelled {
		t.Errorf("task = err %v, cancelled %v; want failed on the read", task.Err, task.Cancelled)
	}
	if !strings.HasPrefix(a.statusText, task.Label+" failed:") {
		t.Errorf("status = %q", a.statusText)
	}
	if a.panels.Count() != 0 {
		t.Errorf("a failed script opened %d window(s)", a.panels.Count())
	}
}

// The run's reads have no deadline, Cancel reaches the read in flight, and
// a cancelled run is reported as cancelled and opens no window.
func TestGenerateScriptsCancelStopsTheRun(t *testing.T) {
	a, d, f, _ := genScriptsFixture(t, nil)
	gate := make(chan struct{})
	defer close(gate)
	seen := make(chan context.Context, 1)
	f.On("", func(q pgmotest.Query) pgmotest.Result {
		select {
		case seen <- q.Ctx:
		default:
		}
		return pgmotest.Hold(gate, pgmotest.Rows())(q)
	})
	d.script()
	task := a.tasks.All()[0]
	var ctx context.Context
	drainUntil(t, a, func() bool {
		select {
		case ctx = <-seen:
			return true
		default:
			return false
		}
	}, "a read to reach the server")
	if _, ok := ctx.Deadline(); ok {
		t.Error("the scripting read has a deadline")
	}
	task.Cancel()
	drainUntil(t, a, func() bool { return task.Done }, "the task to finish")
	if !task.Cancelled {
		t.Errorf("task err %v, cancelled %v; want cancelled", task.Err, task.Cancelled)
	}
	if a.statusText != task.Label+" cancelled" {
		t.Errorf("status = %q", a.statusText)
	}
	if a.panels.Count() != 0 {
		t.Errorf("a cancelled script opened %d window(s)", a.panels.Count())
	}
}

// The pg_dump engine runs the client with the privileges choice, and the
// window gets its script without the \restrict lines it could not run.
func TestGenerateScriptsThroughPgDump(t *testing.T) {
	a, d, _, sc := genScriptsFixture(t, nil)
	gotOpts := dump.ScriptOptions{NoPrivileges: true}
	d.runPgDump = func(_ context.Context, c *dump.Client, got *db.ServerConn, dbName string, o dump.ScriptOptions, w io.Writer) ([]string, error) {
		if c != d.pgDump || got != sc || dbName != pgmotest.DefaultDatabase {
			t.Errorf("ran %v on %v/%s", c, got, dbName)
		}
		gotOpts = o
		_, err := io.WriteString(w, "\\restrict k\nCREATE TABLE t ();\n\\unrestrict k\n")
		return nil, err
	}
	d.engine.SetSelected(genScriptsPgDump)
	d.perms.SetChecked(true)
	d.script()
	task := a.tasks.All()[0]
	drainUntil(t, a, func() bool { return task.Done }, "the task to finish")
	if task.Err != nil || gotOpts.NoPrivileges {
		t.Fatalf("err %v, options %+v; want privileges kept", task.Err, gotOpts)
	}
	qp := a.activeQueryPanel()
	if qp == nil || qp.editor.Text() != "CREATE TABLE t ();\n" {
		t.Fatalf("window = %v", qp)
	}
	// The status line's "Scripted … with pg_dump 99.1" waits for the window's
	// connection, which the fake connection cannot dial.
}

// The Tasks dialog's wording, as gossms's tasks_test.go pins it.
func TestTaskStatusText(t *testing.T) {
	for _, c := range []struct {
		task Task
		want string
	}{
		{Task{Label: "Dump", Progress: -1}, "Dump — running..."},
		{Task{Label: "Dump", Progress: -1, Message: "running pg_dump 18.7"}, "Dump — running pg_dump 18.7"},
		{Task{Label: "Script", Progress: 40, Message: "4 of 10 objects"}, "Script — 40% — 4 of 10 objects"},
		{Task{Label: "Script", Done: true}, "Script — done"},
		{Task{Label: "Script", Done: true, Err: errors.New("boom")}, "Script — failed: boom"},
		{Task{Label: "Script", Done: true, Cancelled: true, Err: context.Canceled}, "Script — cancelled"},
	} {
		if got := taskStatusText(&c.task); got != c.want {
			t.Errorf("taskStatusText = %q, want %q", got, c.want)
		}
	}
}

// The General page looks for pg_dump in Options' client tools directory.
func TestGenerateScriptsFindsPgDumpInTheConfiguredDir(t *testing.T) {
	sc, _ := opFake(t)
	a := newTestApp()
	a.cfg.ClientToolsDir = "/opt/pg/18/bin"
	d := NewGenerateScriptsDialog(a)
	var got atomic.Value
	d.findPgDump = func(_ context.Context, dir string) (*dump.Client, error) {
		got.Store(dir)
		return &dump.Client{Path: "/opt/pg/18/bin/pg_dump", Major: 99, Version: "99.1"}, nil
	}
	d.show(sc, pgmotest.DefaultDatabase)
	drainUntil(t, a, func() bool { return d.engine != nil }, "the General page")
	if got.Load() != "/opt/pg/18/bin" || d.pgDump == nil {
		t.Errorf("looked in %v, client %v", got.Load(), d.pgDump)
	}
}
