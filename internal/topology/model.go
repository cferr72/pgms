// Package topology collects read-only replication observations from explicitly
// registered server connections. It never dials endpoints reported by servers.
package topology

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Family string

const (
	FamilyInfo          Family = "server_info"
	FamilyRole          Family = "role"
	FamilySenders       Family = "senders"
	FamilySlots         Family = "slots"
	FamilyReceiver      Family = "receiver"
	FamilySubscriptions Family = "subscriptions"
	FamilyWorkers       Family = "workers"
)

type ResultState string

const (
	ResultObserved    ResultState = "observed"
	ResultNoRows      ResultState = "no_rows"
	ResultHidden      ResultState = "hidden"
	ResultUnsupported ResultState = "unsupported"
	ResultFailed      ResultState = "failed"
	ResultTimedOut    ResultState = "timed_out"
	ResultCanceled    ResultState = "canceled"
	ResultNotSampled  ResultState = "not_sampled"
	ResultClosed      ResultState = "connection_closed"
)

type Role string

const (
	RolePrimary Role = "primary"
	RoleStandby Role = "standby"
	RoleUnknown Role = "unknown"
)

type LinkKind string

const (
	Physical    LinkKind = "physical"
	Logical     LinkKind = "logical"
	UnknownLink LinkKind = "unknown"
)

type Confidence string

const (
	Confirmed Confidence = "confirmed_observation"
	Inferred  Confidence = "inferred_match"
	Unknown   Confidence = "unknown"
	Stale     Confidence = "stale_last_seen"
)

type LinkState string

const (
	LinkCurrent    LinkState = "current"
	LinkStale      LinkState = "stale"
	LinkUnresolved LinkState = "unresolved"
)

type FamilyResult struct {
	State       ResultState
	Err         string
	SampledAt   time.Time
	CollectedAt time.Time
}
type Node struct {
	ID            string // registration identity only; never derived from endpoint or server metadata
	Label         string
	Route         string
	Via           string // the SSH bastion Route is reached through; "" for a direct connection
	Open          bool
	Role          Role
	RoleSampledAt time.Time
	ServerStart   time.Time
	Version       string
	Timeline      int
	Results       map[Family]FamilyResult
}
type SenderObservation struct {
	ObserverID                                  string
	SampledAt, CollectedAt                      time.Time
	PID                                         int
	BackendStart                                time.Time
	ApplicationName, ClientAddr, ClientHostname string
	ClientPort                                  int
	State, SyncState, SlotName, SlotType        string
	DetailsHidden                               bool
}
type ReceiverObservation struct {
	ObserverID                                    string
	SampledAt, CollectedAt                        time.Time
	PID                                           int
	Status, SenderHost, SlotName                  string
	SenderPort, ReceiveTimeline, ReceivedTimeline int
	DetailsHidden                                 bool
}
type SubscriptionObservation struct {
	ObserverID               string
	SampledAt, CollectedAt   time.Time
	Database, Name, SlotName string
	Enabled                  bool
	Publications             []string
	DetailsHidden            bool
}
type SlotObservation struct {
	ObserverID             string
	SampledAt, CollectedAt time.Time
	Name, Type, Database   string
	Active                 bool
	ActivePID              int
}
type WorkerObservation struct {
	ObserverID                   string
	SampledAt, CollectedAt       time.Time
	Database, Subscription, Type string
	PID                          int
}
type Endpoint struct {
	Host string
	Port int
}
type Relationship struct {
	ID                  string
	FromID, ToID        string
	Kind                LinkKind
	Confidence          Confidence
	State               LinkState
	Evidence            []string
	Candidates          []string
	FirstSeen, LastSeen time.Time
	StaleAt             time.Time
	Sender              *SenderObservation
	Receiver            *ReceiverObservation
	Subscription        *SubscriptionObservation
}
type Snapshot struct {
	StartedAt, CompletedAt time.Time
	Nodes                  []Node
	Senders                []SenderObservation
	Receivers              []ReceiverObservation
	Subscriptions          []SubscriptionObservation
	Slots                  []SlotObservation
	Workers                []WorkerObservation
	Relationships          []Relationship
	Errors                 []ConnectionError
}
type ConnectionError struct {
	ConnectionID string
	State        ResultState
	Message      string
}

// CanonicalEndpoint normalizes a reported TCP route for display/correlation
// evidence only. It is explicitly not a node identity.
func CanonicalEndpoint(host string, port int) Endpoint {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
	}
	return Endpoint{Host: host, Port: port}
}
func (e Endpoint) String() string {
	if e.Port == 0 {
		return e.Host
	}
	return net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
}

