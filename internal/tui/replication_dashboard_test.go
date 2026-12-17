package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
)

// rdTestDashboard is a dashboard with no refresh loop, holding snap and
// laid out at w×h.
func rdTestDashboard(t *testing.T, snap rdSnapshot, w, h int) *ReplicationDashboard {
	t.Helper()
	a := newTestApp()
	d := &ReplicationDashboard{app: a, kick: make(chan struct{}, 1), rateCh: make(chan struct{}, 1)}
	d.sections = [rdSectionCount]*rdSection{
		rdSenders:       {title: "WAL senders", columns: rdSenderColumns},
		rdSlots:         {title: "Replication slots", columns: rdSlotColumns},
		rdSubscriptions: {title: "Subscriptions", columns: rdSubscriptionColumns},
	}
	for _, sec := range d.sections {
		sec.grid = newRDGrid(a)
	}
	d.snap = snap
	d.setRows(d.sections[rdSenders], rdSenderRows(snap.senders))
	d.setRows(d.sections[rdSlots], rdSlotRows(snap.slots))
	d.setRows(d.sections[rdSubscriptions], rdSubscriptionRows(snap.subs))
	d.SetBounds(0, 0, w, h)
	return d
}

// rdTestSnapshot is a primary streaming to one standby through slot
// standby1, with an inactive logical slot and a same-cluster subscription
// whose slot is sub1.
func rdTestSnapshot() rdSnapshot {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	return rdSnapshot{
		recovery: &pgmo.RecoveryStatus{CurrentLSN: 0x3000000, FlushLSN: 0x3000000, SampledAt: at},
		senders: []*pgmo.WALSender{
			{PID: 101, ApplicationName: "standby1", ClientAddr: "10.0.0.2", ClientPort: 5000, State: "streaming",
				SentLSN: 0x3000000, ReplayLSN: 0x2F00000, ReplayLag: 1500 * time.Millisecond,
				WriteLagValid: true, FlushLagValid: true, ReplayLagValid: true, SyncState: "async",
				SlotName: "standby1", CurrentLSN: 0x3000000},
			{PID: 102, ApplicationName: "sub1", ClientPort: -1, State: "streaming", SlotName: "sub1",
				ReplayLSN: 0x3000000, CurrentLSN: 0x3000000},
		},
		slots: []*pgmo.ReplicationSlot{
			{Name: "old", Type: "logical", Database: "app", RestartLSN: 0x1000000, CurrentLSN: 0x3000000,
				WALStatus: "extended", SafeWALSize: -1, InactiveSince: at.Add(-2 * time.Hour), SampledAt: at},
			{Name: "standby1", Type: "physical", Active: true, ActivePID: 101, RestartLSN: 0x2F00000, CurrentLSN: 0x3000000, WALStatus: "reserved"},
			{Name: "sub1", Type: "logical", Database: "app", Active: true, ActivePID: 102, RestartLSN: 0x3000000, CurrentLSN: 0x3000000, WALStatus: "reserved"},
		},
		subs: joinSubscriptions(
			[]*pgmo.SubscriptionWorker{{SubscriptionOID: 7, Subscription: "s1", Database: "copy", WorkerType: "apply", PID: 201,
				ReceivedLSN: 0x3000000, LastMessageReceiptTime: at.Add(-3 * time.Second), SampledAt: at}},
			[]*pgmo.SubscriptionStats{{SubscriptionOID: 7, ApplyErrorCount: 2}},
			[]*pgmo.Subscription{{OID: 7, Name: "s1", Enabled: true, SlotName: "sub1"}}),
		at: at,
	}
}

func TestRDSenderRows(t *testing.T) {
	rows := rdSenderRows(rdTestSnapshot().senders)
	if len(rows) != 2 || len(rows[0]) != len(rdSenderColumns) || len(rows[1]) != len(rdSenderColumns) {
		t.Fatalf("rows = %v", rows)
	}
	want := []string{"101", "standby1", "10.0.0.2:5000", "streaming", "async", "0/3000000", "0/2F00000",
		"1.0 MB", "0s", "0s", "1s", "standby1"}
	if !slices.Equal(rows[0], want) {
		t.Errorf("standby row = %v, want %v", rows[0], want)
	}
	if rows[1][2] != "local socket" {
		t.Errorf("socket client = %q", rows[1][2])
	}
	if got := rows[1][8:11]; !slices.Equal(got, []string{rdUnknown, rdUnknown, rdUnknown}) {
		t.Errorf("invalid sender lag = %v, want three unknown measurements", got)
	}
	// Withheld details are unknown, not zero; the slot is still the server's.
	hidden := rdSenderRows([]*pgmo.WALSender{{PID: 5, DetailsHidden: true, SlotName: "s"}})[0]
	if len(hidden) != len(rdSenderColumns) || hidden[3] != rdUnknown || hidden[7] != rdUnknown || hidden[len(hidden)-1] != "s" {
		t.Errorf("hidden row = %v", hidden)
	}
}

