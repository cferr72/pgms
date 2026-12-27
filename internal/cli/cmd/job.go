package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/db"
)

// The job group: gossms's job.go over pg_cron's jobs, the TUI's pg_cron
// folder. A pg_cron job is one command on one schedule, so gossms's steps,
// schedules, categories and notifications have no counterpart; job_write.go
// has the changes.

// The job commands' own options.
const (
	optFailed      = "failed"
	optFailedSince = "failed-since"
	optSchedule    = "schedule"
	optCommand     = "command"
	optJobDatabase = "job-database"
	optJobUser     = "job-user"
	optInactive    = "inactive"
)

// defaultJobHistoryTop is job history --top's default.
const defaultJobHistoryTop = 20

// failedRunsRead caps job list --failed-since's history read: more failed
// runs than this in the window counts only the newest.
const failedRunsRead = 10000

// jobReadNeeds is where the jobs are and who sees them, said in every job
// command's help.
const jobReadNeeds = "The jobs are read in the database cron.database_name names, whichever -d reaches; a role that may " +
	"not read that setting (pg_read_all_settings) must connect to it. No pg_cron there: exit 11; no USAGE on its " +
	"schema cron: exit 9. A role sees only its own jobs and runs, a superuser every one."

// jobTimeHelp is what --since and --failed-since take.
const jobTimeHelp = "YYYY-MM-DD[THH:MM[:SS]] in UTC, as the times are printed, or with an offset (+01:00)"

const jobArgHelp = "The job's name, exactly; a whole number is its job_id"

// JobCommands is the job group: its node and its commands.
func JobCommands(d Deps) []*spec.Command {
	job := []spec.Arg{{Name: "job", Help: jobArgHelp, Required: true}}
	return append([]*spec.Command{
		{
			Path:    []string{"job"},
			Summary: "List pg_cron's jobs, show one, read its run history; create, change, stop and delete a job",
			Class:   spec.ClassRead,
		},
		{
			Path:    []string{"job", "list"},
			Summary: "List the pg_cron jobs: active, schedule, database, user, last run and its status, command",
			Description: "One row per job in cron.job, by job_id. last_status is pg_cron's own (succeeded, failed; " +
				"starting, connecting, sending or running for a run not finished), NULL when no run is recorded: " +
				"never run, cron.log_run off, or the rows deleted. pg_cron records no next run. --active keeps the " +
				"jobs switched on, --job-database those of one database. --failed-since keeps the jobs with a " +
				"failed run that started at or after the time, read from the run history — so a failure a later " +
				"success hid is found — and adds failed_runs and last_failure. " + jobReadNeeds,
			Options: append(ConnectOptions(),
				spec.Option{Name: optActive, Type: spec.TypeBool, Help: "Only active jobs"},
				spec.Option{Name: optJobDatabase, Type: spec.TypeString, Help: "Only jobs that run in this database (exact name)"},
				spec.Option{Name: optFailedSince, Type: spec.TypeString,
					Help: "Only jobs with a failed run since this time: " + jobTimeHelp},
			),
			Class: spec.ClassRead,
			Run:   d.jobList,
			Examples: []string{
				"pgms job list -p prod-ro",
				"pgms job list --failed-since 2026-12-20 -p prod-ro -o json",
				"pgms job list --active --job-database sales -p prod-ro",
			},
		},
		{
			Path:    []string{"job", "show"},
			Summary: "Show one job: its schedule, command, database, user and latest run",
			Description: "The job's record, its latest run and the message pg_cron recorded for it included (a failed " +
				"run's is the server's error). A job that does not exist, or that the role may not see, is exit 8; " +
				"a name several users' jobs have is exit 2, listing their ids. " + jobReadNeeds,
			Args:    job,
			Options: ConnectOptions(),
			Class:   spec.ClassRead,
			Run:     d.jobShow,
			Examples: []string{
				"pgms job show nightly-vacuum -p prod-ro",
				"pgms job show 12 -p prod-ro -o json",
			},
		},
		{
			Path:    []string{"job", "history"},
			Summary: "Read a job's run history: status, times and message",
			Description: "The job's rows in cron.job_run_details, newest first: message is the command tag of a run " +
				"that succeeded, the server's error of one that failed. --top caps the rows (default 20), --since " +
				"keeps the runs that started at or after the time, --failed the failed ones. pg_cron keeps every " +
				"row until someone deletes it, and records none with cron.log_run off (warned). A deleted job's " +
				"runs are not reached here: the job must exist (exit 8). " + jobReadNeeds,
			Args: job,
			Options: append(ConnectOptions(),
				spec.Option{Name: optTop, Type: spec.TypeInt, Default: strconv.Itoa(defaultJobHistoryTop),
					Help: "Keep this many runs, the newest first"},
				spec.Option{Name: optSince, Type: spec.TypeString, Help: "Only runs since this time: " + jobTimeHelp},
				spec.Option{Name: optFailed, Type: spec.TypeBool, Help: "Only failed runs"},
			),
			Class: spec.ClassRead,
			Run:   d.jobHistory,
			Examples: []string{
				"pgms job history nightly-vacuum --top 5 -p prod-ro",
				"pgms job history nightly-vacuum --failed --since 2026-12-01 -p prod-ro -o json",
			},
		},
	}, jobWriteCommands(d)...)
}

