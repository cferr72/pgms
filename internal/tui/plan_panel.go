package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/tui/planview"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
)

// PlanPanel is a top-level window showing one EXPLAIN plan in its own
// planview.PlanView: Top Queries' Show Plan and a query window's Execution
// Plan tab's Open Source Plan in New Panel open one (gossms's PlanPanel).
// Every Show Plan creates a new PlanPanel. It's an ordinary closable panel
// (no Closable() override), so it gets the tab bar's [x] like a Query window.
type PlanPanel struct {
	title    string
	planView *planview.PlanView
	frame    *layout.TitleFrame

	// filePath is the .json plan this panel was opened from, and where Save
	// writes back without prompting. Empty for a plan that came from a query.
	filePath string
}

// NewPlanPanel creates a plan panel already showing plan. plan goes to a
// fresh planview.PlanView via SetPlan, so the parsed tree is reused, not
// re-parsed. app supplies the clipboard hook for the node summary's "Copy"
// item; without it DataGrid leaves the item out of the menu.
func NewPlanPanel(app *App, title string, plan *explain.Plan) *PlanPanel {
	v := planview.New()
	v.OnCopyRequest = app.copyWithStatus
	v.OnStatus = app.setStatus
	v.SetPlan(plan)
	pp := new(PlanPanel{title: title, planView: v, frame: layout.NewTitleFrame(v)})
	v.OnContextMenu = func(x, y int, items []controls.MenuItem) { app.showPlanContextMenu(x, y, pp, items...) }
	v.OnTextContextMenu = app.showClipboardMenu
	return pp
}

// openPlanPanel parses an EXPLAIN (FORMAT JSON) document and opens it in a
// new PlanPanel titled title, focused.
func (a *App) openPlanPanel(title string, data []byte) error {
	plan, err := explain.Parse(data)
	if err != nil {
		return err
	}
	a.openParsedPlanPanel(title, plan)
	return nil
}

// openParsedPlanPanel opens plan, already parsed, in a new PlanPanel titled
// title, focused, and returns it: the Execution Plan tab's Open Source Plan
// in New Panel hands its own over, then selects the node it had selected.
func (a *App) openParsedPlanPanel(title string, plan *explain.Plan) *PlanPanel {
	pp := NewPlanPanel(a, title, plan)
	a.panels.SetActiveIndex(a.panels.AddPanel(pp))
	a.focusPanels()
	a.setStatus("Opened " + title)
	return pp
}

// Title returns the panel's tab/window title (Panel interface).
func (pp *PlanPanel) Title() string { return pp.title }

// PlanJSON returns the plan's source document, for File > Save.
func (pp *PlanPanel) PlanJSON() string {
	if plan := pp.planView.Plan(); plan != nil {
		return plan.JSON
	}
	return ""
}

// SetBounds positions the panel: the title row, then the plan view.
func (pp *PlanPanel) SetBounds(x, y, w, h int) { pp.frame.SetBounds(x, y, w, h) }

// SetActive applies the workspace focus to the title and the plan view.
func (pp *PlanPanel) SetActive(v bool) { pp.frame.SetActive(v) }

// Draw renders the title bar and the wrapped PlanView.
func (pp *PlanPanel) Draw(s tcell.Screen) {
	pp.DrawContent(s)
	pp.DrawOverlay(s)
}

// DrawContent is Draw without the overlays (layout.LayeredPanel).
func (pp *PlanPanel) DrawContent(s tcell.Screen) {
	pp.frame.DrawContent(s, pp.title)
}

// DrawOverlay draws the plan view's popups — see the "overlays drawn last"
// rule in ~/go/tuikit/ARCHITECTURE.md § Overlays.
func (pp *PlanPanel) DrawOverlay(s tcell.Screen) { pp.frame.DrawOverlay(s) }

// HandleKey delegates to the wrapped PlanView.
func (pp *PlanPanel) HandleKey(ev *tcell.EventKey) bool { return pp.planView.HandleKey(ev) }

// HandleMouse delegates to the wrapped PlanView.
func (pp *PlanPanel) HandleMouse(ev *tcell.EventMouse) bool { return pp.planView.HandleMouse(ev) }

// OverlayActive implements layout.OverlayPanel (PlanView's summary popup).
func (pp *PlanPanel) OverlayActive() bool { return pp.planView.OverlayActive() }

// FocusedClipboardTarget implements core.ClipboardHost for the current plan
// child (PlanView.FocusedClipboardTarget).
func (pp *PlanPanel) FocusedClipboardTarget() core.ClipboardTarget {
	return pp.planView.FocusedClipboardTarget()
}
