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
	"github.com/radix29/pgms/internal/serverlog"
)

// monitor_deadlocks.go is gossms's monitor deadlocks over the server log: SQL
// Server's system_health session keeps each deadlock's graph, PostgreSQL only
// the log entry of the statement it ended. So gossms's --deadlock-format and
// --deadlock-file, which hand over the graph, have no counterpart
// (docs/decisions.md § Deadlock reports).

// optUntil bounds monitor deadlocks' window with server log's --since.
const optUntil = "until"

const (
	defaultDeadlocks    = 20
	deadlockDefaultSpan = 24 * time.Hour
)

func monitorDeadlocksCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"monitor", "deadlocks"},
		Summary: "List the deadlocks the server log records: when, whose statement was ended, what each process waited for and ran",
		Description: "Reads the server log's files for the entries of SQLSTATE 40P01 (in the stderr format, which may " +
			"carry no SQLSTATE, the message \"deadlock detected\"), newest first, --top deadlocks (default 20). " +
			"--since and --until bound the window, YYYY-MM-DD[THH:MM[:SS]], read in log_timezone unless a zone " +
			"follows (Z, +01:00); by default the 24 hours to --until, or to now. Every file of the format written " +
			"since the window began is read, its last 16 MB, a warning naming one that is longer; --log-format " +
			"picks the format as server log's does. Set deadlocks: one row per deadlock, time (in log_timezone, " +
			"with its offset), victim the pid whose statement the server ended, its user, database and " +
			"application, processes how many were in the cycle, relations the ones locked — none for a deadlock " +
			"over rows, where each process waits for the other's transaction: context then names the victim's " +
			"row and table. Set processes: one row per process, n its deadlock's, in the cycle's order: each " +
			"waited for lock_mode on resource, held or awaited before it by blocked_by; query is what it was " +
			"running then, not the earlier statement that took the lock it held, which the server does not " +
			"record. Relation and database names are today's, beside the OID the log has. An entry whose detail " +
			"is not in English (lc_messages) or is missing (log_error_verbosity terse) has no processes, warned: " +
			"server log shows it. A deadlock whose error a function caught is not in the log. Needs what server " +
			"log needs: the logging collector, or exit 11; a superuser, or pg_monitor with EXECUTE on " +
			"pg_read_binary_file and pg_stat_file, or exit 9.",
		Options: append(ConnectOptions(),
			spec.Option{Name: optSince, Type: spec.TypeString,
				Help: "Deadlocks from this time on: YYYY-MM-DD[THH:MM[:SS]], in log_timezone unless a zone follows; default 24 hours before --until"},
			spec.Option{Name: optUntil, Type: spec.TypeString,
				Help: "Deadlocks before this time, given as --since; default now"},
			spec.Option{Name: optTop, Type: spec.TypeInt, Default: strconv.Itoa(defaultDeadlocks),
				Help: "Keep this many deadlocks, the newest first"},
			spec.Option{Name: optLogFormat, Type: spec.TypeEnum,
				Enum: []string{pgmo.LogStderr.String(), pgmo.LogCSV.String(), pgmo.LogJSON.String()},
				Help: "The files to read; default the richest written now (csvlog, jsonlog, stderr)"},
		),
		Class: spec.ClassRead,
		Run:   d.monitorDeadlocks,
		Examples: []string{
			"pgms monitor deadlocks -p prod-ro",
			"pgms monitor deadlocks --since 2026-12-20 --until 2026-12-21 -p prod-ro",
			"pgms monitor deadlocks --top 1 -p prod-ro -o json",
		},
	}
}

