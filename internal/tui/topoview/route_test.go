package topoview

import (
	"reflect"
	"testing"

	"github.com/radix29/tuikit/core"
)

func TestObstacleRouting(t *testing.T) {
	source := core.Rect{X: 2, Y: 2, W: 30, H: 7}
	target := core.Rect{X: 80, Y: 2, W: 30, H: 7}
	obstacle := core.Rect{X: 40, Y: 0, W: 30, H: 14}
	blocked := map[Point]bool{}
	for _, rect := range []core.Rect{source, target, obstacle} {
		for x := rect.X; x < rect.Right(); x++ {
			for y := rect.Y; y < rect.Bottom(); y++ {
				blocked[Point{x, y}] = true
			}
		}
	}
	path := testClearRoute(source, target, blocked, nil)
	if len(path) < 3 {
		t.Fatalf("expected a route around obstacle, got %v", path)
	}
	for p := range pointCells(path) {
		if blocked[p] {
			t.Fatalf("route enters a card at %v: %v", p, path)
		}
	}
}

func TestFallbackNeverCrossesBlockedCards(t *testing.T) {
	a := core.Rect{X: 2, Y: 2, W: 30, H: 7}
	b := core.Rect{X: 80, Y: 2, W: 30, H: 7}
	blocked := map[Point]bool{}
	// Completely enclose the source's exterior. No route can be valid.
	for _, r := range []core.Rect{{X: 0, Y: 0, W: 34, H: 11}, b} {
		for x := r.X; x < r.Right(); x++ {
			for y := r.Y; y < r.Bottom(); y++ {
				blocked[Point{x, y}] = true
			}
		}
	}
	if got := testClearRoute(a, b, blocked, nil); len(got) != 0 {
		t.Fatalf("unsafe fallback path: %v", got)
	}
}

func TestDisjointFailurePreservesRoutes(t *testing.T) {
	a := core.Rect{X: 2, Y: 2, W: 30, H: 7}
	b := core.Rect{X: 80, Y: 2, W: 30, H: 7}
	path := []Point{{32, 5}, {79, 5}}
	layout := &Layout{}
	for range 6 {
		layout.Edges = append(layout.Edges, Edge{From: a, To: b, Path: append([]Point(nil), path...)})
	}
	blocked := map[Point]bool{}
	for _, r := range []core.Rect{a, b} {
		for x := r.X; x < r.Right(); x++ {
			for y := r.Y; y < r.Bottom(); y++ {
				blocked[Point{x, y}] = true
			}
		}
	}
	// Two distinct cards offer fewer mutually disjoint direct routes than six edges.
	if disjointRoutes(layout, blocked) {
		t.Fatal("unexpected disjoint solution")
	}
	for _, e := range layout.Edges {
		if !reflect.DeepEqual(e.Path, path) {
			t.Fatalf("failed search overwrote route: %v", e.Path)
		}
	}
}

func TestPathCellsCountsBendsOnce(t *testing.T) {
	path := []Point{{2, 2}, {6, 2}, {6, 5}}
	counts := map[Point]int{}
	PathCells(path, func(p Point) { counts[p]++ })
	if len(counts) != 8 || counts[Point{6, 2}] != 1 {
		t.Fatalf("incorrect route cells: %+v", counts)
	}
}

func testClearRoute(a, b core.Rect, blocked, used map[Point]bool) []Point {
	budget := searchBudget
	return clearRoute(a, b, blocked, used, &budget)
}
