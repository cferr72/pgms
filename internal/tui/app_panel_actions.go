package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/tuikit/core"
)

// app_panel_actions.go opens what File > Open opens: a query file, a .json
// EXPLAIN plan in a plan panel, or a picture file in a picture panel, and
// saves a plan back out (gossms's app_panel_actions.go at 1613e24866d7, its
// .sqlplan a .json plan). Saving a query is app_query_actions.go's, closing
// and quitting app_panel_close.go's.

// openQueryFile runs File > Open: prompts for a path and loads its content into
// a new query panel, never the active one, as SSMS does. The panel's title then
// tracks the file's name. A .json file that is an EXPLAIN document opens in a
// plan panel instead, and a file whose bytes sniff as a picture in a picture
// panel.
func (a *App) openQueryFile() {
	a.fileDialog().ShowOpen("Open Query File", "", func(path string) { a.openPath(path) })
}

// openPath is File > Open's body once a path is chosen, and what a file named
// on the command line opens through (OpenAtStartup). It returns the query
// panel it opened, nil for a plan, a picture or a failed read.
func (a *App) openPath(path string) *QueryPanel {
	data, err := os.ReadFile(path)
	if err != nil {
		a.setStatus(fmt.Sprintf("Open failed: %v", err))
		return nil
	}
	if strings.EqualFold(filepath.Ext(path), planFileExt) {
		if plan, err := explain.Parse(data); err == nil {
			a.openPlanFile(path, plan)
			return nil
		}
		// Any other JSON is a document to edit: it opens as text, in JSON.
	}
	// By content, never by extension: a picture saved as .bin, or a
	// renamed .sql that is really a PNG, is still a picture.
	if _, ok := sniffPicture(data[:min(len(data), pictureSniffLen)]); ok {
		a.openPictureFile(path, data)
		return nil
	}
	a.queryPanelCnt++
	qp := NewQueryPanel(a, fmt.Sprintf("Query %d", a.queryPanelCnt))
	text, enc, eol, lossy := decodeTextFile(data)
	// Before the text: only SQL has code tabs to expand.
	if l, ok := format.LanguageForExt(filepath.Ext(path)); ok && l != format.LangSQL {
		qp.setLanguage(l)
	}
	qp.editor.SetText(text)
	// Read back from the editor, never from text: SetText expands code tabs, so
	// seeding savedText from the source marks a file indented with tabs
	// dirty the moment it opens, and closing it then prompts to save,
	// rewriting a file the user never touched.
	qp.markSaved()
	qp.filePath = path
	qp.fileEnc, qp.fileEOL = enc, eol
	a.panels.SetActiveIndex(a.panels.AddPanel(qp))
	a.focusPanels()
	if lossy {
		a.setStatus("Opened " + path + " — not valid UTF-8; undecodable bytes shown as � and saving will replace them")
	} else {
		a.setStatus("Opened " + path)
	}
	if sc, database := a.selectedConnTarget(); sc != nil {
		a.connectForQueryPanel(qp, sc, database, nil)
	}
	return qp
}

// OpenAtStartup names a file for Run to open before its first frame: what
// `pgms <file>.sql` starts with. Call it before Run.
func (a *App) OpenAtStartup(path string) {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	a.startupPath = path
}

// openStartupFile is Run's half of OpenAtStartup. No server is connected yet,
// so the panel opens disconnected and waits in startupPanel for the Connect
// dialog Run shows next: the first connect made there connects it too, as
// SSMS connects a double-clicked script's window once the user signs in.
func (a *App) openStartupFile() {
	if a.startupPath == "" {
		return
	}
	a.startupPanel = a.openPath(a.startupPath)
}

// connectStartupPanel gives the panel openStartupFile opened its own
// connection cloned from sc, the first server connected, once. A panel closed
// or connected by hand in the meantime is left alone.
func (a *App) connectStartupPanel(sc *db.ServerConn) {
	qp := a.startupPanel
	if qp == nil {
		return
	}
	a.startupPanel = nil
	if !a.panelHosted(qp) || qp.conn != nil || qp.connectingTo != "" {
		return
	}
	a.connectForQueryPanel(qp, sc, "", nil)
}

