package tui

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/controls"
)

// activity_monitor_filter.go is the order and filter of the Activity
// Monitor's Processes and Blocking tabs: the header click's sort, and the
// field "/" opens over the grid's status bar, which filters as it is typed
// (Replication Topology's). Both rebuild the rows from the read on screen, so
// the blocking tree is drawn for the order it shows in, and both outlive a
// refresh.

// procView is how a session tab shows its read. The zero one is every
// process in PID order.
type procView struct {
	col    string // the column sorted by, "" for none
	desc   bool
	filter string
}

// filterColumns are the columns a filter term can name, in the order
// matches lists their values.
var filterColumns = append([]string{colPID}, procColumns...)

// matches reports whether the process has every term of the filter, in any
// case: column:value looks in that column, any other term in all of them. A
// colon after anything else (an address, a cast) is part of the term. A nil s
// (a blocker the read did not return) has its PID alone.
func (v procView) matches(pid int, s *pgmo.Session, at time.Time) bool {
	terms := strings.Fields(strings.ToLower(v.filter))
	if len(terms) == 0 {
		return true
	}
	cells := []string{pidList([]int{pid})}
	if s != nil {
		cells = append(cells, sessionCells(s, at)...)
	}
	for i := range cells {
		cells[i] = strings.ToLower(cells[i])
	}
	for _, term := range terms {
		in := cells
		if name, value, ok := strings.Cut(term, ":"); ok {
			if c := slices.Index(filterColumns, name); c >= 0 {
				term, in = value, nil
				if c < len(cells) {
					in = cells[c : c+1]
				}
			}
		}
		if !slices.ContainsFunc(in, func(cell string) bool { return strings.Contains(cell, term) }) {
			return false
		}
	}
	return true
}

// compare orders two processes by v's column: PIDs by number, ages by
// length, the rest as text in any case; a NULL last in either direction, as
// the results grid sorts.
func (v procView) compare(aPID int, a *pgmo.Session, bPID int, b *pgmo.Session) int {
	switch v.col {
	case "":
		return 0
	case colPID, colBlockTree:
		return v.directed(cmp.Compare(aPID, bPID))
	}
	if a == nil || b == nil {
		return nullsLast(a == nil, b == nil)
	}
	switch v.col {
	case colBlockedBy:
		if len(a.BlockedBy) == 0 || len(b.BlockedBy) == 0 {
			return nullsLast(len(a.BlockedBy) == 0, len(b.BlockedBy) == 0)
		}
		return v.directed(slices.Compare(a.BlockedBy, b.BlockedBy))
	case colXactAge:
		return v.compareAges(a.XactStart, b.XactStart)
	case colStateAge:
		return v.compareAges(a.StateChange, b.StateChange)
	}
	c := slices.Index(procColumns, v.col)
	if c < 0 {
		return 0
	}
	// No age is compared here, so the cells need no read time.
	x, y := sessionCells(a, time.Time{})[c], sessionCells(b, time.Time{})[c]
	if x == "" || y == "" {
		return nullsLast(x == "", y == "")
	}
	return v.directed(strings.Compare(strings.ToLower(x), strings.ToLower(y)))
}

// compareAges orders by the time since a and b: the later is the younger.
func (v procView) compareAges(a, b time.Time) int {
	if a.IsZero() || b.IsZero() {
		return nullsLast(a.IsZero(), b.IsZero())
	}
	return v.directed(b.Compare(a))
}

func (v procView) directed(c int) int {
	if v.desc {
		return -c
	}
	return c
}

// nullsLast compares two values at least one of which is NULL.
func nullsLast(a, b bool) int {
	switch {
	case a && b:
		return 0
	case a:
		return 1
	}
	return -1
}

// sessionList reports a tab that lists sessions, with an order and a filter.
func (pt *amProcTab) sessionList() bool {
	return pt.kind == procProcesses || pt.kind == procBlocking
}

// procRowKey is a process across reads: a PID is reused.
type procRowKey struct {
	pid   int
	start time.Time
}

// showSessions builds the rows of the read on screen in the tab's view and
// puts them in the grid, the cursor staying on its process.
func (pt *amProcTab) showSessions() {
	if pt.kind == procBlocking {
		pt.rows = blockingRows(pt.last.sessions, pt.view, pt.sampleAt)
	} else {
		pt.rows = processRows(pt.last.sessions, pt.on[procOptIdle], pt.view, pt.sampleAt)
	}
	rows := pt.rows
	pt.grid.SetMaxCellWidth(pt.am.app.cfg.MaxCellLength + 2)
	// The rows are built in order, so the grid's is the identity (nil).
	pt.grid.SetSortedViewPreservingView(controls.GridData{
		Columns: rows.set.Columns,
		// The set is the source, so its NULLs draw dimmed, with its waits' hints.
		Rows: sessionWaitHints(rows, pt.last.sessions, pt.am.waitDescs),
		RowKey: func(i int) any {
			k := procRowKey{pid: rows.pids[i]}
			if s := rows.sessions[i]; s != nil {
				k.start = s.BackendStart
			}
			return k
		},
		Sortable: true,
	}, slices.Index(rows.set.Columns, pt.view.col), pt.view.desc, nil)
	pt.grid.SetColumnAlignments(rows.aligns)
}

// reshow shows the read on screen again after a change of view.
func (pt *amProcTab) reshow() {
	if pt.grid == nil || pt.sampleAt.IsZero() {
		return
	}
	status := pt.status
	pt.showSessions()
	if !pt.busy {
		status = pt.summary(pt.last)
	}
	pt.setStatus(status)
}

// sortBy is the grid's sort request: a header click or its cell menu.
func (pt *amProcTab) sortBy(col int, desc bool) {
	if col < 0 || col >= len(pt.rows.set.Columns) {
		return
	}
	pt.view.col, pt.view.desc = pt.rows.set.Columns[col], desc
	pt.reshow()
}

// setFilter shows the processes text finds.
func (pt *amProcTab) setFilter(text string) {
	pt.view.filter = text
	pt.reshow()
}

// openFilter opens the field on the filter in force.
func (pt *amProcTab) openFilter() {
	pt.filterBefore = pt.view.filter
	pt.filter.SetValue(pt.view.filter)
	pt.filterEditing = true
	pt.Focus(pt.focused)
}

// closeFilter gives the keyboard back to the grid, the filter staying.
func (pt *amProcTab) closeFilter() {
	if !pt.filterEditing {
		return
	}
	pt.filterEditing = false
	pt.filter.CancelMouseDrag()
	pt.Focus(pt.focused)
}

func (pt *amProcTab) handleFilterKey(ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyEscape:
		pt.closeFilter()
		pt.setFilter(pt.filterBefore)
	case tcell.KeyEnter:
		pt.closeFilter()
	default:
		pt.filter.HandleKey(ev)
	}
}
