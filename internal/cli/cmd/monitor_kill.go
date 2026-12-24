package cmd

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/radix29/pgmo"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// --- monitor kill -----------------------------------------------------------

// optCancel is monitor kill --cancel: pg_cancel_backend, the statement alone.
const optCancel = "cancel"

// clientBackend is pg_stat_activity's backend_type of a client connection.
const clientBackend = "client backend"

// signalBackend is the predefined role that may signal another role's
// sessions.
const signalBackend = "pg_signal_backend"

// How long monitor kill waits for the terminated process to exit, and how
// often it looks: the TUI's Terminate Session waits as long.
const (
	killWait = 5 * time.Second
	killPoll = 100 * time.Millisecond
)

func monitorKillCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"monitor", "kill"},
		Summary: "End a session, rolling back its open transaction, or cancel its running statement",
		Description: "pg_terminate_backend on <pid>, or with --cancel pg_cancel_backend: the running statement fails " +
			"and the session stays, its transaction (if any) aborted. Needs --allow admin and --confirm with the pid " +
			"exactly as given (missing or different: exit 7, before connecting). The session is read first (as " +
			"monitor sessions shows it, the session set): one that does not exist is exit 8; one of the server's own " +
			"processes (autovacuum, a WAL sender, the checkpointer) exit 7 and nothing sent; this command's own " +
			"session exit 2. A role may signal the sessions of a role whose privileges it holds, " + signalBackend +
			" any but a superuser's, a superuser any; without: exit 9. --dry-run prints the call and the session " +
			"without sending it. signalled says the signal was sent. After a terminate the session is watched for up " +
			"to 5 seconds: ended false, warned, when its process has not exited by then. A cancel is not watched, " +
			"and one of a session running no statement changes nothing, warned.",
		Args: []spec.Arg{{Name: "pid", Help: "The session's process id (monitor sessions' pid)", Required: true}},
		Options: slices.Concat(ConnectOptions(), writeOptions(), []spec.Option{
			{Name: optConfirm, Type: spec.TypeString, Help: "The pid again, exactly as given: accepts the signal"},
			{Name: optCancel, Type: spec.TypeBool, Help: "Cancel the running statement only; the session stays connected"},
		}),
		Class: spec.ClassAdmin,
		Run:   d.monitorKill,
		Examples: []string{
			"pgms monitor kill 48213 --confirm 48213 -p dev --allow admin --dry-run",
			"pgms monitor kill 48213 --confirm 48213 -p dev --allow admin",
			"pgms monitor kill 48213 --confirm 48213 --cancel -p dev --allow admin",
		},
	}
}

// killTarget is monitor kill's pid and its --confirm, checked before
// connecting: a positive int4, else USAGE_ERROR; --confirm must repeat it
// exactly as given, else BLOCKED.
func killTarget(inv *spec.Invocation) (int, error) {
	arg := inv.Args[0]
	pid, err := strconv.Atoi(arg)
	if err != nil || pid < 1 || pid > math.MaxInt32 {
		return 0, usageError(fmt.Sprintf("pid %q is not a process id (a whole number from 1 to %d)", arg, math.MaxInt32), "")
	}
	confirm, _ := inv.Values[optConfirm].(string)
	if confirm != arg {
		msg := "monitor kill ends session " + arg + " and rolls back its open transaction"
		if inv.Values[optCancel].(bool) {
			msg = "monitor kill --cancel cancels the statement session " + arg + " is running"
		}
		if inv.Given[optConfirm] {
			msg += fmt.Sprintf("; --confirm %q is not the pid as given", confirm)
		}
		return 0, output.NewError(output.CodeBlocked, msg, "Add --confirm "+arg+" to accept it.")
	}
	return pid, nil
}

