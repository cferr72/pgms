package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_inventory.go is IntelliSense's metadata: one pgmo.Catalog
// snapshot, and the tables' constraints beside it, per server identity and
// database, shared by every SQL editor on that database, loaded on first use
// and indexed once for per-keystroke lookups. UI goroutine only.

// completionInventoryTimeout bounds one Catalog load, so a hung or very slow
// server can't leave the popup on "Loading suggestions..." forever.
const completionInventoryTimeout = 30 * time.Second

// completionInventory is one database's cached snapshot. loading is true
// from a load's start until its result lands; catalog keeps the previous
// snapshot meanwhile, so a reload answers from it rather than from a
// placeholder.
type completionInventory struct {
	sc       *db.ServerConn // the connection the last load read through
	database string

	loading  bool
	err      error
	loadedAt time.Time
	load     latest

	catalog *pgmo.Catalog

	// relations and routines index catalog by schema, then name: names are
	// exact (two names differing only by case are two objects).
	relations map[string]map[string]*pgmo.CatalogRelation
	routines  map[string]map[string][]*pgmo.CatalogRoutine
	types     map[string]map[string]*pgmo.CatalogType
	schemas   map[string]bool
	// sequences are the names a FROM can name that relations lacks: completion
	// does not offer them there, query_panel_names.go must not mark them.
	sequences map[pgmo.ObjectName]bool
	// identitySequences are the ones the server refuses to drop.
	identitySequences map[pgmo.ObjectName]bool
	// foreignKeys index the catalog's by the table they are on.
	foreignKeys map[pgmo.ObjectName][]*pgmo.CatalogForeignKey
	// constraints are the user tables', by table (setConstraints). Empty when
	// their read failed.
	constraints map[pgmo.ObjectName][]pgmo.CatalogConstraint

	// settings is the server's configuration parameters, read on their own
	// first use (completion_settings.go).
	settings *completionSettings

	// names is the database's names that only DDL takes, serverNames the
	// cluster's, shared by its databases: each kind read on its own first use
	// (completion_names.go). nil when nothing can be read.
	names, serverNames completionNameSet

	// version is the server's, 0 unknown.
	version pgmo.ServerVersion

	// waiters are the editors whose popup showed the loading placeholder,
	// re-asked (RefreshCompletion) when the load lands.
	waiters []*editor.Editor
}

// completionKey is the cache key of a database's inventory: who is looking
// (the catalog is the same for all, but a future privilege filter would not
// be) and where.
func completionKey(sc *db.ServerConn, database string) string {
	return connectionIdentity(sc) + "\x00" + database
}

func connectionIdentity(sc *db.ServerConn) string {
	if sc.IsEntra() {
		if key := sc.WorkspaceKey(); key != "" {
			return "entra\x00" + key
		}
		return fmt.Sprintf("entra-missing:%p", sc)
	}
	return sc.Opts.IdentityKey()
}

// completionInventoryFor returns the inventory of database on sc, starting a
// load when there is none, the cached one was read through a connection
// since closed, or it is older than since (an editor opened after a create
// sees the new object). ed, when the answer is still loading, is refreshed
// when it lands.
func (a *App) completionInventoryFor(sc *db.ServerConn, database string, since time.Time, ed *editor.Editor) *completionInventory {
	if sc.IsEntra() && !sc.EntraActive() {
		return &completionInventory{err: fmt.Errorf("%s", entraRecoveryMessage)}
	}
	if a.completion == nil {
		a.completion = map[string]*completionInventory{}
	}
	key := completionKey(sc, database)
	inv := a.completion[key]
	if inv == nil {
		inv = &completionInventory{database: database}
		a.completion[key] = inv
	}
	inv.settings = a.completionSettingsFor(sc)
	if inv.names == nil {
		inv.names = completionNameSet{}
	}
	inv.serverNames = a.completionServerNamesFor(sc)
	if sc.Server != nil {
		inv.version = sc.Server.Version()
	}
	stale := inv.catalog == nil && inv.err == nil || inv.sc == nil || !inv.sc.IsOpen() || inv.loadedAt.Before(since)
	if !inv.loading && stale && !a.completionRetryHeld(inv.err) {
		a.startCompletionLoad(key, inv, sc)
	}
	if inv.loading && ed != nil && !slices.Contains(inv.waiters, ed) {
		inv.waiters = append(inv.waiters, ed)
	}
	return inv
}

