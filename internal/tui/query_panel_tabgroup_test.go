package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// query_panel_tabgroup_test.go: the results area hosted in one TabGroup
// (gossms a7538d2's tests, on pgms's fixtures and JSON plans).

// tabGroupResult is two result sets with distinct markers, an actual plan
// and a message pointing at the script's second line.
func tabGroupResult() *query.Result {
	set := func(rows ...string) query.ResultSet {
		s := query.ResultSet{Columns: []string{"v"}, ColumnOIDs: []uint32{25}}
		for _, r := range rows {
			s.Rows = append(s.Rows, []string{r})
		}
		return s
	}
	return &query.Result{
		Sets:     []query.ResultSet{set("first-result", "first-extra"), set("second-result", "second-extra")},
		Messages: []query.Message{{Text: "message-marker", Line: 2}},
		PlanJSON: []byte(planDoc),
	}
}

// click presses and releases Button1 at x, y through the App.
func click(a *App, x, y int) {
	for _, b := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
		a.handleMouse(tcell.NewEventMouse(x, y, b, 0))
	}
}

// Every results view is the group's actual child in its content rect:
// paging from the editor keeps the editor focused, a strip click only
// switches, a content click focuses that child and makes it the clipboard
// target, and each page takes its own keys.
func TestQueryResultsTabGroupHostsAllViewsThroughApp(t *testing.T) {
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })
	for _, mode := range []ResultsMode{ResultsModeGrid, ResultsModeText} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a := newFrameApp(160, 40)
			a.cfg.MaxCellLength = config.DefaultMaxCellLength
			screen := screenOf(a)
			qp := a.openQueryWithText(nil, "", "SELECT 1\nSELECT 2")
			a.focusPanels()
			qp.setResult(tabGroupResult(), false)
			qp.SetResultsMode(mode)
			a.layoutAll()
			want := []controls.TabContent{qp.results, qp.results, qp.planView, qp.messages}
			if mode == ResultsModeText {
				want[0], want[1] = qp.resultsText, qp.resultsText
			}
			group := qp.tabs
			for index, child := range want {
				if index > 0 {
					a.handleKey(key(tcell.KeyPgDn, tcell.ModCtrl))
				}
				a.draw()
				rects := group.Rects()
				if group.ActiveIndex() != index || group.ActiveContent() != child ||
					group.Bounds() != qp.splitter.SecondRect() || child.Bounds() != rects.Content {
					t.Fatalf("page %d is not the retained child in the group's content", index)
				}
				if qp.resultsFocused || !qp.editor.Focused() {
					t.Fatal("editor-focused paging moved the focus ring")
				}
				if ownStatus := mode == ResultsModeGrid && index < 2; (rects.Footer.H == 0) != ownStatus {
					t.Fatalf("page %d: footer %v, grid's own status %v", index, rects.Footer, ownStatus)
				}
				if index != 2 {
					marker := []string{"first-result", "second-result", "", "message-marker"}[index]
					var body strings.Builder
					for y := rects.Content.Y; y < rects.Content.Bottom(); y++ {
						body.WriteString(screen.Text(rects.Content.X, y, rects.Content.W))
					}
					if !strings.Contains(body.String(), marker) {
						t.Fatalf("page %d did not draw its body: %s", index, body.String())
					}
				}
				bar := group.BarView()
				click(a, bar.Segments()[index][0].X+1, bar.Bounds().Y)
				if qp.resultsFocused || group.ActiveIndex() != index {
					t.Fatal("an active-strip click took focus or changed the selection")
				}
				click(a, rects.Content.X+5, rects.Content.Y+2+index)
				// A plan page is a clipboard host: the target is its own focused
				// child (the operator page), as gossms routes it.
				wantTarget := any(child)
				if child == qp.planView {
					wantTarget = qp.planView.FocusedClipboardTarget()
				}
				if !qp.resultsHasFocus() || !child.(core.Focusable).Focused() ||
					qp.editor.Focused() || wantTarget == nil || any(a.activeClipboardTarget()) != wantTarget {
					t.Fatalf("page %d does not own focus and the clipboard", index)
				}
				click(a, bar.Segments()[index][0].X+1, bar.Bounds().Y)
				if !child.(core.Focusable).Focused() || any(a.activeClipboardTarget()) != wantTarget {
					t.Fatal("a strip click introduced a hidden inner focus stop")
				}
				switch index {
				case 2:
					clickPlanViewTab(t, qp.planView, "JSON", func(ev *tcell.EventMouse) bool {
						a.handleMouse(ev)
						return true
					})
					a.draw()
					if !strings.Contains(screen.Snapshot(), `"Node Type"`) {
						t.Fatal("the hosted PlanView did not select or draw JSON")
					}
					a.handleKey(key(tcell.KeyEscape))
				case 3:
					a.handleKey(key(tcell.KeyEnter))
					if row, _ := qp.editor.CursorPos(); row != 1 {
						t.Fatal("Enter on Messages did not go to the query line")
					}
				default:
					a.handleKey(key(tcell.KeyEscape))
				}
				if qp.resultsFocused || !qp.editor.Focused() {
					t.Fatalf("page %d did not hand focus back to the editor", index)
				}
			}
			theme.SetPalette(theme.MCRetro)
			screen.SetSize(80, 20)
			a.layoutAll()
			a.draw()
			footer := group.Rects().Footer
			if group.ActiveContent() != qp.messages || qp.messages.Bounds() != group.Rects().Content ||
				screen.StyleAt(footer.X, footer.Y) != qp.resultsStatusStyle() {
				t.Fatal("a narrow resize or theme change lost the child or the footer style")
			}
			a.handleKey(key(tcell.KeyPgUp, tcell.ModCtrl))
			if group.ActiveContent() != qp.planView || qp.resultsFocused {
				t.Fatal("narrow editor-focused paging did not reach the plan")
			}
		})
	}
}