// openPictureFile shows an already-read picture file in its own PicturePanel,
// titled with the file's name. Like a picture cell it has no connection, and
// Save writes back to the file it came from.
func (a *App) openPictureFile(path string, data []byte) {
	pp := NewPicturePanelBytes(a, filepath.Base(path), data)
	pp.filePath = path
	a.panels.SetActiveIndex(a.panels.AddPanel(pp))
	a.focusPanels()
	a.setStatus("Opened " + path)
}

// planFileExt is the extension a saved EXPLAIN plan takes (gossms's
// .sqlplan): the document is EXPLAIN (FORMAT JSON)'s, which any JSON tool
// reads, and what psql -At writes of it opens here too. File > Open shows a
// .json in a plan panel only when it parses as a plan.
const planFileExt = ".json"

// openPlanFile shows an already-parsed plan file in its own PlanPanel.
func (a *App) openPlanFile(path string, plan *explain.Plan) {
	pp := NewPlanPanel(a, filepath.Base(path), plan)
	pp.filePath = path
	a.panels.SetActiveIndex(a.panels.AddPanel(pp))
	a.focusPanels()
	a.setStatus("Opened " + path)
}

// savePlanPanel runs File > Save / Save As... for a plan panel, writing the
// plan's source document back out. A panel opened from a file saves straight
// back to it; anything else prompts.
func (a *App) savePlanPanel(pp *PlanPanel, saveAs bool) {
	doc := pp.PlanJSON()
	if doc == "" {
		a.setStatus("No execution plan to save")
		return
	}
	write := func(path string) {
		if a.writePlanFile(path, doc) {
			pp.filePath = path
		}
	}
	if !saveAs && pp.filePath != "" {
		write(pp.filePath)
		return
	}
	initial := pp.filePath
	if initial == "" {
		initial = core.SafeFileName(pp.Title()) + planFileExt
	}
	a.fileDialog().ShowSave("Save Execution Plan", initial, write)
}

// saveExecutionPlanAs runs File > Save Execution Plan As..., which works from
// a plan panel and from a query panel's Execution Plan tab alike — unlike
// Save, which in a query panel means the script.
func (a *App) saveExecutionPlanAs() {
	from, ok := panelPlan(a.panels.ActivePanel())
	if !ok {
		a.setStatus("No execution plan to save")
		return
	}
	a.saveExecutionPlanSource(from)
}

// saveExecutionPlanSource saves the plan from shows, the plan it held when
// the menu opened: a plan panel's offers its own file (and becomes it), a
// query panel's the panel's title.
func (a *App) saveExecutionPlanSource(from openPlan) {
	initial := core.SafeFileName(from.panel.Title()) + planFileExt
	pp, detached := from.panel.(*PlanPanel)
	if detached && pp.filePath != "" {
		initial = pp.filePath
	}
	doc := from.plan.JSON
	a.fileDialog().ShowSave("Save Execution Plan", initial, func(path string) {
		if a.writePlanFile(path, doc) && detached && pp.planView.Plan() == from.plan {
			pp.filePath = path
		}
	})
}

// activePlan returns the plan the active panel is showing — a plan panel's,
// or a query panel's Execution Plan tab — or nil when there is none.
func (a *App) activePlan() *explain.Plan {
	switch p := a.panels.ActivePanel().(type) {
	case *PlanPanel:
		return p.planView.Plan()
	case *QueryPanel:
		if p.planView != nil {
			return p.planView.Plan()
		}
	}
	return nil
}

// writePlanFile writes the document as UTF-8, as it was read (a UTF-16 file
// was decoded on open), atomically for the reason writeQueryFile is.
func (a *App) writePlanFile(path, doc string) bool {
	if !strings.HasSuffix(doc, "\n") {
		doc += "\n"
	}
	if err := fileutil.WriteAtomic(path, []byte(doc), 0o644); err != nil {
		a.setStatus(fmt.Sprintf("Save failed: %v", err))
		return false
	}
	a.setStatus("Saved to " + path)
	return true
}
