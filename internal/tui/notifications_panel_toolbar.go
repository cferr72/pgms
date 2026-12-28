package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/tuikit/controls"
)

// notifications_panel_toolbar.go is the Notifications panel's commands: its
// toolbar, keys and mouse, and Export.

// Toolbar cell indexes, in buildTools' order.
const (
	notifyToolListen = iota
	notifyToolChannels
	notifyToolReconnect
	notifyToolClear
	notifyToolExport
)

// notifyIDReconnect is the Reconnect cell's ID, which F5 runs.
const notifyIDReconnect = "reconnect"

func (p *NotificationsPanel) buildTools() {
	p.Tools.Cells = []controls.ToolCell{
		{ID: "listen", Label: "Listen...", Action: p.promptListen},
		{ID: "channels", Action: func() {
			p.Tools.ShowMenu(p.app.contextMenu, notifyToolChannels, p.Bounds(), p.channelItems())
		}},
		{ID: notifyIDReconnect, Label: "Reconnect", Action: func() { p.listen(nil) }},
		{ID: "clear", Label: "Clear", Action: p.clearAll},
		{ID: "export", Label: "Export ▾", Action: func() {
			p.Tools.ShowMenu(p.app.contextMenu, notifyToolExport, p.Bounds(), p.exportItems())
		}},
	}
	p.Tools.Disabled = func(i int) bool { return p.toolRefusal(i) != "" }
	p.Tools.Reason, p.Tools.Status = p.toolRefusal, p.app.setStatus
	p.Tools.ReasonOnly = true
	p.filter.OnChange = func(string) { p.applyFilter() }
	p.refreshToolLabels()
}

func (p *NotificationsPanel) refreshToolLabels() {
	p.Tools.Cells[notifyToolChannels].Label = fmt.Sprintf("Channels: %d ▾", len(p.channels))
}

// toolRefusal is why cell i does nothing now, "" when it does.
func (p *NotificationsPanel) toolRefusal(i int) string {
	switch i {
	case notifyToolListen, notifyToolChannels, notifyToolReconnect:
		if p.busy {
			return "The channels are being changed"
		}
	}
	switch i {
	case notifyToolChannels:
		if len(p.channels) == 0 {
			return "No channel is listened to"
		}
	case notifyToolReconnect:
		if p.lostWhy == "" {
			return "The connection has not been lost"
		}
		if !isConnected(p.conn) {
			return "The server was disconnected: connect to it and open Notifications again"
		}
	case notifyToolClear, notifyToolExport:
		if len(p.items) == 0 {
			return "Nothing has been received"
		}
	}
	return ""
}

// channelItems are the channels listened to, each to be dropped.
func (p *NotificationsPanel) channelItems() []controls.MenuItem {
	// A menu left open while a change ran must not act on the channels before it.
	drop := func(channels []string) func() {
		return func() {
			if !p.busy {
				p.unlisten(channels)
			}
		}
	}
	var items []controls.MenuItem
	for _, ch := range p.channels {
		items = append(items, controls.MenuItem{Label: "Stop Listening to " + pgsql.QuoteIdent(ch), Action: drop([]string{ch})})
	}
	if len(p.channels) > 1 {
		items = append(items, controls.MenuItem{Divider: true},
			controls.MenuItem{Label: "Stop Listening to All", Action: drop(slices.Clone(p.channels))})
	}
	return items
}

// HandleKey runs the filter's Escape and the panel's keys around the
// composition's, as the Server Log viewer does.
func (p *NotificationsPanel) HandleKey(ev *tcell.EventKey) bool {
	defer p.receive() // the key may have closed the popup
	if p.OverlayActive() {
		return p.GridDetailView.HandleKey(ev)
	}
	if ev.Key() == tcell.KeyF5 { // nothing to read again: what arrived is shown
		if p.toolRefusal(notifyToolReconnect) == "" {
			p.Tools.RunID(notifyIDReconnect)
		}
		return true
	}
	if p.FieldFocused() && ev.Key() == tcell.KeyEscape {
		if p.filter.Value() == "" {
			return false
		}
		p.filter.SetValue("")
		p.applyFilter()
		return true
	}
	return p.GridDetailView.HandleKey(ev)
}

// HandleMouse routes a mouse event through the composition, then shows what
// arrived during the gesture or popup it ended.
func (p *NotificationsPanel) HandleMouse(ev *tcell.EventMouse) bool {
	p.held = ev.Buttons()&(tcell.Button1|tcell.Button2|tcell.Button3) != 0
	defer p.receive()
	return p.GridDetailView.HandleMouse(ev)
}

// exportItems are Export's formats, Export Results' own.
func (p *NotificationsPanel) exportItems() []controls.MenuItem {
	items := make([]controls.MenuItem, len(resultsExportFormats))
	for i, f := range resultsExportFormats {
		items[i] = controls.MenuItem{Label: f.label, Action: func() { p.export(f.format, f.ext) }}
	}
	return items
}

// export writes the notifications shown, their payloads whole.
func (p *NotificationsPanel) export(f export.Format, ext string) {
	table := notifyTable(p.shown) // filterShown never writes to it again
	if len(table) == 0 {
		p.app.setStatus("Nothing to export")
		return
	}
	name := "notifications-" + strings.Map(fileNameRune, p.dbName) + "." + ext
	p.app.exportTextTable("Export Notifications", name, "the notifications", "notification(s)", f, notifyExportColumns, table)
}

// exportTextTable asks for a file, name suggested, and writes t to it off the UI
// goroutine: t must not change after the call. The status bar says what is
// exported ("the health report") and how many units ("row(s)") were.
func (a *App) exportTextTable(title, name, what, units string, f export.Format, columns []string, t export.Table) {
	a.fileDialog().ShowSave(title, name, func(path string) {
		neutralize := !a.cfg.ExportKeepFormulas
		a.setStatus("Exporting " + what + " to " + path + "...")
		a.safego("exporting "+what, func() {
			err := writeTextTable(path, f, columns, t, neutralize)
			a.postAndWake(func() {
				if err != nil {
					a.setStatus(fmt.Sprintf("Export failed: %v", err))
					return
				}
				a.setStatus(fmt.Sprintf("Exported %d %s to %s", t.Len(), units, path))
			})
		})
	})
}

// writeTextTable writes a table of text columns to path, whole or not at all.
func writeTextTable(path string, f export.Format, columns []string, t export.Table, neutralize bool) error {
	st, err := fileutil.CreateStream(path, 0o644)
	if err != nil {
		return err
	}
	if err := export.WriteTable(st, f, columns, make([]export.Kind, len(columns)), t, neutralize); err != nil {
		st.Abort()
		return err
	}
	return st.Commit()
}
