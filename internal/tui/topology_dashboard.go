package tui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

type topologyRegistration struct {
	id, label, route string
	conn             *db.ServerConn
	reader           topology.Reader
	selected         bool
}

type topologyDisplayRow struct {
	kind, label, status string
	logicalRole         string
	replicationStatus   string
	fromLabel, toLabel  string
	fromRole, toRole    string
	candidateLabels     []string
	userName            string
	node                *topology.Node
	relationship        *topology.Relationship
	connectionError     *topology.ConnectionError
	diagnostic          *topologyDiagnostic
	detailLines         []string
}

// topologyReading is one collection pass's outcome, as receive takes it.
type topologyReading struct {
	snapshot topology.Snapshot
	err      error
}

// TopologyDashboard samples only the explicitly selected registered sessions.
// It owns its refresh context but borrows every ServerConn from App.
type TopologyDashboard struct {
	app                                                                 *App
	collector                                                           *topology.Collector
	registrations                                                       []topologyRegistration
	nextRegistrationID                                                  uint64
	knownLabels                                                         map[string]string
	selectedKeys                                                        map[string]bool
	monitorAll                                                          bool
	newRegistrations                                                    int
	grid                                                                *controls.DataGrid
	tree                                                                *controls.TreeView
	graphRoots                                                          []*topologyTreeItem
	graphLayout                                                         *topologyGraphLayout
	graphSelected                                                       string
	semanticView, semanticOrientation, semanticActual, semanticSelected string
	semanticServers                                                     []string
	graphDetail                                                         core.Rect
	graphCanvas                                                         core.Rect
	graphViewport                                                       core.Viewport
	// panes routes focus, keys and mouse to the view on screen
	// (topology_panes.go); deferred is a pass that finished during a gesture
	// or under a popup (receive).
	panes            containers.Panes[topologyZone]
	deferred         *topologyReading
	detailCollapsed  bool
	maximized        bool
	detailHeight     int
	view             int // 0 topology, 1 observations, 2 diagnostics
	diagnosticFilter string
	detailOffset     int
	detailKey        string
	treeItems        map[int]*topologyTreeItem
	treeRows         map[int]topologyDisplayRow
	treeExpanded     map[string]bool
	selectedTree     string
	bounds           core.Rect
	modeSelect       bool
	filterEditing    bool
	filterText       string
	filterBefore     string
	closed           atomic.Bool
	ctx              context.Context
	cancel           context.CancelFunc
	cancelPass       context.CancelFunc
	passID           uint64 // the newest pass; an older one's outcome is dropped
	collecting       bool
	snapshot         topology.Snapshot
	hasSnapshot      bool
	err              error
	rows             []topologyDisplayRow
	stale            bool
}

func NewTopologyDashboard(app *App) *TopologyDashboard {
	ctx, cancel := context.WithCancel(context.Background())
	d := &TopologyDashboard{app: app, collector: newTopologyCollector(app), ctx: ctx, cancel: cancel, modeSelect: true, knownLabels: make(map[string]string), selectedKeys: make(map[string]bool), treeExpanded: make(map[string]bool)}
	d.grid = controls.NewDataGrid()
	d.grid.SetFrameEdges(true, true)
	d.grid.SetAutoAlign(listAutoAlign)
	d.grid.SetCellTooltips(true)
	d.grid.SetStatusStyle(theme.StyleGridStatus)
	d.tree = controls.NewTreeView()
	d.tree.SetConnectedBranches(true)
	d.tree.SetInsetScrollbar(true)
	d.tree.SetTitle("Replication hierarchy")
	d.tree.OnSelect = func(id int) {
		if item := d.treeItems[id]; item != nil {
			d.selectedTree = item.key
			if d.semanticView == "" {
				d.graphSelected = item.key
			}
		}
	}
	d.tree.OnExpand = func(id int) {
		if item := d.treeItems[id]; item != nil {
			d.treeExpanded[item.key] = true
			d.refreshTopologyTree()
		}
	}
	d.tree.OnCollapse = func(id int) {
		if item := d.treeItems[id]; item != nil {
			d.treeExpanded[item.key] = false
			d.refreshTopologyTree()
		}
	}
	d.bindPanes()
	d.refreshRegistrations(nil)
	d.newRegistrations = 0
	d.showSelectionRows()
	return d
}

func newTopologyCollector(app *App) *topology.Collector {
	return topology.NewCollector(topology.Config{OnPanic: app.reportPanic})
}

