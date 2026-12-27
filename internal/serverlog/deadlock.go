package serverlog

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
)

// Deadlock is a deadlock's log entry decoded, with the relations and databases
// its locks name by OID put into words, for the Server Log viewer and `monitor
// deadlocks`.
type Deadlock struct {
	Entry *pgmo.LogEntry
	// Report is nil when the entry's detail could not be read
	// (pgmo.DecodeDeadlockReport): the entry is still a deadlock's.
	Report *pgmo.DeadlockReport

	names deadlockNames
}

// deadlockNames are the databases' names, and the relations' by database.
type deadlockNames struct {
	databases map[pgmo.OID]string
	relations map[pgmo.OID]map[pgmo.OID]pgmo.ObjectName
}

// DecodeDeadlock is e as a Deadlock, nil when it is another entry. Its
// resources are in the server's words until NameDeadlocks.
func DecodeDeadlock(e *pgmo.LogEntry) *Deadlock {
	if !e.IsDeadlock() {
		return nil
	}
	r, err := pgmo.DecodeDeadlockReport(e)
	if err != nil {
		return &Deadlock{Entry: e}
	}
	return &Deadlock{Entry: e, Report: r}
}

// NameDeadlocks reads the names of the databases and relations the locks of
// found name. They are the names of now: what was dropped since, or is in a
// database the role cannot connect to, keeps its OID. It reads nothing when no
// lock names either, which is so of a deadlock over rows.
func NameDeadlocks(ctx context.Context, srv *pgmo.Server, found []*Deadlock) {
	need := map[pgmo.OID][]pgmo.OID{}
	for _, d := range found {
		for _, p := range d.processes() {
			db, rel := p.Resource.Database, p.Resource.Relation
			switch {
			case db == 0 && rel == 0:
			case rel == 0: // the database alone
				need[db] = slices.Clip(need[db])
			case !slices.Contains(need[db], rel):
				need[db] = append(need[db], rel)
			}
		}
	}
	if len(need) == 0 {
		return
	}
	dbs, err := srv.Databases(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return
	}
	names := deadlockNames{databases: map[pgmo.OID]string{}, relations: map[pgmo.OID]map[pgmo.OID]pgmo.ObjectName{}}
	for _, d := range dbs {
		names.databases[d.OID] = d.Name
	}
	for db, oids := range need {
		name := names.databases[db]
		if db == 0 { // a shared catalog, which every database lists
			name = srv.CurrentDatabase()
		}
		if name == "" || len(oids) == 0 {
			continue
		}
		if n, err := srv.DatabaseRef(name).RelationNames(ctx, oids); err == nil {
			names.relations[db] = n
		}
	}
	for _, d := range found {
		d.names = names
	}
}

func (d *Deadlock) processes() []pgmo.DeadlockProcess {
	if d.Report == nil {
		return nil
	}
	return d.Report.Processes
}

func oidText(o pgmo.OID) string { return strconv.FormatUint(uint64(o), 10) }

// Resource is what p waited to lock, in the server's words with the names of
// what they give as OIDs: "relation app.orders (16384) of database shop".
func (d *Deadlock) Resource(p pgmo.DeadlockProcess) string {
	res := p.Resource
	text, inDatabase := strings.CutSuffix(res.Text, " of database "+oidText(res.Database))
	if n, ok := d.names.relations[res.Database][res.Relation]; ok {
		text = strings.TrimSuffix(text, oidText(res.Relation)) + n.QualifiedName() + " (" + oidText(res.Relation) + ")"
	}
	if !inDatabase { // a transaction, an advisory lock
		return text
	}
	if name := d.names.databases[res.Database]; name != "" {
		return text + " of database " + name
	}
	return text + " of database " + oidText(res.Database)
}

// Relations are the names of the relations locked, each once; one without a
// known name is its OID. None is usual: a wait for a row names no relation.
func (d *Deadlock) Relations() []string {
	var out []string
	for _, p := range d.processes() {
		if p.Resource.Relation == 0 {
			continue
		}
		name := oidText(p.Resource.Relation)
		if n, ok := d.names.relations[p.Resource.Database][p.Resource.Relation]; ok {
			name = n.QualifiedName()
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
