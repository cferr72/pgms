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

// titleBar is the Details pane's title: the connection caption, the shown
// result's read time and the Refresh action.
func (db *DetailBrowser) titleBar() *controls.HeaderBar {
	at := db.loadedAt
	if db.principalPane != nil {
		at = db.principalPane.loadedAt
	}
	bar := dashboard.MonitorHeader(dashboard.Header{Instance: db.title, SampleAt: at})
	bar.Title, bar.Active = true, db.active
	bar.ActionLabel, bar.ActionDisabled, bar.OnAction = refreshButtonLabel, db.OnRefresh == nil, db.OnRefresh
	return bar
}
