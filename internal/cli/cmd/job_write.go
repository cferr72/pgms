package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgmo"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/db"
)

// job create, set, stop and delete: the TUI's New Job, Job Properties,
// Enable/Disable Job and Delete Job, over cron.schedule, cron.alter_job and
// cron.unschedule. All are admin: a job is SQL that runs again and again
// with nobody watching. gossms's job start has no counterpart (pg_cron runs
// a job on its schedule only); its job stop is a cancel of the run's process.

const scheduleHelp = "Cron expression in the scheduler's time zone (\"5 4 * * *\", @daily, $ for the month's last day) " +
	"or \"[1-59] seconds\""

func jobWriteCommands(d Deps) []*spec.Command {
	job := []spec.Arg{{Name: "job", Help: jobArgHelp, Required: true}}
	return []*spec.Command{
		{
			Path:    []string{"job", "create"},
			Summary: "Schedule a new pg_cron job",
			Description: "cron.schedule, or cron.schedule_in_database when --job-database, --job-user or --inactive asks " +
				"for it (EXECUTE on that function is not PUBLIC's: exit 9 without). Needs --allow admin. pg_cron would " +
				"replace a job of the same name and user; here that is exit 2 (job set changes it). The database and " +
				"the user must exist (exit 8); naming another user needs a superuser. The schedule is pg_cron's to " +
				"check, on the real run only: a bad one is exit 5, and --dry-run does not see it. The record is the " +
				"job as made; jobId is null on a dry run. " + jobReadNeeds,
			Args: []spec.Arg{{Name: "name", Help: "The new job's name: free text, not only digits (job_id's form)", Required: true}},
			Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
				{Name: optSchedule, Type: spec.TypeString, Help: scheduleHelp + "; required"},
				{Name: optCommand, Type: spec.TypeString, Help: "The SQL the job runs; required"},
				{Name: optJobDatabase, Type: spec.TypeString, Help: "Database the command runs in; default pg_cron's own"},
				{Name: optJobUser, Type: spec.TypeString, Help: "Role the command runs as; default the connected one"},
				{Name: optInactive, Type: spec.TypeBool, Help: "Create it switched off (job set --active starts it)"},
			}),
			Class: spec.ClassAdmin,
			Run:   d.jobCreate,
			Examples: []string{
				"pgms job create nightly-vacuum --schedule \"0 3 * * *\" --command \"VACUUM (ANALYZE)\" --job-database sales -p dev --allow admin --dry-run",
				"pgms job create heartbeat --schedule \"30 seconds\" --command \"SELECT 1\" -p dev --allow admin",
			},
		},
		{
			Path:    []string{"job", "set"},
			Summary: "Change a job's schedule, command, database or user, or switch it on or off",
			Description: "One cron.alter_job call with every property given, at least one (exit 2). Needs --allow admin and " +
				"EXECUTE on cron.alter_job, which PUBLIC lacks (exit 9); --job-user naming another user, a superuser. " +
				"--no-active keeps the job but stops it running, --active starts it again; pg_cron cancels a run under " +
				"way when the job is switched off (job delete), and no other change touches it. pg_cron has no rename. --dry-run prints the statement and a planned_change set (option, " +
				"current, new); otherwise the change set holds before, requested and after. " + jobReadNeeds,
			Args: job,
			Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
				{Name: optSchedule, Type: spec.TypeString, Help: scheduleHelp},
				{Name: optCommand, Type: spec.TypeString, Help: "The SQL the job runs"},
				{Name: optJobDatabase, Type: spec.TypeString, Help: "Database the command runs in"},
				{Name: optJobUser, Type: spec.TypeString, Help: "Role the command runs as"},
				{Name: optActive, Type: spec.TypeBool, Help: "Run it on its schedule; --no-active switches it off"},
			}),
			Class: spec.ClassAdmin,
			Run:   d.jobSet,
			Examples: []string{
				"pgms job set nightly-vacuum --no-active -p dev --allow admin",
				"pgms job set nightly-vacuum --schedule \"30 2 * * *\" -p dev --allow admin --dry-run",
			},
		},
		{
			Path:    []string{"job", "stop"},
			Summary: "Cancel a job's run under way; the job stays scheduled",
			Description: "pg_cancel_backend on the process of each run under way: its " +
				"statement fails, and pg_cron records the run failed. Needs --allow admin, and the job's user's " +
				"privileges or " + signalBackend + " (a superuser's job, a superuser; exit 9). A job that is not " +
				"running is exit 0 with stopped false and a warning. The job itself is unchanged: an active one runs " +
				"again at its next time (job set --no-active first to prevent it). The runs are watched for up to 5 " +
				"seconds: stopped false, warned, when one has not ended by then. Set runs: them as last read. " + jobReadNeeds,
			Args:    job,
			Options: slices.Concat(ConnectOptions(), writeOptions()),
			Class:   spec.ClassAdmin,
			Run:     d.jobStop,
			Examples: []string{
				"pgms job stop nightly-vacuum -p dev --allow admin --dry-run",
				"pgms job stop nightly-vacuum -p dev --allow admin",
			},
		},
		{
			Path:    []string{"job", "delete"},
			Summary: "Unschedule a job, deleting it",
			Description: "cron.unschedule. Needs --allow admin and --confirm with the job exactly as given (missing or " +
				"different: exit 7, before connecting). The record is the job as it was, to make it again from. Its " +
				"runs stay in cron.job_run_details, and one under way is cancelled (warned): a background worker is ended, a " +
				"libpq connection (cron.use_background_workers off) only closed, so its command may run to its end. " + jobReadNeeds,
			Args: job,
			Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
				{Name: optConfirm, Type: spec.TypeString, Help: "The job again, exactly as given: accepts the deletion"},
			}),
			Class: spec.ClassAdmin,
			Run:   d.jobDelete,
			Examples: []string{
				"pgms job delete nightly-vacuum --confirm nightly-vacuum -p dev --allow admin --dry-run",
				"pgms job delete 12 --confirm 12 -p dev --allow admin",
			},
		},
	}
}

