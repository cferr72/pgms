package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/widgets"
)

// notifications_panel.go is the LISTEN/NOTIFY viewer, pgMS's own: what the
// sessions of one database notify on the channels chosen, as it arrives, where
// a query window shows a notification only with its next run. Its shell is the
// Server Log viewer's (viewer_panel.go), its session a pgmo.Listener. It only
// listens: NOTIFY is a statement for a query window. This file is state, the
// session and what arrives; see notifications_panel_rows.go (the grid and
// details) and _toolbar.go (commands, keys and mouse).

// notifyKeep is how many notifications the panel keeps before it drops the
// oldest; a payload is up to 8000 bytes.
const notifyKeep = 10_000

// notifyDelay gathers what arrives together into one redraw.
const notifyDelay = 100 * time.Millisecond

// notifyTimeout bounds opening the session and one LISTEN or UNLISTEN.
const notifyTimeout = 30 * time.Second

// notifyChannelMax is a channel name's longest, in bytes: an identifier's.
const notifyChannelMax = 63

// notification is one as it arrived. At is this machine's clock: the server
// sends no time.
type notification struct {
	at               time.Time
	channel, payload string
	pid              uint32
}

// channelListener is what the panel uses of pgmo.Listener.
type channelListener interface {
	Listen(ctx context.Context, channels ...string) error
	Unlisten(ctx context.Context, channels ...string) error
	Done() <-chan struct{}
	Err() error
	Close()
}

// NotificationsPanel shows the notifications of one database's channels.
type NotificationsPanel struct {
	*containers.GridDetailView

	app    *App
	conn   *db.ServerConn
	dbName string

	// open opens the session (pgmo's Server.OpenListener; tests replace it).
	open func(ctx context.Context, handler pgmo.NotificationHandler) (channelListener, error)

	// listener is the session, nil before the first channel and once it is
	// lost; channels are those chosen, which a lost session leaves for
	// Reconnect.
	listener channelListener
	channels []string
	lostWhy  string // why the session ended by itself, "" while it has not

	// change is the LISTEN, UNLISTEN or connection being made.
	change latest
	busy   bool

	// items is everything kept, newest first; shown what the filter leaves.
	items, shown []*notification
	dropped      int
	filter       *widgets.InputField

	inbox  notifyInbox
	held   bool // a mouse button is down on the panel
	closed bool
}

// NewNotificationsPanel creates the panel. No session is opened until a
// channel is chosen.
func NewNotificationsPanel(app *App, sc *db.ServerConn, dbName string) *NotificationsPanel {
	p := new(NotificationsPanel{
		GridDetailView: newViewerPanel(app, "─── Selected notification ─── "+layout.ResizeHint, 0.6),
		app:            app, conn: sc, dbName: dbName,
		filter: widgets.NewInputField(logFilterLabel, logFilterWidth, false),
	})
	p.open = func(ctx context.Context, handler pgmo.NotificationHandler) (channelListener, error) {
		l, err := sc.Server.OpenListener(ctx, dbName, handler)
		if err != nil {
			return nil, err // not a non-nil interface over a nil pointer
		}
		return l, nil
	}
	p.Field = p.filter
	p.ReserveField = true
	p.OnFieldMenu = func(field *widgets.InputField, x, y int) {
		p.app.showClipboardMenu(field, x, y)
		p.app.contextMenu.MarkContext()
	}
	p.Details.Empty = "Nothing selected"
	p.Details.Key = func() any {
		if n := p.selected(); n != nil {
			return n
		}
		return nil
	}
	p.Details.Lines = func(width int) []string { return p.detailLines(p.selected(), width) }
	p.Grid.SetFillLastColumn(true)
	p.Grid.OnShowValue = p.showValue
	p.buildTools()
	p.applyFilter()
	return p
}

// Title returns the panel's tab title (Panel interface).
func (p *NotificationsPanel) Title() string { return "Notifications — " + p.dbName }

// SetActive marks this panel focused (Activatable interface). Losing the focus
// ends the gesture, whose release may go elsewhere.
func (p *NotificationsPanel) SetActive(v bool) {
	p.Focus(v)
	if !v {
		p.held = false
		p.receive()
	}
}

