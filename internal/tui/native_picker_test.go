package tui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/propsheet"
)

// fakeZenity stands in for the desktop's file picker: a zenity first on PATH
// that stays open until pick, leaving the test to change the App under it as a
// user can. It goes through tuikit's real ShowNative*, whose own seam is
// unexported.
type fakeZenity struct{ dir string }

// newFakeZenity installs the fake for one test. Only Linux and the BSDs run
// zenity: elsewhere the prompt would open a real window.
func newFakeZenity(t *testing.T) *fakeZenity {
	t.Helper()
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("the desktop picker is not zenity here")
	}
	z := &fakeZenity{dir: t.TempDir()}
	// It gives up once the test has removed its directory.
	script := `#!/bin/sh
cd "${0%/*}" || exit 2
until [ -e picked ]; do
  [ -e zenity ] || exit 2
  sleep 0.01
done
cat picked
rm picked
`
	if err := os.WriteFile(filepath.Join(z.dir, "zenity"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", z.dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// TestMain made this an SSH session: only a forwarded display is usable.
	t.Setenv("DISPLAY", "fake:0")
	return z
}

// pick chooses path in the picker that is up and returns once the App has taken
// the choice in, whether it used it or dropped it.
func (z *fakeZenity) pick(t *testing.T, a *App, path string) {
	t.Helper()
	if !pickerUp(a) {
		t.Fatal("no desktop picker is up")
	}
	// Renamed into place: the script must not read half a path.
	tmp := filepath.Join(z.dir, "tmp")
	if err := os.WriteFile(tmp, []byte(path+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(z.dir, "picked")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(uiTimeout); pickerUp(a); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the picker's choice")
		}
		a.drainPending()
	}
}

// pickerUp reports whether a desktop picker's outcome is still to come: tuikit
// then refuses a second prompt, and otherwise shows the File dialog at once,
// as NoNative asks.
func pickerUp(a *App) bool {
	d := a.fileDialog()
	d.NoNative = true
	defer func() { d.NoNative = false }()
	if !d.ShowNativeOpen(a.runner(), "", "", func(string) {}, nil) {
		return true
	}
	d.Hide()
	return false
}

// The desktop's picker leaves the window usable: a script asked about on one
// session, database or search_path must not run on what replaced it.
func TestResultsToFileRunsOnlyWhereItWasAskedFor(t *testing.T) {
	const script = "DELETE FROM t"
	for _, tc := range []struct {
		name   string
		change func(p *QueryPanel)
		status string // "" when it runs
	}{
		{"nothing changed", func(*QueryPanel) {}, ""},
		{"database switched", func(p *QueryPanel) { p.database = "other" }, "database changed from app to other"},
		{"session replaced", func(p *QueryPanel) { p.session = &query.Session{} }, "connection changed"},
		{"search_path set", func(p *QueryPanel) { p.settings.SearchPath = "audit" }, "search_path changed from public to audit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			z := newFakeZenity(t)
			a, p := destructivePanel(t, script)
			p.settings.SearchPath = "public"
			p.resultsMode = ResultsModeFile
			p.Execute()
			if q := a.confirmDialog().Message(); !strings.Contains(q, "Database: app") {
				t.Fatalf("asked %q", q)
			}
			answer(a, 1) // Yes: No is the default
			tc.change(p)
			path := filepath.Join(t.TempDir(), "out.csv")
			z.pick(t, a, path)
			if ran := p.runText == script; ran != (tc.status == "") {
				t.Errorf("ran = %v", ran)
			}
			if tc.status == "" {
				return
			}
			if !strings.Contains(a.statusText, "Not executed") || !strings.Contains(a.statusText, tc.status) {
				t.Errorf("status = %q, want it to say nothing ran and %q", a.statusText, tc.status)
			}
			if _, err := os.Stat(path); err == nil {
				t.Error("the refusal wrote the file")
			}
		})
	}
}

// A panel closed under the picker runs nothing.
func TestResultsToFileDropsAClosedPanel(t *testing.T) {
	z := newFakeZenity(t)
	a, p := destructivePanel(t, "SELECT 1")
	p.resultsMode = ResultsModeFile
	p.Execute()
	a.closePanelByPointer(p)
	z.pick(t, a, filepath.Join(t.TempDir(), "out.csv"))
	if p.runText != "" {
		t.Errorf("ran %q", p.runText)
	}
}

// A second prompt while a picker is up opens nothing and says so.
func TestASecondPickerIsRefused(t *testing.T) {
	z := newFakeZenity(t)
	a := newTestApp()
	a.openQueryFile()
	a.openQueryFile()
	if a.fileDialog().Visible() || !strings.Contains(a.statusText, "already open") {
		t.Errorf("File dialog up = %v, status %q", a.fileDialog().Visible(), a.statusText)
	}
	z.pick(t, a, filepath.Join(t.TempDir(), "nosuch.sql"))
}