// isServerProcess reports one of the server's own processes. A session whose
// type is hidden from the role is one when it has no role or no database, as
// a client always has, or is a WAL sender: a logical one has both, and
// pg_stat_replication names it to every role. A background worker run as a
// role in a database cannot be told from a client then; the server decides.
func isServerProcess(ctx context.Context, srv *pgmo.Server, s *pgmo.Session) (bool, error) {
	switch {
	case s.BackendType != "":
		return s.BackendType != clientBackend, nil
	case s.Role == "" || s.Database == "":
		return true, nil
	}
	senders, err := srv.WALSenders(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(senders, func(w *pgmo.WALSender) bool { return w.PID == s.PID }), nil
}

// sameSession reports whether b, read later, is still a: a new process may
// have taken the ended one's pid. A hidden session has no start to compare.
func sameSession(a, b *pgmo.Session) bool {
	return a.BackendStart.Equal(b.BackendStart) && a.RoleOID == b.RoleOID && a.DatabaseOID == b.DatabaseOID
}

// waitEnded watches s until its process has exited, for at most killWait.
func waitEnded(ctx context.Context, srv *pgmo.Server, s *pgmo.Session) (bool, error) {
	for deadline := time.Now().Add(killWait); ; {
		now, err := srv.SessionByPID(ctx, s.PID)
		switch {
		case errors.Is(err, pgmo.ErrNotFound):
			return true, nil
		case err != nil:
			return false, err
		case !sameSession(s, now):
			return true, nil
		case !time.Now().Before(deadline):
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(killPoll):
		}
	}
}

func (d Deps) monitorKill(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	pid, err := killTarget(inv)
	if err != nil {
		return nil, d.confirmRefusal(inv, err)
	}
	cancel := inv.Values[optCancel].(bool)
	res := &output.Result{}
	sc, err := d.connectGated(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	s, err := sc.Server.SessionByPID(ctx, pid)
	if errors.Is(err, pgmo.ErrNotFound) {
		return res, output.NewError(output.CodeNotFound, fmt.Sprintf("session %d does not exist", pid),
			"It has ended, or the pid is wrong: `pgms monitor sessions` lists the sessions.")
	}
	if err != nil {
		return res, readError(err)
	}
	set := sessionsSet([]*pgmo.Session{s})
	set.Name = "session"
	res.Sets = []output.Set{set}
	if s.IsCurrent {
		return res, usageError(fmt.Sprintf("session %d is this command's own connection", pid), "")
	}
	own, err := isServerProcess(ctx, sc.Server, s)
	if err != nil {
		return res, readError(err)
	}
	if own {
		what := s.BackendType
		if what == "" {
			what = "server process"
		}
		return res, output.NewError(output.CodeBlocked,
			fmt.Sprintf("process %d is the server's own (%s): monitor kill signals client sessions only", pid, what), "")
	}
	if s.DetailsHidden {
		res.Warnings = append(res.Warnings, hiddenWarning(1, "is shown with its details hidden"))
	}

	action := "terminate"
	if cancel {
		action = "cancel"
	}
	res.Fields = append(res.Fields, output.Field{Key: "action", Value: action})
	signalled := false
	err = applyWrite(ctx, inv, res, func(ctx context.Context) (err error) {
		if cancel {
			signalled, err = sc.Server.CancelBackend(ctx, pid)
		} else {
			// Without the server's own wait, whose false would not tell "not
			// a session" from "still exiting".
			signalled, err = sc.Server.TerminateBackend(ctx, pid, 0)
		}
		return err
	})
	if err != nil {
		return res, killError(err)
	}
	res.Fields = append(res.Fields, output.Field{Key: "signalled", Value: boolText(signalled)})
	if cancel && !s.DetailsHidden && !isRunning(s) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("session %d was running no statement when read: a cancel leaves "+
			"an idle session, and its open transaction, as they are.", pid))
	}
	switch {
	case dryRun(inv):
		return res, nil
	case !signalled:
		return res, output.NewError(output.CodeNotFound, fmt.Sprintf("session %d does not exist", pid),
			"It ended after it was read.")
	case cancel:
		return res, nil
	}
	ended, err := waitEnded(ctx, sc.Server, s)
	if err != nil {
		res.Fields = append(res.Fields, output.Field{Key: "ended", Null: true})
		res.Warnings = append(res.Warnings, "the session was signalled, but could not be read back: "+err.Error())
		return res, nil
	}
	res.Fields = append(res.Fields, output.Field{Key: "ended", Value: boolText(ended)})
	if !ended {
		res.Warnings = append(res.Warnings, fmt.Sprintf("session %d was signalled but had not exited after %d s: "+
			"it ends once it reaches a point where it can be interrupted. `pgms monitor sessions` shows whether it has.",
			pid, int(killWait/time.Second)))
	}
	return res, nil
}

// killError is applyWrite's error for the signal, a refusal's hint saying
// who may send it.
func killError(err error) error {
	if e, ok := errors.AsType[*output.Error](err); ok && e.Code == output.CodePermissionDenied {
		e.Hint = "Signalling another role's session needs that role's privileges or " + signalBackend +
			"; a superuser's session, a superuser. Use a role that has it, or have it granted."
	}
	return err
}