// Replacing the result, the mode or the plan under a held press ends that
// press: it neither drags into the new content nor switches its tabs, and
// a fresh press after the release works again.
func TestQueryResultsReplacementRetiresHeldPageInput(t *testing.T) {
	for _, replacement := range []string{"result", "text", "estimated"} {
		for _, overlay := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/overlay=%v", replacement, overlay), func(t *testing.T) {
				a := newFrameApp(160, 40)
				a.cfg.MaxCellLength = config.DefaultMaxCellLength
				screen := screenOf(a)
				qp := a.openQueryWithText(nil, "", "SELECT 1")
				a.focusPanels()
				rows := func() *query.Result {
					set := query.ResultSet{Columns: []string{"n"}, ColumnOIDs: []uint32{23}, Rows: [][]string{{"1"}, {"2"}, {"3"}, {"4"}}}
					return &query.Result{Sets: []query.ResultSet{set}, Messages: []query.Message{{Text: "SELECT 4"}}}
				}
				qp.setResult(rows(), false)
				a.draw()
				rect := qp.tabs.Rects().Content
				x, y := rect.X+5, rect.Y+2
				if overlay {
					qp.results.ShowText("Value", "query-held-popup")
					a.draw()
					var ok bool
					if x, y, ok = screen.Find("query-held-popup"); !ok {
						t.Fatal("the grid's overlay did not draw")
					}
					x++
				}
				a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
				switch replacement {
				case "result":
					qp.setResult(rows(), false)
				case "text":
					qp.SetResultsMode(ResultsModeText)
				case "estimated":
					qp.setEstimatedPlan(&query.Result{PlanJSON: []byte(planDoc)}, false)
					a.handleKey(tuikitKeyRune('3'))
				}
				a.draw()
				beforeX, beforeY, beforeShown := screen.Cursor()
				rect = qp.tabs.Rects().Content
				a.handleMouse(tcell.NewEventMouse(rect.X+6, rect.Y+3, tcell.Button1, 0))
				a.draw()
				if replacement == "result" {
					if qp.results.SelectedRow() != 0 {
						t.Fatal("the held press selected a row of the new result")
					}
				} else if cx, cy, shown := screen.Cursor(); cx != beforeX || cy != beforeY || shown != beforeShown {
					t.Fatal("the held press moved the new text or plan caret")
				}
				bar := qp.tabs.BarView()
				last := len(bar.Labels) - 1
				x, y = bar.Segments()[last][0].X+1, bar.Bounds().Y
				a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
				if qp.tabs.ActiveIndex() != 0 {
					t.Fatal("the held press switched a tab")
				}
				a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
				click(a, x, y)
				if !qp.onMessagesTab() {
					t.Fatal("a fresh press after the release did not switch the tab")
				}
			})
		}
	}
}

// tuikitKeyRune is a typed rune with no modifier.
func tuikitKeyRune(r rune) *tcell.EventKey {
	return tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone)
}
