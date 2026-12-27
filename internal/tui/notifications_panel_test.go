package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/gokit/export"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/layout"
)

var _ layout.LayeredPanel = (*NotificationsPanel)(nil)

// fakeListener is a channelListener whose calls succeed unless err is set.
type fakeListener struct {
	handler pgmo.NotificationHandler
	calls   chan string
	err     error
	done    chan struct{}
	lost    error
}

func (l *fakeListener) Listen(_ context.Context, ch ...string) error {
	l.calls <- "listen " + strings.Join(ch, ",")
	return l.err
}
func (l *fakeListener) Unlisten(_ context.Context, ch ...string) error {
	l.calls <- "unlisten " + strings.Join(ch, ",")
	return l.err
}
func (l *fakeListener) Done() <-chan struct{} { return l.done }
func (l *fakeListener) Err() error            { return l.lost }
func (l *fakeListener) Close()                { l.calls <- "close" }

func (l *fakeListener) send(channel, payload string) {
	l.handler(&pgconn.Notification{PID: 7, Channel: channel, Payload: payload})
}

// notifyTestPanel is a hosted panel, and the listeners it opened, in order.
func notifyTestPanel(t *testing.T) (*NotificationsPanel, *[]*fakeListener) {
	t.Helper()
	a := newTestApp()
	p := NewNotificationsPanel(a, &db.ServerConn{Server: pgmotest.New(t).Server()}, "app")
	var opened []*fakeListener
	p.open = func(_ context.Context, h pgmo.NotificationHandler) (channelListener, error) {
		l := &fakeListener{handler: h, calls: make(chan string, 8), done: make(chan struct{})}
		opened = append(opened, l)
		return l, nil
	}
	a.panels.AddPanel(p)
	p.SetBounds(0, 0, 160, 40)
	return p, &opened
}

func settle(t *testing.T, p *NotificationsPanel) {
	t.Helper()
	drainUntil(t, p.app, func() bool { return !p.busy }, "the change of channels")
}

func notified(p *NotificationsPanel) string {
	var out []string
	for _, n := range p.shown {
		out = append(out, n.channel+":"+n.payload)
	}
	return strings.Join(out, " ")
}

// One session serves every channel, opened with the first and closed with the
// last; what arrives goes on top, the cursor staying on its row.
func TestNotificationsListenAndReceive(t *testing.T) {
	p, opened := notifyTestPanel(t)
	p.listen([]string{"a"})
	settle(t, p)
	p.listen([]string{"B", "a"})
	settle(t, p)
	if len(*opened) != 1 || !slices.Equal(p.channels, []string{"a", "B"}) {
		t.Fatalf("%d sessions, channels %q", len(*opened), p.channels)
	}
	l := (*opened)[0]
	if a, b := <-l.calls, <-l.calls; a != "listen a" || b != "listen a,B" {
		t.Errorf("calls %q, %q", a, b)
	}
	if s := p.Grid.Status(); s != `Listening to a, "B"` {
		t.Errorf("status %q", s)
	}
	l.send("a", "1")
	l.send("B", "2")
	drainUntil(t, p.app, func() bool { return len(p.items) == 2 }, "the notifications")
	if got := notified(p); got != "B:2 a:1" || p.Grid.SelectedRow() != 0 {
		t.Errorf("shown %q, cursor %d", got, p.Grid.SelectedRow())
	}
	p.Grid.SetSelectedRow(1)
	l.send("a", "3")
	drainUntil(t, p.app, func() bool { return len(p.items) == 3 }, "the third")
	if n := p.selected(); n.payload != "1" {
		t.Errorf("the cursor moved to %q", n.payload)
	}
	p.filter.SetValue("B")
	p.applyFilter()
	if got := notified(p); got != "B:2" || !strings.Contains(p.Grid.Status(), "1 of 3 match") {
		t.Errorf("filtered %q, %q", got, p.Grid.Status())
	}

	p.unlisten([]string{"a"})
	settle(t, p)
	if c := <-l.calls; c != "unlisten a" || !slices.Equal(p.channels, []string{"B"}) {
		t.Errorf("%q, channels %q", c, p.channels)
	}
	p.unlisten([]string{"B"})
	if c := <-l.calls; c != "close" || p.listener != nil || !strings.HasPrefix(p.Grid.Status(), "Listening to nothing") {
		t.Errorf("%q, %v, %q", c, p.listener, p.Grid.Status())
	}
}

// A refused LISTEN keeps the channels there were, and a session opened for it
// is closed.
func TestNotificationsRefusedListen(t *testing.T) {
	p, _ := notifyTestPanel(t)
	l := &fakeListener{calls: make(chan string, 8), done: make(chan struct{}), err: errors.New("in recovery")}
	p.open = func(context.Context, pgmo.NotificationHandler) (channelListener, error) { return l, nil }
	p.listen([]string{"a"})
	settle(t, p)
	if len(p.channels) != 0 || p.listener != nil || !strings.Contains(p.Grid.Status(), "in recovery") {
		t.Errorf("channels %q, listener %v, status %q", p.channels, p.listener, p.Grid.Status())
	}
	if a, b := <-l.calls, <-l.calls; a != "listen a" || b != "close" {
		t.Errorf("calls %q, %q", a, b)
	}
}

