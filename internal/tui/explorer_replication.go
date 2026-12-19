package tui

import (
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// explorer_replication.go is replication in Object Explorer (P14.3), read
// only like gossms's explorer_replication.go (docs/decisions.md §
// Replication: read only). The server's Replication folder, after Settings
// as gossms hangs its after Server Objects, holds Replication Slots, one
// leaf per slot of the cluster, physical and logical. A database's
// Publications and Subscriptions folders list its logical replication: a
// publication is the database's object, and a subscription applies its
// changes in the database it belongs to (subdbid), though pg_subscription
// is a shared catalog.
//
// Lag is the Replication Dashboard's (replication_dashboard.go), opened from
// every node here: the tree lists what exists, the dashboard how far behind
// each consumer is, refreshed. The slots' Details show each one's retained
// WAL as of the folder's read.

// loadReplicationChildren is the Replication folder's folder.
func loadReplicationChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	return l.folders("", NodeReplicationSlots), nil
}

// loadReplicationSlotsChildren lists the cluster's slots by name, a logical
// one labelled with its database: one slot name is unique in the cluster,
// but which database decodes through it is what tells logical slots apart
// at a glance. pg_replication_slots takes no filter, so the folder has none.
func loadReplicationSlotsChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	retention := readSlotWALRetention(l.ctx, l.sc.Server)
	return listChildren(
		func() ([]*pgmo.ReplicationSlot, error) { return l.sc.Server.ReplicationSlots(l.ctx) },
		func(s *pgmo.ReplicationSlot) *explorerNode {
			n := l.node(replicationSlotLabel(s), NodeReplicationSlot, "", s.Name, "")
			// A slot whose WAL is gone can never be used again: dimmed, as an
			// invalid index is.
			n.data.Disabled = replicationSlotLost(s)
			n.detail = replicationSlotDetail(s, retention)
			return n
		})
}

// replicationSlotLabel is "name (logical, db)" or "name (physical)", with
// "inactive" when no process uses it — the state that makes a slot hold WAL
// back unboundedly — and "lost" for one invalidated.
func replicationSlotLabel(s *pgmo.ReplicationSlot) string {
	kind := s.Type
	if s.Database != "" {
		kind += ", " + s.Database
	}
	switch {
	case replicationSlotLost(s):
		kind += ", lost"
	case !s.Active:
		kind += ", inactive"
	}
	return s.Name + " (" + kind + ")"
}

// replicationSlotLost reports a slot that can no longer be used: its WAL
// removed (wal_status lost), or invalidated for another reason (17's
// invalidation_reason, 16's conflicting).
func replicationSlotLost(s *pgmo.ReplicationSlot) bool {
	return s.WALStatus == "lost" || s.InvalidationReason != "" || s.Conflicting
}

// loadPublicationsChildren lists a database's publications.
var loadPublicationsChildren = familyLoader((*pgmo.Database).Publications, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, p *pgmo.Publication) *explorerNode {
		n := l.node(p.Name, NodePublication, "", p.Name, dbName)
		owned(n, p.Owner, false).detail = publicationDetail(p)
		return n
	})

// loadSubscriptionsChildren lists the subscriptions belonging to a
// database, a disabled one dimmed and marked as a disabled trigger is.
var loadSubscriptionsChildren = familyLoader((*pgmo.Database).Subscriptions, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, s *pgmo.Subscription) *explorerNode {
		n := l.node(disabledLabel(s.Name, !s.Enabled), NodeSubscription, "", s.Name, dbName)
		n.data.Disabled = !s.Enabled
		owned(n, s.Owner, false).detail = subscriptionDetail(s)
		return n
	})

// replicationDashboardTypes are the nodes whose menu offers Show Dashboard:
// the replication family's, server and database side alike. The dashboard
// is the cluster's whichever opened it (pg_stat_subscription is
// cluster-wide), as gossms's Always On dashboard is the instance's from any
// of its folders.
var replicationDashboardTypes = map[NodeType]bool{
	NodeReplication:      true,
	NodeReplicationSlots: true,
	NodeReplicationSlot:  true,
	NodePublications:     true,
	NodePublication:      true,
	NodeSubscriptions:    true,
	NodeSubscription:     true,
}

// replicationMenuItems is a replication node's Show Dashboard, or nil. Not
// permission-gated: every view the dashboard reads is readable by PUBLIC,
// and what pg_read_all_stats withholds the dashboard says it withheld.
func (a *App) replicationMenuItems(node *explorerNode) []controls.MenuItem {
	if !replicationDashboardTypes[node.data.Type] {
		return nil
	}
	sc := resolveConn(node)
	return []controls.MenuItem{showReplicationDashboardItem(a, sc)}
}

// showReplicationDashboardItem is the menus' Show Dashboard, SSMS's label
// for the Always On dashboard.
func showReplicationDashboardItem(a *App, sc *db.ServerConn) controls.MenuItem {
	return controls.MenuItem{Label: "Show Dashboard", Action: func() { a.showReplicationDashboardFor(sc) }}
}
