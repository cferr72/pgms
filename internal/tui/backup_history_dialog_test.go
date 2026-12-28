package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/dump"
)

// Backup History (P13.6): the local history's list, from a database's
// menu and from the Restore dialog's History.

// historyRecord is a finished backup of dbName on server, written to path.
func historyRecord(server, dbName, kind, format, path string, at time.Time) config.BackupRecord {
	return config.BackupRecord{Server: server, ServerLabel: "pg18", Database: dbName, Kind: kind,
		Format: format, Path: path, Bytes: 4096, Started: at, Finished: at.Add(time.Second)}
}

// A database's menu offers View Backup History after Restore Database...,
// as gossms's does.
func TestDatabaseMenuOffersViewBackupHistory(t *testing.T) {
	sc, _ := opFake(t)
	a := newTestApp()
	node := &explorerNode{label: "appdb", data: nodeData{Type: NodeDatabase, DBName: "appdb", Name: "appdb", conn: sc}}
	labels := menuLabels(a.contextMenuItemsForNode(node))
	i := slices.Index(labels, "View Backup History")
	if i < 0 || labels[i-1] != "Restore Database..." {
		t.Errorf("menu = %v", labels)
	}
}

// View Backup History lists the database's backups on this cluster alone,
// newest first, a moved file marked missing; Restore... opens Restore
// Database on the archive, into the database.
func TestViewBackupHistoryOpensRestore(t *testing.T) {
	h := scratchBackupHistory(t)
	fx := newRestoreFixture(t, pgmo.PostgreSQL18, "app")
	fx.d.Hide()
	sc := fx.d.sc
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	gone := filepath.Join(t.TempDir(), "gone.dump")
	h.Record(historyRecord(sc.ClusterKey(), "app", config.BackupKindDatabase, "custom", gone, t0))
	h.Record(historyRecord(sc.ClusterKey(), "app", config.BackupKindDatabase, "custom", fx.archive, t0.Add(time.Hour)))
	h.Record(historyRecord(sc.ClusterKey(), "other", config.BackupKindDatabase, "custom", fx.archive, t0))
	h.Record(historyRecord("elsewhere:5432", "app", config.BackupKindDatabase, "custom", fx.archive, t0))

	// The Restore dialog the menu opens is the App's; give it the fixture's fakes.
	rd := fx.a.restoreDialog()
	rd.findPgRestore, rd.listArchive = fx.d.findPgRestore, fx.d.listArchive

	fx.a.showBackupHistoryFor(sc, "app")
	hd := fx.a.backupHistoryDialog()
	if !hd.Visible() || len(hd.rows) != 2 {
		t.Fatalf("visible %v, %d rows; want this cluster's two backups of app", hd.Visible(), len(hd.rows))
	}
	if got := hd.item(0); !strings.HasSuffix(got, string(filepath.Separator)+"app.dump") || strings.Contains(got, "missing") ||
		!strings.Contains(got, "4.0 KB") {
		t.Errorf("newest row %q", got)
	}
	if got := hd.item(1); !strings.HasSuffix(got, string(filepath.Separator)+"gone.dump") || !strings.Contains(got, "missing") {
		t.Errorf("a moved file's row %q, want it marked missing", got)
	}
	hd.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if hd.Visible() || !rd.Visible() {
		t.Fatalf("Restore... left history visible %v, restore visible %v", hd.Visible(), rd.Visible())
	}
	if rd.fFile.Value() != fx.archive || rd.fTarget.Value() != "app" {
		t.Errorf("restore form file %q target %q", rd.fFile.Value(), rd.fTarget.Value())
	}
}

// The Restore dialog's History lists every cluster's archives pg_restore
// reads — not a plain script nor globals — and Restore... puts the one
// picked in the form, an unedited target following its database.
func TestRestoreHistoryFillsTheForm(t *testing.T) {
	h := scratchBackupHistory(t)
	fx := newRestoreFixture(t, pgmo.PostgreSQL18, "")
	fx.d.fFile.SetValue("")
	t0 := time.Now()
	dir := filepath.Join(t.TempDir(), "sales_dir")
	h.Record(historyRecord("elsewhere:5432", "sales", config.BackupKindDatabase, "directory", dir, t0))
	h.Record(historyRecord("elsewhere:5432", "sales", config.BackupKindDatabase, "plain", "/x.sql", t0))
	h.Record(historyRecord("elsewhere:5432", "", config.BackupKindGlobals, "plain", "/g.sql", t0))

	fx.d.pickFromHistory()
	hd := fx.a.backupHistoryDialog()
	if !hd.Visible() || len(hd.rows) != 1 {
		t.Fatalf("visible %v, %d rows; want the one archive", hd.Visible(), len(hd.rows))
	}
	if got := hd.item(0); !strings.HasSuffix(got, "sales @ pg18") || !strings.Contains(got, "directory") {
		t.Errorf("row %q, want the server and database", got)
	}
	hd.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if hd.Visible() || !fx.d.Visible() {
		t.Fatal("Restore... did not return to the form")
	}
	if fx.d.fFile.Value() != dump.ArchivePath(dir) || fx.d.fTarget.Value() != "sales" {
		t.Errorf("form file %q target %q", fx.d.fFile.Value(), fx.d.fTarget.Value())
	}

	// A target the user typed is theirs.
	fx.d.fTarget.SetValue("mine")
	fx.d.pickFromHistory()
	hd.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if fx.d.fTarget.Value() != "mine" {
		t.Errorf("a typed target became %q", fx.d.fTarget.Value())
	}
}