// connectCronGated is connectCron for a change: the gate first.
func (d Deps) connectCronGated(ctx context.Context, inv *spec.Invocation, res *output.Result) (*db.ServerConn, *pgmo.Cron, error) {
	sc, err := d.connectGated(ctx, inv, res)
	if err != nil {
		return nil, nil, err
	}
	c, err := readCron(ctx, sc, res)
	if err != nil {
		sc.Close()
		return nil, nil, err
	}
	return sc, c, nil
}

// jobChanges is the job properties inv's options give, checked before
// connecting: none may be empty.
func jobChanges(inv *spec.Invocation) (pgmo.CronJobChanges, error) {
	var ch pgmo.CronJobChanges
	for _, o := range []struct {
		name string
		to   **string
	}{
		{optSchedule, &ch.Schedule}, {optCommand, &ch.Command},
		{optJobDatabase, &ch.Database}, {optJobUser, &ch.Username},
	} {
		if !inv.Given[o.name] {
			continue
		}
		v := inv.Values[o.name].(string)
		if strings.TrimSpace(v) == "" {
			return ch, usageError("--"+o.name+" is empty", "")
		}
		*o.to = &v
	}
	return ch, nil
}

// checkJobTarget refuses a database or a role ch names that does not exist:
// pg_cron would too, but a dry run would not say so.
func checkJobTarget(ctx context.Context, srv *pgmo.Server, ch pgmo.CronJobChanges) error {
	if ch.Database != nil {
		// A result of its own: the header keeps naming pg_cron's database.
		if _, err := namedDatabase(ctx, srv, *ch.Database, &output.Result{}); err != nil {
			return err
		}
	}
	if ch.Username != nil {
		if _, err := namedRole(ctx, srv, *ch.Username); err != nil {
			return err
		}
	}
	return nil
}

// executeDenied is the refusal of a change whose function the role may not
// execute.
func executeDenied(function string) error {
	return output.NewError(output.CodePermissionDenied, "the role has no EXECUTE on "+function,
		"A superuser grants it (PUBLIC has none), or use a role that has it.")
}

// cancelledRun says what pg_cron does to the run under way of a job deleted or
// switched off, recorded failed either way: it depends on how it runs jobs.
func cancelledRun(c *pgmo.Cron) string {
	const ended = "Its process is ended and its open transaction rolled back."
	const closed = "only its connection is closed, so its command may run to its end on the server: job stop first cancels that."
	switch {
	case !c.SettingsVisible:
		return ended + " With cron.use_background_workers off " + closed
	case c.UseBackgroundWorkers:
		return ended
	}
	return "Here " + closed
}

// --- job create -------------------------------------------------------------