// Close ends the session (layout.Disposable), off the UI goroutine: it says
// goodbye to the server.
func (p *NotificationsPanel) Close() {
	p.closed = true
	p.CancelMouseDrag()
	p.change.Abandon()
	p.endSession()
}

func (p *NotificationsPanel) endSession() {
	if l := p.listener; l != nil {
		p.listener = nil
		p.app.safego("closing the notifications session", l.Close)
	}
}

// Draw renders the panel (Panel interface).
func (p *NotificationsPanel) Draw(s tcell.Screen) {
	p.DrawContent(s)
	p.DrawOverlay(s)
}

func (p *NotificationsPanel) DrawContent(s tcell.Screen) {
	p.refreshToolLabels()
	p.GridDetailView.DrawContent(s)
}

func (p *NotificationsPanel) setStatus(s string) { p.Grid.SetStatus(s) }

// listen adds channels, opening the session for the first; none listens again
// to the ones chosen before the session was lost.
func (p *NotificationsPanel) listen(added []string) {
	want := slices.Clone(p.channels)
	for _, ch := range added {
		if !slices.Contains(want, ch) {
			want = append(want, ch)
		}
	}
	l := p.listener
	what := "Listening..."
	if l == nil {
		what = "Connecting..."
	}
	p.run(what, func(ctx context.Context) (channelListener, error) {
		if l != nil {
			return l, l.Listen(ctx, want...)
		}
		opened, err := p.open(ctx, func(n *pgconn.Notification) { p.arrived(n) })
		if err != nil {
			return nil, err
		}
		if err := opened.Listen(ctx, want...); err != nil {
			opened.Close()
			return nil, err
		}
		return opened, nil
	}, func() { p.channels = want })
}

// unlisten drops channels, and the session with the last of them.
func (p *NotificationsPanel) unlisten(dropped []string) {
	want := slices.DeleteFunc(slices.Clone(p.channels), func(ch string) bool { return slices.Contains(dropped, ch) })
	l := p.listener
	if l == nil || len(want) == 0 {
		if p.channels = want; len(want) == 0 {
			p.lostWhy = ""
		}
		p.endSession()
		p.setStatus(p.summary())
		return
	}
	p.run("Stopping...", func(ctx context.Context) (channelListener, error) {
		return l, l.Unlisten(ctx, dropped...)
	}, func() { p.channels = want })
}

// run makes one change to the session in the background; done records it. The
// toolbar's channel commands are withheld meanwhile, so none supersedes it.
func (p *NotificationsPanel) run(what string, change func(context.Context) (channelListener, error), done func()) {
	if !p.app.requireConn(p.conn) {
		return
	}
	ctx, seq := p.change.BeginTimeout(p.conn.Server.Context(), notifyTimeout)
	p.busy = true
	p.setStatus(what)
	p.app.safegoRepair("changing the channels listened to", func() {
		if p.change.Done(seq) {
			p.busy = false
			p.setStatus("Stopped unexpectedly — see the log for details")
		}
	}, func() {
		l, err := change(ctx)
		p.app.postAndWake(func() {
			if !p.change.Done(seq) { // the panel was closed
				if err == nil && l != p.listener {
					p.app.safego("closing the notifications session", l.Close)
				}
				return
			}
			p.busy = false
			if err != nil {
				p.setStatus(displayError(err).Error())
				return
			}
			if p.listener != l {
				p.listener = l
				p.watch(l)
			}
			p.lostWhy = ""
			done()
			p.setStatus(p.summary())
		})
	})
}

// watch reports l's end, unless the panel ended it.
func (p *NotificationsPanel) watch(l channelListener) {
	p.app.safego("watching the notifications session", func() {
		<-l.Done()
		p.app.postAndWake(func() {
			if p.closed || p.listener != l {
				return
			}
			p.listener = nil
			if err := l.Err(); err == nil {
				p.lostWhy = "Not listening: the server was disconnected"
			} else {
				p.lostWhy = fmt.Sprintf("Not listening since %s, what is sent is missed; Reconnect (F5): %v", time.Now().Format(time.TimeOnly), displayError(err))
			}
			if !p.busy {
				p.setStatus(p.summary())
			}
		})
	})
}

