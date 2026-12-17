package cmd

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/radix29/pgmo"

	"github.com/radix29/pgms/internal/activity"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// The monitor waits options. --top is db table-sizes' name, --all gossms's
// for the idle waits.
const (
	optInterval = "interval"
	optAllWaits = "all"
)

// maxWaitInterval bounds --interval, in seconds; defaultWaitTop is --top's
// default.
const (
	maxWaitInterval = 300
	defaultWaitTop  = 20
)

// waitSampleEvery is the time between two reads under --interval.
const waitSampleEvery = time.Second

// sleepCtx waits d or until ctx is done; a test replaces it.
var sleepCtx = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func monitorWaitsCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"monitor", "waits"},
		Summary: "Show what the server's working sessions wait on, by wait event and by category",
		Description: "PostgreSQL keeps no cumulative wait times: pg_stat_activity says what each process waits on at " +
			"the moment it is read. So this counts the processes at work — a client running a statement, a " +
			"server process not idle in its main loop — by wait_event_type and wait_event, a working process " +
			"waiting on nothing counted as CPU (the TUI's Waits chart's count). By default one read; " +
			"--interval n (1 to 300 seconds) reads once a second for n seconds, n+1 reads, and averages: " +
			"sessions is then the average number of processes on that wait — average active sessions. " +
			"since is the first read's server time, elapsedMs the server time to the last, samples the reads. " +
			"--all adds the processes not at work, on the waits they idle in (Client: ClientRead, Activity: " +
			"the main loops). The CLI's own session is left out. Set waits: one row per wait event seen, " +
			"most sessions first, --top rows (default 20, 0 for all); wait_event_type and wait_event NULL for " +
			"CPU; pct the share of every process counted, not only the rows shown (NULL when none was). Set " +
			"categories: the sessions by wait_event_type, CPU for none, most first — every type the TUI's Waits " +
			"chart plots, at 0 when none was seen, and any other seen (Activity under --all). Without " + readAllStats + " another role's processes cannot be counted: " +
			"their wait is withheld, warned with the number left out. Ctrl+C during --interval is exit 130.",
		Options: append(ConnectOptions(),
			spec.Option{Name: optTop, Type: spec.TypeInt, Default: strconv.Itoa(defaultWaitTop),
				Help: "Keep this many wait events, the most sessions first; 0 for every one"},
			spec.Option{Name: optInterval, Type: spec.TypeInt, Default: "0",
				Help: "Seconds to sample, once a second, 1 to 300, averaging; 0 for one read"},
			spec.Option{Name: optAllWaits, Type: spec.TypeBool, Help: "Count the idle processes too, on what they idle in"},
		),
		Class: spec.ClassRead,
		Run:   d.monitorWaits,
		Examples: []string{
			"pgms monitor waits -p prod-ro",
			"pgms monitor waits --interval 10 --top 10 -p prod-ro -o json",
		},
	}
}

func (d Deps) monitorWaits(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	top := inv.Values[optTop].(int)
	if top < 0 {
		return nil, usageError(fmt.Sprintf("--top: %d is negative", top),
			"Give the number of wait events to keep, or --top 0 for every one.")
	}
	interval := inv.Values[optInterval].(int)
	if interval < 0 || interval > maxWaitInterval {
		return nil, usageError(fmt.Sprintf("--interval: %d is not between 1 and %d", interval, maxWaitInterval),
			"Give the seconds to sample, or leave --interval out for one read.")
	}
	all := inv.Values[optAllWaits].(bool)

	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	var w waitTally
	for i := 0; i <= interval; i++ {
		if i > 0 {
			if err := sleepCtx(ctx, waitSampleEvery); err != nil {
				return res, err
			}
		}
		ss, err := sc.Server.Sessions(ctx, pgmo.AllSessions)
		if err != nil {
			return res, readError(err)
		}
		w.add(ss, all)
	}

	if w := hiddenWarning(w.hidden, "are not counted"); w != "" {
		res.Warnings = append(res.Warnings, w+" The most left out of one read is given.")
	}
	res.Fields = []output.Field{
		timeField("since", w.first),
		{Key: "elapsedMs", Value: strconv.FormatInt(max(w.last.Sub(w.first), 0).Milliseconds(), 10)},
		{Key: "samples", Value: strconv.Itoa(w.samples)},
	}
	events, cats, total := w.rows()
	if top > 0 && len(events) > top {
		events = events[:top]
	}
	res.Sets = []output.Set{waitsSet(events, total), categoriesSet(cats, total)}
	return res, nil
}

