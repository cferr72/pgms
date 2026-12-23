package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/radix29/pgms/internal/topology"
)

type topologyDiagnostic struct {
	severity, server, explanation, evidence, investigation string
}

func topologyDiagnostics(snapshot topology.Snapshot, labels map[string]string) []topologyDiagnostic {
	label := func(id string) string {
		if labels[id] != "" {
			return labels[id]
		}
		for _, node := range snapshot.Nodes {
			if node.ID == id && node.Label != "" {
				return node.Label
			}
		}
		return id
	}
	var diagnostics []topologyDiagnostic
	// Registration identity belongs to the live session, so two sessions aimed
	// at the same endpoint must remain separate nodes. Surface exact endpoint
	// collisions as informational findings: they may be intentional, but can
	// also explain duplicate-looking coverage without silently merging nodes.
	routes := make(map[string][]string)
	for _, node := range snapshot.Nodes {
		route := strings.TrimSpace(node.Route)
		if route != "" {
			routes[route] = append(routes[route], node.ID)
		}
	}
	routeNames := make([]string, 0, len(routes))
	for route := range routes {
		routeNames = append(routeNames, route)
	}
	sort.Strings(routeNames)
	for _, route := range routeNames {
		ids := routes[route]
		if len(ids) < 2 {
			continue
		}
		seen := make(map[string]bool)
		names := make([]string, 0, len(ids))
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				names = append(names, label(id))
			}
		}
		if len(names) < 2 {
			continue
		}
		diagnostics = append(diagnostics, topologyDiagnostic{"Info", strings.Join(names, ", "),
			"Multiple registered sessions share one endpoint", "Registered endpoint: " + route,
			"Confirm the registrations are intentional and compare their profile, database and user settings."})
	}
	for _, r := range snapshot.Relationships {
		if r.State != topology.LinkUnresolved && r.State != topology.LinkStale {
			continue
		}
		server := r.FromID
		if r.Receiver != nil {
			server = r.Receiver.ObserverID
		}
		explanation := "Peer identity remains unresolved"
		investigation := "Compare sender and receiver statistics, slot names and registered endpoints."
		evidence := strings.Join(r.Evidence, "; ")
		if r.Subscription != nil {
			sub := r.Subscription
			server = sub.ObserverID
			if server == "" {
				server = r.FromID
			}
			explanation = "Subscription publisher identity remains unverified"
			evidence += fmt.Sprintf("; database %s; subscription %s; slot %s; enabled %t", sub.Database, sub.Name, sub.SlotName, sub.Enabled)
			for _, candidate := range snapshot.Relationships {
				if candidate.Kind == topology.Logical && candidate.Confidence == topology.Inferred && candidate.ToID == server &&
					candidate.Sender != nil && sub.SlotName != "" && candidate.Sender.SlotName == sub.SlotName {
					evidence += "; matching inferred sender on " + label(candidate.FromID) + " (slot match, publisher identity unverified)"
				}
			}
			investigation = "Compare pg_subscription and pg_stat_subscription with publisher pg_replication_slots and pg_stat_replication; verify publisher connection identity."
		}
		if len(r.Candidates) > 0 {
			evidence += "; candidates: " + strings.Join(topologyCandidateLabels(r.Candidates, labels), ", ")
		}
		if r.State == topology.LinkStale {
			explanation = "Previously observed relationship is stale"
		}
		diagnostics = append(diagnostics, topologyDiagnostic{"Info", label(server), explanation, evidence, investigation})
	}
	for _, sub := range snapshot.Subscriptions {
		if !sub.Enabled {
			continue
		}
		// A successful worker sample is required before reporting a missing worker.
		available := false
		for _, node := range snapshot.Nodes {
			if node.ID == sub.ObserverID {
				state := node.Results[topology.FamilyWorkers].State
				available = state == topology.ResultObserved || state == topology.ResultNoRows
			}
		}
		if !available {
			continue
		}
		running := false
		for _, worker := range snapshot.Workers {
			if worker.ObserverID == sub.ObserverID && worker.Database == sub.Database && worker.Subscription == sub.Name && worker.PID > 0 && (worker.Type == "apply" || worker.Type == "") {
				running = true
			}
		}
		if !running {
			diagnostics = append(diagnostics, topologyDiagnostic{"Warning", label(sub.ObserverID), "Enabled subscription has no observed apply worker",
				fmt.Sprintf("pg_stat_subscription: no active apply worker for %s/%s", sub.Database, sub.Name),
				"Recheck worker status, PostgreSQL logs, publisher connectivity and replication worker limits."})
		}
	}
	for _, failure := range snapshot.Errors {
		diagnostics = append(diagnostics, topologyDiagnostic{"Error", label(failure.ConnectionID), "Collection failed: " + string(failure.State), failure.Message,
			"Check the registered monitoring connection, privileges, server availability and query timeout."})
	}
	return diagnostics
}

func (d *TopologyDashboard) diagnostics() []topologyDiagnostic {
	rows := topologyDiagnostics(d.snapshot, d.knownLabels)
	if d.err != nil {
		rows = append(rows, topologyDiagnostic{"Error", "Dashboard", "Collection failed", d.err.Error(), "Retry collection and inspect monitoring connectivity."})
	}
	return rows
}

func (d *TopologyDashboard) diagnosticCount(severity string) int {
	count := 0
	for _, diagnostic := range d.diagnostics() {
		if diagnostic.severity == severity {
			count++
		}
	}
	return count
}

func (d *TopologyDashboard) showDiagnostics(severity string) {
	d.view = topologyDiagnosticsView
	d.diagnosticFilter = severity
	d.refreshTopologyRows()
}