func (d Deps) jobCreate(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	name := inv.Args[0]
	if strings.TrimSpace(name) == "" {
		return nil, usageError("the job's name is empty", "")
	}
	if _, err := strconv.ParseInt(name, 10, 64); err == nil {
		return nil, usageError(fmt.Sprintf("a job named %s could not be told from the job with that id", name),
			"Give a name that is not a number.")
	}
	ch, err := jobChanges(inv)
	switch {
	case err != nil:
		return nil, err
	case ch.Schedule == nil || ch.Command == nil:
		return nil, usageError("job create needs --schedule and --command", "")
	}
	res := &output.Result{}
	sc, c, err := d.connectCronGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	// The defaults are sent as none, so a job taking them needs only
	// cron.schedule. The planned job is what the request comes to.
	planned := c.JobRef(0)
	planned.Name, planned.Schedule, planned.Command = name, *ch.Schedule, *ch.Command
	planned.Database, planned.Username = c.Database().Name, sc.User()
	req := pgmo.CreateCronJobRequest{Name: name, Schedule: *ch.Schedule, Command: *ch.Command,
		Inactive: inv.Values[optInactive].(bool)}
	planned.Active = !req.Inactive
	if ch.Database != nil && *ch.Database != planned.Database {
		req.Database, planned.Database = *ch.Database, *ch.Database
	}
	if ch.Username != nil && *ch.Username != planned.Username {
		req.Username, planned.Username = *ch.Username, *ch.Username
	}
	if (req.Database != "" || req.Username != "" || req.Inactive) && !c.CanScheduleInDatabase {
		return res, executeDenied("cron.schedule_in_database")
	}
	if err := checkJobTarget(ctx, sc.Server, ch); err != nil {
		return res, err
	}
	jobs, err := c.Jobs(ctx)
	if err != nil {
		return res, readError(err)
	}
	for _, j := range jobs {
		if j.Name == name && j.Username == planned.Username {
			return res, usageError(fmt.Sprintf("%s already has a job named %s (id %d): pg_cron would replace it",
				j.Username, name, j.JobID), fmt.Sprintf("job set %d changes it.", j.JobID))
		}
	}

	made := planned
	err = applyWrite(ctx, inv, res, func(ctx context.Context) error {
		j, err := c.CreateJob(ctx, req)
		if err == nil && !dryRun(inv) {
			made = j
		}
		return err
	})
	if err != nil {
		return res, err
	}
	res.Fields = slices.Concat(jobFields(made), res.Fields)
	return res, nil
}

// --- job set ----------------------------------------------------------------

func (d Deps) jobSet(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	ch, err := jobChanges(inv)
	if err != nil {
		return nil, err
	}
	if inv.Given[optActive] {
		ch.Active = new(inv.Values[optActive].(bool))
	}
	if ch == (pgmo.CronJobChanges{}) {
		return nil, usageError("job set: give at least one of --schedule, --command, --job-database, --job-user, "+
			"--active and --no-active", "")
	}
	res := &output.Result{}
	sc, c, err := d.connectCronGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	if !c.CanAlterJob {
		return res, executeDenied("cron.alter_job")
	}
	j, err := findJob(ctx, c, inv.Args[0])
	if err != nil {
		return res, err
	}
	if err := checkJobTarget(ctx, sc.Server, ch); err != nil {
		return res, err
	}

	var active *string
	if ch.Active != nil {
		active = boolCell(*ch.Active)
	}
	running := false
	if ch.Active != nil && !*ch.Active {
		if running, err = runUnderWay(ctx, sc.Server, c, j); err != nil {
			return res, readError(err)
		}
	}
	was := *j // Alter updates j's own fields as it succeeds.
	res.Fields = jobFields(j)[:2]
	werr := applyWrite(ctx, inv, res, func(ctx context.Context) error { return j.Alter(ctx, ch) })
	if werr != nil {
		return res, werr
	}
	now := &was
	columns := []output.Column{{Name: "option", Type: "text"}, {Name: "current", Type: "text"}, {Name: "new", Type: "text"}}
	set := output.Set{Name: "planned_change", Columns: columns}
	if !dryRun(inv) {
		if now, err = c.JobByID(ctx, j.JobID); err != nil {
			e := readError(err)
			e.Message = "the job was changed, but could not be read back: " + e.Message
			return res, e
		}
		set = output.Set{Name: "change", Columns: []output.Column{{Name: "option", Type: "text"},
			{Name: "before", Type: "text"}, {Name: "requested", Type: "text"}, {Name: "after", Type: "text"}}}
	}
	for _, p := range []struct {
		option    string
		requested *string
		of        func(*pgmo.CronJob) string
	}{
		{optSchedule, ch.Schedule, func(j *pgmo.CronJob) string { return j.Schedule }},
		{optCommand, ch.Command, func(j *pgmo.CronJob) string { return j.Command }},
		{optJobDatabase, ch.Database, func(j *pgmo.CronJob) string { return j.Database }},
		{optJobUser, ch.Username, func(j *pgmo.CronJob) string { return j.Username }},
		{optActive, active, func(j *pgmo.CronJob) string { return boolText(j.Active) }},
	} {
		if p.requested == nil {
			continue
		}
		row := []*string{ptr(p.option), ptr(p.of(&was)), p.requested}
		if !dryRun(inv) {
			row = append(row, ptr(p.of(now)))
		}
		set.Rows = append(set.Rows, row)
	}
	set.TotalRowCount = len(set.Rows)
	res.Sets = []output.Set{set}
	if running {
		res.Warnings = append(res.Warnings, "A run was under way: pg_cron cancels it when the job is switched off. "+cancelledRun(c))
	}
	return res, nil
}

