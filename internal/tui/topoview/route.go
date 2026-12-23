package topoview

import (
	"sort"

	"github.com/radix29/tuikit/core"
)

// Limit detailed routing before allocating per-cell occupancy maps. The
// estimate covers port-pair candidate scans, and searches share a pop budget.
const detailedCellBudget = 2_000_000
const searchBudget = 24_000

// routeEdges routes every edge around the cards, in detail while the budgets
// last, and places the badges.
func routeEdges(layout *Layout, physical, vertical bool) {
	work := 0
	for _, edge := range layout.Edges {
		a, b := edge.From, edge.To
		span := abs(a.X-b.X) + abs(a.Y-b.Y) + a.W + b.W + a.H + b.H
		work += 128 * span
		if work > detailedCellBudget || !physical && len(layout.Edges) > 2*len(layout.Cards) {
			simplifiedRoutes(layout)
			return
		}
	}
	budget := searchBudget
	used := map[Point]bool{}
	blocked := map[Point]bool{}
	for _, card := range layout.Cards {
		r := card.Rect
		for x := r.X; x < r.Right(); x++ {
			for y := r.Y; y < r.Bottom(); y++ {
				blocked[Point{x, y}] = true
			}
		}
	}
	outgoing := map[string][]int{}
	for i, edge := range layout.Edges {
		outgoing[edge.Link.From] = append(outgoing[edge.Link.From], i)
	}
	for _, indices := range outgoing {
		sort.SliceStable(indices, func(i, j int) bool {
			a, b := layout.Edges[indices[i]].To, layout.Edges[indices[j]].To
			if vertical {
				return a.X < b.X
			}
			return a.Y < b.Y
		})
	}
	for i := range layout.Edges {
		e := &layout.Edges[i]
		a, b := e.From, e.To
		if physical {
			rank, count := 0, len(outgoing[e.Link.From])
			for j, index := range outgoing[e.Link.From] {
				if index == i {
					rank = j
				}
			}
			if vertical {
				port := a.W / 2
				if count > 1 {
					port = 2 + rank*(a.W-5)/(count-1)
				}
				start, end := Point{a.X + port, a.Bottom() - 1}, Point{b.X + b.W/2, b.Y - 1}
				e.Path = compactPath([]Point{start, {start.X, a.Bottom()}, {end.X, a.Bottom()}, end})
			} else {
				port := a.H / 2
				if count > 1 {
					port = 1 + rank*(a.H-3)/(count-1)
				}
				start, end := Point{a.Right() - 1, a.Y + port}, Point{b.X - 1, b.Y + b.H/2}
				e.Path = compactPath([]Point{start, {a.Right() + 1, start.Y}, {a.Right() + 1, end.Y}, end})
			}
			if !pathClear(e.Path, blocked, true) {
				e.Path = clearRoute(a, b, blocked, used, &budget)
			}
		} else {
			e.Path = clearRoute(a, b, blocked, used, &budget)
		}
		if budget == 0 {
			simplifiedRoutes(layout)
			return
		}
		PathCells(e.Path, func(p Point) { used[p] = true })
	}
	if !physical && disjointRoutes(layout, blocked) {
		clear(used)
		for _, edge := range layout.Edges {
			PathCells(edge.Path, func(p Point) { used[p] = true })
		}
	}
	placeBadges(layout, blocked, used)
}

