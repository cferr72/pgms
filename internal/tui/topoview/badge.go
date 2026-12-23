package topoview

import (
	"sort"
	"strings"

	"github.com/radix29/tuikit/core"
)

// placeBadges puts each label on its route's longest clear run, or beside a
// vertical one.
func placeBadges(layout *Layout, blocked, used map[Point]bool) {
	reserved := map[Point]bool{}
	routeCounts := map[Point]int{}
	for _, e := range layout.Edges {
		PathCells(e.Path, func(p Point) { routeCounts[p]++ })
		for _, p := range e.Path {
			reserved[p] = true
		}
	}
	for i := range layout.Edges {
		e := &layout.Edges[i]
		label := strings.TrimPrefix(e.Link.Badge, "~ ")
		width := core.DisplayWidth(label)
		e.BadgeText = ""
		bestSpan := -1
		clear := func(x, y int, beside bool) bool {
			if x < 0 || y < 0 {
				return false
			}
			for k := 0; k < width; k++ {
				p := Point{x + k, y}
				if blocked[p] || reserved[p] || routeCounts[p] > 1 || beside && used[p] {
					return false
				}
			}
			return true
		}
		for j := 1; j < len(e.Path); j++ {
			a, b := e.Path[j-1], e.Path[j]
			span := abs(a.X - b.X)
			if a.Y != b.Y || span < width+1 || span <= bestSpan {
				continue
			}
			x := min(a.X, b.X) + 1 + (span-1-width)/2
			if clear(x, a.Y, false) {
				e.Badge = Point{x, a.Y}
				bestSpan = span
			}
		}
		if bestSpan < 0 {
			for j := 1; j < len(e.Path); j++ {
				a, b := e.Path[j-1], e.Path[j]
				if a.X != b.X {
					continue
				}
				low, high := min(a.Y, b.Y), max(a.Y, b.Y)
				if high-low <= bestSpan {
					continue
				}
				rows := []int{}
				for y := low; y <= high; y++ {
					rows = append(rows, y)
				}
				sort.SliceStable(rows, func(i, j int) bool {
					return abs(2*rows[i]-low-high) < abs(2*rows[j]-low-high)
				})
				found := false
				for _, y := range rows {
					for _, x := range []int{a.X + 2, a.X - width - 1} {
						if routeCounts[Point{a.X, y}] <= 1 && clear(x, y, true) {
							e.Badge = Point{x, y}
							bestSpan = high - low
							found = true
							break
						}
					}
					if found {
						break
					}
				}
			}
		}
		if bestSpan >= 0 {
			e.BadgeText = label
			for k := 0; k < width; k++ {
				reserved[Point{e.Badge.X + k, e.Badge.Y}] = true
			}
		}
	}
}
