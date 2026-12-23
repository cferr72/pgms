package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// cronFake is a server whose pg_cron lives in database crondb.
type cronFake struct {
	setup   []any // Database.Cron's row
	status  string
	pid     int32 // the running run's process, as pg_stat_activity has it
	role    string
	sent    []string
	filter  []any     // the last history read's arguments
	lag     int       // history reads a cancelled run still shows running in
	started time.Time // the process's
	latest  string    // job 3's last status, "running" when empty
}

func newCronFake() *cronFake {
	return &cronFake{status: "running", pid: 77, role: "alice",
		setup: []any{true, "1.6", true, true, "crondb", "GMT", "5", true, true, false, "localhost", true, true, true}}
}

func oids(o uint32, n int) []uint32 { return slices.Repeat([]uint32{o}, n) }

var (
	cronSetupTypes = slices.Concat(oids(pgtype.BoolOID, 1), oids(pgtype.TextOID, 1), oids(pgtype.BoolOID, 2),
		oids(pgtype.TextOID, 3), oids(pgtype.BoolOID, 3), oids(pgtype.TextOID, 1), oids(pgtype.BoolOID, 3))
	cronJobTypes = slices.Concat(oids(pgtype.Int8OID, 1), oids(pgtype.TextOID, 5), oids(pgtype.TextOID, 1),
		oids(pgtype.Int4OID, 1), oids(pgtype.BoolOID, 1), oids(pgtype.Int8OID, 1), oids(pgtype.TextOID, 2),
		oids(pgtype.TimestamptzOID, 2))
	cronRunTypes = slices.Concat(oids(pgtype.Int8OID, 2), oids(pgtype.TextOID, 1), oids(pgtype.Int4OID, 1),
		oids(pgtype.TextOID, 5), oids(pgtype.TimestamptzOID, 2))
	cronT0 = time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
)

func (c *cronFake) server(t *testing.T) *pgmotest.Fake {
	f := pgmotest.New(t)
	f.On("JOIN pg_catalog.pg_tablespace t", pgmotest.Rows())
	f.On("c.name = 'cron.database_name'", pgmotest.Rows([]any{"crondb"}))
	f.On("a.pid = $1", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: monSessionTypes}
		if fmt.Sprint(q.Arg(0)) == fmt.Sprint(c.pid) {
			r.Rows = [][]any{monSessionRow(pgmo.Session{PID: int(c.pid), Database: "sales", Role: c.role, BackendType: "pg_cron", BackendStart: c.started})}
		}
		return r
	})
	f.On("pg_cancel_backend(", func(q pgmotest.Query) pgmotest.Result {
		c.sent = append(c.sent, strings.TrimSpace(q.Bound()))
		c.status = "failed"
		return pgmotest.Rows([]any{true})(q)
	})
	d := f.Database("crondb")
	d.On("pg_catalog.pg_extension x", func(pgmotest.Query) pgmotest.Result {
		return pgmotest.Result{Types: cronSetupTypes, Rows: [][]any{c.setup}}
	})
	jobs := [][]any{
		{int64(3), "nightly", "0 3 * * *", "VACUUM", "sales", "alice", "localhost", int32(5432), true,
			int64(41), cmp.Or(c.latest, "running"), "", cronT0, nil},
		{int64(4), "", "30 seconds", "SELECT 1", "crondb", "bob", "localhost", int32(5432), false,
			int64(40), "failed", "ERROR: no", cronT0, cronT0.Add(1500 * time.Millisecond)},
		{int64(5), "dup", "@daily", "SELECT 2", "crondb", "alice", "localhost", int32(5432), true, int64(0), "", "", nil, nil},
		{int64(6), "dup", "@daily", "SELECT 2", "crondb", "bob", "localhost", int32(5432), true, int64(0), "", "", nil, nil},
	}
	d.On("FROM cron.job j", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: cronJobTypes}
		for _, j := range jobs {
			switch {
			case strings.Contains(q.Text, "j.jobid = $1") && fmt.Sprint(j[0]) != fmt.Sprint(q.Arg(0)),
				strings.Contains(q.Text, "j.jobname = $1") && j[1] != q.Arg(0):
				continue
			}
			r.Rows = append(r.Rows, j)
		}
		return r
	})
	d.On("FROM cron.job_run_details d\nLEFT JOIN cron.job j", func(q pgmotest.Query) pgmotest.Result {
		c.filter = q.Args
		r := pgmotest.Result{Types: cronRunTypes}
		add := func(run, job int64, status, message string, at time.Time, end any) {
			// A status filter is an array argument.
			if i := slices.IndexFunc(q.Args, func(a any) bool { _, ok := a.([]string); return ok }); i >= 0 &&
				!slices.Contains(q.Args[i].([]string), status) {
				return
			}
			r.Rows = append(r.Rows, []any{run, job, "nightly", int32(77), "sales", "alice", "VACUUM", status, message, at, end})
		}
		if c.status != "" {
			status := c.status
			if len(c.sent) > 0 && c.lag > 0 {
				c.lag--
				status = "running"
			}
			var end any
			if status == "succeeded" {
				end = cronT0.Add(time.Second)
			}
			add(41, 3, status, "", cronT0, end)
		}
		add(39, 3, "failed", "ERROR: disk full", cronT0.Add(-24*time.Hour), cronT0.Add(-24*time.Hour+time.Second))
		add(38, 3, "failed", "ERROR: disk full", cronT0.Add(-48*time.Hour), cronT0.Add(-48*time.Hour+time.Second))
		return r
	})
	write := func(q pgmotest.Query) pgmotest.Result {
		c.sent = append(c.sent, strings.TrimSpace(q.Bound()))
		return pgmotest.Rows([]any{int64(3)})(q)
	}
	d.On("SELECT cron.schedule", write)
	d.OnExec("SELECT cron.", write)
	return f
}