// simplifiedRoutes gives every edge the best of a fixed number of candidates,
// tested against the cards directly. An edge none of them suits keeps its ends
// and no path.
func simplifiedRoutes(layout *Layout) {
	layout.Simplified = true
	for i := range layout.Edges {
		e := &layout.Edges[i]
		e.Path = nil
		e.BadgeText = ""
		e.Badge = Point{}
		a, b := e.From, e.To
		source, target := ports(a), ports(b)
		best := int(^uint(0) >> 1)
		consider := func(points ...Point) {
			// Compact into stack storage. Only the winning candidate needs
			// to survive this edge's routing.
			var storage [4]Point
			path := storage[:0]
			for _, point := range points {
				n := len(path)
				if n > 0 && path[n-1] == point {
					continue
				}
				if n > 1 && (path[n-2].X == path[n-1].X && path[n-1].X == point.X ||
					path[n-2].Y == path[n-1].Y && path[n-1].Y == point.Y) {
					path = path[:n-1]
				}
				path = append(path, point)
			}
			if len(path) < 2 {
				return
			}
			cost := 20 * (len(path) - 2)
			for j := 1; j < len(path); j++ {
				cost += abs(path[j].X-path[j-1].X) + abs(path[j].Y-path[j-1].Y)
			}
			if cost >= best || !segmentsClear(path, layout.Cards) {
				return
			}
			best, e.Path = cost, append(e.Path[:0], path...)
		}
		if a == b {
			s, t := source[1].p, target[3].p
			consider(s, Point{s.X + 2, s.Y}, Point{t.X + 2, t.Y}, t)
		}
		for _, si := range []int{0, 1, 6, 7} {
			for _, ti := range []int{0, 1, 6, 7} {
				s, t := source[si], target[ti]
				// For perpendicular ports, only one corner respects both
				// directions. For parallel ports, try a dogleg in the gap
				// or just outside the two cards.
				if s.direction.X != 0 && t.direction.Y != 0 {
					corner := Point{t.p.X, s.p.Y}
					if (corner.X-s.p.X)*s.direction.X > 0 && (corner.Y-t.p.Y)*t.direction.Y > 0 {
						consider(s.p, corner, t.p)
					}
				} else if s.direction.Y != 0 && t.direction.X != 0 {
					corner := Point{s.p.X, t.p.Y}
					if (corner.Y-s.p.Y)*s.direction.Y > 0 && (corner.X-t.p.X)*t.direction.X > 0 {
						consider(s.p, corner, t.p)
					}
				} else if s.direction.X != 0 {
					for _, x := range []int{(s.p.X + t.p.X) / 2, min(s.p.X, t.p.X) - 2, max(s.p.X, t.p.X) + 2} {
						if (x-s.p.X)*s.direction.X > 0 && (x-t.p.X)*t.direction.X > 0 && (s.p.Y != t.p.Y || s.direction.X != t.direction.X) {
							consider(s.p, Point{x, s.p.Y}, Point{x, t.p.Y}, t.p)
						}
					}
				} else {
					for _, y := range []int{(s.p.Y + t.p.Y) / 2, min(s.p.Y, t.p.Y) - 2, max(s.p.Y, t.p.Y) + 2} {
						if (y-s.p.Y)*s.direction.Y > 0 && (y-t.p.Y)*t.direction.Y > 0 && (s.p.X != t.p.X || s.direction.Y != t.direction.Y) {
							consider(s.p, Point{s.p.X, y}, Point{t.p.X, y}, t.p)
						}
					}
				}
			}
		}
	}
}

func segmentsClear(path []Point, cards []Card) bool {
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		if min(a.X, b.X) < 0 || min(a.Y, b.Y) < 0 {
			return false
		}
		for _, card := range cards {
			r := card.Rect
			if max(a.X, b.X) >= r.X && min(a.X, b.X) < r.Right() &&
				max(a.Y, b.Y) >= r.Y && min(a.Y, b.Y) < r.Bottom() {
				return false
			}
		}
	}
	return true
}

type port struct{ p, direction Point }

func ports(r core.Rect) []port {
	out := []port{}
	for _, row := range []int{r.H / 2, 1, r.H - 2} {
		out = append(out, port{Point{r.X - 1, r.Y + row}, Point{-1, 0}}, port{Point{r.Right(), r.Y + row}, Point{1, 0}})
	}
	return append(out, port{Point{r.X + r.W/2, r.Y - 1}, Point{0, -1}}, port{Point{r.X + r.W/2, r.Bottom()}, Point{0, 1}})
}

type routeCandidate struct {
	path []Point
	cost int
}

