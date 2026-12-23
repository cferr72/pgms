package topoview

import (
	"sort"

	"github.com/radix29/tuikit/core"
)

type component struct {
	coords map[string]Point
	w, h   int
	key    string
}

// Groups splits the cards into the groups their physical links join, the
// cards of each and the groups by ID.
func Groups(ids []string, links []Link) [][]string {
	parent := map[string]string{}
	for _, id := range ids {
		parent[id] = id
	}
	var find func(string) string
	find = func(id string) string {
		if parent[id] != id {
			parent[id] = find(parent[id])
		}
		return parent[id]
	}
	for _, link := range links {
		if !link.Physical {
			continue
		}
		a, b := find(link.From), find(link.To)
		if a != b {
			parent[max(a, b)] = min(a, b)
		}
	}
	groups := map[string][]string{}
	for _, id := range ids {
		root := find(id)
		groups[root] = append(groups[root], id)
	}
	result := [][]string{}
	for _, group := range groups {
		sort.Strings(group)
		result = append(result, group)
	}
	sort.Slice(result, func(i, j int) bool { return result[i][0] < result[j][0] })
	return result
}

func extent(coords map[string]Point, w, h int) (int, int) {
	right, bottom := 0, 0
	for _, p := range coords {
		right = max(right, p.X+w)
		bottom = max(bottom, p.Y+h)
	}
	return right, bottom
}

// overflow is 1 for a graph that fits the canvas, and grows with what does not.
func overflow(w, h, vw, vh int) float64 {
	return max(1, float64(w)/float64(max(1, vw))) * max(1, float64(h)/float64(max(1, vh)))
}

// placeTree places each physical group as a tree, parents over their children,
// or left of them, and packs the trees.
func placeTree(ids []string, links []Link, w, h, vw, vh int, vertical bool) map[string]Point {
	children := map[string][]string{}
	indegree := map[string]int{}
	for _, link := range links {
		children[link.From] = append(children[link.From], link.To)
		indegree[link.To]++
	}
	for _, ch := range children {
		sort.Strings(ch)
	}
	breadth, depth := w+5, h+2
	if !vertical {
		breadth, depth = h+3, w+12
	}
	seen := map[string]bool{}
	var place func(string) map[string]Point
	place = func(id string) map[string]Point {
		seen[id] = true
		coords := map[string]Point{}
		contour := map[int]int{}
		first, last := -1, 0
		for _, child := range children[id] {
			if seen[child] {
				continue
			}
			branch := place(child)
			shift := 0
			for _, p := range branch {
				if right, ok := contour[p.Y+1]; ok {
					shift = max(shift, right+breadth-p.X)
				}
			}
			for n, p := range branch {
				p.X += shift
				p.Y++
				coords[n] = p
				contour[p.Y] = max(contour[p.Y], p.X)
			}
			if first < 0 {
				first = coords[child].X
			}
			last = coords[child].X
		}
		center := 0
		if first >= 0 {
			center = (first + last) / 2
		}
		coords[id] = Point{center, 0}
		return coords
	}
	components := []component{}
	for _, group := range Groups(ids, links) {
		roots := append([]string(nil), group...)
		sort.SliceStable(roots, func(i, j int) bool { return indegree[roots[i]] == 0 && indegree[roots[j]] != 0 })
		raw := map[string]Point{}
		offset := 0
		for _, root := range roots {
			if seen[root] {
				continue
			}
			branch := place(root)
			right := offset
			for id, p := range branch {
				p.X += offset
				raw[id] = p
				right = max(right, p.X+breadth)
			}
			offset = right
		}
		for id, p := range raw {
			if vertical {
				p.Y *= depth
			} else {
				p = Point{p.Y * depth, p.X}
			}
			raw[id] = p
		}
		cw, ch := extent(raw, w, h)
		components = append(components, component{raw, cw, ch, group[0]})
	}
	return packComponents(components, w, h, vw, vh)
}

