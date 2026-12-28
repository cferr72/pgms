package topology

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/radix29/pgmo"
)

const (
	DefaultMaxConcurrent     = 2
	DefaultConnectionTimeout = 8 * time.Second
	DefaultPassTimeout       = 30 * time.Second
)

type Reader interface {
	Info(context.Context) (*pgmo.ServerInfo, error)
	RecoveryStatus(context.Context) (*pgmo.RecoveryStatus, error)
	WALSenders(context.Context) ([]*pgmo.WALSender, error)
	ReplicationSlots(context.Context) ([]*pgmo.ReplicationSlot, error)
	WALReceiver(context.Context) (*pgmo.WALReceiver, error)
	Subscriptions(context.Context, pgmo.ObjectFilter) ([]*pgmo.Subscription, error)
	SubscriptionWorkers(context.Context) ([]*pgmo.SubscriptionWorker, error)
}

// Connection is a snapshot of an already registered, authorized app
// connection. Reader must wrap that open session; Collector never constructs
// a connection or uses Route to dial anything.
type Connection struct {
	ID, Label, Route string
	// Via is the SSH bastion Route is reached through; "" for a direct one.
	Via    string
	Open   bool
	Reader Reader
}
type Config struct {
	MaxConcurrent                  int
	ConnectionTimeout, PassTimeout time.Duration
	Now                            func() time.Time
	// OnPanic is told of a panic recovered while reading one connection, on
	// the goroutine that panicked. The connection counts as failed either way.
	OnPanic func(what string, r any, stack []byte)
}
type Collector struct {
	cfg     Config
	refresh sync.Mutex
}

func NewCollector(cfg Config) *Collector {
	if cfg.MaxConcurrent < 1 {
		cfg.MaxConcurrent = DefaultMaxConcurrent
	}
	if cfg.ConnectionTimeout <= 0 {
		cfg.ConnectionTimeout = DefaultConnectionTimeout
	}
	if cfg.PassTimeout <= 0 {
		cfg.PassTimeout = DefaultPassTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Collector{cfg: cfg}
}

var ErrRefreshInProgress = errors.New("topology refresh already in progress")

// Refresh samples a fixed set of registered connections. Concurrent refresh
// requests are rejected (never queued); each pass has a global deadline and a
// bounded worker pool, with one serial reader per connection.
func (c *Collector) Refresh(ctx context.Context, connections []Connection) (Snapshot, error) {
	if !c.refresh.TryLock() {
		return Snapshot{}, ErrRefreshInProgress
	}
	defer c.refresh.Unlock()
	started := c.cfg.Now()
	passCtx, cancel := context.WithTimeout(ctx, c.cfg.PassTimeout)
	defer cancel()
	snap := Snapshot{StartedAt: started, Nodes: make([]Node, len(connections))}
	jobs := make(chan int)
	results := make(chan connectionResult, len(connections))
	workers := c.cfg.MaxConcurrent
	if workers > len(connections) {
		workers = len(connections)
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				results <- c.collectRecovered(index, passCtx, connections[index])
			}
		}()
	}
	go func() {
		defer close(jobs)
		for i := range connections {
			select {
			case jobs <- i:
			case <-passCtx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(results) }()
	ordered := make([]connectionResult, len(connections))
	for r := range results {
		ordered[r.index] = r
	}
	// Assemble by registration order so snapshots stay deterministic even when
	// server response times differ.
	for i, conn := range connections {
		r := ordered[i]
		if r.node.ID == "" {
			snap.Nodes[i] = failedNode(conn, passCtx.Err(), c.cfg.Now())
			result := snap.Nodes[i].Results[FamilyInfo]
			snap.Errors = append(snap.Errors, ConnectionError{conn.ID, result.State, "collection was not scheduled: " + result.Err})
			continue
		}
		snap.Nodes[i] = r.node
		snap.Errors = append(snap.Errors, r.errors...)
		snap.Senders = append(snap.Senders, r.senders...)
		snap.Receivers = append(snap.Receivers, r.receivers...)
		snap.Subscriptions = append(snap.Subscriptions, r.subscriptions...)
		snap.Slots = append(snap.Slots, r.slots...)
		snap.Workers = append(snap.Workers, r.workers...)
	}
	snap.CompletedAt = c.cfg.Now()
	snap.DeriveRelationships()
	return snap, nil
}

type connectionResult struct {
	index         int
	node          Node
	senders       []SenderObservation
	receivers     []ReceiverObservation
	subscriptions []SubscriptionObservation
	slots         []SlotObservation
	workers       []WorkerObservation
	errors        []ConnectionError
}

// families is every family, in the order they are read.
var families = []Family{FamilyInfo, FamilyRole, FamilySenders, FamilySlots, FamilyReceiver, FamilySubscriptions, FamilyWorkers}

// failureState is the state of a read that ended with err.
func failureState(err error) ResultState {
	switch {
	case errors.Is(err, context.Canceled):
		return ResultCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return ResultTimedOut
	}
	return ResultFailed
}

func failedNode(conn Connection, err error, at time.Time) Node {
	state := failureState(err)
	n := Node{ID: conn.ID, Label: conn.Label, Route: conn.Route, Via: conn.Via, Open: conn.Open, Role: RoleUnknown, Results: map[Family]FamilyResult{}}
	for _, f := range families {
		n.Results[f] = FamilyResult{State: state, Err: errorString(err), CollectedAt: at}
	}
	return n
}
func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// collectRecovered is collectOne with a panic (a driver's, on a value newer
// than it knows) turned into that connection's failure: the caller cannot
// recover it from the worker, and the other connections are still wanted.
func (c *Collector) collectRecovered(index int, passCtx context.Context, conn Connection) (r connectionResult) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		err := fmt.Errorf("internal error: %v", v)
		r = connectionResult{index: index, node: failedNode(conn, err, c.cfg.Now()),
			errors: []ConnectionError{{conn.ID, ResultFailed, err.Error()}}}
		if c.cfg.OnPanic != nil {
			c.cfg.OnPanic("reading the replication topology", v, debug.Stack())
		}
	}()
	return c.collectOne(index, passCtx, conn)
}

