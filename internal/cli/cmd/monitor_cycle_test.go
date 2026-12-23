package cmd

import (
	"maps"
	"slices"
	"testing"

	"github.com/radix29/pgmo"
)

// Only the processes in a loop are marked: not one waiting behind it, nor
// one a head blocker accounts for.
func TestCyclePIDs(t *testing.T) {
	ss := func(pid int, by ...int) *pgmo.Session { return &pgmo.Session{PID: pid, BlockedBy: by} }
	for _, c := range []struct {
		name     string
		sessions []*pgmo.Session
		want     []int
	}{
		{"queue", []*pgmo.Session{ss(1), ss(2, 1), ss(3, 1, 2), ss(4, 1, 2, 3)}, nil},
		{"loop with a waiter", []*pgmo.Session{ss(1, 2), ss(2, 1), ss(3, 2, 2)}, []int{1, 2}},
		{"loop a head also blocks", []*pgmo.Session{nil, ss(9), ss(1, 9, 2), ss(2, 1), ss(3, 9)}, []int{1, 2}},
		{"loop feeding a loop", []*pgmo.Session{ss(1, 2), ss(2, 1), ss(3, 2), ss(4, 3, 5), ss(5, 4)}, []int{1, 2, 4, 5}},
	} {
		if got := slices.Sorted(maps.Keys(cyclePIDs(c.sessions))); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