func peerID(obs SenderObservation) string {
	return fmt.Sprintf("unknown:%s:sender:%d:%d", obs.ObserverID, obs.PID, obs.BackendStart.UnixNano())
}
func receiverPeerID(obs ReceiverObservation) string {
	return fmt.Sprintf("unknown:%s:receiver:%d:%s", obs.ObserverID, obs.PID, CanonicalEndpoint(obs.SenderHost, obs.SenderPort).String())
}

// DeriveRelationships emits confirmed server-reported links to observation-
// scoped unknown peers. Registered route/application labels are intentionally
// never used to merge identities in C5A.
func (s *Snapshot) DeriveRelationships() {
	seen := map[string]bool{}
	links := make([]Relationship, 0, len(s.Senders)+len(s.Receivers)+len(s.Subscriptions))
	for i := range s.Senders {
		o := s.Senders[i]
		kind := Physical
		if o.SlotType == "logical" {
			kind = Logical
		} else if o.SlotType != "physical" {
			kind = UnknownLink
		}
		evidence := []string{"server reported direct WAL sender session"}
		if o.SlotName != "" {
			evidence = append(evidence, "sender slot: "+o.SlotName)
		}
		if o.SlotType != "" {
			evidence = append(evidence, "slot type: "+o.SlotType)
		}
		if o.ApplicationName != "" {
			evidence = append(evidence, "application_name: "+o.ApplicationName)
		}
		id := fmt.Sprintf("%s/%s/%d/%d", o.ObserverID, kind, o.PID, o.BackendStart.UnixNano())
		if seen[id] {
			continue
		}
		seen[id] = true
		links = append(links, Relationship{ID: id, FromID: o.ObserverID, ToID: peerID(o), Kind: kind, Confidence: Confirmed, State: LinkUnresolved, Evidence: evidence, FirstSeen: o.SampledAt, LastSeen: o.SampledAt, Sender: &o})
	}
	for i := range s.Receivers {
		o := s.Receivers[i]
		id := fmt.Sprintf("%s/receiver/%d/%s", o.ObserverID, o.PID, CanonicalEndpoint(o.SenderHost, o.SenderPort).String())
		if seen[id] {
			continue
		}
		seen[id] = true
		links = append(links, Relationship{ID: id, FromID: receiverPeerID(o), ToID: o.ObserverID, Kind: Physical, Confidence: Confirmed, State: LinkUnresolved, Evidence: []string{"server reported local WAL receiver", "reported upstream endpoint: " + CanonicalEndpoint(o.SenderHost, o.SenderPort).String()}, FirstSeen: o.SampledAt, LastSeen: o.SampledAt, Receiver: &o})
	}
	for i := range s.Subscriptions {
		o := s.Subscriptions[i]
		id := fmt.Sprintf("%s/subscription/%s/%s", o.ObserverID, o.Database, o.Name)
		if seen[id] {
			continue
		}
		seen[id] = true
		evidence := []string{"server reported local logical subscription intent"}
		if o.SlotName != "" {
			evidence = append(evidence, "configured publisher slot: "+o.SlotName)
		}
		links = append(links, Relationship{ID: id, FromID: o.ObserverID, ToID: "unknown:" + id, Kind: Logical, Confidence: Confirmed, State: LinkUnresolved, Evidence: evidence, FirstSeen: o.SampledAt, LastSeen: o.SampledAt, Subscription: &o})
	}
	// Resolve only exact, unique route and slot matches; these remain inferred.
	for i := range links {
		e := &links[i]
		if e.Sender != nil && e.Kind == Physical && e.Sender.SlotName != "" {
			matches := matchingReceivers(s.Receivers, e.Sender.SlotName)
			senders := matchingPhysicalSenders(s.Senders, e.Sender.SlotName)
			if len(matches) == 1 && len(senders) == 1 && matches[0] != e.FromID {
				e.ToID = matches[0]
				e.Confidence = Inferred
				e.State = LinkCurrent
				e.Evidence = append(e.Evidence, "sender slot matches one registered streaming receiver; peer identity inferred from slot metadata")
			} else if len(matches) > 1 || len(senders) > 1 {
				e.Candidates = matches
				e.Evidence = append(e.Evidence, "sender slot matches multiple registered receivers; peer remains ambiguous")
			}
		}
		if e.Receiver != nil {
			if e.Receiver.Status == "streaming" && e.Receiver.SlotName != "" {
				matches := matchingPhysicalSenders(s.Senders, e.Receiver.SlotName)
				receivers := matchingReceivers(s.Receivers, e.Receiver.SlotName)
				if len(matches) == 1 && len(receivers) == 1 && matches[0] != e.ToID {
					e.FromID = matches[0]
					e.Confidence = Inferred
					e.State = LinkCurrent
					e.Evidence = append(e.Evidence, "receiver slot matches one registered physical sender; peer identity inferred from slot metadata")
				} else if len(matches) > 1 || len(receivers) > 1 {
					e.Candidates = matches
					if len(receivers) > 1 {
						e.Candidates = receivers
					}
					e.Evidence = append(e.Evidence, "receiver slot matches multiple registered physical senders; peer remains ambiguous")
				}
			}
			matches, elsewhere := matchingRoutes(s.Nodes, e.ToID, CanonicalEndpoint(e.Receiver.SenderHost, e.Receiver.SenderPort))
			if len(matches) == 1 && matches[0] != e.ToID && strings.HasPrefix(e.FromID, "unknown:") {
				e.FromID = matches[0]
				e.Confidence = Inferred
				e.State = LinkCurrent
				e.Evidence = append(e.Evidence, "reported upstream route exactly matches registered route; server identity unverified")
			} else if len(matches) > 1 && strings.HasPrefix(e.FromID, "unknown:") {
				e.Candidates = matches
				e.Evidence = append(e.Evidence, "reported upstream route matches multiple registered routes; peer remains unidentified")
			} else if len(matches) == 0 && len(elsewhere) > 0 && len(e.Candidates) == 0 && strings.HasPrefix(e.FromID, "unknown:") {
				e.Candidates = elsewhere
				e.Evidence = append(e.Evidence, "reported upstream route matches only routes registered through another SSH bastion or none; peer remains unidentified")
			}
		}
		if e.Sender != nil && e.Kind == Logical && e.Sender.SlotName != "" {
			matches := matchingSubscriptions(s.Subscriptions, e.Sender.SlotName, e.FromID)
			publishers := matchingLogicalSenders(s.Senders, e.Sender.SlotName)
			if len(matches) == 1 && len(publishers) == 1 {
				e.ToID = matches[0]
				e.Confidence = Inferred
				e.State = LinkCurrent
				e.Evidence = append(e.Evidence, "sender slot matches one registered subscription; subscriber identity unverified")
			} else if len(matches) > 1 || len(publishers) > 1 {
				e.Candidates = matches
				if len(publishers) > 1 {
					e.Candidates = publishers
				}
				e.Evidence = append(e.Evidence, "logical slot is ambiguous across registered publishers or subscriptions")
			}
		}
	}
	s.Relationships = coalescePhysicalObservations(links)
}
func coalescePhysicalObservations(links []Relationship) []Relationship {
	out := make([]Relationship, 0, len(links))
	byID := make(map[string]int, len(links))
	for _, link := range links {
		slot := ""
		if link.Sender != nil && link.Sender.SlotType == "physical" {
			slot = link.Sender.SlotName
		} else if link.Receiver != nil && link.Receiver.Status == "streaming" {
			slot = link.Receiver.SlotName
		}
		if link.Kind == Physical && link.Confidence == Inferred && slot != "" {
			key := link.FromID + "\x00" + link.ToID + "\x00" + slot
			if index, ok := byID[key]; ok {
				prior := &out[index]
				if prior.Sender != nil && prior.Receiver == nil && link.Receiver != nil && link.Receiver.Status == "streaming" && link.Receiver.SlotName == slot {
					prior.Receiver = link.Receiver
					prior.Evidence = append(prior.Evidence, link.Evidence...)
					if link.FirstSeen.Before(prior.FirstSeen) {
						prior.FirstSeen = link.FirstSeen
					}
					if link.LastSeen.After(prior.LastSeen) {
						prior.LastSeen = link.LastSeen
					}
					continue
				}
			}
			byID[key] = len(out)
		}
		out = append(out, link)
	}
	return out
}
func matchingReceivers(receivers []ReceiverObservation, slot string) []string {
	set := map[string]bool{}
	for _, receiver := range receivers {
		if receiver.Status == "streaming" && receiver.SlotName == slot {
			set[receiver.ObserverID] = true
		}
	}
	return sortedKeys(set)
}
func matchingPhysicalSenders(senders []SenderObservation, slot string) []string {
	set := map[string]bool{}
	for _, sender := range senders {
		if sender.SlotName == slot && sender.SlotType == "physical" {
			set[sender.ObserverID] = true
		}
	}
	return sortedKeys(set)
}
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// matchingRoutes is the nodes registered at endpoint, as observer reports it:
// those reached as observer is, and apart, those reached through another SSH
// bastion or none, where one address can be another server.
func matchingRoutes(nodes []Node, observer string, endpoint Endpoint) (same, elsewhere []string) {
	if endpoint.Host == "" || endpoint.Port == 0 {
		return nil, nil
	}
	via := ""
	for _, n := range nodes {
		if n.ID == observer {
			via = n.Via
		}
	}
	for _, n := range nodes {
		host, port, err := net.SplitHostPort(strings.TrimSpace(n.Route))
		if err != nil {
			continue
		}
		p, err := strconv.Atoi(port)
		switch {
		case err != nil || CanonicalEndpoint(host, p) != endpoint:
		case n.Via == via:
			same = append(same, n.ID)
		default:
			elsewhere = append(elsewhere, n.ID)
		}
	}
	sort.Strings(same)
	sort.Strings(elsewhere)
	return same, elsewhere
}

