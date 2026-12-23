package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
)

// On a terminal shorter than the dialog, a click in an open list picks the
// row drawn there, and every row is drawn: rows over the dialog's border were
// hidden and still took the click. gossms's test is over Authentication; here
// only Service, as long as the service file, reaches the border. Eight
// services and "(none)" end on it from 80x14 to 80x22.
func TestConnectDialogSmallTerminalClickPicksTheDrawnService(t *testing.T) {
	for h := 14; h <= connectDialogHeight; h++ {
		t.Run(fmt.Sprintf("80x%d", h), func(t *testing.T) {
			a, d := newConnectApp(t)
			var file strings.Builder
			for i := range 8 {
				fmt.Fprintf(&file, "[svc%d]\nhost=h%d\n", i, i)
			}
			svc := filepath.Join(t.TempDir(), "svc.conf")
			if err := os.WriteFile(svc, []byte(file.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PGSERVICEFILE", svc)
			s := screenOf(a)
			s.SetSize(80, h)
			reached := map[string]bool{}
			for y := range h {
				d.Show()
				a.modals.Sync()
				d.setService("")
				d.focusWidget(d.ddService)
				a.modals.Draw(s)
				a.modals.HandleKey(key(tcell.KeyF4))
				a.modals.Draw(s)
				if !d.ddService.OverlayActive() {
					t.Fatal("F4 did not open the list")
				}
				// Row y of the list; the control's own row closes it instead.
				if b := d.ddService.Bounds(); y != b.Y {
					x := b.Right() - d.ddService.Width() - 1
					drawn := strings.TrimSpace(screenRow(s, y, x, x+d.ddService.Width()-1))
					before := d.ddService.Value()
					a.modals.HandleMouse(tcell.NewEventMouse(x+1, y, tcell.Button1, tcell.ModNone))
					a.modals.HandleMouse(tcell.NewEventMouse(x+1, y, tcell.ButtonNone, tcell.ModNone))
					got := d.ddService.Value()
					if got != before && drawn != got {
						t.Errorf("row %d shows %q but selected %q", y, drawn, got)
					}
					if drawn == got {
						reached[got] = true
					}
				}
				d.Hide()
				a.modals.Sync()
			}
			for _, item := range d.ddService.Items() {
				if !reached[item] {
					t.Errorf("no visible row selects %q", item)
				}
			}
		})
	}
}
