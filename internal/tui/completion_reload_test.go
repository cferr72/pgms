package tui

import (
	"errors"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/sqlparse"
)

// A reload that fails while its popup is open is tried again at the next
// keystroke, not by the refresh its own failure causes: that would ask a server
// refusing it again and again for as long as the popup stays.
func TestCompletionFailedReloadDoesNotRepeat(t *testing.T) {
	for _, tt := range []struct {
		name, sql string
		stale     func(inv *completionInventory)
	}{
		{"catalog", "SELECT * FROM ", func(inv *completionInventory) { inv.loadedAt = time.Time{} }},
		{"names", "DROP EXTENSION ", func(inv *completionInventory) { inv.names[sqlparse.DDLExtension].loadedAt = time.Time{} }},
		{"both", "DROP INDEX ", func(inv *completionInventory) {
			inv.loadedAt = time.Time{}
			inv.names[sqlparse.DDLIndex].loadedAt = time.Time{}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := newStatusTestApp(t, 180, 40)
			f := pgmotest.New(t)
			sc := &db.ServerConn{Server: f.Server()}
			f.On("", pgmotest.Fail(errors.New("refused")))
			before := len(f.Queries())
			qp := NewQueryPanel(a, "Query")
			qp.conn, qp.database = sc, pgmotest.DefaultDatabase

			inv := namesInventory()
			inv.database, inv.sc, inv.loadedAt = pgmotest.DefaultDatabase, sc, time.Now().Add(time.Hour)
			for _, n := range inv.names {
				n.sc, n.loadedAt = sc, time.Now().Add(time.Hour)
			}
			tt.stale(inv)
			a.completion = map[string]*completionInventory{completionKey(sc, inv.database): inv}

			qp.editor.SetText(tt.sql)
			qp.editor.SelectRange(0, len(tt.sql), 0, len(tt.sql))
			qp.editor.ClearSelection()
			qp.editor.HandleKey(tcell.NewEventKey(tcell.KeyRune, "x", tcell.ModNone))
			if !qp.editor.OverlayActive() {
				t.Fatal("no popup")
			}
			settle := func() int {
				for range 100 {
					a.drainPending()
					time.Sleep(time.Millisecond)
				}
				return len(f.Queries()) - before
			}
			sent := settle()
			if sent == 0 || sent > 4 {
				t.Fatalf("%d statements sent, want one failed try of each list", sent)
			}
			if !qp.editor.OverlayActive() {
				t.Fatal("the failure closed the popup over the old list")
			}
			if qp.editor.HandleKey(tcell.NewEventKey(tcell.KeyRune, "_", tcell.ModNone)); settle() == sent {
				t.Error("asking again did not try again")
			}
		})
	}
}
