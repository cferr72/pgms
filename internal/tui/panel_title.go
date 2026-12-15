package tui

import (
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/dashboard"
)

// connectionHeader names the watched server for a monitor's header: its
// profile, else the host[:port] Object Explorer's root shows, and its
// release.
func connectionHeader(app *App, sc *dbconn.ServerConn) dashboard.Header {
	if sc == nil {
		return dashboard.Header{}
	}
	h := dashboard.Header{Instance: sc.Address()}
	if sc.Server != nil {
		h.Version = sc.Server.Version().String()
	}
	if profile := app.profileOf(sc.Opts); profile != "" {
		h.Instance = profile
	}
	return h
}