// --- shared -----------------------------------------------------------------

// readCron is pg_cron as sc's role sees it, refused when its jobs cannot be
// read; res's header then names the database they are in.
func readCron(ctx context.Context, sc *db.ServerConn, res *output.Result) (*pgmo.Cron, error) {
	c, err := sc.Server.Cron(ctx)
	if err != nil {
		return nil, readError(err)
	}
	if err := c.Available(); err != nil {
		e := readError(err)
		if !c.Installed && !c.SettingsVisible {
			e.Hint = "The role may not read cron.database_name, so only the connection's database was looked in: " +
				"add -d with the database pg_cron is in."
		}
		return nil, e
	}
	res.Database = c.Database().Name
	if !c.CanRead {
		return nil, output.NewError(output.CodePermissionDenied, "the role has no USAGE on schema cron",
			"A superuser grants it: GRANT USAGE ON SCHEMA cron TO <role>, in database "+pgsql.QuoteIdent(res.Database)+".")
	}
	if c.SettingsVisible && !c.Preloaded {
		res.Warnings = append(res.Warnings, "pg_cron is not in shared_preload_libraries: the scheduler is not running, "+
			"and no job runs.")
	}
	return c, nil
}

// connectCron is connectServer and readCron: what a job read does first.
func (d Deps) connectCron(ctx context.Context, inv *spec.Invocation, res *output.Result) (*pgmo.Cron, func(), error) {
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return nil, nil, err
	}
	c, err := readCron(ctx, sc, res)
	if err != nil {
		sc.Close()
		return nil, nil, err
	}
	return c, sc.Close, nil
}

// warnNoRunLog warns that runs go unrecorded.
func warnNoRunLog(c *pgmo.Cron, res *output.Result) {
	if c.SettingsVisible && c.Preloaded && !c.LogRun {
		res.Warnings = append(res.Warnings, "cron.log_run is off: runs are not recorded.")
	}
}

// findJob is the job arg names: a whole number is a job id, anything else a
// name, matched exactly.
func findJob(ctx context.Context, c *pgmo.Cron, arg string) (*pgmo.CronJob, error) {
	var j *pgmo.CronJob
	id, err := strconv.ParseInt(arg, 10, 64)
	if err == nil {
		j, err = c.JobByID(ctx, id)
	} else {
		j, err = c.JobByName(ctx, arg)
	}
	switch {
	case errors.Is(err, pgmo.ErrNotFound):
		return nil, output.NewError(output.CodeNotFound, fmt.Sprintf("no pg_cron job %s", arg),
			"`pgms job list` lists the jobs the role sees: its own, or every one for a superuser. A name is matched exactly.")
	case errors.Is(err, pgmo.ErrAmbiguous):
		return nil, usageError(fmt.Sprintf("several users have a job named %s", arg),
			"Give the job's id instead: `pgms job list` shows them.")
	case err != nil:
		return nil, readError(err)
	}
	return j, nil
}