func (d Deps) monitorDeadlocks(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	top := inv.Values[optTop].(int)
	if top < 1 {
		return nil, usageError(fmt.Sprintf("--top: %d is not a number of deadlocks", top),
			"Give the number of deadlocks to keep, 1 or more.")
	}
	since, _ := inv.Values[optSince].(string)
	until, _ := inv.Values[optUntil].(string)
	for opt, s := range map[string]string{optSince: since, optUntil: until} {
		if s != "" { // refused before connecting; read in log_timezone after
			if _, _, err := parseLogTime(opt, s, time.UTC); err != nil {
				return nil, err
			}
		}
	}

	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()
	info, err := sc.Server.ServerLog(ctx)
	if err != nil {
		return res, readError(err)
	}
	if err := info.Available(); err != nil {
		return res, readError(err)
	}
	if err := logAccessError(info, 0); err != nil {
		return res, err
	}

	to := time.Now()
	if until != "" {
		if to, err = logTimeIn(optUntil, until, info); err != nil {
			return res, err
		}
	}
	from := to.Add(-deadlockDefaultSpan)
	if since != "" {
		if from, err = logTimeIn(optSince, since, info); err != nil {
			return res, err
		}
	}
	if !from.Before(to) {
		return res, usageError(fmt.Sprintf("the window %s to %s is empty", from.Format(logTimeLayout), to.Format(logTimeLayout)),
			"Give a --since before --until.")
	}

	if loc, err := time.LoadLocation(info.TimeZone); err == nil {
		from, to = from.In(loc), to.In(loc)
	}

	files, err := deadlockFiles(ctx, sc.Server, info, inv, from)
	if err != nil {
		return res, err
	}
	if !info.CanList {
		res.Warnings = append(res.Warnings, "Only the file written now was read: listing the older ones needs a superuser or pg_monitor (pg_ls_logdir).")
	}
	var found []*serverlog.Deadlock
	var names []string
	for _, f := range files {
		tail, entries, err := serverlog.Read(ctx, info, f)
		if errors.Is(err, pgmo.ErrNotFound) {
			res.Warnings = append(res.Warnings, f.Name+" was removed before it could be read.")
			continue
		}
		if err != nil {
			return res, readError(err)
		}
		names = append(names, f.Name)
		if tail.From > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("Only the last %d of %s's %d bytes were read: older deadlocks in it are not shown.",
				tail.Size-tail.From, f.Name, tail.Size))
		}
		for _, e := range entries {
			// The default --until is this machine's clock, which bounds nothing.
			if e.Time.Before(from) || until != "" && !e.Time.Before(to) {
				continue
			}
			if dl := serverlog.DecodeDeadlock(e); dl != nil {
				found = append(found, dl)
			}
		}
	}
	slices.SortStableFunc(found, func(a, b *serverlog.Deadlock) int { return b.Entry.Time.Compare(a.Entry.Time) })
	inWindow := len(found)
	found = found[:min(top, len(found))]
	serverlog.NameDeadlocks(ctx, sc.Server, found)
	unread := 0
	for _, dl := range found {
		if dl.Report == nil {
			unread++
		}
	}
	if unread > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d deadlock(s) shown without processes: the entry's detail is missing "+
			"or not in English (lc_messages %q). server log --search 40P01 shows it as written.", unread, info.Messages))
	}
	res.Fields = []output.Field{
		{Key: "logFormat", Value: files[0].Format.String()}, {Key: "files", Value: strings.Join(names, ", ")},
		{Key: "from", Value: from.Format(logTimeLayout)}, {Key: "to", Value: to.Format(logTimeLayout)},
		{Key: "deadlocksInWindow", Value: strconv.Itoa(inWindow)},
	}
	res.Sets = []output.Set{deadlocksSet(found), deadlockProcessesSet(found)}
	return res, nil
}

// deadlockFiles are the files of the chosen format that may hold an entry
// from from on: the one written now, and those last written since then.
func deadlockFiles(ctx context.Context, srv *pgmo.Server, info *pgmo.ServerLog, inv *spec.Invocation, from time.Time) ([]*pgmo.LogFile, error) {
	r := logRequest{}
	if name, _ := inv.Values[optLogFormat].(string); name != "" {
		r.Format, r.FormatSet = logFormatNamed(name), true
	}
	cur, all, err := logFilesOf(ctx, srv, info, &r)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(f *pgmo.LogFile) bool { return f != cur && f.Modified.Before(from) }), nil
}

func listCell(values []string) *string { return orNull(strings.Join(values, ", ")) }

func deadlocksSet(found []*serverlog.Deadlock) output.Set {
	text := func(name string) output.Column { return output.Column{Name: name, Type: "text", Nullable: true} }
	set := output.Set{Name: "deadlocks", Columns: []output.Column{
		{Name: "n", Type: "int4"}, {Name: "time", Type: "timestamptz"}, {Name: "victim", Type: "int4", Nullable: true},
		text("user"), text("database"), text("application"), {Name: "processes", Type: "int4", Nullable: true},
		text("relations"), text("context"),
	}}
	for i, dl := range found {
		e := dl.Entry
		row := []*string{ptr(strconv.Itoa(i + 1)), ptr(e.Time.Format(logTimeLayout)), nil,
			orNull(e.User), orNull(e.Database), orNull(e.Application), nil, listCell(dl.Relations()), orNull(e.Context)}
		if e.PID != 0 {
			row[2] = ptr(strconv.Itoa(e.PID))
		}
		if dl.Report != nil {
			row[2], row[6] = ptr(strconv.Itoa(dl.Report.Victim)), ptr(strconv.Itoa(len(dl.Report.Processes)))
		}
		set.Rows = append(set.Rows, row)
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

func deadlockProcessesSet(found []*serverlog.Deadlock) output.Set {
	set := output.Set{Name: "processes", Columns: []output.Column{
		{Name: "n", Type: "int4"}, {Name: "pid", Type: "int4"}, {Name: "victim", Type: "bool"},
		{Name: "lock_mode", Type: "text"}, {Name: "resource", Type: "text"}, {Name: "blocked_by", Type: "int4"},
		{Name: "query", Type: "text", Nullable: true},
	}}
	for i, dl := range found {
		if dl.Report == nil {
			continue
		}
		for _, p := range dl.Report.Processes {
			set.Rows = append(set.Rows, []*string{ptr(strconv.Itoa(i + 1)), ptr(strconv.Itoa(p.PID)), boolCell(p.Victim),
				ptr(p.LockMode), ptr(dl.Resource(p)), ptr(strconv.Itoa(p.BlockedBy)), orNull(p.Query)})
		}
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
