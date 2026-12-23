package topoview

import (
	"sort"

	"github.com/radix29/tuikit/core"
)

const (
	layerGap  = 24
	branchGap = 6
)

// placeLayers assigns the cards to Sugiyama-style layers.
// Strongly connected components are collapsed before assigning longest-path
// ranks, so cycles cannot make layer assignment recurse forever.
// reduceCrossings then orders nodes within each layer to reduce crossings.
func placeLayers(layout *Layout) {
	components := make(map[string]int)
	nodes := make(map[string]int)
	for i, card := range layout.Cards {
		nodes[card.ID] = i
	}
	if len(nodes) == 0 {
		return
	}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	adj := make(map[string][]string, len(nodes))
	for _, edge := range layout.Edges {
		adj[edge.Link.From] = append(adj[edge.Link.From], edge.Link.To)
	}
	for id := range adj {
		sort.Strings(adj[id])
	}

	index, low := map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	componentNames := make([]string, 0, len(nodes))
	next := 1
	var visit func(string)
	visit = func(id string) {
		index[id], low[id] = next, next
		next++
		stack = append(stack, id)
		onStack[id] = true
		for _, to := range adj[id] {
			if index[to] == 0 {
				visit(to)
				low[id] = min(low[id], low[to])
			} else if onStack[to] {
				low[id] = min(low[id], index[to])
			}
		}
		if low[id] != index[id] {
			return
		}
		component := len(componentNames)
		name := ""
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[last] = false
			components[last] = component
			if name == "" || last < name {
				name = last
			}
			if last == id {
				break
			}
		}
		componentNames = append(componentNames, name)
	}
	for _, id := range ids {
		if index[id] == 0 {
			visit(id)
		}
	}

	count := len(componentNames)
	dag := make([]map[int]bool, count)
	indegree := make([]int, count)
	for i := range dag {
		dag[i] = map[int]bool{}
	}
	for _, edge := range layout.Edges {
		a, b := components[edge.Link.From], components[edge.Link.To]
		if a != b && !dag[a][b] {
			dag[a][b] = true
			indegree[b]++
		}
	}
	queue := make([]int, 0, count)
	for i, degree := range indegree {
		if degree == 0 {
			queue = append(queue, i)
		}
	}
	lessComponent := func(a, b int) bool { return componentNames[a] < componentNames[b] }
	var componentLayer = make([]int, count)
	order := make([]int, 0, count)
	for len(queue) > 0 {
		sort.Slice(queue, func(i, j int) bool { return lessComponent(queue[i], queue[j]) })
		component := queue[0]
		queue = queue[1:]
		order = append(order, component)
		for nextComponent := range dag[component] {
			componentLayer[nextComponent] = max(componentLayer[nextComponent], componentLayer[component]+1)
			indegree[nextComponent]--
			if indegree[nextComponent] == 0 {
				queue = append(queue, nextComponent)
			}
		}
	}
	if len(order) != count {
		return
	}

	type laneGroup struct{ from, to int }
	laneCounts := map[laneGroup]int{}
	maxBadge := 0
	for _, edge := range layout.Edges {
		a, b := components[edge.Link.From], components[edge.Link.To]
		laneCounts[laneGroup{componentLayer[a], componentLayer[b]}]++
		maxBadge = max(maxBadge, core.DisplayWidth(edge.Link.Badge))
	}
	maxLanes := 1
	for _, n := range laneCounts {
		maxLanes = max(maxLanes, n)
	}
	gap := max(layerGap, maxBadge+5+2*maxLanes)
	width := layout.Cards[0].Rect.W
	for _, id := range ids {
		layout.Cards[nodes[id]].Rect.X = componentLayer[components[id]] * (width + gap)
	}
	// Keep SCC members ordered by their previous vertical positions. The
	// crossing sweeps below may reorder components' members only where links
	// between layers provide useful evidence.
	columns := map[int][]int{}
	for i, card := range layout.Cards {
		columns[card.Rect.X] = append(columns[card.Rect.X], i)
	}
	for _, indexes := range columns {
		sort.SliceStable(indexes, func(i, j int) bool {
			a, b := layout.Cards[indexes[i]], layout.Cards[indexes[j]]
			if a.Rect.Y != b.Rect.Y {
				return a.Rect.Y < b.Rect.Y
			}
			return a.ID < b.ID
		})
		bottom := 0
		for _, i := range indexes {
			layout.Cards[i].Rect.Y = bottom
			bottom += layout.Cards[i].Rect.H + branchGap
		}
	}
	reduceCrossings(layout)
}

// reduceCrossings reorders the cards of each column, in sweeps both ways, by
// the mean height of the cards they link to.
func reduceCrossings(layout *Layout) {
	if len(layout.Cards) < 5 || len(layout.Edges) < 2 {
		return
	}
	byNode := make(map[string]int, len(layout.Cards))
	columns := make(map[int][]int)
	for i, card := range layout.Cards {
		columns[card.Rect.X] = append(columns[card.Rect.X], i)
		byNode[card.ID] = i
	}
	var xs []int
	for x := range columns {
		xs = append(xs, x)
		sort.SliceStable(columns[x], func(i, j int) bool {
			a, b := layout.Cards[columns[x][i]], layout.Cards[columns[x][j]]
			if a.Rect.Y != b.Rect.Y {
				return a.Rect.Y < b.Rect.Y
			}
			return a.ID < b.ID
		})
	}
	sort.Ints(xs)
	neighbors := make(map[int][]int, len(layout.Cards))
	for _, edge := range layout.Edges {
		a, b := byNode[edge.Link.From], byNode[edge.Link.To]
		if layout.Cards[a].Rect.X != layout.Cards[b].Rect.X {
			neighbors[a] = append(neighbors[a], b)
			neighbors[b] = append(neighbors[b], a)
		}
	}
	for pass := 0; pass < 4; pass++ {
		for sweep := 0; sweep < 2; sweep++ {
			for step := 1; step < len(xs); step++ {
				column := step
				if sweep == 1 {
					column = len(xs) - 1 - step
				}
				x := xs[column]
				sort.SliceStable(columns[x], func(i, j int) bool {
					a, b := columns[x][i], columns[x][j]
					score := func(node int) float64 {
						var sum float64
						n := 0
						for _, other := range neighbors[node] {
							if (sweep == 0 && layout.Cards[other].Rect.X < x) || (sweep == 1 && layout.Cards[other].Rect.X > x) {
								sum += float64(layout.Cards[other].Rect.Y + layout.Cards[other].Rect.H/2)
								n++
							}
						}
						if n == 0 {
							return float64(layout.Cards[node].Rect.Y + layout.Cards[node].Rect.H/2)
						}
						return sum / float64(n)
					}
					sa, sb := score(a), score(b)
					if sa != sb {
						return sa < sb
					}
					return layout.Cards[a].ID < layout.Cards[b].ID
				})
				bottom := 0
				for _, index := range columns[x] {
					layout.Cards[index].Rect.Y = bottom
					bottom += layout.Cards[index].Rect.H + branchGap
				}
			}
		}
	}
}
