package tui

import (
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/controls"
)

// connectionHeader names the watched server for a monitor's header: its
// profile, else the host[:port] Object Explorer's root shows (an Azure or
// Fabric host cut to its first label), and its release.
func connectionHeader(app *App, sc *dbconn.ServerConn) dashboard.Header {
	if sc == nil {
		return dashboard.Header{}
	}
	h := dashboard.Header{Instance: sc.ShortAddress()}
	if sc.Server != nil {
		h.Version = sc.Server.Version().String()
	}
	if profile := app.profileOf(sc.Opts); profile != "" {
		h.Instance = profile
	}
	return h
}

// newRefreshHeader is a connection title whose ⟳ action runs onAction. The
// header owns the action's geometry and its click (controls.HeaderBar), so a
// host gives it presses and never hit-tests the button itself (gossms
// f3a2af3).
func newRefreshHeader(onAction func()) *controls.HeaderBar {
	return &controls.HeaderBar{Title: true, ActionLabel: refreshButtonLabel, OnAction: onAction}
}

// setRefreshHeader refreshes bar's data from h, keeping its bounds and action.
func setRefreshHeader(bar *controls.HeaderBar, h dashboard.Header, active, disabled bool) {
	next := panelHeader(h, active, true, disabled)
	next.OnAction = bar.OnAction
	r := bar.Bounds()
	*bar = *next
	bar.SetBounds(r.X, r.Y, r.W, r.H)
}

// panelHeader is the data of a panel's connection title: lit while active,
// with the refresh action when refresh is set.
func panelHeader(h dashboard.Header, active, refresh, disabled bool) *controls.HeaderBar {
	bar := dashboard.MonitorHeader(h)
	bar.Title, bar.Active, bar.ActionDisabled = true, active, disabled
	if refresh {
		bar.ActionLabel = refreshButtonLabel
	}
	return bar
}

// titleHeader is the Details pane's title data: the connection caption and
// the shown result's read time.
func (db *DetailBrowser) titleHeader() dashboard.Header {
	at := db.loadedAt
	if db.principalPane != nil {
		at = db.principalPane.loadedAt
	}
	return dashboard.Header{Instance: db.title, SampleAt: at}
}

// syncTitleBar refreshes the persistent title bar from the pane's state.
func (db *DetailBrowser) syncTitleBar() {
	setRefreshHeader(db.header, db.titleHeader(), db.active, db.OnRefresh == nil)
}