// waitTally is the reads' wait counts summed: by wait event, the reads
// taken, the first and last read's server time, and the most hidden
// sessions one read had.
type waitTally struct {
	counts      map[activity.WaitEvent]int
	samples     int
	first, last time.Time
	hidden      int
}

// add counts one read.
func (w *waitTally) add(sessions []*pgmo.Session, all bool) {
	if w.counts == nil {
		w.counts = map[activity.WaitEvent]int{}
	}
	events, hidden := activity.CountWaits(sessions, all)
	for _, e := range events {
		n := e.Sessions
		e.Sessions = 0
		w.counts[e] += n
	}
	w.hidden = max(w.hidden, hidden)
	// Every session of one read carries the read's time; with none (no
	// process at all) the read has no time to give.
	if len(sessions) > 0 {
		at := sessions[0].SampledAt
		if w.samples == 0 {
			w.first = at
		}
		w.last = at
	}
	w.samples++
}

// waitRow is one wait event's average sessions; categoryRow one wait event
// type's.
type waitRow struct {
	event    activity.WaitEvent
	sessions float64
}

type categoryRow struct {
	name     string
	sessions float64
}

// categoryName is a wait event type's row in the categories set: the type
// as the server names it, CPU for a working process waiting on nothing.
// Not activity's WaitCategory, which files a type the Waits chart never
// counts (Activity, under --all) as Other.
func categoryName(e activity.WaitEvent) string {
	if e.Type == "" {
		return activity.WaitCategoryNames[activity.WaitCPU]
	}
	return e.Type
}

// rows is the wait events by average sessions, most first, then by type and
// event; the categories — every type the Waits chart knows, at zero when
// none was seen, and any other type seen — most first, then by name; and
// the average sessions counted in all, which the shares are of.
func (w *waitTally) rows() (events []waitRow, cats []categoryRow, total float64) {
	byName := map[string]float64{}
	for c, n := range activity.WaitCategoryNames {
		if activity.WaitCategory(c) != activity.WaitOther {
			byName[n] = 0
		}
	}
	for e, n := range w.counts {
		avg := float64(n) / float64(max(w.samples, 1))
		events = append(events, waitRow{event: e, sessions: avg})
		byName[categoryName(e)] += avg
		total += avg
	}
	for n, v := range byName {
		cats = append(cats, categoryRow{name: n, sessions: v})
	}
	slices.SortFunc(events, func(a, b waitRow) int {
		return cmp.Or(cmp.Compare(b.sessions, a.sessions), cmp.Compare(a.event.Type, b.event.Type),
			cmp.Compare(a.event.Event, b.event.Event))
	})
	slices.SortFunc(cats, func(a, b categoryRow) int {
		return cmp.Or(cmp.Compare(b.sessions, a.sessions), cmp.Compare(a.name, b.name))
	})
	return events, cats, total
}

// sessionsCell is an average count of sessions, two decimals.
func sessionsCell(n float64) *string { return ptr(strconv.FormatFloat(n, 'f', 2, 64)) }

// shareCell is n's share of total as a percentage, two decimals; NULL when
// total is none.
func shareCell(n, total float64) *string {
	if total == 0 {
		return nil
	}
	return ptr(strconv.FormatFloat(n/total*100, 'f', 2, 64))
}

// waitsSet is monitor waits' waits set.
func waitsSet(rows []waitRow, total float64) output.Set {
	set := output.Set{Name: "waits", Columns: []output.Column{
		{Name: "wait_event_type", Type: "text", Nullable: true}, {Name: "wait_event", Type: "text", Nullable: true},
		{Name: "sessions", Type: "numeric"}, {Name: "pct", Type: "numeric", Nullable: true},
	}}
	for _, r := range rows {
		set.Rows = append(set.Rows, []*string{
			orNull(r.event.Type), orNull(r.event.Event), sessionsCell(r.sessions), shareCell(r.sessions, total),
		})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// categoriesSet is monitor waits' categories set: the wait event types,
// summed.
func categoriesSet(cats []categoryRow, total float64) output.Set {
	set := output.Set{Name: "categories", Columns: []output.Column{
		{Name: "category", Type: "text"}, {Name: "sessions", Type: "numeric"},
		{Name: "pct", Type: "numeric", Nullable: true},
	}}
	for _, c := range cats {
		set.Rows = append(set.Rows, []*string{ptr(c.name), sessionsCell(c.sessions), shareCell(c.sessions, total)})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
