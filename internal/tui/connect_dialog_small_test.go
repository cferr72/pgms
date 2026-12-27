package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
)

// connectMinTestHeight is the shortest terminal the dialog must be usable on.
const connectMinTestHeight = 12

// Every field, Custom Properties and Theme can be reached and seen on a short
// terminal. At 80x12 the tab keeps one field row, which scrolls.
func TestConnectDialogSmallTerminalShowsEveryField(t *testing.T) {
	for _, w := range []int{80, 120} {
		for h := connectMinTestHeight; h <= connectDialogHeight; h++ {
			t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
				a, d := newConnectApp(t)
				s := screenOf(a)
				s.SetSize(w, h)
				d.Show()
				a.modals.Sync()
				d.focusWidget(d.fHost)
				a.modals.Draw(s)
				if n := d.properties.Bounds().H; n < 1 {
					t.Errorf("the tab shows %d field rows, want at least 1", n)
				}
				if got := screenRow(s, d.fHost.Bounds().Y, 0, w); !strings.Contains(got, "Host") {
					t.Errorf("Host is not drawn: %q", got)
				}
				d.focusWidget(d.ddService)
				a.modals.Draw(s)
				if got := screenRow(s, d.ddService.Bounds().Y, 0, w); !strings.Contains(got, "Service") {
					t.Errorf("the last field is not scrolled into view: %q", got)
				}

				a.modals.HandleKey(key(tcell.KeyTab))
				if d.focusedWidget() != focusable(d.fExtraProps) {
					t.Fatal("Tab from the last field did not reach Custom Properties")
				}
				a.modals.HandleKey(tcell.NewEventKey(tcell.KeyRune, "k", tcell.ModNone))
				a.modals.Draw(s)
				b := d.fExtraProps.Bounds()
				if got := screenRow(s, b.Y, b.X, b.Right()); !strings.HasPrefix(got, "k") {
					t.Errorf("Custom Properties does not show what was typed: %q", got)
				}
				if got := screenRow(s, b.Y-1, 0, w); !strings.Contains(got, "Custom Properties") {
					t.Errorf("Custom Properties has no heading: %q", got)
				}
				if b.Bottom()-1 >= d.themeLabelY {
					t.Errorf("Custom Properties ends on row %d, at or past Appearance %d", b.Bottom()-1, d.themeLabelY)
				}

				a.modals.HandleKey(key(tcell.KeyTab))
				a.modals.Draw(s)
				if d.focusedWidget() != focusable(d.ddTheme) {
					t.Fatal("Tab from Custom Properties did not reach Theme")
				}
				if got := screenRow(s, d.themeLabelY, 0, w); !strings.Contains(got, "Appearance") {
					t.Errorf("Theme has no Appearance heading: %q", got)
				}
				if got := screenRow(s, d.ddTheme.Bounds().Y, 0, w); !strings.Contains(got, "Theme") {
					t.Errorf("Theme is not drawn: %q", got)
				}
				if last := d.ButtonRowY() - 2; d.ddTheme.Bounds().Y > last {
					t.Errorf("Theme is on row %d, past %d", d.ddTheme.Bounds().Y, last)
				}

				d.focusWidget(d.fHost)
				a.modals.HandleMouse(tcell.NewEventMouse(b.X, b.Y, tcell.Button1, tcell.ModNone))
				a.modals.HandleMouse(tcell.NewEventMouse(b.X, b.Y, tcell.ButtonNone, tcell.ModNone))
				if d.focusedWidget() != focusable(d.fExtraProps) {
					t.Error("a click did not focus Custom Properties")
				}
			})
		}
	}
}

// The Microsoft Entra note, in Custom Properties' place, stays above the
// buttons on a short terminal.
func TestConnectDialogSmallTerminalEntraNote(t *testing.T) {
	for h := connectMinTestHeight; h <= connectDialogHeight; h++ {
		a, d := newConnectApp(t)
		s := screenOf(a)
		s.SetSize(80, h)
		d.Show()
		a.modals.Sync()
		d.setAuthentication(config.AuthEntraMFA)
		a.modals.Draw(s)
		for y := d.ButtonRowY() - 1; y < h; y++ {
			if got := screenRow(s, y, 0, 80); strings.Contains(got, "Development sign-in") || strings.Contains(got, "Tenant/Client") {
				t.Errorf("80x%d: the note is on row %d, over the separator or buttons: %q", h, y, got)
			}
		}
	}
}

// On a terminal shorter than the dialog, a click in an open list picks the
// row drawn there, and every row is drawn: rows over the dialog's border were
// hidden and still took the click. gossms's test is over Authentication; here
// only Service, as long as the service file, reaches the border. Eight
// services and "(none)" reach it at every height tested.
func TestConnectDialogSmallTerminalClickPicksTheDrawnService(t *testing.T) {
	for h := connectMinTestHeight; h <= connectDialogHeight; h++ {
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
			reached, fieldY := map[string]bool{}, 0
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
				b := d.ddService.Bounds()
				if fieldY = b.Y; y != b.Y {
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
			// A list longer than the larger side of its field scrolls.
			items := d.ddService.Items()
			fit := min(len(items), max(fieldY, h-1-fieldY))
			if len(reached) != fit {
				t.Errorf("%d of %d items have a visible row, want %d: %v", len(reached), len(items), fit, reached)
			}
		})
	}
}
