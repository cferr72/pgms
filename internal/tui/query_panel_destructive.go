package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgms/internal/cli/safety"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/sqltext"
)

// destructiveListed is how many statements confirmDestructive's question names.
const destructiveListed = 5

// confirmDestructive calls run, after asking when Options' "Confirm destructive
// statements" is on and text holds one whose effect stays (destructive). No, the
// default, runs nothing and keeps the previous results. run is for the text
// asked about, never a re-read of the editor (gossms 4243bada).
func (p *QueryPanel) confirmDestructive(text string, origin query.Origin, run func()) {
	var found []safety.Destruction
	if p.app.cfg.ConfirmDestructive {
		found = p.destructive(text)
	}
	if len(found) == 0 {
		run()
		return
	}
	p.app.confirmDialog().ShowConfirmDefaultNo("Destructive Statements", p.destructiveQuestion(found, origin),
		func(confirmed bool) {
			switch {
			case !confirmed:
				p.app.setStatus("Not executed")
			case p.stillRunnable():
				run()
			}
		})
}

// destructive is safety.Destructive of a run of text now, without what it would
// roll back: with Include Actual Execution Plan on, what the statements EXPLAIN
// takes change. TRUNCATE and DROP are not among them, and run for good.
func (p *QueryPanel) destructive(text string) []safety.Destruction {
	found := safety.Destructive(text)
	// A Results To File run captures no plan, and so rolls nothing back.
	if len(found) == 0 || !p.app.actualPlanEnabled || p.resultsMode == ResultsModeFile {
		return found
	}
	stmts := sqltext.SplitStatements(text)
	return slices.DeleteFunc(found, func(d safety.Destruction) bool { return query.Explainable(stmts[d.Statement].Text) })
}

// destructiveQuestion lists found by editor line and names where it would run.
func (p *QueryPanel) destructiveQuestion(found []safety.Destruction, origin query.Origin) string {
	var b strings.Builder
	b.WriteString("This script changes or removes whole objects:\n\n")
	for _, d := range found[:min(len(found), destructiveListed)] {
		// A quoted name can hold a line end, which would break the list.
		object := strings.NewReplacer("\r", " ", "\n", " ").Replace(d.Object)
		fmt.Fprintf(&b, "Line %d: %s %s", origin.Line+d.Line, d.Verb, object)
		switch d.Verb {
		case "UPDATE", "DELETE":
			b.WriteString(" (no WHERE)")
		case "DROP SCHEMA":
			b.WriteString(" CASCADE")
		}
		b.WriteString("\n")
	}
	if n := len(found) - destructiveListed; n > 0 {
		fmt.Fprintf(&b, "and %d more\n", n)
	}
	fmt.Fprintf(&b, "\nServer: %s\nDatabase: %s\n\nExecute it?", p.conn.Label(), p.database)
	return b.String()
}
