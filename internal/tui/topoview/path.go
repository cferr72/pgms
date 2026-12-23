package topoview

// PathCells visits the cells of a route, counting a shared bend once.
func PathCells(path []Point, visit func(Point)) {
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		for x := min(a.X, b.X); x <= max(a.X, b.X); x++ {
			for y := min(a.Y, b.Y); y <= max(a.Y, b.Y); y++ {
				p := Point{x, y}
				if i > 1 && p == a {
					continue
				}
				visit(p)
			}
		}
	}
}

func pointCells(path []Point) map[Point]bool {
	cells := map[Point]bool{}
	PathCells(path, func(p Point) { cells[p] = true })
	return cells
}

func compactPath(path []Point) []Point {
	out := []Point{}
	for _, p := range path {
		n := len(out)
		if n > 0 && out[n-1] == p {
			continue
		}
		if n > 1 && (out[n-2].X == out[n-1].X && out[n-1].X == p.X || out[n-2].Y == out[n-1].Y && out[n-1].Y == p.Y) {
			out = out[:n-1]
		}
		out = append(out, p)
	}
	return out
}

// pathClear accepts the origin border cell of a physical tree route.
func pathClear(path []Point, blocked map[Point]bool, allowOrigin bool) bool {
	if len(path) < 2 {
		return false
	}
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		if a.X != b.X && a.Y != b.Y {
			return false
		}
		for x := min(a.X, b.X); x <= max(a.X, b.X); x++ {
			for y := min(a.Y, b.Y); y <= max(a.Y, b.Y); y++ {
				p := Point{x, y}
				if allowOrigin && i == 1 && p == path[0] {
					continue
				}
				if blocked[p] || x < 0 || y < 0 {
					return false
				}
			}
		}
	}
	return true
}