// --- job stop ---------------------------------------------------------------

// unfinished are the statuses of a run still under way.
var unfinished = []pgmo.CronRunStatus{pgmo.CronRunStarting, pgmo.CronRunConnecting, pgmo.CronRunSending, pgmo.CronRunRunning}

// cronWorker is pg_stat_activity's backend_type of a background worker
// running a job.
const cronWorker = "pg_cron"

// runProcess reports whether r's process is still there, and still r's: the
// pid may since be another session's. A background worker's run is recorded
// succeeded, with an end, as each of its statements ends: it is under way
// while the worker, started before that end, is there.
func runProcess(ctx context.Context, srv *pgmo.Server, r *pgmo.CronJobRun) (bool, error) {
	if r.PID == 0 {
		return false, nil
	}
	s, err := srv.SessionByPID(ctx, r.PID)
	if errors.Is(err, pgmo.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if s.Database != r.Database || s.Role != r.Username {
		return false, nil
	}
	return r.Status.Running() || s.BackendType == cronWorker && s.BackendStart.Before(r.End), nil
}

// liveRuns is j's runs whose process is still there.
func liveRuns(ctx context.Context, srv *pgmo.Server, c *pgmo.Cron, j *pgmo.CronJob) ([]*pgmo.CronJobRun, error) {
	runs, err := c.SearchJobHistory(ctx, pgmo.CronJobHistoryFilter{JobID: j.JobID, Statuses: unfinished})
	if err != nil {
		return nil, err
	}
	if !j.Running() {
		// The latest may have a statement left: see runProcess.
		last, err := c.SearchJobHistory(ctx, pgmo.CronJobHistoryFilter{JobID: j.JobID, Max: 1})
		if err != nil {
			return nil, err
		}
		for _, r := range last {
			if !r.Status.Running() {
				runs = append(runs, r)
			}
		}
	}
	var live []*pgmo.CronJobRun
	for _, r := range runs {
		ok, err := runProcess(ctx, srv, r)
		if err != nil {
			return nil, err
		}
		if ok {
			live = append(live, r)
		}
	}
	return live, nil
}

// runUnderWay reports whether j is running: as pg_cron records it, or by a
// process it left a finished status on.
func runUnderWay(ctx context.Context, srv *pgmo.Server, c *pgmo.Cron, j *pgmo.CronJob) (bool, error) {
	if j.Running() {
		return true, nil
	}
	live, err := liveRuns(ctx, srv, c, j)
	return len(live) > 0, err
}

func (d Deps) jobStop(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	sc, c, err := d.connectCronGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	j, err := findJob(ctx, c, inv.Args[0])
	if err != nil {
		return res, err
	}
	live, err := liveRuns(ctx, sc.Server, c, j)
	if err != nil {
		return res, readError(err)
	}
	res.Fields = jobFields(j)[:3]
	res.Sets = []output.Set{runsSet("runs", live)}

	signalled := 0
	werr := applyWrite(ctx, inv, res, func(ctx context.Context) error {
		for _, r := range live {
			sent, err := sc.Server.CancelBackend(ctx, r.PID)
			if err != nil {
				return err
			}
			if sent {
				signalled++
			}
		}
		return nil
	})
	if werr != nil {
		return res, killError(werr)
	}
	stopped := output.Field{Key: "stopped", Value: "false"}
	if len(live) == 0 {
		warnNoRunLog(c, res)
		res.Warnings = append(res.Warnings, "the job has no run under way: nothing was sent.")
		res.Fields = append(res.Fields, stopped)
		return res, nil
	}
	if j.Active {
		res.Warnings = append(res.Warnings, "the job is still active: it runs again at its next scheduled time.")
	}
	if dryRun(inv) {
		return res, nil
	}
	ended, err := waitRuns(ctx, sc.Server, c, j.JobID, live)
	res.Sets = []output.Set{runsSet("runs", live)}
	switch {
	case err != nil:
		stopped = output.Field{Key: "stopped", Null: true}
		res.Warnings = append(res.Warnings, "the cancel was sent, but the run could not be read back: "+err.Error())
	case ended:
		stopped.Value = boolText(signalled > 0)
		if signalled == 0 {
			res.Warnings = append(res.Warnings, "the run ended by itself before the cancel.")
		}
	default:
		res.Warnings = append(res.Warnings, fmt.Sprintf("the run was cancelled but had not ended after %d s: "+
			"`pgms job history %d` shows whether it has.", int(killWait/time.Second), j.JobID))
	}
	res.Fields = append(res.Fields, stopped)
	return res, nil
}

// waitRuns reads runs again into place until all have ended, for at most
// killWait.
func waitRuns(ctx context.Context, srv *pgmo.Server, c *pgmo.Cron, jobID int64, runs []*pgmo.CronJobRun) (bool, error) {
	// A run read as finished (runProcess) is recorded failed a moment after its
	// worker has gone.
	late := slices.ContainsFunc(runs, func(r *pgmo.CronJobRun) bool { return !r.Status.Running() })
	const recorded = 1500 * time.Millisecond
	var gone time.Duration // since every run has ended
	for waited := time.Duration(0); ; waited += killPoll {
		// The newest runs: a job on a seconds schedule may start another.
		now, err := c.SearchJobHistory(ctx, pgmo.CronJobHistoryFilter{JobID: jobID})
		if err != nil {
			return false, err
		}
		running := false
		for i, r := range runs {
			for _, n := range now {
				if n.RunID == r.RunID {
					runs[i] = n
				}
			}
			on := runs[i].Status.Running()
			if !on {
				if on, err = runProcess(ctx, srv, runs[i]); err != nil {
					return false, err
				}
			}
			running = running || on
		}
		if !running {
			failed := !slices.ContainsFunc(runs, func(r *pgmo.CronJobRun) bool { return r.Status != pgmo.CronRunFailed })
			if !late || failed || gone >= recorded {
				return true, nil
			}
			gone += killPoll
		} else if waited >= killWait {
			return false, nil
		}
		if err := sleepCtx(ctx, killPoll); err != nil {
			return false, err
		}
	}
}

// --- job delete -------------------------------------------------------------

func (d Deps) jobDelete(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	arg := inv.Args[0]
	if confirm, _ := inv.Values[optConfirm].(string); confirm != arg {
		msg := "job delete unschedules job " + arg + " for good"
		if inv.Given[optConfirm] {
			msg += fmt.Sprintf("; --confirm %q is not the job as given", confirm)
		}
		return nil, d.confirmRefusal(inv, output.NewError(output.CodeBlocked, msg,
			fmt.Sprintf("Add --confirm %q to accept it.", arg)))
	}
	res := &output.Result{}
	sc, c, err := d.connectCronGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	j, err := findJob(ctx, c, arg)
	if err != nil {
		return res, err
	}
	res.Fields = jobFields(j)
	running, err := runUnderWay(ctx, sc.Server, c, j)
	if err != nil {
		return res, readError(err)
	}
	if running {
		res.Warnings = append(res.Warnings, fmt.Sprintf("job %s has a run under way: pg_cron cancels it when the job is deleted. ",
			jobLabel(j))+cancelledRun(c))
	}
	if err := applyWrite(ctx, inv, res, func(ctx context.Context) error { return j.Drop(ctx) }); err != nil {
		return res, err
	}
	if !dryRun(inv) {
		res.Fields = append(res.Fields, output.Field{Key: "deleted", Value: "true"})
	}
	return res, nil
}