func routeCandidates(a, b core.Rect, blocked, used map[Point]bool) []routeCandidate {
	candidates := []routeCandidate{}
	for _, s := range ports(a) {
		for _, t := range ports(b) {
			for _, corner := range []Point{{s.p.X, t.p.Y}, {t.p.X, s.p.Y}} {
				path := compactPath([]Point{s.p, corner, t.p})
				if len(path) < 2 {
					continue
				}
				p, q := path[1], path[len(path)-2]
				if (p.X-s.p.X)*s.direction.X+(p.Y-s.p.Y)*s.direction.Y <= 0 || (q.X-t.p.X)*t.direction.X+(q.Y-t.p.Y)*t.direction.Y <= 0 {
					continue
				}
				cost := 20 * (len(path) - 2)
				for i := 1; i < len(path); i++ {
					a, b := path[i-1], path[i]
					for x := min(a.X, b.X); x <= max(a.X, b.X); x++ {
						for y := min(a.Y, b.Y); y <= max(a.Y, b.Y); y++ {
							p := Point{x, y}
							cost++
							if blocked[p] || x < 0 || y < 0 {
								cost += 100000
							}
							if used[p] {
								cost += 1000
							}
						}
					}
				}
				candidates = append(candidates, routeCandidate{path, cost})
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].cost < candidates[j].cost })
	return candidates
}

func clearRoute(a, b core.Rect, blocked, used map[Point]bool, budget *int) []Point {
	candidates := routeCandidates(a, b, blocked, used)
	if len(candidates) > 0 && candidates[0].cost < 1000 {
		return candidates[0].path
	}
	if path := obstacleRoute(a, b, blocked, used, budget); len(path) > 1 {
		return path
	}
	if len(candidates) > 0 && candidates[0].cost < 100000 {
		return candidates[0].path
	}
	// An external track also handles loops and cards with no direct L-shaped route.
	s, t := Point{a.Right(), a.Y + a.H/2}, Point{b.Right(), b.Y + b.H/2}
	if a == b {
		t.Y = a.Y + 1
	}
	x := max(s.X, t.X) + 8
	for p := range blocked {
		x = max(x, p.X+2)
	}
	path := compactPath([]Point{s, {x, s.Y}, {x, t.Y}, t})
	if pathClear(path, blocked, false) && len(path) > 1 {
		return path
	}
	// A bounded search may fail on crowded or pathological graphs. A false
	// route through a card would misrepresent connectivity.
	return nil
}

func disjointRoutes(layout *Layout, blocked map[Point]bool) bool {
	if len(layout.Edges) > 6 {
		return false
	}
	options := make([][]routeCandidate, len(layout.Edges))
	order := make([]int, len(layout.Edges))
	for i, e := range layout.Edges {
		order[i] = i
		for _, candidate := range routeCandidates(e.From, e.To, blocked, nil) {
			if candidate.cost >= 100000 {
				break
			}
			options[i] = append(options[i], candidate)
			if len(options[i]) >= 20 {
				break
			}
		}
		if len(options[i]) == 0 {
			return false
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return len(options[order[i]]) < len(options[order[j]]) })
	used := map[Point]bool{}
	attempts := 0
	chosen := make([][]Point, len(layout.Edges))
	var search func(int) bool
	search = func(index int) bool {
		if index == len(order) {
			return true
		}
		i := order[index]
		for _, candidate := range options[i] {
			attempts++
			if attempts > 160 {
				return false
			}
			cells := pointCells(candidate.path)
			clear := true
			for p := range cells {
				if used[p] {
					clear = false
					break
				}
			}
			if !clear {
				continue
			}
			for p := range cells {
				used[p] = true
			}
			chosen[i] = candidate.path
			if search(index + 1) {
				return true
			}
			for p := range cells {
				delete(used, p)
			}
		}
		return false
	}
	if !search(0) {
		return false
	}
	for i, path := range chosen {
		layout.Edges[i].Path = path
	}
	return true
}
