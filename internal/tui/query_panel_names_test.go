package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/tuikittest"
)

// newNamesTestPanel is a connected panel over testInventory, marking on, its
// session's path pg_catalog, public and app, with a temporary table "scratch".
func newNamesTestPanel(t *testing.T) (*QueryPanel, *completionInventory) {
	t.Helper()
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxIdle)
	a.cfg.MarkUnknownTables = true
	qp.database = "testdb"
	qp.settings.Schemas = []string{"pg_temp_3", "pg_catalog", "public", "app"}
	qp.settings.TempRelations = []string{"scratch"}
	inv := testInventory()
	inv.sc, inv.loadedAt = qp.conn, time.Now()
	a.completion = map[string]*completionInventory{completionKey(qp.conn, "testdb"): inv}
	return qp, inv
}

// unknownIn returns the names underlined in the panel's text.
func unknownIn(qp *QueryPanel) []string {
	var out []string
	doc := qp.editor.Document()
	for row, line := range doc.Lines() {
		for _, s := range qp.unknownTableSpans(doc, row) {
			out = append(out, string(line[s.Start:s.Start+s.Len]))
		}
	}
	return out
}

func readNames(qp *QueryPanel, sql string) {
	qp.editor.SetText(sql)
	qp.nameMarks.doc = qp.editor.Document()
	qp.nameMarks.byRow = tableNameMarks(sqlparse.FlattenLinesInto(nil, qp.editor.Document().Lines()))
}

func TestUnknownTablesAreMarked(t *testing.T) {
	qp, inv := newNamesTestPanel(t)
	const sql = "SELECT 1\nFROM ORDERS, \"Orders\", items, public.items, leads, sales.leads, nosuch.t, pg_class, tables,\n" +
		"  information_schema.tables, \"Order Lines\", orders_id_seq, app.orders_id_seq, scratch, public.scratch,\n" +
		"  pg_temp.x, pg_toast.pg_toast_1, testdb.public.x, other.public.x"
	want := []string{`"Orders"`, "public.items", "leads", "nosuch.t", "tables", "app.orders_id_seq", "public.scratch", "testdb.public.x"}
	check := func(when string, want []string) {
		t.Helper()
		if got := unknownIn(qp); !slices.Equal(got, want) {
			t.Errorf("%s: marked %q, want %q", when, got, want)
		}
	}
	readNames(qp, sql)
	check("loaded", want)

	inv.loading = true
	check("while the inventory reloads", nil)
	inv.loading = false
	inv.loadedAt = qp.completion.since.Add(-time.Second)
	check("inventory older than the panel", nil)
	inv.loadedAt = time.Now()
	path := qp.settings.Schemas
	qp.settings.Schemas = nil
	check("the session's path not read", nil)
	qp.settings.Schemas = []string{"pg_catalog", "sales"}
	readNames(qp, "SELECT 1 FROM leads, orders")
	check("another path", []string{"orders"})
	qp.settings.Schemas = path
	readNames(qp, sql)

	cfg := qp.app.cfg
	cfg.IntelliSenseDisabled = true
	check("IntelliSense off", nil)
	cfg.IntelliSenseDisabled = false
	cfg.MarkUnknownTables = false
	check("option off", nil)
	cfg.MarkUnknownTables = true
	qp.setLanguage(format.LangXML)
	check("not SQL", nil)
	qp.setLanguage(format.LangSQL)
	check("SQL again", want)
	qp.session = nil
	check("not connected", nil)
}

// Marking never starts a load.
func TestUnknownTablesWaitForAnInventory(t *testing.T) {
	qp, _ := newNamesTestPanel(t)
	clear(qp.app.completion)
	readNames(qp, "SELECT 1 FROM nosuch")
	if got := unknownIn(qp); got != nil || len(qp.app.completion) != 0 {
		t.Errorf("marked %q, %d inventories, want none of either", got, len(qp.app.completion))
	}
}

// The name at the caret is left alone, and so is a mark whose text changed.
func TestUnknownTableMarkAtCaretAndAfterEdit(t *testing.T) {
	qp, _ := newNamesTestPanel(t)
	readNames(qp, "SELECT 1 FROM ordrs, bad")
	qp.SetActive(true)
	qp.editor.SelectRange(0, 19, 0, 19)
	if got := unknownIn(qp); !slices.Equal(got, []string{"bad"}) {
		t.Errorf("caret after ordrs: marked %q, want bad", got)
	}
	qp.editor.SelectRange(0, 0, 0, 0)
	if got := unknownIn(qp); !slices.Equal(got, []string{"ordrs", "bad"}) {
		t.Errorf("caret elsewhere: marked %q", got)
	}
	marks := qp.nameMarks.byRow
	qp.editor.SetText("SELECT 11 FROM ordrs, bad")
	qp.nameMarks.doc, qp.nameMarks.byRow = qp.editor.Document(), marks
	if got := unknownIn(qp); got != nil {
		t.Errorf("shifted text: marked %q before it was read again", got)
	}
}

// The whole path: a drawn panel reads its names after the pause and underlines
// them, and turning the option off clears them.
func TestUnknownTableIsUnderlinedOnScreen(t *testing.T) {
	qp, _ := newNamesTestPanel(t)
	qp.editor.SetText("SELECT 1 FROM ordrs")
	s := tuikittest.NewScreen(60, 10)
	qp.SetBounds(0, 0, 60, 10)
	underlined := func() string {
		s.Clear()
		qp.Draw(s)
		var b strings.Builder
		for y := range 10 {
			for x := range 60 {
				if s.StyleAt(x, y).HasUnderline() {
					str, _, _ := s.Get(x, y)
					b.WriteString(str)
				}
			}
		}
		return b.String()
	}
	drainUntil(t, qp.app, func() bool { return underlined() != "" }, "the name to be underlined")
	if got := underlined(); got != "ordrs" {
		t.Fatalf("underlined %q, want ordrs", got)
	}
	qp.app.cfg.MarkUnknownTables = false
	if got := underlined(); got != "" || qp.nameMarks.byRow != nil {
		t.Errorf("option off: %q underlined, marks %v", got, qp.nameMarks.byRow)
	}
}
