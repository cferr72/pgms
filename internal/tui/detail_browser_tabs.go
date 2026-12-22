package tui

import (
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// detail_browser_tabs.go is a composite object view's folder tabs (gossms's
// detail_browser_tabs.go at 8953d7ef): the node's folders as the tabs of a
// TabGroup under the top part, sharing the embedded DetailBrowser that lists
// the active one (objectDetailPane.selectFolder).

// setFolderTabs rebuilds the tabs from the owner's folder rows, as showRows
// installs them: the active tab stays on the folder it showed, by its key,
// wherever a Refresh puts it, and the strip is rebuilt only when its labels
// change.
func (p *objectDetailPane) setFolderTabs() {
	db := p.owner
	pages := make([]controls.TabPage, len(db.rowObjs))
	active := max(p.tabs.ActiveIndex(), 0)
	var selected nodeKey
	known := active < len(p.tabFolders)
	if known {
		selected = p.tabFolders[active].key()
		active = 0
	}
	changed := len(pages) != len(p.tabs.Labels)
	for i, data := range db.rowObjs {
		if i < len(db.base.rows) && len(db.base.rows[i]) > 0 {
			pages[i].Label = db.base.rows[i][0]
		}
		changed = changed || pages[i].Label != p.tabs.Labels[i]
		if known && selected == data.key() {
			active = i
		}
	}
	p.tabFolders = db.rowObjs
	if changed {
		p.tabs.SetPages(pages)
	}
	p.tabs.SetActiveIndex(active)
	p.layout(db.bodyRect())
}

// detailTabsRect is the tab strip as last laid out; zero without one, or
// while the panel is too short to show it.
func (p *objectDetailPane) detailTabsRect() core.Rect {
	if p.tabs == nil {
		return core.Rect{}
	}
	return p.tabs.Rects().Tabs
}

// layoutDetailTabs splits body between the top part and the tabs. The
// splitter keeps the lower part at least the list's four rows (five with the
// strip), and the ratio the user chose survives a resize that clamped it
// (preferredRatio); the strip hides on a body under seven rows.
func (p *objectDetailPane) layoutDetailTabs(body core.Rect) {
	p.owner.grid.SetBounds(body.X, body.Y, 0, 0)
	p.split.SetBounds(body.X, body.Y, body.W, body.H)
	ratio := p.split.Ratio()
	minRatio, maxRatio := 0.0, 1.0
	minLowerH := 4
	p.tabs.Layout.Hidden = body.H < 7
	if p.tabs.Layout.Split(body).Tabs.H > 0 {
		minLowerH++
	}
	if body.W > 0 && body.H >= minLowerH+2 {
		minRatio = 1 / float64(body.H)
		maxRatio = float64(body.H-minLowerH-1) / float64(body.H)
	}
	// Compare accepted cells so blocked moves keep the preference; save
	// their centers so sampled and coalesced drags agree at either limit.
	p.split.SetRatio(core.Clamp(ratio, minRatio, maxRatio))
	position := p.split.SplitPos()
	p.split.SetRatio(core.Clamp(p.layoutRatio, minRatio, maxRatio))
	if p.preferredRatio == 0 {
		p.preferredRatio = ratio
	} else if p.split.SplitPos() != position {
		p.split.SetRatio(core.Clamp((float64(position-body.Y)+0.5)/float64(body.H), minRatio, maxRatio))
		p.preferredRatio = p.split.Ratio()
	}
	p.split.SetRatio(core.Clamp(p.preferredRatio, minRatio, maxRatio))
	p.layoutRatio = p.split.Ratio()
	top := p.split.FirstRect()
	p.propsRect = top
	if p.definition != nil {
		p.definition.SetBounds(top.X, top.Y, top.W, top.H)
	} else if p.summary != nil {
		p.summary.SetBounds(top.X, top.Y, top.W, top.H)
	}
	bottom := p.split.SecondRect()
	p.tabs.SetBounds(bottom.X, bottom.Y, bottom.W, bottom.H)
	p.tabs.Navigation.Paging = p.tabs.Rects().Tabs.H > 0
	p.focus()
}