// Database Properties says when pgMS last backed the database up.
func TestLastBackupByPgMS(t *testing.T) {
	h := scratchBackupHistory(t)
	sc, _ := opFake(t)
	if got := lastBackupByPgMS(sc, "app"); got != "Never" {
		t.Errorf("no history: %q", got)
	}
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	h.Record(historyRecord(sc.ClusterKey(), "app", config.BackupKindDatabase, "tar", "/a.tar", at))
	if got := lastBackupByPgMS(sc, "app"); got != "2026-12-16 10:00:01 (tar)" {
		t.Errorf("last backup %q", got)
	}
	// One that is not the whole database says what it holds.
	r := historyRecord(sc.ClusterKey(), "app", config.BackupKindDatabase, "custom", "/b.dump", at.Add(time.Hour))
	r.Contents = "schema and data, partial"
	h.Record(r)
	if got := lastBackupByPgMS(sc, "app"); got != "2026-12-16 11:00:01 (custom, schema and data, partial)" {
		t.Errorf("last partial backup %q", got)
	}
	// A history that could not be read does not say Never.
	path := filepath.Join(t.TempDir(), "h.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	config.UseBackupHistory(config.LoadBackupHistoryFrom(path))
	if got := lastBackupByPgMS(sc, "app"); !strings.HasPrefix(got, "(unknown") {
		t.Errorf("an unread history: %q", got)
	}
}

// A server's menu offers View Backup History after Back Up Globals...; it
// lists every backup on the cluster, the globals' named so.
func TestServerBackupHistoryListsTheCluster(t *testing.T) {
	h := scratchBackupHistory(t)
	sc, _ := opFake(t)
	a := newTestApp()
	node := &explorerNode{label: "srv", data: nodeData{Type: NodeServer, conn: sc}}
	labels := menuLabels(a.contextMenuItemsForNode(node))
	if i := slices.Index(labels, "View Backup History"); i < 0 || labels[i-1] != "Back Up Globals..." {
		t.Errorf("menu = %v", labels)
	}
	t0 := time.Now()
	h.Record(historyRecord(sc.ClusterKey(), "app", config.BackupKindDatabase, "custom", "/b/app.dump", t0))
	h.Record(historyRecord(sc.ClusterKey(), "", config.BackupKindGlobals, "plain", "/b/g.sql", t0.Add(time.Minute)))
	h.Record(historyRecord("elsewhere:5432", "app", config.BackupKindDatabase, "custom", "/c/app.dump", t0))
	a.showServerBackupHistory(sc)
	hd := a.backupHistoryDialog()
	if len(hd.rows) != 2 {
		t.Fatalf("%d rows, want this cluster's two", len(hd.rows))
	}
	if got := hd.item(0); !strings.Contains(got, "(globals)") || !strings.HasSuffix(got, "/b/g.sql") {
		t.Errorf("globals row %q", got)
	}
	if got := hd.item(1); !strings.Contains(got, "app ") || !strings.HasSuffix(got, "/b/app.dump") {
		t.Errorf("database row %q", got)
	}
}

// A server reached by another address lists the same backups, each taken
// elsewhere saying where, in all three readers.
func TestBackupHistoryJoinsAddressesAndNamesThem(t *testing.T) {
	h := scratchBackupHistory(t)
	sc, f := opFake(t)
	f.On("pg_control_system", pgmotest.Rows([]any{int64(77)}))
	sc.ProbeSystemID(t.Context())
	a := newTestApp()
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	add := func(server, label, id string) {
		r := historyRecord(server, "app", config.BackupKindDatabase, "custom", "/b/app.dump", at)
		r.ServerLabel, r.SystemID = label, id
		h.Record(r)
	}
	add(sc.ClusterKey(), "here", "77")
	add("other:5432", "other", "88")
	add("10.0.0.1:5418", "10.0.0.1:5418", "77")

	hd := a.backupHistoryDialog()
	for _, tc := range []struct {
		show         func()
		there, local string
	}{
		{func() { a.showBackupHistoryFor(sc, "app") }, "@ 10.0.0.1:5418    /b/app.dump", "missing   /b/app.dump"},
		{func() { a.showServerBackupHistory(sc) }, "app @ 10.0.0.1:5418", "/b/app.dump"},
	} {
		tc.show()
		if len(hd.rows) != 2 {
			t.Fatalf("%d rows, want the cluster's two", len(hd.rows))
		}
		if got := hd.item(0); !strings.HasSuffix(got, tc.there) {
			t.Errorf("row taken elsewhere %q, want it to end %q", got, tc.there)
		}
		if got := hd.item(1); !strings.HasSuffix(got, tc.local) || strings.Contains(got, "@") {
			t.Errorf("row taken here %q, want it to end %q", got, tc.local)
		}
	}
	if got := lastBackupByPgMS(sc, "app"); got != "2026-12-16 10:00:01 (custom) from 10.0.0.1:5418" {
		t.Errorf("last backup %q", got)
	}
}