// runJob runs a job command as alice over c.
func runJob(t *testing.T, c *cronFake, argv ...string) (int, map[string]any) {
	t.Helper()
	d := newQueryHarness(t).deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return &db.ServerConn{Server: c.server(t).Server(), Opts: config.Connection{User: "alice"}}, nil
	}
	argv = slices.Concat([]string{"job"}, argv, []string{"--server", "db1", "-o", "json"})
	r := runTree(t, context.Background(), newCommandTree(d), argv...)
	return r.exit, envelope(t, r.stdout)
}

func TestJobReads(t *testing.T) {
	exit, env := runJob(t, newCronFake(), "list")
	want := []string{
		"[3 nightly true 0 3 * * * sales alice 2026-12-20 03:00:00.000Z running <nil> VACUUM]",
		"[4 <nil> false 30 seconds crondb bob 2026-12-20 03:00:00.000Z failed 1500.000 SELECT 1]",
		"[5 dup true @daily crondb alice <nil> <nil> <nil> SELECT 2]",
		"[6 dup true @daily crondb bob <nil> <nil> <nil> SELECT 2]"}
	if got := setRows(t, env); exit != 0 || !slices.Equal(got, want) || env["database"] != "crondb" {
		t.Errorf("list: exit %d, database %v, rows\n%s", exit, env["database"], strings.Join(got, "\n"))
	}
	if _, env = runJob(t, newCronFake(), "list", "--active", "--job-database", "sales"); len(setRows(t, env)) != 1 {
		t.Errorf("filtered list: %v", setRows(t, env))
	}

	// A zoneless time is UTC; the failures are counted per job.
	c := newCronFake()
	exit, env = runJob(t, c, "list", "--failed-since", "2026-12-01")
	if got := setRows(t, env); exit != 0 || len(got) != 1 || !strings.HasSuffix(got[0], "VACUUM 2 2026-12-19 03:00:00.000Z]") {
		t.Errorf("--failed-since: exit %d, %v", exit, got)
	}
	if at, ok := c.filter[0].(time.Time); !ok || !at.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("--failed-since sent %v", c.filter)
	}

	exit, env = runJob(t, newCronFake(), "show", "4")
	data, _ := env["data"].(map[string]any)
	if exit != 0 || data["name"] != nil || data["command"] != "SELECT 1" || data["lastMessage"] != "ERROR: no" || data["lastDurationMs"] != "1500.000" {
		t.Errorf("show 4: exit %d, %v", exit, data)
	}

	c = newCronFake()
	exit, env = runJob(t, c, "history", "nightly", "--failed", "--top", "7", "--since", "2026-12-01T10:00+02:00")
	if got := setRows(t, env); exit != 0 || len(got) != 2 ||
		got[0] != "[39 failed 2026-12-19 03:00:00.000Z 2026-12-19 03:00:01.000Z 1000.000 77 ERROR: disk full]" {
		t.Errorf("history: exit %d, %v", exit, got)
	}
	if fmt.Sprint(c.filter[0]) != "3" || !c.filter[1].(time.Time).Equal(time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)) ||
		fmt.Sprint(c.filter[len(c.filter)-1]) != "7" {
		t.Errorf("history sent %v", c.filter)
	}
}