func (c *Collector) collectOne(index int, passCtx context.Context, conn Connection) connectionResult {
	at := c.cfg.Now()
	r := connectionResult{index: index, node: Node{ID: conn.ID, Label: conn.Label, Route: conn.Route, Via: conn.Via, Open: conn.Open, Role: RoleUnknown, Results: map[Family]FamilyResult{}}}
	if !conn.Open || conn.Reader == nil {
		for _, f := range families {
			r.node.Results[f] = FamilyResult{State: ResultClosed, CollectedAt: at}
		}
		r.errors = append(r.errors, ConnectionError{conn.ID, ResultClosed, "registered connection is closed or unavailable"})
		return r
	}
	ctx, cancel := context.WithTimeout(passCtx, c.cfg.ConnectionTimeout)
	defer cancel()
	now, reader := c.cfg.Now, conn.Reader
	// read records what one family's read came to: its state, and when the
	// server sampled it if it says. Nothing is read once the time is up.
	read := func(f Family, sample func() (ResultState, time.Time, error)) {
		state, sampled, err := ResultFailed, time.Time{}, ctx.Err()
		if err == nil {
			state, sampled, err = sample()
		}
		if err != nil {
			state = failureState(err)
			r.node.Results[f] = FamilyResult{State: state, Err: err.Error(), CollectedAt: now()}
			r.errors = append(r.errors, ConnectionError{conn.ID, state, fmt.Sprintf("%s: %v", f, err)})
			return
		}
		r.node.Results[f] = FamilyResult{State: state, SampledAt: sampled, CollectedAt: now()}
	}
	read(FamilyInfo, func() (ResultState, time.Time, error) {
		info, err := reader.Info(ctx)
		if err != nil {
			return "", time.Time{}, err
		}
		if info == nil {
			return "", time.Time{}, errors.New("nil server info")
		}
		r.node.Version = info.VersionString
		r.node.ServerStart = info.StartTime
		return ResultObserved, info.ReadTime, nil
	})
	read(FamilyRole, func() (ResultState, time.Time, error) {
		role, err := reader.RecoveryStatus(ctx)
		if err != nil {
			return "", time.Time{}, err
		}
		if role == nil {
			return "", time.Time{}, errors.New("nil recovery status")
		}
		r.node.Role = RolePrimary
		if role.InRecovery {
			r.node.Role = RoleStandby
		}
		r.node.RoleSampledAt = role.SampledAt
		return ResultObserved, role.SampledAt, nil
	})
	read(FamilySenders, func() (ResultState, time.Time, error) {
		visible := false
		state, err := readRows(ctx, reader.WALSenders, func(row *pgmo.WALSender) {
			visible = visible || !row.DetailsHidden
			r.senders = append(r.senders, SenderObservation{ObserverID: conn.ID, SampledAt: sampledAt(row.SampledAt, now), CollectedAt: now(), PID: row.PID, BackendStart: row.BackendStart, ApplicationName: row.ApplicationName, ClientAddr: row.ClientAddr, ClientHostname: row.ClientHostname, ClientPort: row.ClientPort, State: row.State, SyncState: row.SyncState, SlotName: row.SlotName, DetailsHidden: row.DetailsHidden})
		})
		if state == ResultObserved && !visible {
			state = ResultHidden
		}
		return state, time.Time{}, err
	})
	read(FamilySlots, func() (ResultState, time.Time, error) {
		state, err := readRows(ctx, reader.ReplicationSlots, func(row *pgmo.ReplicationSlot) {
			r.slots = append(r.slots, SlotObservation{ObserverID: conn.ID, CollectedAt: now(), Name: row.Name, Type: row.Type, Database: row.Database, Active: row.Active, ActivePID: row.ActivePID})
		})
		return state, time.Time{}, err
	})
	// Slot type is joined locally after both independent calls. The row reads
	// remain separate and their sample race is represented in provenance.
	types := map[string]string{}
	for _, slot := range r.slots {
		types[slot.Name] = slot.Type
	}
	for i := range r.senders {
		if r.senders[i].SlotType == "" {
			r.senders[i].SlotType = types[r.senders[i].SlotName]
		}
	}
	read(FamilyReceiver, func() (ResultState, time.Time, error) {
		row, err := reader.WALReceiver(ctx)
		if err != nil || row == nil {
			return ResultNoRows, time.Time{}, err
		}
		sampled := sampledAt(row.SampledAt, now)
		r.receivers = append(r.receivers, ReceiverObservation{ObserverID: conn.ID, SampledAt: sampled, CollectedAt: now(), PID: row.PID, Status: row.Status, SenderHost: row.SenderHost, SenderPort: row.SenderPort, SlotName: row.SlotName, ReceiveTimeline: row.ReceiveStartTimeline, ReceivedTimeline: row.ReceivedTimeline, DetailsHidden: row.DetailsHidden})
		if row.DetailsHidden {
			return ResultHidden, sampled, nil
		}
		return ResultObserved, sampled, nil
	})
	read(FamilySubscriptions, func() (ResultState, time.Time, error) {
		all := func(ctx context.Context) ([]*pgmo.Subscription, error) {
			// A standby holds its primary's rows of pg_subscription, and applies
			// none of them.
			if r.node.Role == RoleStandby {
				return nil, nil
			}
			return reader.Subscriptions(ctx, pgmo.ObjectFilter{})
		}
		state, err := readRows(ctx, all, func(row *pgmo.Subscription) {
			r.subscriptions = append(r.subscriptions, SubscriptionObservation{ObserverID: conn.ID, SampledAt: now(), CollectedAt: now(), Database: row.Database, Name: row.Name, SlotName: row.SlotName, Enabled: row.Enabled, Publications: append([]string(nil), row.Publications...), DetailsHidden: row.ConnInfoHidden})
		})
		return state, time.Time{}, err
	})
	read(FamilyWorkers, func() (ResultState, time.Time, error) {
		state, err := readRows(ctx, reader.SubscriptionWorkers, func(row *pgmo.SubscriptionWorker) {
			r.workers = append(r.workers, WorkerObservation{ObserverID: conn.ID, SampledAt: row.SampledAt, CollectedAt: now(), Database: row.Database, Subscription: row.Subscription, Type: row.WorkerType, PID: row.PID})
		})
		return state, time.Time{}, err
	})
	return r
}

// readRows reads a family that is a list, handing each row to add.
func readRows[T any](ctx context.Context, read func(context.Context) ([]*T, error), add func(*T)) (ResultState, error) {
	rows, err := read(ctx)
	if err != nil {
		return "", err
	}
	for _, row := range rows {
		if row != nil {
			add(row)
		}
	}
	if len(rows) == 0 {
		return ResultNoRows, nil
	}
	return ResultObserved, nil
}

// sampledAt is when the server sampled a row, or now when it does not say.
func sampledAt(at time.Time, now func() time.Time) time.Time {
	if at.IsZero() {
		return now()
	}
	return at
}

// pgmo.Server is the only production reader used by the application adapter.
// Callers pass the Server from an already open, explicitly registered
// ServerConn; this package has no Connect or dial path.
var _ Reader = (*pgmo.Server)(nil)