// refreshCompletions asks the providers of waiters again, a load having landed.
func (a *App) refreshCompletions(waiters []*editor.Editor) {
	a.completionLanding = true
	defer func() { a.completionLanding = false }()
	for _, ed := range waiters {
		ed.RefreshCompletion()
	}
}

// completionRetryHeld reports that what last failed to load with err is not to
// be tried again now: a landing load is asking, not the user. A failure would
// otherwise start the next try itself, for as long as the popup stays open.
func (a *App) completionRetryHeld(err error) bool { return a.completionLanding && err != nil }

// startCompletionLoad reads the catalog in the background and installs it
// on the UI goroutine, unless a newer load superseded it or the entry left
// the cache (a disconnect).
func (a *App) startCompletionLoad(key string, inv *completionInventory, sc *db.ServerConn) {
	inv.loading, inv.sc = true, sc
	ctx, seq := inv.load.BeginTimeout(sc.Server.Context(), completionInventoryTimeout)
	started := time.Now()
	land := func(cat *pgmo.Catalog, constraints []pgmo.CatalogConstraint, constraintsErr, err error) {
		if !inv.load.Done(seq) || a.completion[key] != inv {
			return
		}
		inv.loading = false
		if err != nil {
			inv.err = err
			if inv.catalog == nil {
				a.setStatus("IntelliSense: " + err.Error())
			}
		} else {
			inv.err = nil
			inv.loadedAt = started
			inv.apply(cat)
			inv.setConstraints(constraints)
			if constraintsErr != nil {
				a.setStatus("IntelliSense: no constraint names: " + constraintsErr.Error())
			}
			if cat.ForeignKeysErr != nil {
				a.setStatus("IntelliSense: no join conditions: " + cat.ForeignKeysErr.Error())
			}
		}
		waiters := inv.waiters
		inv.waiters = nil
		a.refreshCompletions(waiters)
	}
	a.safegoRepair("loading the IntelliSense catalog", func() {
		// A panic: forget the entry, so the next keystroke retries cleanly,
		// and close the popups left on the placeholder.
		if a.completion[key] == inv {
			delete(a.completion, key)
		}
		for _, ed := range inv.waiters {
			ed.CloseCompletion()
		}
	}, func() {
		d := sc.Server.DatabaseRef(inv.database)
		cat, err := d.Catalog(ctx)
		var constraints []pgmo.CatalogConstraint
		var constraintsErr error
		if err == nil {
			// Its failure leaves the snapshot usable.
			constraints, constraintsErr = d.TableConstraints(ctx)
		}
		a.postAndWake(func() { land(cat, constraints, constraintsErr, err) })
	})
}

// reloadCompletion re-reads the inventory of database on sc now, a load in
// flight superseded: a query panel's Ctrl+R, after the user changed the
// schema outside pgMS. The cached catalog keeps answering until the new one
// lands.
func (a *App) reloadCompletion(sc *db.ServerConn, database string) {
	if sc.IsEntra() && !sc.EntraActive() {
		a.setStatus(entraRecoveryMessage)
		return
	}
	if a.completion == nil {
		a.completion = map[string]*completionInventory{}
	}
	key := completionKey(sc, database)
	inv := a.completion[key]
	if inv == nil {
		inv = &completionInventory{database: database}
		a.completion[key] = inv
	}
	a.startCompletionLoad(key, inv, sc)
	a.reloadSettings(sc)
	a.reloadNames(inv.names, sc, database)
	a.reloadNames(a.completionServerNames[connectionIdentity(sc)], sc, database)
}

// purgeCompletion drops every inventory read through sc, on disconnect.
func (a *App) purgeCompletion(sc *db.ServerConn) {
	a.purgeSettings(sc)
	a.purgeServerNames(sc)
	for key, inv := range a.completion {
		if inv.sc == sc || sc.IsEntra() && strings.HasPrefix(key, connectionIdentity(sc)+"\x00") {
			inv.load.Abandon()
			inv.names.purge(nil)
			if sc.IsEntra() {
				for _, ed := range inv.waiters {
					ed.CloseCompletion()
				}
				inv.waiters = nil
			}
			delete(a.completion, key)
		}
	}
}