// jobLabel names j in a message: its name, else its id.
func jobLabel(j *pgmo.CronJob) string {
	if j.Name != "" {
		return j.Name
	}
	return strconv.FormatInt(j.JobID, 10)
}

// readJobTime is the time option opt gives, the zero time when not given.
func readJobTime(inv *spec.Invocation, opt string) (time.Time, error) {
	if !inv.Given[opt] {
		return time.Time{}, nil
	}
	s := inv.Values[opt].(string)
	t, _, err := parseLogTime(optSince, s, time.UTC)
	if err != nil {
		return time.Time{}, usageError(fmt.Sprintf("--%s %q is not a time", opt, s), "Give "+jobTimeHelp+".")
	}
	return t, nil
}

// runMS is a run's duration in milliseconds, NULL while it runs.
func runMS(start, end time.Time) *string {
	if start.IsZero() || end.IsZero() {
		return nil
	}
	return msCell(end.Sub(start))
}

// --- job list ---------------------------------------------------------------

// jobFailures is one job's failed runs in job list --failed-since's window.
type jobFailures struct {
	runs int
	last time.Time
}

func (d Deps) jobList(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	since, err := readJobTime(inv, optFailedSince)
	if err != nil {
		return nil, err
	}
	database, _ := inv.Values[optJobDatabase].(string)
	if inv.Given[optJobDatabase] && database == "" {
		return nil, usageError("--job-database is empty", "Name a database, or leave --job-database out for every one.")
	}
	res := &output.Result{}
	c, done, err := d.connectCron(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()

	jobs, err := c.Jobs(ctx)
	if err != nil {
		return res, readError(err)
	}
	onlyActive := inv.Values[optActive].(bool)
	jobs = slices.DeleteFunc(jobs, func(j *pgmo.CronJob) bool {
		return (onlyActive && !j.Active) || (database != "" && j.Database != database)
	})

	failedOnly := inv.Given[optFailedSince]
	failures := map[int64]*jobFailures{}
	if failedOnly {
		warnNoRunLog(c, res)
		runs, err := c.SearchJobHistory(ctx, pgmo.CronJobHistoryFilter{Since: since,
			Statuses: []pgmo.CronRunStatus{pgmo.CronRunFailed}, Max: failedRunsRead})
		if err != nil {
			return res, readError(err)
		}
		if len(runs) == failedRunsRead {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%d or more failed runs since %s: only the newest %d were counted",
				failedRunsRead, recordTime(since), failedRunsRead))
		}
		for _, r := range runs {
			f := failures[r.JobID]
			if f == nil {
				f = &jobFailures{}
				failures[r.JobID] = f
			}
			f.runs++
			if r.Start.After(f.last) {
				f.last = r.Start
			}
		}
		jobs = slices.DeleteFunc(jobs, func(j *pgmo.CronJob) bool { return failures[j.JobID] == nil })
	}

	set := output.Set{Name: "jobs", Columns: []output.Column{
		{Name: "job_id", Type: "int8"}, {Name: "name", Type: "text", Nullable: true}, {Name: "active", Type: "bool"},
		{Name: "schedule", Type: "text"}, {Name: "database", Type: "text"}, {Name: "username", Type: "text"},
		{Name: "last_run", Type: "timestamptz", Nullable: true}, {Name: "last_status", Type: "text", Nullable: true},
		{Name: "last_duration_ms", Type: "numeric", Nullable: true}, {Name: "command", Type: "text"},
	}}
	if failedOnly {
		set.Columns = append(set.Columns, output.Column{Name: "failed_runs", Type: "int8"},
			output.Column{Name: "last_failure", Type: "timestamptz"})
	}
	for _, j := range jobs {
		row := []*string{int64Cell(j.JobID), nonEmpty(j.Name), boolCell(j.Active), ptr(j.Schedule), ptr(j.Database),
			ptr(j.Username), timeCell(j.LastRunStart), nonEmpty(string(j.LastRunStatus)),
			runMS(j.LastRunStart, j.LastRunEnd), ptr(j.Command)}
		if failedOnly {
			f := failures[j.JobID]
			row = append(row, ptr(strconv.Itoa(f.runs)), timeCell(f.last))
		}
		set.Rows = append(set.Rows, row)
	}
	set.TotalRowCount = len(set.Rows)
	res.Sets = []output.Set{set}
	return res, nil
}