// packComponents arranges the groups for the least overflow of the canvas.
func packComponents(components []component, w, h, vw, vh int) map[string]Point {
	var best map[string]Point
	bestOverflow := 1e100
	bestArea, bestWidth := 0, 0
	for order := 0; order < 3; order++ {
		sort.SliceStable(components, func(i, j int) bool {
			a, b := components[i], components[j]
			av, bv := a.w, b.w
			if order == 1 {
				av, bv = a.h, b.h
			}
			if order == 2 {
				av, bv = a.w*a.h, b.w*b.h
			}
			if av != bv {
				return av > bv
			}
			if order == 0 && a.h != b.h {
				return a.h > b.h
			}
			if order == 1 && a.w != b.w {
				return a.w > b.w
			}
			return a.key < b.key
		})
		for _, column := range []bool{false, true} {
			coords := map[string]Point{}
			placed := []core.Rect{}
			right, bottom := 0, 0
			x, y, rowH := 0, 0, 0
			for _, c := range components {
				if len(components) > 24 {
					if x > 0 && x+c.w > vw {
						x = 0
						y += rowH + 2
						rowH = 0
					}
				} else {
					xs, ys := []int{0}, []int{0}
					for _, r := range placed {
						xs = append(xs, r.Right()+3)
						ys = append(ys, r.Bottom()+2)
					}
					score := 1e100
					primary, secondary, area := 0, 0, 0
					for _, cx := range xs {
						for _, cy := range ys {
							candidate := core.Rect{X: cx, Y: cy, W: c.w + 3, H: c.h + 2}
							clear := true
							for _, r := range placed {
								padded := r
								padded.W += 3
								padded.H += 2
								if overlap(candidate, padded) {
									clear = false
									break
								}
							}
							if !clear {
								continue
							}
							rw, rh := max(right, cx+c.w), max(bottom, cy+c.h)
							s := overflow(rw, rh, vw, vh)
							p, q := cy, cx
							if column {
								p, q = cx, cy
							}
							if s < score || s == score && (p < primary || p == primary && (q < secondary || q == secondary && rw*rh < area)) {
								score, primary, secondary, area = s, p, q, rw*rh
								x, y = cx, cy
							}
						}
					}
				}
				for id, p := range c.coords {
					coords[id] = Point{p.X + x, p.Y + y}
				}
				placed = append(placed, core.Rect{X: x, Y: y, W: c.w, H: c.h})
				right, bottom = max(right, x+c.w), max(bottom, y+c.h)
				if len(components) > 24 {
					x += c.w + 3
					rowH = max(rowH, c.h)
				}
			}
			score := overflow(right, bottom, vw, vh)
			if score < bestOverflow || score == bestOverflow && (right*bottom < bestArea || right*bottom == bestArea && right < bestWidth) {
				best, bestOverflow, bestArea, bestWidth = coords, score, right*bottom, right
			}
		}
	}
	return best
}

// placeCards places the cards of every view but Physical.
func placeCards(ids []string, links []Link, w, h, vw, vh int, view View, selected string) map[string]Point {
	coords := map[string]Point{}
	if view == Overview {
		slots := []Point{{w + 12, 0}, {0, 0}, {0, h + 2}, {0, 2 * (h + 2)}, {2 * (w + 12), 2 * (h + 2)}}
		for i, id := range ids {
			p := Point{0, i * (h + 2)}
			if i < len(slots) {
				p = slots[i]
			}
			coords[id] = Point{p.X + 4, p.Y + 4}
		}
		return coords
	}
	if view == Focus {
		incoming, outgoing := map[string]bool{}, map[string]bool{}
		for _, link := range links {
			if link.To == selected {
				incoming[link.From] = true
			}
			if link.From == selected {
				outgoing[link.To] = true
			}
		}
		left, right := 0, 0
		for _, id := range ids {
			if id == selected {
				coords[id] = Point{w + 12, h + 2}
				continue
			}
			if outgoing[id] {
				coords[id] = Point{2 * (w + 12), right * (h + 2)}
				right++
			} else {
				coords[id] = Point{0, left * (h + 2)}
				left++
			}
		}
		return coords
	}
	if coords := placeSmall(ids, links, w, h, vw, vh); coords != nil {
		return coords
	}
	if view == Logical && len(ids) > 6 {
		layout := &Layout{}
		for i, id := range ids {
			layout.Cards = append(layout.Cards, Card{ID: id, Rect: core.Rect{Y: i * (h + 2), W: w, H: h}})
		}
		for _, link := range links {
			layout.Edges = append(layout.Edges, Edge{Link: link})
		}
		placeLayers(layout)
		for _, card := range layout.Cards {
			coords[card.ID] = Point{card.Rect.X + 4, card.Rect.Y + 4}
		}
		return coords
	}
	// Pack compact rectangular cards.
	columns := max(1, min(3, vw/(w+12)))
	for i, id := range ids {
		coords[id] = Point{2 + (i%columns)*(w+12), 2 + (i/columns)*(h+4)}
	}
	return coords
}