// topologyRoute is the "host:port" sc resolved to, the port always there:
// topology matches it against the endpoint a standby reports. A connection
// with no known host has its Address, which matches nothing.
func topologyRoute(sc *db.ServerConn) string {
	if sc == nil {
		return ""
	}
	host, port := sc.Endpoint()
	if host = strings.TrimSpace(host); host == "" {
		return sc.Address()
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func topologyRegistrationLabel(sc *db.ServerConn, registeredName string) string {
	if sc == nil {
		return "unknown registration"
	}
	if registeredName = strings.TrimSpace(registeredName); registeredName != "" {
		return registeredName
	}
	if profile := strings.TrimSpace(sc.Opts.Profile); profile != "" {
		return profile
	}
	if name := strings.TrimSpace(sc.Opts.Name); name != "" {
		return name
	}
	return sc.Label()
}

func (d *TopologyDashboard) refreshRegistrations(keep map[*db.ServerConn]bool) {
	previous := map[*db.ServerConn]bool{}
	if keep == nil {
		seenPrevious := make(map[string]int)
		for _, registration := range d.registrations {
			previous[registration.conn] = registration.selected
			baseKey := topologyRegistrationSelectionKey(registration)
			key := fmt.Sprintf("%s#%d", baseKey, seenPrevious[baseKey])
			seenPrevious[baseKey]++
			d.selectedKeys[key] = registration.selected
		}
		keep = previous
	}
	old := make(map[string]topologyRegistration, len(d.registrations))
	sessionIDs := make(map[*db.ServerConn]string, len(d.registrations))
	oldSeen := make(map[string]int)
	for _, registration := range d.registrations {
		baseKey := topologyRegistrationSelectionKey(registration)
		key := fmt.Sprintf("%s#%d", baseKey, oldSeen[baseKey])
		oldSeen[baseKey]++
		old[key] = registration
		sessionIDs[registration.conn] = registration.id
	}
	clear(d.registrations)
	d.registrations = d.registrations[:0]
	d.newRegistrations = 0
	seen := make(map[string]int)
	for _, sc := range d.app.connections {
		if sc == nil {
			continue
		}
		var reader topology.Reader
		if sc.Server != nil {
			reader = sc.Server
		}
		label := topologyRegistrationLabel(sc, d.app.profileOf(sc.Opts))
		baseKey := topologyRegistrationSelectionKey(topologyRegistration{label: label, route: topologyRoute(sc), conn: sc})
		key := fmt.Sprintf("%s#%d", baseKey, seen[baseKey])
		seen[baseKey]++
		previousRegistration, wasRegistered := old[key]
		selected, sameSession := keep[sc]
		if !sameSession {
			if wasRegistered {
				selected = previousRegistration.selected
			} else {
				selected = d.selectedKeys[key]
			}
		}
		if !wasRegistered {
			d.newRegistrations++
		}
		if d.monitorAll {
			selected = sc.IsOpen() && reader != nil
		}
		id := sessionIDs[sc]
		if id == "" {
			d.nextRegistrationID++
			id = fmt.Sprintf("registered:%020d", d.nextRegistrationID)
		}
		registration := topologyRegistration{
			id: id, label: label, route: topologyRoute(sc), conn: sc, reader: reader, selected: selected,
		}
		d.registrations = append(d.registrations, registration)
		d.knownLabels[registration.id] = registration.label
		d.selectedKeys[key] = selected
	}
}

// Selection identity survives a ServerConn replacement on reconnect. The
// occurrence suffix in refreshRegistrations keeps duplicate registrations
// separate and never turns discovered peers into dialable registrations.
func topologyRegistrationSelectionKey(r topologyRegistration) string {
	if r.conn == nil {
		return r.label + "\x00" + r.route
	}
	return strings.Join([]string{r.label, r.route, r.conn.Opts.Database, r.conn.Opts.User}, "\x00")
}

func (d *TopologyDashboard) showSelectionRows() {
	rows := make([][]string, len(d.registrations))
	for i, registration := range d.registrations {
		state := "connected"
		if registration.conn == nil || !registration.conn.IsOpen() || registration.conn.Server == nil {
			state = "disconnected"
		}
		rows[i] = []string{controls.CheckMark(registration.selected), registration.label, state}
	}
	d.grid.SetData([]string{"Use", "Registered server", "Session"}, rows)
	mode := "explicit subset"
	if d.monitorAll {
		mode = "all registered, connected sessions"
	}
	d.grid.SetStatus(fmt.Sprintf("%d selected · %d connected · %d registered · %s · A all · Space toggle · Enter collect",
		d.selectedCount(), d.connectedCount(), len(d.registrations), mode))
	available := d.unselectedConnectedCount()
	if available > 0 {
		d.grid.SetStatus(fmt.Sprintf("%d selected · %d connected · %d registered · %d additional available · %s · A all · Space toggle · Enter collect",
			d.selectedCount(), d.connectedCount(), len(d.registrations), available, mode))
	}
}

func (d *TopologyDashboard) connectedCount() int {
	n := 0
	for _, registration := range d.registrations {
		if registration.conn != nil && registration.conn.IsOpen() && registration.conn.Server != nil {
			n++
		}
	}
	return n
}

func (d *TopologyDashboard) observedNodeCount() int {
	n := 0
	for _, node := range d.snapshot.Nodes {
		if !node.RoleSampledAt.IsZero() {
			n++
		}
	}
	return n
}

func (d *TopologyDashboard) unselectedConnectedCount() int {
	n := 0
	for _, registration := range d.registrations {
		if !registration.selected && registration.conn != nil && registration.conn.IsOpen() && registration.conn.Server != nil {
			n++
		}
	}
	return n
}

func (d *TopologyDashboard) selectedCount() int {
	n := 0
	for _, registration := range d.registrations {
		if registration.selected {
			n++
		}
	}
	return n
}

func (d *TopologyDashboard) toggleSelectedRow() {
	row := d.grid.SelectedRow()
	if row < 0 || row >= len(d.registrations) {
		return
	}
	d.registrations[row].selected = !d.registrations[row].selected
	key := d.registrationSelectionKey(row)
	d.selectedKeys[key] = d.registrations[row].selected
	d.showSelectionRows()
	d.grid.SetSelectedRow(row)
}

func (d *TopologyDashboard) registrationSelectionKey(index int) string {
	if index < 0 || index >= len(d.registrations) {
		return ""
	}
	baseKey := topologyRegistrationSelectionKey(d.registrations[index])
	occurrence := 0
	for i := 0; i < index; i++ {
		if topologyRegistrationSelectionKey(d.registrations[i]) == baseKey {
			occurrence++
		}
	}
	return fmt.Sprintf("%s#%d", baseKey, occurrence)
}

func (d *TopologyDashboard) selectedConnections() []topology.Connection {
	connections := make([]topology.Connection, 0, d.selectedCount())
	for _, registration := range d.registrations {
		if !registration.selected {
			continue
		}
		sc := registration.conn
		reader := registration.reader
		open := sc != nil && sc.IsOpen() && reader != nil
		if !open {
			reader = nil
		}
		connections = append(connections, topology.Connection{
			ID: registration.id, Label: registration.label, Route: registration.route, Open: open, Reader: reader,
		})
	}
	return connections
}

// beginCollection starts a pass over the selected registrations. While one is
// running, only a new choice of servers starts over: that pass is cancelled
// and its outcome dropped.
func (d *TopologyDashboard) beginCollection() {
	if d.closed.Load() || d.collecting && !d.modeSelect {
		return
	}
	if !d.modeSelect {
		d.refreshRegistrations(nil)
	}
	connections := d.selectedConnections()
	if len(connections) == 0 {
		d.err = fmt.Errorf("no registered connections remain selected")
		if d.hasSnapshot {
			d.snapshot = markTopologySnapshotStale(d.snapshot, d.err)
			d.stale = true
			d.refreshTopologyRows()
		}
		d.grid.SetStatus(d.err.Error())
		return
	}
	if d.collecting {
		d.cancelPass()
		d.deferred = nil
		// The cancelled pass holds its collector until its readers return.
		d.collector = newTopologyCollector(d.app)
	}
	chosen := d.modeSelect
	d.modeSelect = false
	d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
	d.collecting = true
	d.err = nil
	if chosen {
		d.refreshTopologyRows() // the grid still lists the servers to choose
	}
	d.grid.SetStatus(fmt.Sprintf("Collecting from %d selected registrations…", len(connections)))
	ctx, cancel := context.WithCancel(d.ctx)
	d.cancelPass = cancel
	d.passID++
	pass, collector := d.passID, d.collector
	finish := func(r topologyReading) {
		if pass == d.passID {
			d.receive(r)
		}
	}
	d.app.safegoRepair("collecting the replication topology", func() {
		finish(topologyReading{err: errors.New("the collection stopped on an internal error")})
	}, func() {
		defer cancel()
		snapshot, err := collector.Refresh(ctx, connections)
		d.app.postAndWake(func() { finish(topologyReading{snapshot, err}) })
	})
}

// receive installs a finished pass, or holds it while a mouse gesture or an
// open popup owns the rows it would replace (gossms 3ae4024): the held motion
// would become a press on the new rows, the popup act on another one. The
// pass counts as collecting until then.
func (d *TopologyDashboard) receive(r topologyReading) {
	if d.closed.Load() || !d.app.panelHosted(d) {
		return
	}
	if d.panes.Held() || d.OverlayActive() {
		d.deferred = &r
		return
	}
	d.deferred = nil
	d.collecting = false
	d.cancelPass = nil
	d.err = r.err
	if err := r.err; err != nil {
		if d.hasSnapshot {
			d.snapshot = markTopologySnapshotStale(d.snapshot, err)
			d.stale = true
		}
		d.refreshTopologyRows()
		switch {
		case d.modeSelect: // the status line is the choice's
		case d.hasSnapshot:
			d.grid.SetStatus("Refresh failed; last sample is stale: " + firstErrorLine(err.Error()))
		default:
			d.grid.SetStatus("Collection failed: " + firstErrorLine(err.Error()))
		}
		return
	}
	snapshot := r.snapshot
	if d.hasSnapshot {
		snapshot = topology.MarkUnobservedAsStale(d.snapshot, snapshot)
	}
	d.snapshot, d.hasSnapshot = snapshot, true
	d.pruneTopologyLabels()
	d.stale = false
	d.refreshTopologyRows()
}

// routed hands an event's outcome back, installing a held pass once the
// gesture and the popup that held it have both ended.
func (d *TopologyDashboard) routed(handled bool) bool {
	if d.deferred != nil {
		d.receive(*d.deferred)
	}
	return handled
}

// Keep historical labels while the corresponding observation is retained.
func (d *TopologyDashboard) pruneTopologyLabels() {
	labels := make(map[string]string)
	for _, r := range d.registrations {
		labels[r.id] = r.label
	}
	for _, rel := range d.snapshot.Relationships {
		for _, id := range append([]string{rel.FromID, rel.ToID}, rel.Candidates...) {
			if label, ok := d.knownLabels[id]; ok {
				labels[id] = label
			}
		}
	}
	d.knownLabels = labels
}

// refreshTopologyRows shows the snapshot. While servers are being chosen the
// grid lists those, and beginCollection refreshes on leaving.
func (d *TopologyDashboard) refreshTopologyRows() {
	if d.modeSelect {
		return
	}
	selectedKey := ""
	selected := d.grid.SelectedRow()
	if selected >= 0 && selected < len(d.rows) {
		selectedKey = topologyDisplayRowKey(d.rows[selected])
	}
	allRows := topologyDisplayRows(d.snapshot, d.knownLabels)
	if d.view == 2 {
		allRows = nil
		for _, diagnostic := range d.diagnostics() {
			if d.diagnosticFilter != "" && diagnostic.severity != d.diagnosticFilter {
				continue
			}
			allRows = append(allRows, topologyDisplayRow{kind: diagnostic.severity, label: diagnostic.server, status: diagnostic.explanation, diagnostic: &diagnostic})
		}
	}
	if d.stale {
		for i := range allRows {
			allRows[i].status = "stale · " + allRows[i].status
		}
	}
	d.rows = make([]topologyDisplayRow, 0, len(allRows))
	for _, row := range allRows {
		if d.view == 2 || topologyRowMatchesFilter(row, d.filterText) {
			d.rows = append(d.rows, row)
		}
	}
	data := make([][]string, len(d.rows))
	users := make(map[string]string, len(d.registrations))
	for _, registration := range d.registrations {
		if registration.conn != nil {
			users[registration.id] = strings.TrimSpace(registration.conn.Opts.User)
		}
	}
	for i, row := range d.rows {
		if row.node != nil {
			row.userName = users[row.node.ID]
			d.rows[i] = row
		}
		data[i] = []string{row.kind, row.label, row.status}
	}
	if d.view == 2 {
		for i, row := range d.rows {
			data[i] = append(data[i], row.diagnostic.evidence, row.diagnostic.investigation)
		}
		d.grid.SetData([]string{"Severity", "Affected server", "Explanation", "Evidence", "DBA investigation"}, data)
	} else {
		d.grid.SetData([]string{"Item", "Node or relationship", "Observation"}, data)
	}
	if len(data) > 0 {
		selectedRow := -1
		if selectedKey != "" {
			for i, row := range d.rows {
				if topologyDisplayRowKey(row) == selectedKey {
					selectedRow = i
					break
				}
			}
		}
		if selectedRow < 0 {
			selectedRow = min(max(selected, 0), len(data)-1)
		}
		d.grid.SetSelectedRow(selectedRow)
	}
	status := fmt.Sprintf("%d registered · %d connected · %d selected · %d observed · %d relationship observations · sample %s · F5 refresh · S subset",
		len(d.registrations), d.connectedCount(), d.selectedCount(), d.observedNodeCount(), len(d.snapshot.Relationships), d.snapshot.CompletedAt.Local().Format("15:04:05"))
	if d.newRegistrations > 0 && !d.monitorAll {
		status += fmt.Sprintf(" · %d additional available: S to include", d.newRegistrations)
	}
	if d.view == 2 {
		status = fmt.Sprintf("%d diagnostic findings", len(d.rows))
		if d.diagnosticFilter != "" {
			status += " · " + d.diagnosticFilter + " · D all diagnostics"
		}
	}
	if d.view != 2 && d.filterText != "" {
		status = fmt.Sprintf("%d of %d rows · filter %q", len(d.rows), len(allRows), d.filterText)
	}
	if d.collecting {
		status = "Collection in progress…"
	}
	if d.err != nil {
		status = "Collection failed: " + firstErrorLine(d.err.Error())
	}
	d.grid.SetStatus(status)
	d.refreshTopologyTree()
}

func (d *TopologyDashboard) refreshTopologyTree() {
	if d.tree == nil || !d.hasSnapshot {
		return
	}
	if selected := d.tree.SelectedNode(); selected != nil {
		if item := d.treeItems[selected.ID]; item != nil {
			d.selectedTree = item.key
		}
	}
	roots := buildTopologyTree(d.snapshot, d.knownLabels, d.filterText, d.treeExpanded)
	d.graphRoots = roots
	nodes := make([]controls.TreeNode, 0, len(d.snapshot.Nodes)+len(d.snapshot.Relationships))
	d.treeItems = make(map[int]*topologyTreeItem)
	d.treeRows = make(map[int]topologyDisplayRow)
	selectedID := 0
	var flatten func(*topologyTreeItem, int, int)
	flatten = func(item *topologyTreeItem, parentID, depth int) {
		id := len(nodes) + 1
		if item.row.node != nil {
			item.row.userName = d.registeredUser(item.row.node.ID)
		}
		nodes = append(nodes, controls.TreeNode{ID: id, Parent: parentID, Depth: depth,
			Label: item.label, Expanded: item.expanded, Loaded: true, HasKids: len(item.children) > 0, Tag: item.key})
		d.treeItems[id] = item
		d.treeRows[id] = item.row
		if item.key == d.selectedTree {
			selectedID = id
		}
		if item.expanded {
			for _, child := range item.children {
				flatten(child, id, depth+1)
			}
		}
	}
	for _, root := range roots {
		flatten(root, 0, 0)
	}
	if selectedID == 0 {
		d.selectedTree = ""
	}
	d.tree.SetNodes(nodes)
	if d.graphSelected == "" && len(roots) > 0 {
		d.graphSelected = firstTopologyGraphKey(roots)
	}
	d.rebuildTopologyGraph()
	if selectedID != 0 {
		d.tree.SelectID(selectedID)
	} else if selected := d.tree.SelectedNode(); selected != nil {
		if row, ok := d.treeRows[selected.ID]; ok {
			d.selectedTree = topologyDisplayRowKey(row)
		}
	}
	if d.filterText != "" {
		d.tree.SetTitle(fmt.Sprintf("Replication hierarchy · %d matching rows", len(nodes)))
	} else {
		d.tree.SetTitle("Replication hierarchy")
	}
}

func (d *TopologyDashboard) registeredUser(id string) string {
	for _, registration := range d.registrations {
		if registration.id == id && registration.conn != nil {
			return strings.TrimSpace(registration.conn.Opts.User)
		}
	}
	return ""
}

func topologyRowMatchesFilter(row topologyDisplayRow, filter string) bool {
	for _, term := range strings.Fields(strings.ToLower(strings.TrimSpace(filter))) {
		field, value, tagged := strings.Cut(term, ":")
		if !tagged {
			field, value = "server", term
		}
		match := false
		switch field {
		case "server":
			match = strings.Contains(strings.ToLower(row.label+" "+row.fromLabel+" "+row.toLabel), value)
			for _, candidate := range row.candidateLabels {
				match = match || strings.Contains(strings.ToLower(candidate), value)
			}
			if row.node != nil {
				match = match || strings.Contains(strings.ToLower(row.node.Route+" "+row.node.ID), value)
			}
		case "role":
			match = strings.Contains(strings.ToLower(row.fromRole+" "+row.toRole), value)
		case "type":
			match = strings.Contains(strings.ToLower(row.kind), value)
			if row.relationship != nil {
				match = match || strings.Contains(strings.ToLower(string(row.relationship.Kind)), value)
			}
		case "status":
			match = strings.Contains(strings.ToLower(row.status), value)
		default:
			match = strings.Contains(strings.ToLower(row.label+" "+row.status), value)
		}
		if !match {
			return false
		}
	}
	return true
}

func topologyDisplayRowKey(row topologyDisplayRow) string {
	if row.diagnostic != nil || row.detailLines != nil {
		return row.kind + ":" + row.label + ":" + row.status + ":" + strings.Join(row.detailLines, "|")
	}
	if row.node != nil {
		return "node:" + row.node.ID
	}
	if row.relationship != nil {
		r := row.relationship
		if r.ID != "" {
			return "relationship:" + r.ID
		}
		return fmt.Sprintf("relationship:%s:%s:%s", r.Kind, r.FromID, r.ToID)
	}
	if row.connectionError != nil {
		return "error:" + row.connectionError.ConnectionID + ":" + string(row.connectionError.State) + ":" + row.connectionError.Message
	}
	return ""
}

func markTopologySnapshotStale(snapshot topology.Snapshot, cause error) topology.Snapshot {
	stale := snapshot
	stale.Nodes = append([]topology.Node(nil), snapshot.Nodes...)
	for i := range stale.Nodes {
		if snapshot.Nodes[i].Results != nil {
			stale.Nodes[i].Results = make(map[topology.Family]topology.FamilyResult, len(snapshot.Nodes[i].Results))
			for family, result := range snapshot.Nodes[i].Results {
				stale.Nodes[i].Results[family] = result
			}
		}
	}
	stale.Relationships = append([]topology.Relationship(nil), snapshot.Relationships...)
	for i := range stale.Relationships {
		stale.Relationships[i].Evidence = append([]string(nil), stale.Relationships[i].Evidence...)
		if stale.Relationships[i].State != topology.LinkStale {
			stale.Relationships[i].State = topology.LinkStale
			stale.Relationships[i].Confidence = topology.Stale
			stale.Relationships[i].StaleAt = time.Now()
			stale.Relationships[i].Evidence = append(stale.Relationships[i].Evidence, "latest dashboard refresh failed: "+cause.Error())
		}
	}
	return stale
}

func topologyDisplayRows(snapshot topology.Snapshot, knownLabels ...map[string]string) []topologyDisplayRow {
	labels := make(map[string]string, len(snapshot.Nodes))
	roles := make(map[string]string, len(snapshot.Nodes))
	logicalRoles := make(map[string]map[string]bool, len(snapshot.Nodes))
	linkStates := make(map[string]map[topology.LinkState]int, len(snapshot.Nodes))
	for _, known := range knownLabels {
		for id, label := range known {
			labels[id] = label
		}
	}
	for i := range snapshot.Nodes {
		n := &snapshot.Nodes[i]
		if labels[n.ID] == "" {
			labels[n.ID] = n.Label
		}
		roles[n.ID] = string(n.Role)
		logicalRoles[n.ID] = make(map[string]bool)
		linkStates[n.ID] = make(map[topology.LinkState]int)
		if labels[n.ID] == "" {
			labels[n.ID] = n.ID
		}
	}
	for _, r := range snapshot.Relationships {
		if r.Subscription != nil && r.State != topology.LinkStale {
			subscriber := r.Subscription.ObserverID
			if subscriber == "" {
				subscriber = r.FromID
			}
			if logicalRoles[subscriber] != nil {
				logicalRoles[subscriber]["subscriber"] = true
			}
		}
		if r.Kind == topology.Logical && r.State != topology.LinkStale && r.Sender != nil && logicalRoles[r.FromID] != nil {
			logicalRoles[r.FromID]["publisher"] = true
		}
		for _, id := range []string{r.FromID, r.ToID} {
			if linkStates[id] != nil {
				linkStates[id][r.State]++
			}
		}
	}
	logicalRole := func(id string) string {
		roles := logicalRoles[id]
		switch {
		case roles["publisher"] && roles["subscriber"]:
			return "publisher and subscriber"
		case roles["publisher"]:
			return "publisher"
		case roles["subscriber"]:
			return "subscriber"
		default:
			return "none observed"
		}
	}
	replicationStatus := func(id string) string {
		states := linkStates[id]
		total := 0
		for _, count := range states {
			total += count
		}
		if total == 0 {
			return "no relationship observed"
		}
		parts := make([]string, 0, 3)
		for _, state := range []topology.LinkState{topology.LinkCurrent, topology.LinkUnresolved, topology.LinkStale} {
			if states[state] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", states[state], state))
			}
		}
		return fmt.Sprintf("%d relationship(s): %s", total, strings.Join(parts, ", "))
	}
	rows := make([]topologyDisplayRow, 0, len(snapshot.Nodes)+len(snapshot.Relationships)+len(snapshot.Errors))
	for i := range snapshot.Nodes {
		n := &snapshot.Nodes[i]
		state := "monitoring " + topologyMonitoringState(n)
		if hasHiddenTopologyFamily(n) {
			state += " · monitoring details restricted"
		}
		rows = append(rows, topologyDisplayRow{kind: "Node", label: labels[n.ID], status: state,
			fromRole: string(n.Role), logicalRole: logicalRole(n.ID), replicationStatus: replicationStatus(n.ID), node: n})
	}
	for i := range snapshot.Relationships {
		r := &snapshot.Relationships[i]
		from, to := labels[r.FromID], labels[r.ToID]
		if r.Subscription != nil {
			from = "Publisher unknown"
			toID := r.Subscription.ObserverID
			if toID == "" {
				toID = r.FromID
			}
			to = labels[toID]
		}
		if from == "" {
			from = topologyPeerLabel(r.FromID)
		}
		if to == "" {
			to = topologyPeerLabel(r.ToID)
		}
		confidence := string(r.Confidence)
		if r.Confidence == topology.Confirmed {
			confidence = "observed · peer identity unknown"
		}
		rows = append(rows, topologyDisplayRow{
			kind: string(r.Kind), label: from + " → " + to,
			status: confidence + " · " + string(r.State), relationship: r, fromLabel: from, toLabel: to, fromRole: roles[r.FromID], toRole: roles[r.ToID], candidateLabels: topologyCandidateLabels(r.Candidates, labels),
		})
	}
	for _, slot := range snapshot.Slots {
		detail := fmt.Sprintf("Slot %s · %s · database %s · active %t · PID %d", slot.Name, slot.Type, slot.Database, slot.Active, slot.ActivePID)
		rows = append(rows, topologyDisplayRow{kind: "Slot", label: labels[slot.ObserverID], status: detail, detailLines: []string{detail, "Collected · " + slot.CollectedAt.String()}})
	}
	for _, worker := range snapshot.Workers {
		detail := fmt.Sprintf("Worker %s/%s · %s · PID %d", worker.Database, worker.Subscription, worker.Type, worker.PID)
		rows = append(rows, topologyDisplayRow{kind: "Worker", label: labels[worker.ObserverID], status: detail, detailLines: []string{detail, "Sampled · " + worker.SampledAt.String(), "Collected · " + worker.CollectedAt.String()}})
	}
	for _, failure := range snapshot.Errors {
		label := labels[failure.ConnectionID]
		if label == "" {
			label = failure.ConnectionID
		}
		rows = append(rows, topologyDisplayRow{kind: "Collection error", label: label, status: string(failure.State) + " · " + firstErrorLine(failure.Message), connectionError: &failure})
	}
	return rows
}

func topologyPeerLabel(id string) string {
	if strings.HasPrefix(id, "unknown:") {
		return "unknown peer"
	}
	return id
}

func topologyCandidateLabels(candidates []string, labels map[string]string) []string {
	if len(candidates) == 0 {
		return nil
	}
	out := make([]string, len(candidates))
	for i, candidate := range candidates {
		out[i] = labels[candidate]
		if out[i] == "" {
			out[i] = topologyPeerLabel(candidate)
		}
	}
	return out
}

// An open registration may have no functioning database connection.
func topologyMonitoringState(n *topology.Node) string {
	if !n.Open {
		return "disconnected"
	}
	available, failed := false, false
	for _, result := range n.Results {
		switch result.State {
		case topology.ResultObserved, topology.ResultNoRows, topology.ResultHidden:
			available = true
		case topology.ResultFailed, topology.ResultTimedOut, topology.ResultCanceled, topology.ResultClosed:
			failed = true
		}
	}
	if failed {
		if available {
			return "partial collection"
		}
		return "unavailable (registration open)"
	}
	return "connected"
}

func hasHiddenTopologyFamily(n *topology.Node) bool {
	for _, family := range []topology.Family{topology.FamilySenders, topology.FamilyReceiver, topology.FamilySubscriptions, topology.FamilyWorkers} {
		if n.Results[family].State == topology.ResultHidden {
			return true
		}
	}
	return false
}

func topologyDetailLines(row topologyDisplayRow) []string {
	if row.diagnostic != nil {
		v := row.diagnostic
		return []string{v.severity + " · " + v.server, v.explanation, "Evidence · " + v.evidence, "DBA investigation · " + v.investigation}
	}
	if row.detailLines != nil {
		return row.detailLines
	}
	if row.node != nil {
		n := row.node
		monitoring := topologyMonitoringState(n)
		if !n.Open {
			monitoring += "; registered session unavailable"
		}
		registration := "Registration · " + row.label
		if n.Route != "" {
			registration += " · " + n.Route
		}
		if row.userName != "" {
			registration += " · " + row.userName
		}
		lines := []string{
			registration,
			"Roles · physical " + string(n.Role) + " · logical " + row.logicalRole,
			"Monitoring · " + monitoring,
			"Replication · " + row.replicationStatus,
		}
		if n.Version != "" {
			lines = append(lines, "Server · PostgreSQL "+n.Version)
		}
		if hasHiddenTopologyFamily(n) {
			lines = append(lines, "Access · some monitoring details restricted")
		}
		for _, family := range []topology.Family{topology.FamilyInfo, topology.FamilyRole, topology.FamilySenders, topology.FamilySlots, topology.FamilyReceiver, topology.FamilySubscriptions, topology.FamilyWorkers} {
			if result, ok := n.Results[family]; ok {
				lines = append(lines, fmt.Sprintf("%s · %s · %s", family, result.State, result.Err))
			}
		}
		if row.relationship != nil {
			lines = append(lines, topologyRelationshipDetailLines(row)...)
		}
		return lines
	}
	if row.connectionError != nil {
		failure := row.connectionError
		return []string{"Registration · " + row.label, "Monitoring · " + string(failure.State), "Error · " + failure.Message}
	}
	if row.relationship == nil {
		return []string{"No observation selected"}
	}
	return topologyRelationshipDetailLines(row)
}

func topologyRelationshipDetailLines(row topologyDisplayRow) []string {
	r := row.relationship
	if r == nil {
		return nil
	}
	lines := []string{"Replication · " + string(r.Kind) + " · " + string(r.State),
		"Direction · " + row.fromLabel + " → " + row.toLabel,
		"Evidence · " + string(r.Confidence)}
	if len(r.Candidates) > 0 {
		candidates := row.candidateLabels
		if len(candidates) == 0 {
			candidates = r.Candidates
		}
		lines = append(lines, "Candidates · "+strings.Join(candidates, ", "))
	}
	if r.Sender != nil {
		lines = append(lines, "Sender · "+orNone(r.Sender.SyncState)+" · slot "+orNone(r.Sender.SlotName), fmt.Sprintf("Session · PID %d · %s · application %s · client %s:%d", r.Sender.PID, r.Sender.State, r.Sender.ApplicationName, r.Sender.ClientAddr, r.Sender.ClientPort))
	}
	if r.Receiver != nil {
		lines = append(lines, "Receiver · "+orNone(r.Receiver.Status)+" · upstream "+topology.CanonicalEndpoint(r.Receiver.SenderHost, r.Receiver.SenderPort).String(), fmt.Sprintf("Receiver PID %d · slot %s · timeline %d/%d", r.Receiver.PID, r.Receiver.SlotName, r.Receiver.ReceiveTimeline, r.Receiver.ReceivedTimeline))
	}
	if r.Subscription != nil {
		lines = append(lines, "Logical roles · publisher unknown · subscriber observed")
		lines = append(lines, "Subscription · "+r.Subscription.Name+" · "+enabledLabel(r.Subscription.Enabled)+" · slot "+orNone(r.Subscription.SlotName), "Database · "+r.Subscription.Database+" · publications "+strings.Join(r.Subscription.Publications, ", "))
	}
	for _, evidence := range r.Evidence {
		lines = append(lines, "Evidence · "+evidence)
	}
	if !r.FirstSeen.IsZero() {
		lines = append(lines, "Observed · first "+r.FirstSeen.Local().Format("15:04:05"))
		if !r.LastSeen.IsZero() && !r.LastSeen.Equal(r.FirstSeen) {
			lines[len(lines)-1] += " · last " + r.LastSeen.Local().Format("15:04:05")
		}
	}
	if !r.StaleAt.IsZero() {
		lines = append(lines, "Stale since · "+r.StaleAt.Local().Format("2006-01-02 15:04:05"))
	}
	return lines
}

func enabledLabel(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func (d *TopologyDashboard) selectedDetail() topologyDisplayRow {
	if !d.modeSelect && d.view == 0 {
		if !d.useTreeFallback() {
			if tile := d.graphTileByKey(d.graphSelected); tile != nil {
				return tile.item.row
			}
		}
		if selected := d.tree.SelectedNode(); selected != nil {
			if row, ok := d.treeRows[selected.ID]; ok {
				return row
			}
		}
		return topologyDisplayRow{}
	}
	row := d.grid.SelectedRow()
	if row >= 0 && row < len(d.rows) {
		return d.rows[row]
	}
	return topologyDisplayRow{}
}

func (d *TopologyDashboard) Title() string { return "Replication Topology" }

// SetActive marks this panel focused (Activatable interface): its title and
// the view on screen light up.
func (d *TopologyDashboard) SetActive(v bool) { d.panes.Focus(v) }

// CancelMouseDrag implements core.DragCanceller.
func (d *TopologyDashboard) CancelMouseDrag() { d.panes.CancelMouseDrag() }

func (d *TopologyDashboard) SetBounds(x, y, w, h int) {
	d.bounds = core.Rect{X: x, Y: y, W: w, H: h}
	d.panes.SetBounds(x, y, w, h)
	header := 4
	if d.modeSelect {
		d.grid.SetBounds(x, y+2, w, max(1, h-2))
		return
	}
	footerH := 1
	detailH := min(max(4, h/4), max(1, h-header-footerH-1))
	if d.detailHeight > 0 {
		detailH = min(max(4, d.detailHeight), max(1, h-header-footerH-1))
	}
	if d.detailCollapsed || d.maximized {
		detailH = 0
	}
	canvasH := max(1, h-header-footerH-detailH-1)
	previousCanvas := d.graphCanvas
	d.graphCanvas = core.Rect{X: x, Y: y + header, W: w, H: canvasH}
	d.graphDetail = core.Rect{X: x, Y: y + header + canvasH + 1, W: w, H: detailH}
	d.tree.SetBounds(d.graphCanvas.X, d.graphCanvas.Y, d.graphCanvas.W, d.graphCanvas.H)
	d.grid.SetBounds(d.graphCanvas.X, d.graphCanvas.Y, d.graphCanvas.W, d.graphCanvas.H)
	if d.semanticView == "" || d.graphLayout == nil || previousCanvas != d.graphCanvas {
		d.rebuildTopologyGraph()
	}
}

func (d *TopologyDashboard) useTreeFallback() bool {
	return d.semanticView == "" && d.graphCanvas.W > 0 && d.graphCanvas.W < 70
}
func (d *TopologyDashboard) Draw(s tcell.Screen) { d.DrawContent(s); d.DrawOverlay(s) }
func (d *TopologyDashboard) DrawContent(s tcell.Screen) {
	if d.bounds.W <= 0 || d.bounds.H <= 0 {
		return
	}
	d.panes.Sync() // a view switched since the last event takes the focus
	core.FillRect(s, d.bounds, ' ', theme.StylePanel())
	var title, help string
	if d.modeSelect {
		title, help = "Choose registered connections", "Space toggle · A all connected sessions · Enter collect · Ctrl+W close dashboard"
	} else {
		title = "Replication Topology"
		if d.collecting {
			title += "  ·  collecting…"
		} else if d.stale {
			title += "  ·  STALE SAMPLE"
		} else if d.err != nil {
			title += "  ·  COLLECTION FAILED: " + firstErrorLine(d.err.Error())
		}
		help = "Ctrl+W close · ↑↓ select · PgUp/Dn/Home/End · wheel/bar drag · ←→ expand · M max · [ ] details · F5 · S subset · V view"
		if d.useTreeFallback() {
			help = "Narrow tree · ↑↓ move · ←→ expand · V switch · W warnings · E errors · Ctrl+W close"
		}
		if d.semanticView != "" && d.view == 0 {
			help = "O Overview · P Physical · L Logical · F Focus · H orientation · A auto · Tab select · D details · arrows scroll · F5 refresh · V ledger · Ctrl+W close"
		}
		if d.filterEditing {
			help = "Filter: " + d.filterText + "_  Enter apply · Esc cancel"
		}
	}
	layout.DrawTitleBar(s, d.bounds, title, d.panes.Focused(), "")
	if d.modeSelect {
		core.DrawTextClipped(s, d.bounds.X+1, d.bounds.Y+1, max(0, d.bounds.W-2), theme.StyleStatusBar(), help)
		d.grid.Draw(s)
		return
	}
	tabs := d.topologyTabs()
	tabs.Draw(s)
	core.DrawTextClipped(s, d.bounds.X+1, d.bounds.Y+2, max(0, d.bounds.W-2), theme.StyleMenuDim(), d.topologySummary())
	if d.semanticView != "" && d.view == 0 {
		status := strings.ToUpper(d.semanticView)
		if d.graphLayout != nil {
			if d.graphLayout.simplified {
				status += " · SIMPLIFIED [V ledger]"
			}
			status += fmt.Sprintf(" · %d cards · %d links", len(d.graphLayout.tiles), len(d.graphLayout.edges))
			unrouted := 0
			for _, edge := range d.graphLayout.edges {
				if len(edge.path) < 2 {
					unrouted++
				}
			}
			if unrouted > 0 {
				status += fmt.Sprintf(" · %d ledger-only [V]", unrouted)
			}
		}
		if d.semanticView == "physical" {
			status += " · " + strings.ToUpper(d.semanticActual) + " (" + strings.ToUpper(d.semanticOrientation) + ")"
		}
		if tile := d.graphTileByKey(d.graphSelected); tile != nil {
			status += " · selected " + tile.item.row.label
		}
		status += fmt.Sprintf(" · offset %d,%d", d.graphViewport.X, d.graphViewport.Y)
		core.DrawTextClipped(s, d.bounds.X+1, d.bounds.Y+3, d.bounds.W-2, theme.StyleTitleActive(), status)
	}
	switch d.shownZone() {
	case topologyGridZone:
		d.grid.Draw(s)
	case topologyTreeZone:
		d.tree.Draw(s)
	default:
		d.drawTopologyGraph(s)
	}
	if d.graphDetail.H > 0 {
		core.DrawBox(s, d.graphDetail, theme.StylePanel())
		d.drawTopologyDetails(s, d.graphDetail)
	}
	core.DrawTextClipped(s, d.bounds.X+1, d.bounds.Bottom()-1, max(0, d.bounds.W-2), theme.StyleStatusBar(), help)
}

func (d *TopologyDashboard) drawTopologyDetails(s tcell.Screen, rect core.Rect) {
	if rect.W < 4 || rect.H < 2 {
		return
	}
	core.DrawTextClipped(s, rect.X+1, rect.Y, rect.W-2, theme.StyleTitleActive(), "Selected details")
	lines := []string{}
	if d.modeSelect {
		lines = []string{fmt.Sprintf("%d selected. Press Enter to collect.", d.selectedCount())}
	} else if d.hasSnapshot || d.view == 2 {
		if d.view == 2 && len(d.rows) == 0 {
			lines = []string{"No diagnostic findings"}
			if d.diagnosticFilter != "" {
				lines[0] += " with severity " + d.diagnosticFilter
			}
		} else {
			lines = topologyDetailLines(d.selectedDetail())
			if d.semanticView != "" && d.view == 0 {
				lines = d.semanticDetails(lines)
			}
		}
		if d.stale && d.err != nil {
			lines = append([]string{"Sample: stale · " + firstErrorLine(d.err.Error())}, lines...)
		}
	}
	key := topologyDisplayRowKey(d.selectedDetail())
	if key != d.detailKey {
		d.detailKey = key
		d.detailOffset = 0
	}
	lineY, lineH, width := rect.Y+1, max(0, rect.H-2), max(0, rect.W-2)
	var wrapped []string
	for _, line := range lines {
		wrapped = append(wrapped, core.WrapTextLimit(line, width, max(1, len([]rune(line))))...)
	}
	d.detailOffset = max(0, min(d.detailOffset, len(wrapped)-lineH))
	if len(wrapped) > lineH {
		core.DrawTextClipped(s, rect.X+1, rect.Y, width, theme.StyleTitleActive(), "Selected details · Ctrl+↑/↓ scroll")
	}
	for _, part := range wrapped[d.detailOffset:min(len(wrapped), d.detailOffset+lineH)] {
		core.DrawTextClipped(s, rect.X+1, lineY, width, theme.StylePanel(), part)
		lineY++
	}
}

// DrawOverlay draws the grid's hover preview of a clipped value, and a popup
// were one open (layout.LayeredPanel).
func (d *TopologyDashboard) DrawOverlay(s tcell.Screen) { d.panes.DrawOverlay(s) }

// OverlayActive implements layout.OverlayPanel.
func (d *TopologyDashboard) OverlayActive() bool { return d.panes.OverlayActive() }

// FocusedClipboardTarget implements core.ClipboardHost: the grid while it is
// on screen; the graph and the tree have nothing to copy.
func (d *TopologyDashboard) FocusedClipboardTarget() core.ClipboardTarget {
	return d.panes.FocusedClipboardTarget()
}

func (d *TopologyDashboard) HandleKey(ev *tcell.EventKey) bool {
	// An open grid popup takes every key.
	if d.OverlayActive() {
		return d.routed(d.panes.HandleKey(ev))
	}
	if d.filterEditing {
		switch ev.Key() {
		case tcell.KeyEscape:
			d.filterText = d.filterBefore
			d.filterEditing = false
			d.refreshTopologyRows()
			return true
		case tcell.KeyEnter:
			d.filterEditing = false
			d.refreshTopologyRows()
			return true
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			value := []rune(d.filterText)
			if len(value) > 0 {
				d.filterText = string(value[:len(value)-1])
			}
			d.refreshTopologyRows()
			return true
		case tcell.KeyRune:
			if ev.Str() != "" {
				d.filterText += ev.Str()
				d.refreshTopologyRows()
			}
			return true
		}
		return true
	}
	if d.modeSelect {
		if ev.Key() == tcell.KeyF5 {
			d.refreshRegistrations(nil)
			d.showSelectionRows()
			return true
		}
		if ev.Key() == tcell.KeyRune && (ev.Str() == "a" || ev.Str() == "A") {
			d.monitorAll = true
			d.refreshRegistrations(nil)
			d.showSelectionRows()
			return true
		}
		if ev.Key() == tcell.KeyRune && ev.Str() == " " {
			// Never a row the panel is too short to show.
			if !rdGridHasDataSpace(d.grid.Bounds()) {
				d.app.setStatus("Enlarge the panel to choose connections")
				return true
			}
			d.toggleSelectedRow()
			return true
		}
		if ev.Key() == tcell.KeyEnter {
			d.beginCollection()
			return true
		}
		return d.panes.HandleKey(ev)
	}
	if ev.Modifiers()&tcell.ModCtrl != 0 {
		switch ev.Key() {
		case tcell.KeyUp:
			d.detailOffset = max(0, d.detailOffset-1)
			return true
		case tcell.KeyDown:
			d.detailOffset++
			return true
		}
	}
	if ev.Key() == tcell.KeyF5 {
		d.beginCollection()
		return true
	}
	if d.semanticView != "" && d.handleSemanticKey(ev) {
		return true
	}
	if ev.Key() == tcell.KeyRune {
		switch strings.ToLower(ev.Str()) {
		case "m":
			d.maximized = !d.maximized
			d.detailCollapsed = d.maximized
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		case "[":
			d.detailHeight = max(4, d.detailHeight-2)
			d.detailCollapsed = false
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		case "]":
			d.detailHeight += 2
			d.detailCollapsed = false
			d.SetBounds(d.bounds.X, d.bounds.Y, d.bounds.W, d.bounds.H)
			return true
		}
	}
	if ev.Key() == tcell.KeyRune && ev.Str() == "/" {
		d.filterBefore = d.filterText
		d.filterEditing = true
		return true
	}
	if ev.Key() == tcell.KeyRune && ev.Str() == "?" {
		d.grid.SetStatus("Filters: server:<name> role:<primary|standby> type:<physical|logical> status:<text>; combine with spaces")
		return true
	}
	if ev.Key() == tcell.KeyEscape && d.filterText != "" {
		d.filterText = ""
		d.refreshTopologyRows()
		return true
	}
	if ev.Key() == tcell.KeyRune && (ev.Str() == "s" || ev.Str() == "S") {
		d.monitorAll = false
		d.refreshRegistrations(nil)
		d.modeSelect = true
		d.showSelectionRows()
		return true
	}
	if ev.Key() == tcell.KeyRune && (ev.Str() == "v" || ev.Str() == "V") {
		d.setView((d.view + 1) % 3)
		return true
	}
	if ev.Key() == tcell.KeyRune {
		switch strings.ToLower(ev.Str()) {
		case "w":
			d.showDiagnostics("Warning")
			return true
		case "e":
			d.showDiagnostics("Error")
			return true
		case "d":
			d.showDiagnostics("")
			return true
		}
	}
	return d.panes.HandleKey(ev)
}

// HandleMouse routes a press to what is under it; the rest of the gesture
// follows the press (Panes), so a drag that wanders neither presses a counter
// or tab it crosses nor starts a selection in the grid (gossms 91a6135).
func (d *TopologyDashboard) HandleMouse(ev *tcell.EventMouse) bool {
	if handled, done := d.panes.Intercept(ev); done {
		return d.routed(handled)
	}
	if !d.modeSelect && d.pressChrome(ev) {
		d.panes.Claim(ev)
		return true
	}
	return d.panes.Dispatch(ev)
}

// pressChrome handles a press on the summary's counters or the view tabs.
func (d *TopologyDashboard) pressChrome(ev *tcell.EventMouse) bool {
	x, y := ev.Position()
	if ev.Buttons()&tcell.Button1 != 0 && y == d.bounds.Y+2 {
		summary := d.topologySummary()
		for _, counter := range []struct{ text, severity string }{
			{fmt.Sprintf("%d warnings [W]", d.topologyWarningCount()), "Warning"},
			{fmt.Sprintf("%d errors [E]", d.topologyErrorCount()), "Error"},
		} {
			if start := strings.Index(summary, counter.text); start >= 0 {
				left := d.bounds.X + 1 + len([]rune(summary[:start]))
				if x >= left && x < left+len([]rune(counter.text)) {
					d.showDiagnostics(counter.severity)
					return true
				}
			}
		}
	}
	tabs := d.topologyTabs()
	if ev.Buttons()&tcell.Button1 != 0 && tabs.TabAt(x, y) == 2 {
		d.showDiagnostics("")
		return true
	}
	return tabs.HandleMouse(ev)
}

// pressGraph scrolls the graph by its bars or the wheel, and selects the tile
// pressed.
func (d *TopologyDashboard) pressGraph(ev *tcell.EventMouse) bool {
	if ev.Buttons() == tcell.Button1 && d.graphViewport.HandleScrollbars(ev, true) {
		return true
	}
	if wheel, _ := d.graphViewport.Wheel(ev, core.WheelCells, core.WheelRows*3); wheel {
		return true
	}
	if d.graphLayout == nil {
		return false
	}
	x, y := ev.Position()
	cx := x - d.graphCanvas.X + d.graphViewport.X
	cy := y - d.graphCanvas.Y + d.graphViewport.Y
	for _, tile := range d.graphLayout.tiles {
		if tile.rect.Contains(cx, cy) {
			d.graphSelected = tile.item.key
			if d.semanticView != "" && tile.item.row.node != nil {
				d.semanticSelected = tile.item.row.node.ID
				if d.semanticView == "focus" {
					d.rebuildTopologyGraph()
				}
			}
			return true
		}
	}
	return false
}
func (d *TopologyDashboard) Close() {
	if !d.closed.CompareAndSwap(false, true) {
		return
	}
	if d.cancelPass != nil {
		d.cancelPass()
	}
	d.cancel()
}
func (a *App) showTopologyDashboard() {
	open := false
	for _, sc := range a.connections {
		if sc != nil && sc.IsOpen() {
			open = true
			break
		}
	}
	if !open {
		a.setStatus("Connect to at least one server before opening Replication Topology")
		return
	}
	idx := a.panels.FindIndex(func(p layout.Panel) bool { _, ok := p.(*TopologyDashboard); return ok })
	if idx < 0 {
		dashboard := NewTopologyDashboard(a)
		dashboard.semanticView = "overview"
		dashboard.semanticOrientation = "auto"
		dashboard.detailCollapsed = true
		idx = a.panels.AddPanel(dashboard)
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
}

var _ layout.Panel = (*TopologyDashboard)(nil)
var _ layout.Disposable = (*TopologyDashboard)(nil)