// apply installs cat and rebuilds the indexes.
func (inv *completionInventory) apply(cat *pgmo.Catalog) {
	inv.catalog = cat
	inv.schemas = make(map[string]bool, len(cat.Schemas))
	for _, s := range cat.Schemas {
		inv.schemas[s] = true
	}
	inv.relations = map[string]map[string]*pgmo.CatalogRelation{}
	for i := range cat.Relations {
		r := &cat.Relations[i]
		m := inv.relations[r.Schema]
		if m == nil {
			m = map[string]*pgmo.CatalogRelation{}
			inv.relations[r.Schema] = m
		}
		m[r.Name] = r
	}
	inv.sequences = make(map[pgmo.ObjectName]bool, len(cat.Sequences))
	for _, n := range cat.Sequences {
		inv.sequences[n] = true
	}
	inv.identitySequences = make(map[pgmo.ObjectName]bool, len(cat.IdentitySequences))
	for _, n := range cat.IdentitySequences {
		inv.identitySequences[n] = true
	}
	inv.routines = map[string]map[string][]*pgmo.CatalogRoutine{}
	for i := range cat.Routines {
		r := &cat.Routines[i]
		m := inv.routines[r.Schema]
		if m == nil {
			m = map[string][]*pgmo.CatalogRoutine{}
			inv.routines[r.Schema] = m
		}
		m[r.Name] = append(m[r.Name], r)
	}
	inv.types = map[string]map[string]*pgmo.CatalogType{}
	for i := range cat.Types {
		t := &cat.Types[i]
		m := inv.types[t.Schema]
		if m == nil {
			m = map[string]*pgmo.CatalogType{}
			inv.types[t.Schema] = m
		}
		m[t.Name] = t
	}
	inv.foreignKeys = map[pgmo.ObjectName][]*pgmo.CatalogForeignKey{}
	for i := range cat.ForeignKeys {
		k := &cat.ForeignKeys[i]
		inv.foreignKeys[k.Table] = append(inv.foreignKeys[k.Table], k)
	}
}

// setConstraints indexes constraints by the table each is on.
func (inv *completionInventory) setConstraints(constraints []pgmo.CatalogConstraint) {
	inv.constraints = map[pgmo.ObjectName][]pgmo.CatalogConstraint{}
	for _, c := range constraints {
		inv.constraints[c.Table] = append(inv.constraints[c.Table], c)
	}
}

// relation finds schema.name, or a bare name through path, as the server
// resolves it: the first schema on the path holding the name.
func (inv *completionInventory) relation(path []string, schema, name string) *pgmo.CatalogRelation {
	if schema != "" {
		return inv.relations[schema][name]
	}
	for _, s := range path {
		if r := inv.relations[s][name]; r != nil {
			return r
		}
	}
	return nil
}

// routine finds the overloads of schema.name, or of a bare name through
// path (the first schema holding any: overload resolution across schemas
// is the server's, and the common case has one).
func (inv *completionInventory) routine(path []string, schema, name string) []*pgmo.CatalogRoutine {
	if schema != "" {
		return inv.routines[schema][name]
	}
	for _, s := range path {
		if r := inv.routines[s][name]; len(r) > 0 {
			return r
		}
	}
	return nil
}

// relationVisible reports whether a bare name finds r through path: no
// schema ahead of r's on the path holds the name, and r's is on it.
func (inv *completionInventory) relationVisible(path []string, r *pgmo.CatalogRelation) bool {
	return inv.relation(path, "", r.Name) == r
}

// searchPath is the path names resolve through by default: the catalog's
// (the database's pool sessions'); a query tab passes its own session's
// (sqlCompletion.searchPath).
func (inv *completionInventory) searchPath() []string {
	if inv.catalog == nil {
		return nil
	}
	return inv.catalog.SearchPath
}

// ready reports a snapshot to answer from, current or stale.
func (inv *completionInventory) ready() bool { return inv.catalog != nil }