// A lost session is said with what it means; Reconnect listens to the same
// channels on a new one, and what arrived stays.
func TestNotificationsLostAndReconnected(t *testing.T) {
	p, opened := notifyTestPanel(t)
	p.listen([]string{"a", "b"})
	settle(t, p)
	l := (*opened)[0]
	l.send("a", "kept")
	drainUntil(t, p.app, func() bool { return len(p.items) == 1 }, "the notification")
	if p.toolRefusal(notifyToolReconnect) == "" {
		t.Error("Reconnect is offered on a live session")
	}
	l.lost = errors.New("terminated")
	close(l.done)
	drainUntil(t, p.app, func() bool { return p.listener == nil }, "the loss")
	if s := p.Grid.Status(); !strings.Contains(s, "terminated") || !strings.Contains(s, "missed") {
		t.Errorf("status %q", s)
	}
	p.unlisten([]string{"b"}) // with no session: still lost
	if p.lostWhy == "" || !slices.Equal(p.channels, []string{"a"}) {
		t.Errorf("lost %q, channels %q", p.lostWhy, p.channels)
	}
	p.HandleKey(tcell.NewEventKey(tcell.KeyF5, "", 0))
	settle(t, p)
	if len(*opened) != 2 || len(p.items) != 1 || p.lostWhy != "" {
		t.Fatalf("%d sessions, %d items, lost %q", len(*opened), len(p.items), p.lostWhy)
	}
	if c := <-(*opened)[1].calls; c != "listen a" {
		t.Errorf("the new session: %q", c)
	}
	p.Close()
	if c := <-(*opened)[1].calls; c != "close" {
		t.Errorf("Close: %q", c)
	}
}

// Disconnecting the server ends the session too, and there Reconnect has
// nothing to reconnect through.
func TestNotificationsServerDisconnected(t *testing.T) {
	p, opened := notifyTestPanel(t)
	p.listen([]string{"a"})
	settle(t, p)
	p.conn.Close()
	close((*opened)[0].done)
	drainUntil(t, p.app, func() bool { return p.listener == nil }, "the end")
	if s := p.Grid.Status(); s != "Not listening: the server was disconnected" {
		t.Errorf("status %q", s)
	}
	if r := p.toolRefusal(notifyToolReconnect); !strings.Contains(r, "disconnected") {
		t.Errorf("Reconnect: %q", r)
	}
}

// New rows would end a gesture, so what arrives during one waits for its
// release.
func TestNotificationsWaitForTheGesture(t *testing.T) {
	p, _ := notifyTestPanel(t)
	p.HandleMouse(tcell.NewEventMouse(5, 10, tcell.Button1, 0))
	p.arrived(&pgconn.Notification{Channel: "a"})
	p.receive()
	if len(p.items) != 0 {
		t.Fatal("installed under the held button")
	}
	p.HandleMouse(tcell.NewEventMouse(5, 10, tcell.ButtonNone, 0))
	if len(p.items) != 1 {
		t.Error("the release did not install it")
	}
}

// The oldest go past what is kept, on screen and waiting, and are counted.
func TestNotificationsDropTheOldest(t *testing.T) {
	p, _ := notifyTestPanel(t)
	const sent = 2*notifyKeep + 5
	for i := range sent {
		p.arrived(&pgconn.Notification{PID: uint32(i), Channel: "a"})
	}
	p.receive()
	if len(p.items) != notifyKeep || p.dropped != sent-notifyKeep || p.items[0].pid != sent-1 {
		t.Errorf("%d kept, %d dropped, newest %d", len(p.items), p.dropped, p.items[0].pid)
	}
	if !strings.Contains(p.Grid.Status(), "the oldest 10005 dropped") {
		t.Errorf("status %q", p.Grid.Status())
	}
	p.clearAll()
	if len(p.items) != 0 || p.dropped != 0 || p.toolRefusal(notifyToolClear) == "" {
		t.Errorf("after Clear: %d, %d", len(p.items), p.dropped)
	}
}

func TestNotificationsDetailsAndExport(t *testing.T) {
	p, _ := notifyTestPanel(t)
	p.arrived(&pgconn.Notification{PID: 9, Channel: "a", Payload: `{"id": 1, "tags": ["x"]}`})
	p.arrived(&pgconn.Notification{PID: 9, Channel: "a", Payload: "two\nlines"})
	p.receive()
	if d := strings.Join(p.detailLines(p.items[1], 60), "\n"); !strings.Contains(d, "Process   9") || !strings.Contains(d, "\n      \"id\": 1,\n") {
		t.Errorf("details:\n%s", d)
	}
	if c := p.items[0].cells(); c[3] != "two lines" {
		t.Errorf("cells %q", c)
	}
	path := filepath.Join(t.TempDir(), "n.csv")
	if err := writeTextTable(path, export.FormatCSV, notifyExportColumns, notifyTable(p.shown), true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if s := string(b); !strings.Contains(s, "received,channel,pid,payload") || !strings.Contains(s, "\"two\nlines\"") {
		t.Errorf("export %q", s)
	}
}

func TestChannelNames(t *testing.T) {
	got, err := channelNames(`Orders, "Orders" , "a,b"`)
	if err != nil || !slices.Equal(got, []string{"orders", "Orders", "a,b"}) {
		t.Errorf("%q, %v", got, err)
	}
	for _, s := range []string{"a,", `""`, `"a`, strings.Repeat("x", 64)} {
		if n, err := channelNames(s); err == nil {
			t.Errorf("channelNames(%q) = %q, want a refusal", s, n)
		}
	}
}