// arrived takes a notification on the session's goroutine, which must not
// wait, and has the UI goroutine collect it shortly.
func (p *NotificationsPanel) arrived(n *pgconn.Notification) {
	if p.inbox.put(&notification{at: time.Now(), channel: n.Channel, payload: n.Payload, pid: n.PID}) {
		time.AfterFunc(notifyDelay, func() { p.app.postAndWake(p.receive) })
	}
}

// receive puts what arrived on screen, or leaves it waiting during a mouse
// gesture or under the grid's popup, which new rows would end: the event that
// ends them calls again (gossms 91a6135).
func (p *NotificationsPanel) receive() {
	if p.closed || p.held || p.OverlayActive() {
		return
	}
	got, lost := p.inbox.take()
	if len(got) == 0 {
		return
	}
	slices.Reverse(got)
	p.items = append(got, p.items...)
	p.dropped += lost
	if n := len(p.items) - notifyKeep; n > 0 {
		clear(p.items[notifyKeep:])
		p.items = p.items[:notifyKeep]
		p.dropped += n
	}
	p.refreshShown()
}

// clearAll forgets what arrived.
func (p *NotificationsPanel) clearAll() {
	p.inbox.take()
	p.items, p.dropped = nil, 0
	p.applyFilter()
}

// channelNames reads the channels typed: identifiers separated by commas, as
// LISTEN takes them.
func channelNames(s string) ([]string, error) {
	names, err := pgsql.SplitIdentifiers(s, ',')
	if err != nil {
		return nil, errors.New(`separate channels with commas; quote one with capitals: a, "B"`)
	}
	for _, n := range names {
		if n == "" {
			return nil, errors.New("a channel name cannot be empty")
		}
		if len(n) > notifyChannelMax {
			return nil, fmt.Errorf("longer than %d bytes: %s", notifyChannelMax, n)
		}
	}
	return names, nil
}

// promptListen asks for the channels to add.
func (p *NotificationsPanel) promptListen() {
	d := p.app.promptDialog()
	d.ShowPrompt("Listen", "The channels to listen to in database "+p.dbName+`, separated by commas. As in LISTEN, a name `+
		`with capitals needs quotes: pg_notify('Orders', ...) is received by "Orders".`, "Channels:", "", func(v string) {
		names, err := channelNames(v)
		if err != nil || p.closed || p.busy {
			return
		}
		p.listen(names)
	})
	d.Validate = func(v string) error { _, err := channelNames(v); return err }
}

// channelList names channels as LISTEN would.
func channelList(channels []string) string {
	quoted := make([]string, len(channels))
	for i, ch := range channels {
		quoted[i] = pgsql.QuoteIdent(ch)
	}
	return strings.Join(quoted, ", ")
}

// showNotifications runs Tools > Notifications on the selected node's
// database, or the connection's own.
func (a *App) showNotifications() {
	sc, dbName := a.selectedConnTarget()
	if sc == nil {
		a.setStatus(notConnectedMessage)
		return
	}
	a.showNotificationsFor(sc, dbName)
}

// showNotificationsFor opens the Notifications panel of dbName ("": the
// connection's own), asking for its first channels. One panel per
// (connection, database): asking again raises it.
func (a *App) showNotificationsFor(sc *db.ServerConn, dbName string) {
	if !a.requireConn(sc) {
		return
	}
	if dbName == "" {
		dbName = sc.Server.CurrentDatabase()
	}
	idx := a.panels.FindIndex(func(lp layout.Panel) bool {
		p, ok := lp.(*NotificationsPanel)
		return ok && p.conn == sc && p.dbName == dbName
	})
	var opened *NotificationsPanel
	if idx < 0 {
		opened = NewNotificationsPanel(a, sc, dbName)
		idx = a.panels.AddPanel(opened)
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
	if opened != nil {
		opened.promptListen()
	}
}