// Search compact grid permutations for small logical graphs. Evaluate at most
// 96 placements, those overflowing the canvas least and with the shortest
// links first.
func placeSmall(ids []string, links []Link, w, h, vw, vh int) map[string]Point {
	if len(ids) < 2 || len(ids) > 6 || len(links) == 0 || len(links) > 6 {
		return nil
	}
	type placement struct {
		coords       map[string]Point
		overflow     float64
		length, area int
	}
	candidates := []placement{}
	for _, grid := range [][2]int{{2, 2}, {2, 3}, {3, 2}} {
		slots := []Point{}
		for y := 0; y < grid[1]; y++ {
			for x := 0; x < grid[0]; x++ {
				slots = append(slots, Point{2 + x*(w+12), 2 + y*(h+4)})
			}
		}
		if len(slots) < len(ids) {
			continue
		}
		coords := map[string]Point{}
		var visit func(int, uint)
		visit = func(i int, used uint) {
			if i == len(ids) {
				left, top := 100000, 100000
				for _, p := range coords {
					left = min(left, p.X)
					top = min(top, p.Y)
				}
				if left != 2 || top != 2 {
					return
				}
				cw, ch := extent(coords, w, h)
				length := 0
				for _, link := range links {
					a, b := coords[link.From], coords[link.To]
					length += abs(a.X-b.X) + abs(a.Y-b.Y)
				}
				copyCoords := map[string]Point{}
				for k, v := range coords {
					copyCoords[k] = v
				}
				candidates = append(candidates, placement{copyCoords, overflow(cw, ch, vw, vh), length, cw * ch})
				return
			}
			for j, p := range slots {
				bit := uint(1) << j
				if used&bit == 0 {
					coords[ids[i]] = p
					visit(i+1, used|bit)
				}
			}
		}
		visit(0, 0)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.overflow != b.overflow {
			return a.overflow < b.overflow
		}
		if a.length != b.length {
			return a.length < b.length
		}
		return a.area < b.area
	})
	var best map[string]Point
	bestScore := int(^uint(0) >> 1)
	for _, candidate := range candidates[:min(96, len(candidates))] {
		blocked, used := map[Point]bool{}, map[Point]bool{}
		for _, p := range candidate.coords {
			for x := p.X; x < p.X+w; x++ {
				for y := p.Y; y < p.Y+h; y++ {
					blocked[Point{x, y}] = true
				}
			}
		}
		score := 0
		for _, link := range links {
			a, b := candidate.coords[link.From], candidate.coords[link.To]
			options := routeCandidates(core.Rect{X: a.X, Y: a.Y, W: w, H: h}, core.Rect{X: b.X, Y: b.Y, W: w, H: h}, blocked, used)
			if len(options) == 0 {
				score += 100000
				continue
			}
			path := options[0].path
			cells := pointCells(path)
			score += len(cells) + 20*(len(path)-2)
			for p := range cells {
				if blocked[p] || used[p] {
					score += 100000
				}
				used[p] = true
			}
		}
		score += int(candidate.overflow * 1000)
		if score < bestScore {
			bestScore = score
			best = candidate.coords
		}
	}
	return best
}
