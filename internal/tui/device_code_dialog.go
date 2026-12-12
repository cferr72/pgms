package tui

import (
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/theme"
)

type DeviceCodeDialog struct {
	dialogs.MessageDialog
	app     *App
	prompt  db.DeviceCodePrompt
	cancel  func()
	attempt *entraConnectAttempt
}

const (
	deviceCodeDialogMinW = 64
	deviceCodeDialogH    = 13
)

var deviceCodeButtons = []string{"Copy Code", "Cancel Sign-in"}

func NewDeviceCodeDialog(app *App) *DeviceCodeDialog {
	d := &DeviceCodeDialog{app: app}
	d.InitMessage(dialogs.MessageDialogSpec{
		Title: "Microsoft Entra Sign-in", W: deviceCodeDialogMinW, H: deviceCodeDialogH,
		Buttons: deviceCodeButtons, OnButton: d.doButton, OnEscape: d.cancelSignIn,
	})
	return d
}

func (d *DeviceCodeDialog) showCode(prompt db.DeviceCodePrompt, cancel func(), attempt *entraConnectAttempt) {
	d.prompt, d.cancel, d.attempt = prompt, cancel, attempt
	d.SetLines([]dialogs.MessageLine{
		{Text: "To sign in, open this page in a browser on any device:", Indent: 1},
		{Text: prompt.URL, Indent: 3, Style: theme.StyleDialog().Bold(true)},
		{},
		{Text: "and enter the code:", Indent: 1},
		{Text: " " + prompt.Code + " ", Indent: 3, Style: theme.StyleSelected().Bold(true)},
		{},
		{Text: "The connection continues once the sign-in completes.", Indent: 1},
	})
	d.SetButtons(deviceCodeButtons, 0)
	d.SetSize(max(deviceCodeDialogMinW, core.DisplayWidth(prompt.URL)+8), deviceCodeDialogH)
	d.Show()
}

func (d *DeviceCodeDialog) signInEnded(attempt *entraConnectAttempt) {
	if d.attempt == attempt {
		d.close()
	}
}

func (d *DeviceCodeDialog) close() {
	d.Hide()
	d.prompt, d.cancel, d.attempt = db.DeviceCodePrompt{}, nil, nil
	d.SetLines(nil)
}

func (d *DeviceCodeDialog) cancelSignIn() {
	cancel := d.cancel
	d.close()
	if cancel != nil {
		cancel()
	}
}

func (d *DeviceCodeDialog) doButton(i int) {
	switch i {
	case 0:
		if d.prompt.Code != "" {
			d.app.copyWithStatus(d.prompt.Code)
		}
	case 1:
		d.cancelSignIn()
	}
}
