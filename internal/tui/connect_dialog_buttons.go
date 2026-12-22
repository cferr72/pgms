package tui

import (
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/widgets"
)

// setButtons installs the button row: stable action IDs with their live
// gates; tuikit owns selection, arrows, geometry and activation. Cancel is
// never gated — it is the only way out of an attempt. Connect needs no
// field: libpq's defaults (the local socket, the operating-system user) are
// a connection, as a bare psql is.
func (d *ConnectDialog) setButtons() {
	historyEnabled := func() bool { return !d.connecting && !d.usingEntra() && d.history.Selected() >= 0 }
	idle := func() bool { return !d.connecting }
	group := widgets.NewButtonGroup([]widgets.ButtonAction{
		{ID: connectBtnDelete, Label: "Delete", Enabled: historyEnabled, Run: d.deleteSelectedHistory},
		{ID: connectBtnProfile, Label: "Profile...", Enabled: historyEnabled, Run: d.profileSelectedHistory},
		{ID: connectBtnNew, Label: "New", Enabled: idle, Run: d.resetForm},
		{ID: connectBtnConnect, Label: "Connect", Enabled: idle, Run: d.connectFromForm},
		{ID: connectBtnCancel, Label: "Cancel", Run: d.Hide},
	})
	options := dialogs.ModalButtonOptions(connectBtnConnect, d.Hide, d.moveFocus)
	options.Alignment, options.LeftCount = widgets.ButtonAlignSplit, 2
	group.SetOptions(options)
	d.SetButtonGroup(group)
}

// connectFromForm is Connect: text typed into the Connection String tab is
// what to connect to, and a bad port is refused before anything is dialled.
func (d *ConnectDialog) connectFromForm() {
	if !d.applyConnStr() {
		d.app.alertDialog().ShowAlert("Connect", "The connection string does not parse: "+d.connStrErr)
		return
	}
	opts, err := d.currentOptions()
	if err != nil {
		d.app.alertDialog().ShowAlert("Connect", "Cannot connect: "+err.Error())
		return
	}
	d.startConnect(opts)
}