// --- job show ---------------------------------------------------------------

func (d Deps) jobShow(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	c, done, err := d.connectCron(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()
	j, err := findJob(ctx, c, inv.Args[0])
	if err != nil {
		return res, err
	}
	warnNoRunLog(c, res)
	res.Fields = append(jobFields(j), lastRunFields(j)...)
	return res, nil
}

// idField is a job's or run's id as a record field, null for 0, none.
func idField(key string, id int64) output.Field {
	if id == 0 {
		return output.Field{Key: key, Null: true}
	}
	return output.Field{Key: key, Value: strconv.FormatInt(id, 10)}
}

// jobFields is a job's definition as a record; a job not made yet (a dry
// run) has no id. The envelope's database is pg_cron's, so the job's own is
// jobDatabase.
func jobFields(j *pgmo.CronJob) []output.Field {
	return []output.Field{
		idField("jobId", j.JobID),
		{Key: "name", Value: j.Name, Null: j.Name == ""},
		{Key: "active", Value: boolText(j.Active)},
		{Key: "schedule", Value: j.Schedule},
		{Key: "jobDatabase", Value: j.Database},
		{Key: "jobUser", Value: j.Username},
		{Key: "command", Value: j.Command, Verbatim: true},
	}
}

// lastRunFields is a job's latest recorded run, all null without one.
func lastRunFields(j *pgmo.CronJob) []output.Field {
	ms := output.Field{Key: "lastDurationMs", Null: true}
	if v := runMS(j.LastRunStart, j.LastRunEnd); v != nil {
		ms.Value, ms.Null = *v, false
	}
	return []output.Field{
		idField("lastRunId", j.LastRunID),
		{Key: "lastStatus", Value: string(j.LastRunStatus), Null: j.LastRunStatus == ""},
		timeField("lastRun", j.LastRunStart), ms,
		{Key: "lastMessage", Value: j.LastRunMessage, Null: j.LastRunMessage == "", Verbatim: true},
	}
}

// --- job history ------------------------------------------------------------

func (d Deps) jobHistory(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	top := inv.Values[optTop].(int)
	if top < 1 {
		return nil, usageError(fmt.Sprintf("--top: %d is not a number of runs", top), "Give the number of runs to keep, 1 or more.")
	}
	f := pgmo.CronJobHistoryFilter{Max: top}
	var err error
	if f.Since, err = readJobTime(inv, optSince); err != nil {
		return nil, err
	}
	if inv.Values[optFailed].(bool) {
		f.Statuses = []pgmo.CronRunStatus{pgmo.CronRunFailed}
	}
	res := &output.Result{}
	c, done, err := d.connectCron(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()
	j, err := findJob(ctx, c, inv.Args[0])
	if err != nil {
		return res, err
	}
	warnNoRunLog(c, res)
	f.JobID = j.JobID
	runs, err := c.SearchJobHistory(ctx, f)
	if err != nil {
		return res, readError(err)
	}
	res.Fields = jobFields(j)[:2]
	res.Sets = []output.Set{runsSet("history", runs)}
	return res, nil
}

// runsSet is a job's runs, as job history and job stop show them.
func runsSet(name string, runs []*pgmo.CronJobRun) output.Set {
	set := output.Set{Name: name, Columns: []output.Column{
		{Name: "run_id", Type: "int8"}, {Name: "status", Type: "text"},
		{Name: "start", Type: "timestamptz", Nullable: true}, {Name: "end", Type: "timestamptz", Nullable: true},
		{Name: "duration_ms", Type: "numeric", Nullable: true}, {Name: "pid", Type: "int4", Nullable: true},
		{Name: "message", Type: "text", Nullable: true},
	}}
	for _, r := range runs {
		var pid *string
		if r.PID != 0 {
			pid = ptr(strconv.Itoa(r.PID))
		}
		set.Rows = append(set.Rows, []*string{int64Cell(r.RunID), ptr(string(r.Status)), timeCell(r.Start),
			timeCell(r.End), runMS(r.Start, r.End), pid, nonEmpty(r.Message)})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