func TestJobReadRefusals(t *testing.T) {
	setup := func(i int, v any) *cronFake {
		c := newCronFake()
		c.setup[i] = v
		return c
	}
	for _, c := range []struct {
		name string
		fake *cronFake
		argv string
		exit int
		says string
	}{
		{"not installed", setup(0, false), "list", 11, "not installed"},
		{"old", setup(1, "1.3"), "list", 11, "older than 1.4"},
		{"no USAGE", setup(11, false), "list", 9, "GRANT USAGE ON SCHEMA cron"},
		{"unknown name", newCronFake(), "show gone", 8, "pgms job list"},
		{"a name is not folded", newCronFake(), "show Nightly", 8, ""},
		{"unknown id", newCronFake(), "history 99", 8, ""},
		{"two users' name", newCronFake(), "show dup", 2, "job's id"},
		{"bad time", newCronFake(), "history 3 --since yesterday", 2, "in UTC"},
		{"empty time", newCronFake(), "list --failed-since=", 2, "in UTC"},
		{"no rows", newCronFake(), "history 3 --top 0", 2, "--top"},
	} {
		if exit, env := runJob(t, c.fake, strings.Fields(c.argv)...); exit != c.exit || !strings.Contains(errorLine(env), c.says) {
			t.Errorf("%s: exit %d, %s; want %d, …%s…", c.name, exit, errorLine(env), c.exit, c.says)
		}
	}
	for i, says := range map[int]string{3: "shared_preload_libraries", 8: "cron.log_run is off"} {
		if exit, env := runJob(t, setup(i, false), "history", "3"); exit != 0 || !strings.Contains(strings.Join(warnings(env), " "), says) {
			t.Errorf("setup %d off: exit %d, warnings %q", i, exit, warnings(env))
		}
	}
}

func TestJobWrites(t *testing.T) {
	denied := func(i int) *cronFake {
		c := newCronFake()
		c.setup[i] = false
		return c
	}
	create := []string{"create", "new", "--schedule", "@daily", "--command", "SELECT 'x'"}
	for _, c := range []struct {
		name string
		fake *cronFake
		argv []string
		exit int
		want []string
	}{
		{"create", newCronFake(), create, 0, []string{"SELECT cron.schedule('new', '@daily', 'SELECT ''x''')"}},
		{"create, no schedule", newCronFake(), create[:2], 2, nil},
		{"create, a number", newCronFake(), append([]string{"create", "12"}, create[2:]...), 2, nil},
		{"create, no such database", newCronFake(), slices.Concat(create, []string{"--job-database", "gone"}), 8, nil},
		{"create inactive", newCronFake(), slices.Concat(create, []string{"--inactive"}), 0,
			[]string{"SELECT cron.schedule_in_database('new', '@daily', 'SELECT ''x''', 'crondb', NULL::pg_catalog.text, false::boolean)"}},
		{"create inactive, denied", denied(12), slices.Concat(create, []string{"--inactive"}), 9, nil},
		{"create, denied elsewhere only", denied(12), create, 0, []string{"SELECT cron.schedule('new', '@daily', 'SELECT ''x''')"}},
		{"set", newCronFake(), []string{"set", "nightly", "--no-active", "--schedule", "@hourly"}, 0,
			[]string{"SELECT cron.alter_job(job_id => 3::bigint, schedule => '@hourly'::pg_catalog.text, active => false::boolean)"}},
		{"set nothing", newCronFake(), []string{"set", "nightly"}, 2, nil},
		{"set empty", newCronFake(), []string{"set", "nightly", "--command", " "}, 2, nil},
		{"set, denied", denied(13), []string{"set", "nightly", "--active"}, 9, nil},
		{"delete", newCronFake(), []string{"delete", "nightly", "--confirm", "nightly"}, 0, []string{"SELECT cron.unschedule(3::bigint)"}},
		{"delete unconfirmed", newCronFake(), []string{"delete", "nightly", "--confirm", "3"}, 7, nil},
		{"stop", newCronFake(), []string{"stop", "nightly"}, 0, []string{"SELECT pg_catalog.pg_cancel_backend(77)"}},
	} {
		exit, env := runJob(t, c.fake, slices.Concat(c.argv, []string{"--allow", "admin"})...)
		if exit != c.exit || !slices.Equal(c.fake.sent, c.want) {
			t.Errorf("%s: exit %d, sent %q; want %d, %q\n%v", c.name, exit, c.fake.sent, c.exit, c.want, env["errors"])
		}
		if c.exit != 0 {
			continue
		}
		// The dry run prints what the real one sent, and sends nothing.
		c.fake.sent, c.fake.status = nil, "running"
		exit, env = runJob(t, c.fake, slices.Concat(c.argv, []string{"--allow", "admin", "--dry-run"})...)
		data, _ := env["data"].(map[string]any)
		if sql, _ := data["sql"].(string); exit != 0 || len(c.fake.sent) != 0 || strings.TrimSpace(sql) != c.want[0]+";" {
			t.Errorf("%s --dry-run: exit %d, sent %q, sql %q", c.name, exit, c.fake.sent, sql)
		}
		c.fake.sent = nil
		if exit, _ := runJob(t, c.fake, slices.Concat(c.argv, []string{"--allow", "ddl"})...); exit != 7 || len(c.fake.sent) != 0 {
			t.Errorf("%s --allow ddl: exit %d, sent %q", c.name, exit, c.fake.sent)
		}
	}
}

