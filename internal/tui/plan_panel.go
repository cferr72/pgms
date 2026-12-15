package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/tui/planview"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
)

// PlanPanel is a top-level window showing one EXPLAIN plan in its own
// planview.PlanView: Top Queries' Show Plan and a query window's Execution
// Plan tab's "[ Expand ]" open one (gossms's PlanPanel).
// Every Show Plan creates a new PlanPanel. It's an ordinary closable panel
// (no Closable() override), so it gets the tab bar's [x] like a Query window.
type PlanPanel struct {
	rect     core.Rect
	title    string
	planView *planview.PlanView
	active   bool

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
	pp := new(PlanPanel{title: title, planView: v})
	v.OnContextMenu = func(x, y int) { app.showPlanContextMenu(x, y, pp) }
	v.OnTextContextMenu = func(x, y int) { app.showClipboardMenu(v, x, y) }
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
// title, focused: the Execution Plan tab's "[ Expand ]" hands its own over.
func (a *App) openParsedPlanPanel(title string, plan *explain.Plan) {
	a.panels.SetActiveIndex(a.panels.AddPanel(NewPlanPanel(a, title, plan)))
	a.focusPanels()
	a.setStatus("Opened " + title)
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

// SetBounds positions the panel, reserving the first row for the title bar.
func (pp *PlanPanel) SetBounds(x, y, w, h int) {
	pp.rect = core.Rect{X: x, Y: y, W: w, H: h}
	pp.planView.SetBounds(x, y+1, w, max(h-1, 0))
}

// SetActive marks this panel focused (affects title bar colour).
func (pp *PlanPanel) SetActive(v bool) {
	pp.active = v
	pp.planView.SetActive(v)
}

// Draw renders the title bar and the wrapped PlanView.
func (pp *PlanPanel) Draw(s tcell.Screen) {
	pp.DrawContent(s)
	pp.DrawOverlay(s)
}

// DrawContent is Draw without the overlays (layout.LayeredPanel).
func (pp *PlanPanel) DrawContent(s tcell.Screen) {
	layout.DrawTitleBar(s, pp.rect, pp.title, pp.active, "")
	pp.planView.Draw(s)
}

// DrawOverlay draws the plan view's popups — see the "overlays drawn last"
// rule in ~/go/tuikit/ARCHITECTURE.md § Overlays.
func (pp *PlanPanel) DrawOverlay(s tcell.Screen) { pp.planView.DrawOverlay(s) }

// HandleKey delegates to the wrapped PlanView.
func (pp *PlanPanel) HandleKey(ev *tcell.EventKey) bool { return pp.planView.HandleKey(ev) }

// HandleMouse delegates to the wrapped PlanView.
func (pp *PlanPanel) HandleMouse(ev *tcell.EventMouse) bool { return pp.planView.HandleMouse(ev) }

// OverlayActive implements layout.OverlayPanel (PlanView's summary popup).
func (pp *PlanPanel) OverlayActive() bool { return pp.planView.OverlayActive() }

// FocusedClipboardTarget implements core.ClipboardHost: the wrapped PlanView,
// whose text views are the panel's only copyable content.
func (pp *PlanPanel) FocusedClipboardTarget() core.ClipboardTarget { return pp.planView }