// A destination or archive picked for one showing of Back Up, Back Up Globals or
// Restore lands in that one's form only.
func TestPickedPathLandsInItsOwnForm(t *testing.T) {
	type form struct {
		a                           *App
		browse, hide, reopen, leave func()
		value                       func() string
	}
	for name, open := range map[string]func(t *testing.T) form{
		"backup": func(t *testing.T) form {
			a, d, _ := backupFixture(t, nil)
			return form{a, d.browseDest, d.Hide, func() { d.show(d.sc, "app") }, func() { d.mode = backupModeProgress },
				func() string { return d.fDest.Value() }}
		},
		"globals": func(t *testing.T) form {
			sc, _ := opFake(t)
			a, d, _ := globalsFixture(t, sc)
			return form{a, d.browseDest, d.Hide, func() { d.show(d.sc) }, func() { d.mode = backupModeProgress },
				func() string { return d.fDest.Value() }}
		},
		"restore": func(t *testing.T) form {
			fx := newRestoreFixture(t, pgmo.PostgreSQL18, "app")
			d := fx.d
			return form{fx.a, d.browseFile, d.Hide, func() { d.show(d.sc, "app") }, func() { d.setMode(restoreModeInspect) },
				func() string { return d.fFile.Value() }}
		},
	} {
		for _, tc := range []struct {
			name  string
			under func(f form)
			lands bool
		}{
			{"same showing", func(form) {}, true},
			{"closed", func(f form) { f.hide() }, false},
			{"reopened", func(f form) { f.hide(); f.reopen() }, false},
			{"form left", func(f form) { f.leave() }, false},
		} {
			t.Run(name+" "+tc.name, func(t *testing.T) {
				z := newFakeZenity(t)
				f := open(t)
				f.browse()
				tc.under(f)
				path := filepath.Join(t.TempDir(), "picked.dump")
				z.pick(t, f.a, path)
				if got := f.value() == path; got != tc.lands {
					t.Errorf("the field holds the pick: %v, want %v (%q)", got, tc.lands, f.value())
				}
			})
		}
	}
}

// exportWhere is the sheet's WHERE field.
func exportWhere(d *ExportDataDialog) *propsheet.TextRow {
	for _, r := range d.forms[exportGeneralPage].Rows() {
		if f, ok := r.(*propsheet.TextRow); ok {
			return f // the first
		}
	}
	return nil
}

// Export Data exports what its sheet shows when the file is picked, and nothing
// for a sheet closed or reopened meanwhile.
func TestExportDataUsesTheSheetUnderThePicker(t *testing.T) {
	for _, tc := range []struct {
		name  string
		under func(d *ExportDataDialog)
		want  string // the SELECT exported, "" for none
	}{
		{"unchanged", func(*ExportDataDialog) {}, "SELECT *\nFROM app.t"},
		{"edited", func(d *ExportDataDialog) { exportWhere(d).Edit("id > 1") }, "SELECT *\nFROM app.t\nWHERE (id > 1\n)"},
		{"edited wrongly", func(d *ExportDataDialog) { exportWhere(d).Edit("true;") }, ""},
		{"closed", func(d *ExportDataDialog) { d.Dismiss() }, ""},
		{"reopened", func(d *ExportDataDialog) { d.Dismiss(); d.ctx = t.Context(); d.PropertySheet.Show() }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			z := newFakeZenity(t)
			a := newTestApp()
			d := a.exportDataDialog()
			d.source = nodeData{Type: NodeTable, Schema: "app", Name: "t", DBName: pgmotest.DefaultDatabase}
			d.prefetch = &exportPrefetch{cols: []*pgmo.Column{{Name: "id"}}}
			sc, _ := opFake(t)
			buildNew(&d.newObjectDialog, sc, d.prefetch)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			d.ctx = ctx // this showing's, not the one reopened below
			d.PropertySheet.Show()
			d.export(true)
			tc.under(d)
			d.text = ""
			z.pick(t, a, filepath.Join(t.TempDir(), "out.csv"))
			if started := len(a.tasks.All()) == 1; started != (tc.want != "") || started && d.text != tc.want {
				t.Errorf("%d tasks, exported %q, want %q", len(a.tasks.All()), d.text, tc.want)
			}
			if tc.want != "" && d.Visible() {
				t.Error("OK's export left the sheet open")
			}
			drainUntil(t, a, func() bool { return !slices.ContainsFunc(a.tasks.All(), func(k *Task) bool { return !k.Done }) }, "the export to end")
		})
	}
}

// Quitting asks about a panel edited while a save picker was up, and not again
// about changes already declined.
func TestQuitAsksAboutPanelsEditedDuringTheSave(t *testing.T) {
	a, declined := newQueryApp(t)
	declined.editor.SetText("SELECT 1")
	clean := a.openQueryWithText(nil, "", "")
	third := a.openQueryWithText(nil, "", "")
	third.editor.SetText("SELECT 3")
	if clean.Dirty() {
		t.Fatal("test premise: an empty query is dirty")
	}

	a.requestQuit()
	answer(a, 1) // the first: No
	answer(a, 0) // the third: Yes, which asks where
	clean.editor.SetText("SELECT 2 -- edited")
	path := filepath.Join(t.TempDir(), "q.sql")
	a.fileDialog().Hide()
	a.fileDialog().OnChoose(path)

	if a.wake.Closed() || !a.confirmDialog().Visible() {
		t.Fatal("quit without asking about the panel edited during the save")
	}
	answer(a, 1) // the second: No
	if !a.wake.Closed() || !declined.Dirty() {
		t.Error("did not quit once every panel was answered")
	}
}

// The same for closing one panel: a transaction opened meanwhile is asked about
// rather than rolled back.
func TestCloseAsksAboutATransactionOpenedDuringTheSave(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxIdle)
	qp.editor.SetText("SELECT 1")
	a.closeActivePanel()
	answer(a, 0)
	qp.tx = query.TxActive
	a.fileDialog().Hide()
	a.fileDialog().OnChoose(filepath.Join(t.TempDir(), "q.sql"))
	if !a.panelHosted(qp) || !a.confirmDialog().Visible() || !strings.Contains(a.confirmDialog().Message(), "uncommitted transaction") {
		t.Error("closed a panel holding an open transaction without asking")
	}
}
