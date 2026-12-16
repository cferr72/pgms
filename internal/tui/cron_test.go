package tui

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// cronSetupTypes is pgmo's cronQuery's columns, in its SELECT order.
var cronSetupTypes = []uint32{pgtype.BoolOID, pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.TextOID,
	pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.TextOID,
	pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID}

// onCron answers Server.Cron on f: cron.database_name unreadable (so the
// connected database is read), and the extension installed there or not.
func onCron(f *pgmotest.Fake, installed bool) {
	f.On("WHERE c.name = 'cron.database_name'", rowsOf([]uint32{pgtype.TextOID}, []any{""}))
	version := ""
	if installed {
		version = "1.6"
	}
	f.On("x.extname = 'pg_cron'", rowsOf(cronSetupTypes,
		[]any{installed, version, false, false, "", "", "", false, false, false, "", installed, false, installed}))
}

// The server lists its pg_cron folder only where the extension is
// installed, bound to the database it is installed in.
func TestServerListsPgCronWhereInstalled(t *testing.T) {
	for _, installed := range []bool{false, true} {
		f, l := fakeLoader(t)
		onCron(f, installed)
		server, err := loadServerChildren(l, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"Databases", "Roles", "Tablespaces", "Settings", "Replication"}
		if installed {
			want = append(want, "pg_cron")
		}
		if got := labels(server); !slices.Equal(got, want) {
			t.Errorf("installed %v: server children = %v, want %v", installed, got, want)
		}
		if installed {
			if got := server[len(server)-1].data; got.Type != NodeCron || got.DBName != pgmotest.DefaultDatabase {
				t.Errorf("pg_cron folder = %v in %q, want NodeCron in %q", got.Type, got.DBName, pgmotest.DefaultDatabase)
			}
			cron, err := loadCronChildren(l, server[len(server)-1])
			if err != nil {
				t.Fatal(err)
			}
			if got := labels(cron); !slices.Equal(got, []string{"Jobs", "Job History"}) {
				t.Errorf("pg_cron children = %v", got)
			}
			for _, c := range cron {
				if c.data.DBName != pgmotest.DefaultDatabase {
					t.Errorf("%s: DBName %q, want pg_cron's database", c.label, c.data.DBName)
				}
			}
		}
	}
}

// cronJobTypes is pgmo's cronJobSelect's columns.
var cronJobTypes = []uint32{pgtype.Int8OID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
	pgtype.TextOID, pgtype.TextOID, pgtype.Int4OID, pgtype.BoolOID,
	pgtype.Int8OID, pgtype.TextOID, pgtype.TextOID, pgtype.TimestamptzOID, pgtype.TimestamptzOID}

// A job is named by its id; one without a name is labelled with it, an
// inactive one marked and dimmed, and its record names it, not its id.
func TestCronJobsListing(t *testing.T) {
	f, l := fakeLoader(t)
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	f.On("FROM cron.job j", rowsOf(cronJobTypes,
		[]any{int64(1), "nightly", "0 3 * * *", "VACUUM", "app", "radu", "localhost", int32(5432), true,
			int64(9), "succeeded", "VACUUM", start, start.Add(1500 * time.Millisecond)},
		[]any{int64(2), "", "30 seconds", "SELECT 1", "app", "radu", "localhost", int32(5432), false,
			int64(0), "", "", nil, nil}))
	folder := l.folder(NodeCronJobs, pgmotest.DefaultDatabase)
	jobs, err := loadCronJobsChildren(l, folder)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := labels(jobs), []string{"nightly", "(job 2) (Disabled)"}; !slices.Equal(got, want) {
		t.Fatalf("jobs = %v, want %v", got, want)
	}
	if jobs[0].data.Name != "1" || cronJobID(jobs[1]) != 2 || jobs[0].data.Disabled || !jobs[1].data.Disabled {
		t.Errorf("job nodes = %+v, %+v: want named by id, the inactive one dimmed", jobs[0].data, jobs[1].data)
	}
	if got := cronJobName(jobs[1]); got != "(job 2)" {
		t.Errorf("unnamed job's name = %q", got)
	}
	cells := jobs[0].detail.cells
	if len(cells) != len(cronJobColumns) || cells[0] != "nightly" || cells[9] != "1.5s" || cells[8] != "succeeded" {
		t.Errorf("job row = %q", cells)
	}
	props := jobs[0].detailProps(cronJobColumns)
	if !reflect.DeepEqual(props[0], []string{"Name", "nightly"}) {
		t.Errorf("job record starts %q, want its name", props[0])
	}
}

// View History reads one job's runs, or every job's.
func TestCronJobHistoryQuery(t *testing.T) {
	if q := cronJobHistoryQuery(7); !strings.Contains(q, "WHERE  d.jobid = 7") {
		t.Errorf("one job's history:\n%s", q)
	}
	if q := cronJobHistoryQuery(0); strings.Contains(q, "WHERE") {
		t.Errorf("every job's history is narrowed:\n%s", q)
	}
}

// Job Properties is read only for a role that may not call cron.alter_job.
func TestCronAlterReason(t *testing.T) {
	for _, c := range []struct {
		cron pgmo.Cron
		ok   bool
	}{
		{pgmo.Cron{CanRead: true, CanAlterJob: true}, true},
		{pgmo.Cron{CanRead: true}, false},
		{pgmo.Cron{}, false},
	} {
		if got := cronAlterReason(&c.cron) == ""; got != c.ok {
			t.Errorf("%+v: may alter %v, want %v", c.cron, got, c.ok)
		}
	}
	if got := cronRunDuration(time.Time{}, time.Now()); got != "" {
		t.Errorf("a run never started took %q", got)
	}
}
