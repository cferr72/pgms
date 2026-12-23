package topoview

import (
	"container/heap"

	"github.com/radix29/tuikit/core"
)

type routeState struct {
	p         Point
	direction int
}
type searchEntry struct {
	state                    routeState
	cost, priority, sequence int
}
type searchQueue []searchEntry

func (q searchQueue) Len() int { return len(q) }
func (q searchQueue) Less(i, j int) bool {
	if q[i].priority != q[j].priority {
		return q[i].priority < q[j].priority
	}
	return q[i].sequence < q[j].sequence
}
func (q searchQueue) Swap(i, j int)   { q[i], q[j] = q[j], q[i] }
func (q *searchQueue) Push(value any) { *q = append(*q, value.(searchEntry)) }
func (q *searchQueue) Pop() any {
	old := *q
	value := old[len(old)-1]
	*q = old[:len(old)-1]
	return value
}

// Search only when a direct orthogonal route intersects a card or another
// relationship. The expansion bound keeps pathological graphs responsive.
func obstacleRoute(a, b core.Rect, blocked, used map[Point]bool, budget *int) []Point {
	directions := []Point{{1, 0}, {0, 1}, {-1, 0}, {0, -1}}
	directionIndex := func(p Point) int {
		for i, d := range directions {
			if d == p {
				return i
			}
		}
		return 0
	}
	goals := map[Point]int{}
	for _, port := range ports(b) {
		goals[port.p] = directionIndex(Point{-port.direction.X, -port.direction.Y})
	}
	heuristic := func(p Point) int {
		nearest := int(^uint(0) >> 1)
		for goal := range goals {
			nearest = min(nearest, abs(goal.X-p.X)+abs(goal.Y-p.Y))
		}
		return nearest
	}
	queue := &searchQueue{}
	cost := map[routeState]int{}
	previous := map[routeState]routeState{}
	sequence := 0
	for _, port := range ports(a) {
		if blocked[port.p] || port.p.X < 0 || port.p.Y < 0 {
			continue
		}
		state := routeState{port.p, directionIndex(port.direction)}
		cost[state] = 0
		heap.Push(queue, searchEntry{state, 0, heuristic(port.p), sequence})
		sequence++
	}
	right, bottom := max(a.Right(), b.Right())+24, max(a.Bottom(), b.Bottom())+12
	for tries := 0; queue.Len() > 0 && tries < 4000 && *budget > 0; tries++ {
		*budget--
		entry := heap.Pop(queue).(searchEntry)
		state := entry.state
		if cost[state] != entry.cost {
			continue
		}
		if direction, ok := goals[state.p]; ok && state.direction == direction {
			path := []Point{state.p}
			for {
				prior, ok := previous[state]
				if !ok {
					break
				}
				state = prior
				path = append(path, state.p)
			}
			for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
				path[i], path[j] = path[j], path[i]
			}
			if len(path) > 1 {
				return compactPath(path)
			}
		}
		for i, d := range directions {
			if _, ok := previous[state]; !ok && i != state.direction {
				continue
			}
			p := Point{state.p.X + d.X, state.p.Y + d.Y}
			if p.X < 0 || p.Y < 0 || p.X > right || p.Y > bottom || blocked[p] {
				continue
			}
			next := routeState{p, i}
			total := entry.cost + 1
			if i != state.direction {
				total += 6
			}
			if used[p] {
				total += 30
			}
			if best, ok := cost[next]; ok && best <= total {
				continue
			}
			cost[next] = total
			previous[next] = state
			heap.Push(queue, searchEntry{next, total, total + heuristic(p), sequence})
			sequence++
		}
	}
	return nil
}
