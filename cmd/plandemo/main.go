// Command plandemo shows one planview.PlanView full-screen, for checking the
// EXPLAIN viewer against real plan files (gossms's plandemo). Not in the
// release build.
//
//	plandemo <plan.json>
//
// The file is EXPLAIN (FORMAT JSON)'s document, or auto_explain's single
// plan, in UTF-8 or UTF-16 with a BOM: what psql -At writes, a plan saved by
// File > Save Execution Plan As..., or internal/explain/testdata's corpus.
// gossms's -live replay of Live Query Statistics has no PostgreSQL
// counterpart. q or Ctrl+Q quits.
package main

import (
	"fmt"
	"os"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/tui/planview"
	"github.com/radix29/tuikit/core"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: plandemo <plan.json>")
		os.Exit(1)
	}
	plan, err := loadPlan(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "plandemo:", err)
		os.Exit(1)
	}

	s, err := core.Init()
	if err != nil {
		fmt.Fprintln(os.Stderr, "plandemo:", err)
		os.Exit(1)
	}
	defer s.Fini()

	view := planview.New()
	view.SetActive(true)
	view.SetPlan(plan)

	w, h := s.Size()
	view.SetBounds(0, 0, w, h)
	view.Draw(s)
	view.DrawOverlay(s)
	s.Show()

	for ev := range s.EventQ() {
		switch e := ev.(type) {
		case *tcell.EventResize:
			s.Sync()
			w, h := s.Size()
			view.SetBounds(0, 0, w, h)
		case *tcell.EventKey:
			// Ctrl+Q is the harness's, and so is a 'q' the control declines:
			// typed into Find, a 'q' is the query's.
			if e.Key() == tcell.KeyCtrlQ {
				return
			}
			if !view.HandleKey(e) && core.EvRune(e) == 'q' && e.Modifiers() == 0 {
				return
			}
		case *tcell.EventMouse:
			view.HandleMouse(e)
		}
		view.Draw(s)
		view.DrawOverlay(s)
		s.Show()
	}
}

func loadPlan(path string) (*explain.Plan, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return explain.Parse(data)
}
