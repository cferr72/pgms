package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// new_cron_job_dialog.go is New Job (P14.5, the pg_cron folder and its
// Jobs), gossms's new_job_dialog.go for pg_cron: one General page — name,
// schedule, command, the database it runs in, the user it runs as, active —
// and one cron.schedule (cron.schedule_in_database for a job naming its
// database or user, or inactive; pgmo's Cron.CreateJob picks). gossms's
// Steps, Schedules and Notifications pages have no counterpart.

// ncronPrefetch is everything New Job reads before it opens.
type ncronPrefetch struct {
	cron  *pgmo.Cron
	jobs  []*pgmo.CronJob
	dbs   []string
	users []string
}

func fetchNewCronJobPrefetch(ctx context.Context, sc *db.ServerConn, at fetchScope) (*ncronPrefetch, error) {
	c, err := sc.Server.DatabaseRef(at.database).Cron(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.Available(); err != nil {
		return nil, err
	}
	jobs, err := c.Jobs(ctx)
	if err != nil {
		return nil, err
	}
	dbs, err := sc.Server.Databases(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &ncronPrefetch{cron: c, jobs: jobs, dbs: cronDatabaseNames(dbs), users: cronUserNames(roles)}, nil
}

// NewCronJobDialog is the New Job dialog.
type NewCronJobDialog struct {
	newObjectDialog[ncronPrefetch]
}

// NewNewCronJobDialog creates the dialog and wires its callbacks.
func NewNewCronJobDialog(app *App) *NewCronJobDialog {
	d := &NewCronJobDialog{}
	d.init(app, newObjectConfig[ncronPrefetch]{
		title: "New Job",
		noun:  "Job",
		pages: []string{"General"},
		fetch: fetchNewCronJobPrefetch,
		build: d.build,
		refresh: func(sc *db.ServerConn) {
			app.explorer.ReloadFolders(sc, folderOf(d.database, NodeCronJobs))
		},
	})
	return d
}

// connectedRole is the role sc is connected as, "" when not yet probed.
func connectedRole(sc *db.ServerConn) string {
	if caps := sc.Capabilities(); caps != nil {
		return caps.Role
	}
	return ""
}

func (d *NewCronJobDialog) build(pf *ncronPrefetch) {
	sc, dbName := d.sc, d.database
	name := propsheet.Text("Name", "", 30)
	schedule := cronScheduleRow("")
	command := cronCommandRow()
	database := propsheet.SelectPreserving("Database", pf.dbs, dbName, cronUnsetItem)
	user := propsheet.Select("User", append([]string{connectedRoleItem}, pf.users...), 0)
	active := propsheet.Check("Active", true)
	rows := []propsheet.Row{
		propsheet.Section("Job"),
		name,
		schedule,
		command,
		database,
		user,
		active,
		propsheet.Note("Name is free text, not an identifier. A job with the name of one of the same user's is replaced (pg_cron's rule): " +
			"here that is refused. An unnamed job runs in " + dbName + " as the connected role, active."),
		propsheet.Note(cronScheduleNote),
	}
	if !pf.cron.CanScheduleInDatabase {
		rows = append(rows, propsheet.Note("Another database, another user or an inactive job need EXECUTE on cron.schedule_in_database, which the role lacks."))
	}
	d.forms[0] = propsheet.NewForm(rows...)

	var req pgmo.CreateCronJobRequest
	d.objectName = func() string {
		if n := strings.TrimSpace(name.Value()); n != "" {
			return strconv.Quote(n)
		}
		return "(unnamed)"
	}
	d.preflight = func() error {
		text, err := cronCommand(command)
		if err != nil {
			return err
		}
		if err := schedule.Validate(); err != nil {
			return err
		}
		req = pgmo.CreateCronJobRequest{
			Name:     strings.TrimSpace(name.Value()),
			Schedule: strings.TrimSpace(schedule.Value()),
			Command:  text,
			Inactive: !active.Checked(),
		}
		// The defaults are sent as none, so a job taking them needs only
		// cron.schedule.
		if v := database.PreservedValue(); v != dbName {
			req.Database = v
		}
		if v := pickedOwner(user); v != "" {
			req.Username = v
		}
		if req.Name == "" {
			if req.Database != "" || req.Username != "" || req.Inactive {
				return errors.New("an unnamed job runs in " + dbName + " as the connected role, active: name it to choose otherwise")
			}
			return nil
		}
		runAs := req.Username
		if runAs == "" {
			runAs = connectedRole(sc)
		}
		for _, j := range pf.jobs {
			if j.Name == req.Name && j.Username == runAs {
				return fmt.Errorf("%s already has a job named %q (id %d): pg_cron would replace it; change it in its Properties", runAs, req.Name, j.JobID)
			}
		}
		return nil
	}
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := pf.cron.CreateJob(ctx, req)
		return err
	}
}

// showNewCronJobDialog is the pg_cron folder's and Jobs folder's New
// Job..., in the database pg_cron lives in.
func (a *App) showNewCronJobDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newCronJobDialog().show(sc, node.data.DBName)
}