func TestRDSenderLagValidityIndependent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sender pgmo.WALSender
		want   []string
	}{
		{
			name: "valid zero measurements",
			sender: pgmo.WALSender{
				WriteLagValid: true, FlushLagValid: true, ReplayLagValid: true,
			},
			want: []string{"0s", "0s", "0s"},
		},
		{
			name: "invalid positive values remain unknown",
			sender: pgmo.WALSender{
				WriteLag: time.Second, FlushLag: 2 * time.Second, ReplayLag: 3 * time.Second,
			},
			want: []string{rdUnknown, rdUnknown, rdUnknown},
		},
		{
			name: "each measurement keeps independent validity",
			sender: pgmo.WALSender{
				WriteLag: 0, WriteLagValid: true,
				FlushLag:  2 * time.Second,
				ReplayLag: 500 * time.Millisecond, ReplayLagValid: true,
			},
			want: []string{"0s", rdUnknown, "500ms"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := rdSenderRows([]*pgmo.WALSender{&tc.sender})[0]
			if got := row[8:11]; !slices.Equal(got, tc.want) {
				t.Errorf("lag columns = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRDSlotIssues(t *testing.T) {
	snap := rdTestSnapshot()
	rows := rdSlotRows(snap.slots)
	if got := rows[0][len(rows[0])-1]; got != "Inactive for 2h 00m, holding WAL" {
		t.Errorf("inactive slot issues = %q", got)
	}
	if got := rows[0][6]; got != "32.0 MB" {
		t.Errorf("retained = %q", got)
	}
	if got := rows[0][7]; got != "Unlimited" {
		t.Errorf("safe WAL size = %q", got)
	}
	if got := rows[1][len(rows[1])-1]; got != "" {
		t.Errorf("healthy slot issues = %q", got)
	}
	lost := &pgmo.ReplicationSlot{Name: "x", WALStatus: "lost", InvalidationReason: "wal_removed"}
	if got := rdSlotIssues(lost); got != "Invalidated: wal_removed" {
		t.Errorf("lost slot issues = %q", got)
	}
	if !replicationSlotLost(lost) || !strings.Contains(replicationSlotLabel(lost), "lost") {
		t.Errorf("lost slot label = %q", replicationSlotLabel(lost))
	}
}

func TestRDSubscriptionRows(t *testing.T) {
	snap := rdTestSnapshot()
	row := rdSubscriptionRows(snap.subs)[0]
	want := []string{"copy", "s1", "True", "apply", "201", "0/3000000", "", "3s ago", "2", "0", "2 error(s)"}
	if !slices.Equal(row, want) {
		t.Errorf("row = %v, want %v", row, want)
	}
	// A subscription no worker runs for: disabled says why; enabled, it is
	// failing.
	idle := rdSubscription{worker: &pgmo.SubscriptionWorker{SubscriptionOID: 8}, sub: &pgmo.Subscription{Enabled: false}}
	if got := rdSubscriptionIssues(idle); got != "Disabled" {
		t.Errorf("disabled issues = %q", got)
	}
	idle.sub.Enabled = true
	if got := rdSubscriptionIssues(idle); got != "No worker running" {
		t.Errorf("enabled idle issues = %q", got)
	}
}

func TestRDRoleSummary(t *testing.T) {
	got := rdRoleSummary(rdTestSnapshot())
	for _, want := range []string{"Role: Primary", "WAL: 0/3000000", "WAL senders: 2", "Slots: 3 (1 inactive)", "Subscriptions: 1"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary %q lacks %q", got, want)
		}
	}
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	standby := rdSnapshot{
		recovery: &pgmo.RecoveryStatus{InRecovery: true, ReplayLSN: 0x10, ReceiveLSN: 0x20,
			LastReplayTime: at.Add(-5 * time.Second), SampledAt: at, ReplayPauseState: "paused"},
		receiver: &pgmo.WALReceiver{Status: "streaming", SenderHost: "primary", SenderPort: 5432, SlotName: "standby1"},
	}
	got = rdRoleSummary(standby)
	for _, want := range []string{"Role: Standby (replay paused)", "Last replayed txn age: 5s", "Receiver: streaming from primary:5432, slot standby1"} {
		if !strings.Contains(got, want) {
			t.Errorf("standby summary %q lacks %q", got, want)
		}
	}
}

func TestRDRoleSummaryReplayAge(t *testing.T) {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	streaming := &pgmo.WALReceiver{Status: "streaming", SenderHost: "primary", SenderPort: 5432}
	for _, tc := range []struct {
		name     string
		recovery pgmo.RecoveryStatus
		receiver *pgmo.WALReceiver
		want     string
		also     []string
		absent   string
	}{
		{
			name: "idle standby with no WAL backlog",
			recovery: pgmo.RecoveryStatus{InRecovery: true, ReceiveLSN: 0x200, ReplayLSN: 0x200,
				LastReplayTime: at.Add(-time.Hour), SampledAt: at},
			receiver: streaming,
			want:     "Last replayed txn age: 1h 00m",
			also:     []string{"Replayed: 0/200", "Received: 0/200"},
		},
		{
			name: "active standby",
			recovery: pgmo.RecoveryStatus{InRecovery: true, ReceiveLSN: 0x300, ReplayLSN: 0x300,
				LastReplayTime: at.Add(-2 * time.Second), SampledAt: at},
			receiver: streaming,
			want:     "Last replayed txn age: 2s",
		},
		{
			name: "paused standby with received WAL backlog",
			recovery: pgmo.RecoveryStatus{InRecovery: true, ReceiveLSN: 0x400, ReplayLSN: 0x300,
				LastReplayTime: at.Add(-25 * time.Second), SampledAt: at, ReplayPauseState: "paused"},
			receiver: streaming,
			want:     "Last replayed txn age: 25s",
			also:     []string{"Role: Standby (replay paused)", "Replayed: 0/300", "Received: 0/400"},
		},
		{
			name: "disconnected standby",
			recovery: pgmo.RecoveryStatus{InRecovery: true, ReceiveLSN: 0x300, ReplayLSN: 0x300,
				LastReplayTime: at.Add(-time.Minute), SampledAt: at},
			want: "Last replayed txn age: 1m 00s",
			also: []string{"Receiver: not running"},
		},
		{
			name:     "promoted standby",
			recovery: pgmo.RecoveryStatus{CurrentLSN: 0x400, LastReplayTime: at.Add(-time.Minute), SampledAt: at},
			want:     "Role: Primary",
			absent:   "Last replayed txn age:",
		},
		{
			name:     "unavailable replay timestamp",
			recovery: pgmo.RecoveryStatus{InRecovery: true, ReceiveLSN: 0x300, ReplayLSN: 0x300, SampledAt: at},
			want:     "Last replayed txn age: —",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := rdRoleSummary(rdSnapshot{recovery: &tc.recovery, receiver: tc.receiver})
			if !strings.Contains(got, tc.want) {
				t.Errorf("summary %q lacks %q", got, tc.want)
			}
			for _, want := range tc.also {
				if !strings.Contains(got, want) {
					t.Errorf("summary %q lacks %q", got, want)
				}
			}
			if tc.absent != "" && strings.Contains(got, tc.absent) {
				t.Errorf("summary %q unexpectedly contains %q", got, tc.absent)
			}
		})
	}
}

func TestRDNoteReplicationEmptyState(t *testing.T) {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	standalone := rdSnapshot{
		recovery: &pgmo.RecoveryStatus{SampledAt: at},
	}
	streaming := rdSnapshot{
		recovery: &pgmo.RecoveryStatus{InRecovery: true, SampledAt: at},
		receiver: &pgmo.WALReceiver{Status: "streaming", SenderHost: "primary", SenderPort: 5432},
	}
	disconnected := rdSnapshot{
		recovery: &pgmo.RecoveryStatus{InRecovery: true, SampledAt: at},
	}
	cascading := rdSnapshot{
		recovery: &pgmo.RecoveryStatus{InRecovery: true, SampledAt: at},
		receiver: &pgmo.WALReceiver{Status: "streaming", SenderHost: "async-standby", SenderPort: 5432},
	}
	restricted := rdSnapshot{
		recovery: &pgmo.RecoveryStatus{InRecovery: true, SampledAt: at},
		receiver: &pgmo.WALReceiver{DetailsHidden: true},
	}
	primaryWithSender := rdSnapshot{
		recovery: &pgmo.RecoveryStatus{SampledAt: at},
		senders:  []*pgmo.WALSender{{PID: 101, State: "streaming"}},
	}

	for _, tc := range []struct {
		name string
		snap rdSnapshot
		want string
	}{
		{name: "standalone primary", snap: standalone, want: "Nothing replicates from or to this server: no WAL sender, slot or subscription."},
		{name: "streaming standby", snap: streaming, want: "Enter on a sender or a subscription goes to its slot; on a slot, to the sender using it."},
		{name: "disconnected standby", snap: disconnected, want: "Nothing replicates from or to this server: no WAL sender, slot or subscription."},
		{name: "cascading standby", snap: cascading, want: "Enter on a sender or a subscription goes to its slot; on a slot, to the sender using it."},
		{name: "restricted role receiver", snap: restricted, want: "The server shows WAL sender and receiver details only to roles with pg_read_all_stats."},
		{name: "primary with WAL sender", snap: primaryWithSender, want: "Enter on a sender or a subscription goes to its slot; on a slot, to the sender using it."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := rdTestDashboard(t, tc.snap, 120, 40)
			if got := d.note(); got != tc.want {
				t.Errorf("note() = %q, want %q", got, tc.want)
			}
		})
	}
}

// rdSplit sizes sections to their rows when they fit, else shares the
// room, and drops the later ones when even their least does not fit.
func TestRDSplit(t *testing.T) {
	for _, c := range []struct {
		avail int
		wants []int
		want  []int
	}{
		{30, []int{4, 5, 4}, []int{4, 5, 18}},
		{20, []int{10, 10, 10}, []int{5, 5, 7}},
		{20, []int{4, 30, 30}, []int{4, 6, 7}},
		{10, []int{4, 4, 4}, []int{4, 4, 0}},
		{3, []int{4, 4, 4}, []int{0, 0, 0}},
	} {
		got := rdSplit(c.avail, c.wants)
		if !slices.Equal(got, c.want) {
			t.Errorf("rdSplit(%d, %v) = %v, want %v", c.avail, c.wants, got, c.want)
		}
		used := 0
		for _, h := range got {
			if h > 0 {
				used += h + 1
			}
		}
		if used > c.avail {
			t.Errorf("rdSplit(%d, %v) uses %d lines", c.avail, c.wants, used)
		}
	}
}

// Enter goes from a sender to its slot, from that slot back to the sender,
// and from a subscription to its slot.
func TestRDDrill(t *testing.T) {
	d := rdTestDashboard(t, rdTestSnapshot(), 120, 40)
	d.focus = rdSenders
	d.sections[rdSenders].grid.SetSelectedRow(1) // sub1's sender
	if !d.HandleKey(key(tcell.KeyEnter)) {
		t.Fatal("Enter on a sender was not handled")
	}
	if d.focus != rdSlots || d.sections[rdSlots].grid.SelectedRow() != 2 {
		t.Fatalf("after Enter: focus %d row %d, want slots row 2", d.focus, d.sections[rdSlots].grid.SelectedRow())
	}
	d.HandleKey(key(tcell.KeyEnter))
	if d.focus != rdSenders || d.sections[rdSenders].grid.SelectedRow() != 1 {
		t.Fatalf("back from the slot: focus %d row %d, want senders row 1", d.focus, d.sections[rdSenders].grid.SelectedRow())
	}
	d.focus = rdSubscriptions
	d.HandleKey(key(tcell.KeyEnter))
	if d.focus != rdSlots || d.sections[rdSlots].grid.SelectedRow() != 2 {
		t.Errorf("from the subscription: focus %d row %d, want slots row 2", d.focus, d.sections[rdSlots].grid.SelectedRow())
	}
	// An inactive slot has no sender: Enter is the grid's.
	d.sections[rdSlots].grid.SetSelectedRow(0)
	if d.drill() {
		t.Error("an inactive slot drilled")
	}
}

// Tab walks the sections and leaves after the last; Shift+Tab from the
// first leaves too.
func TestRDTab(t *testing.T) {
	d := rdTestDashboard(t, rdTestSnapshot(), 120, 40)
	d.focusTabEntry(false)
	for _, want := range []int{rdSlots, rdSubscriptions} {
		if !d.HandleKey(key(tcell.KeyTab)) || d.focus != want {
			t.Fatalf("Tab: focus %d, want %d", d.focus, want)
		}
	}
	if d.HandleKey(key(tcell.KeyTab)) {
		t.Error("Tab past the last section stayed in the panel")
	}
	if d.focus != rdSenders {
		t.Errorf("after leaving, focus %d, want the first", d.focus)
	}
	if d.HandleKey(key(tcell.KeyBacktab)) {
		t.Error("Shift+Tab before the first section stayed in the panel")
	}
	d.focusTabEntry(true)
	if d.focus != rdSubscriptions {
		t.Errorf("reverse entry: focus %d, want the last", d.focus)
	}
}

// Every replication node offers Show Dashboard; nothing else does.
func TestReplicationMenuItems(t *testing.T) {
	a := newTestApp()
	sc := addTestConn(a, "srv")
	for nt := range nodeTypeCount {
		n := &explorerNode{label: "x", data: nodeData{Type: nt, Name: "x", conn: sc}}
		got := menuLabels(a.replicationMenuItems(n))
		want := []string(nil)
		if replicationDashboardTypes[nt] {
			want = []string{"Show Dashboard"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s offers %v, want %v", nodeTypeName(nt), got, want)
		}
	}
}
