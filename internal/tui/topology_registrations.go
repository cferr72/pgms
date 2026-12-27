package tui

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/controls"
)

// topology_registrations.go is the registered connections the panel samples: the list to choose from, and
// what a choice survives.

type topologyRegistration struct {
	id, label, route string
	conn             *db.ServerConn
	reader           topology.Reader
	selected         bool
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

// topologyVia is the SSH bastion sc is reached through, "" for none: one
// route through two bastions is two servers. The SSH user is left out, as it
// does not change what the bastion reaches.
func topologyVia(sc *db.ServerConn) string {
	if sc == nil || !sc.Opts.UsesSSH() {
		return ""
	}
	return strings.ToLower(sc.Opts.SSH.Address())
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
	return strings.Join([]string{r.label, r.route, topologyVia(r.conn), r.conn.Opts.Database, r.conn.Opts.User}, "\x00")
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
			ID: registration.id, Label: registration.label, Route: registration.route, Via: topologyVia(sc), Open: open, Reader: reader,
		})
	}
	return connections
}
