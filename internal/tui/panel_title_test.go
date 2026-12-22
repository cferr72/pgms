package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// A monitor's caption is the saved profile, else the host — an Azure or
// Fabric one cut to its first label (gossms ff18f68), any other whole.
func TestConnectionHeaderNamesProfileElseShortHost(t *testing.T) {
	a := newFrameApp(120, 40)
	azure := config.Connection{Host: "orders.postgres.database.azure.com", User: "alice"}
	if got := connectionHeader(a, &db.ServerConn{Opts: azure}).Instance; got != "orders" {
		t.Errorf("Azure host with no profile: %q, want %q", got, "orders")
	}
	plain := config.Connection{Host: "db1.example.com", Port: 5433, User: "alice"}
	if got := connectionHeader(a, &db.ServerConn{Opts: plain}).Instance; got != "db1.example.com:5433" {
		t.Errorf("on-premises host: %q, want it whole", got)
	}

	azure.Profile = "Orders prod"
	a.cfg.AddOrUpdate(azure)
	if got := connectionHeader(a, &db.ServerConn{Opts: azure}).Instance; got != "Orders prod" {
		t.Errorf("saved Azure connection: %q, want its profile", got)
	}
}

// Top Queries' header names the ranking above both tool rows, lit as the
// panel's tab is, and a press on it reaches no selector (gossms b411c64).
func TestTopQueriesHeaderMatchesTabFocusAndKeepsMenusBelow(t *testing.T) {
	usePalette(t, theme.MCRetro)

	a := newFrameApp(160, 40)
	p := NewTopQueriesPanel(a, nil, "app", false)
	a.panels.SetActiveIndex(a.panels.AddPanel(p))
	a.panels.SetBounds(2, 1, 140, 30)
	screen := core.NewBuffer(144, 33)

	for i, want := range map[int]string{0: "Statements by total time", 2: "Statements by calls"} {
		p.orderIdx = i
		for _, focused := range []bool{true, false} {
			a.panels.Focus(focused)
			a.panels.Draw(screen)
			if got := strings.Trim(screen.Row(2), " │"); got != "Top Queries — "+want {
				t.Fatalf("header = %q, want Top Queries — %s", got, want)
			}
			style := theme.StyleTitleInactive()
			if focused {
				style = theme.StyleTitleActive()
			}
			tab, _, ok := strings.Cut(screen.Row(1), p.Title())
			if !ok {
				t.Fatalf("no %q tab in %q", p.Title(), screen.Row(1))
			}
			_, tabStyle, _ := screen.Get(core.DisplayWidth(tab), 1)
			_, headerStyle, _ := screen.Get(4, 2)
			if tabStyle != style || headerStyle != style {
				t.Fatalf("focused=%v: tab style %v and header style %v, want %v", focused, tabStyle, headerStyle, style)
			}
			if !strings.Contains(screen.Row(3), "Order: "+p.order().label) ||
				!strings.Contains(screen.Row(4), "Show Plan") ||
				p.sel.Cells[tqToolOrder].Rect.Y != 3 || p.acts.Cells[tqActShowPlan].Rect.Y != 4 {
				t.Fatalf("tool rows below %q missing or out of step with their hits", want)
			}
		}
	}

	a.panels.Focus(true)
	a.panels.Draw(screen)
	cell := p.sel.Cells[tqToolOrder].Rect
	mouse := func(y int, b tcell.ButtonMask) { a.panels.HandleMouse(tcell.NewEventMouse(cell.X, y, b, 0)) }
	mouse(2, tcell.Button1)
	mouse(cell.Y, tcell.Button1)
	mouse(cell.Y, tcell.ButtonNone)
	if a.contextMenu.OverlayActive() {
		t.Fatal("a drag from the header opened the Order menu")
	}
	mouse(cell.Y, tcell.Button1)
	mouse(cell.Y, tcell.ButtonNone)
	if !a.contextMenu.OverlayActive() {
		t.Fatal("a click below the header did not open the Order menu")
	}
}