// job create refuses the name the same user already has: pg_cron would
// replace that job.
func TestJobCreateExisting(t *testing.T) {
	c := newCronFake()
	exit, env := runJob(t, c, "create", "nightly", "--schedule", "@daily", "--command", "SELECT 1", "--allow", "admin")
	if exit != 2 || len(c.sent) != 0 || !strings.Contains(errorLine(env), "id 3") {
		t.Errorf("exit %d, sent %q, %s", exit, c.sent, errorLine(env))
	}
}

// job stop signals only a process that is still the run's.
func TestJobStopNothingRunning(t *testing.T) {
	for name, set := range map[string]func(*cronFake){
		"no run":            func(c *cronFake) { c.status = "" },
		"process gone":      func(c *cronFake) { c.pid = 78 },
		"another's process": func(c *cronFake) { c.role = "bob" },
	} {
		c := newCronFake()
		set(c)
		exit, env := runJob(t, c, "stop", "3", "--allow", "admin")
		data, _ := env["data"].(map[string]any)
		if exit != 0 || len(c.sent) != 0 || data["stopped"] != "false" || !strings.Contains(strings.Join(warnings(env), " "), "no run under way") {
			t.Errorf("%s: exit %d, sent %q, %v, %q", name, exit, c.sent, data, warnings(env))
		}
	}
	// The run is watched until it has ended.
	c := newCronFake()
	c.lag = 2
	if _, env := runJob(t, c, "stop", "3", "--allow", "admin"); env["data"].(map[string]any)["stopped"] != "true" ||
		!strings.Contains(setRows(t, env)[0], "failed") {
		t.Errorf("a stopped run: %v", env)
	}
}

// A background worker's run reads succeeded after its first statement: while
// the worker that started before that is there, job stop cancels it.
func TestJobStopLaterStatement(t *testing.T) {
	for _, tc := range []struct {
		name    string
		started time.Time
		stopped string
	}{
		{"the run's worker", cronT0, "true"},
		{"a later worker with its pid", cronT0.Add(time.Hour), "false"},
	} {
		c := newCronFake()
		c.status, c.started = "succeeded", tc.started
		c.latest = "succeeded"
		exit, env := runJob(t, c, "stop", "3", "--allow", "admin")
		data, _ := env["data"].(map[string]any)
		if exit != 0 || data["stopped"] != tc.stopped || (len(c.sent) == 1) != (tc.stopped == "true") {
			t.Errorf("%s: exit %d, sent %q, %v, %q", tc.name, exit, c.sent, data, warnings(env))
		}
	}
}

// A dry run's record is the job as it would be made.
func TestJobCreateDryRunRecord(t *testing.T) {
	_, env := runJob(t, newCronFake(), "create", "new", "--schedule", "@daily", "--command", "SELECT 1", "--inactive",
		"--allow", "admin", "--dry-run")
	data, _ := env["data"].(map[string]any)
	if data["jobId"] != nil || data["active"] != "false" || data["jobDatabase"] != "crondb" || data["jobUser"] != "alice" {
		t.Errorf("record %v", data)
	}
}

// pg_cron cancels the run under way of a job deleted or switched off, and how
// depends on cron.use_background_workers. A background worker's run reads
// succeeded from its first statement on.
func TestJobRemovedWhileRunning(t *testing.T) {
	for _, argv := range [][]string{{"delete", "nightly", "--confirm", "nightly"}, {"set", "nightly", "--no-active"}} {
		for _, tc := range []struct {
			name, status string
			visible      bool // the cron.* settings
			background   bool
			started      time.Time // the process
			says         string    // "" for no warning
		}{
			{"worker", "running", true, true, cronT0, "transaction rolled back"},
			{"worker, a later statement", "succeeded", true, true, cronT0, "transaction rolled back"},
			{"worker, ended", "succeeded", true, true, cronT0.Add(time.Hour), ""},
			{"libpq", "running", true, false, cronT0, "Here only its connection is closed"},
			{"settings hidden", "running", false, false, cronT0, "rolled back. With cron.use_background_workers off only its connection"},
		} {
			c := newCronFake()
			c.status, c.latest, c.started = tc.status, tc.status, tc.started
			c.setup[2], c.setup[7] = tc.visible, tc.background
			exit, env := runJob(t, c, slices.Concat(argv, []string{"--allow", "admin"})...)
			w := strings.Join(warnings(env), " ")
			if exit != 0 || !strings.Contains(w, tc.says) || strings.Contains(w, "pg_cron cancels it") != (tc.says != "") {
				t.Errorf("%s, %s: exit %d, warnings %q; want …%s…", argv[0], tc.name, exit, w, tc.says)
			}
		}
	}
}