// RouteText is the node's Route with its SSH bastion: "db1:5432 via bastion".
func (n Node) RouteText() string {
	route := strings.TrimSpace(n.Route)
	if route != "" && n.Via != "" {
		route += " via " + n.Via
	}
	return route
}
func matchingLogicalSenders(senders []SenderObservation, slot string) []string {
	set := map[string]bool{}
	for _, sender := range senders {
		if sender.SlotName == slot && sender.SlotType == "logical" {
			set[sender.ObserverID] = true
		}
	}
	return sortedKeys(set)
}
func matchingSubscriptions(subs []SubscriptionObservation, slot, observer string) []string {
	set := map[string]bool{}
	for _, sub := range subs {
		if sub.Enabled && sub.ObserverID != observer && sub.SlotName == slot {
			set[sub.ObserverID] = true
		}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// maxStaleRelationships bounds session history independently of the number of
// refreshes. All current and unresolved observations are retained.
const maxStaleRelationships = 4096

// MarkUnobservedAsStale retains previously seen relationships when they are
// absent from the new sample. A successful empty read means the prior session
// was not seen, not that a named remote node is known to have disconnected.
//
// A session the new sample reports under another ID is not absent: a receiver's
// link joins its sender's once both are read, and a sender's kind follows its
// slot's type.
func MarkUnobservedAsStale(previous, current Snapshot) Snapshot {
	currentIDs := make(map[string]bool, len(current.Relationships))
	for _, r := range current.Relationships {
		currentIDs[r.ID] = true
	}
	sessions := make(map[string]bool, len(current.Senders)+len(current.Receivers))
	for _, o := range current.Senders {
		sessions[peerID(o)] = true
	}
	for _, o := range current.Receivers {
		sessions[receiverPeerID(o)] = true
	}
	states := map[string]map[Family]ResultState{}
	for _, n := range current.Nodes {
		states[n.ID] = map[Family]ResultState{}
		for f, r := range n.Results {
			states[n.ID][f] = r.State
		}
	}
	stale := make([]Relationship, 0, min(len(previous.Relationships), maxStaleRelationships))
	for _, prior := range previous.Relationships {
		old := prior
		if currentIDs[old.ID] {
			continue
		}
		// A link of both ends is its sender's (coalescePhysicalObservations).
		observer, f, session := old.FromID, FamilySenders, ""
		switch {
		case old.Sender != nil:
			session = peerID(*old.Sender)
		case old.Receiver != nil:
			observer, f, session = old.ToID, FamilyReceiver, receiverPeerID(*old.Receiver)
		case old.Subscription != nil:
			f = FamilySubscriptions
		}
		if sessions[session] {
			continue
		}
		state, sampled := states[observer][f]
		if old.State != LinkStale {
			old.Evidence = append([]string(nil), old.Evidence...)
			old.State = LinkStale
			old.Confidence = Stale
			old.StaleAt = current.CompletedAt
			if old.StaleAt.IsZero() {
				old.StaleAt = time.Now()
			}
			if sampled && (state == ResultObserved || state == ResultNoRows) {
				old.Evidence = append(old.Evidence, "session was not reported by the latest successful sample")
			} else if sampled {
				old.Evidence = append(old.Evidence, "latest family sample unavailable: "+string(state))
			} else {
				old.Evidence = append(old.Evidence, "latest family was not sampled")
			}
		}
		stale = append(stale, old)
	}
	if len(stale) > maxStaleRelationships {
		sort.SliceStable(stale, func(i, j int) bool {
			if !stale[i].StaleAt.Equal(stale[j].StaleAt) {
				return stale[i].StaleAt.After(stale[j].StaleAt)
			}
			return stale[i].ID < stale[j].ID
		})
		stale = stale[:maxStaleRelationships]
	}
	current.Relationships = append(current.Relationships, stale...)
	return current
}
