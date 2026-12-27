package serverlog

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

func deadlockEntry(waits string) *Deadlock {
	return DecodeDeadlock(&pgmo.LogEntry{SQLState: "40P01", PID: 1, Detail: waits})
}

func resources(d *Deadlock) []string {
	var out []string
	for _, p := range d.Report.Processes {
		out = append(out, d.Resource(p))
	}
	return out
}

// A lock's relation is named in its own database, beside its OID; what is
// gone, or of a database that is, keeps the server's words.
func TestNameDeadlocks(t *testing.T) {
	d := deadlockEntry("Process 1 waits for ShareLock on tuple (0,1) of relation 16384 of database 5; blocked by process 2.\n" +
		"Process 2 waits for ShareLock on relation 16385 of database 5; blocked by process 3.\n" +
		"Process 3 waits for ShareLock on relation 16384 of database 9; blocked by process 4.\n" +
		"Process 4 waits for ExclusiveLock on advisory lock [5,7,8,2]; blocked by process 1.")
	plain := resources(d)
	if want := "tuple (0,1) of relation 16384 of database 5"; plain[0] != want {
		t.Errorf("before the names: %q", plain[0])
	}
	f := pgmotest.New(t)
	tx, b := uint32(pgtype.TextOID), uint32(pgtype.BoolOID)
	ta := uint32(pgtype.TextArrayOID)
	f.On("FROM pg_catalog.pg_database d", func(pgmotest.Query) pgmotest.Result {
		return pgmotest.Result{Types: []uint32{pgtype.OIDOID, tx, tx, tx, tx, tx, tx, tx, tx, tx, b, b, pgtype.Int4OID, tx, ta, b, ta, ta, ta, pgtype.BoolArrayOID, tx},
			Rows: [][]any{{uint32(5), "shop", "postgres", "UTF8", "c", "C", "C", "", "", "", false, true, -1, "pg_default", nil, true,
				[]string{""}, []string{"postgres"}, []string{"CONNECT"}, []bool{false}, ""}}}
	})
	f.Database("shop").On("FROM pg_catalog.pg_class c", func(pgmotest.Query) pgmotest.Result {
		return pgmotest.Result{Types: []uint32{pgtype.OIDOID, tx, tx}, Rows: [][]any{{uint32(16384), "app", "Orders"}}}
	})
	NameDeadlocks(context.Background(), f.Server(), []*Deadlock{d})
	want := []string{`tuple (0,1) of relation app."Orders" (16384) of database shop`, "relation 16385 of database shop",
		"relation 16384 of database 9", "advisory lock [5,7,8,2]"}
	if got := resources(d); !slices.Equal(got, want) {
		t.Errorf("named %q, want %q", got, want)
	}
	if got := d.Relations(); !slices.Equal(got, []string{`app."Orders"`, "16385", "16384"}) {
		t.Errorf("relations %q", got)
	}
}

// A deadlock over rows names nothing by OID, so nothing is read (the fake
// refuses any query); an entry that is unreadable, or no deadlock's, is told
// apart.
func TestDeadlocksWithNothingToName(t *testing.T) {
	d := deadlockEntry("Process 1 waits for ShareLock on transaction 7; blocked by process 2.\nProcess 2 waits for ShareLock on transaction 8; blocked by process 1.")
	unread := deadlockEntry("Prozess 1 wartet")
	if unread == nil || unread.Report != nil || unread.Relations() != nil {
		t.Errorf("unreadable: %+v", unread)
	}
	NameDeadlocks(context.Background(), pgmotest.New(t).Server(), []*Deadlock{d, unread})
	if got := resources(d); !slices.Equal(got, []string{"transaction 7", "transaction 8"}) || d.Relations() != nil {
		t.Errorf("%q, %q", got, d.Relations())
	}
	if DecodeDeadlock(&pgmo.LogEntry{SQLState: "40001"}) != nil {
		t.Error("a serialization failure is taken for a deadlock")
	}
}
