package topoview

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/radix29/tuikit/core"
)

func TestLayersReduceCrossings(t *testing.T) {
	layout := &Layout{}
	for i, id := range []string{"a", "b", "c", "x", "y", "z"} {
		x, y := 0, i*7
		if i >= 3 {
			x = 70
			y = (i - 3) * 7
		}
		layout.Cards = append(layout.Cards, Card{ID: id, Rect: core.Rect{X: x, Y: y, W: 20, H: 5}})
	}
	for _, link := range []Link{{From: "a", To: "z"}, {From: "b", To: "y"}, {From: "c", To: "x"}} {
		layout.Edges = append(layout.Edges, Edge{Link: link})
	}
	before := crossings(layout)
	reduceCrossings(layout)
	if after := crossings(layout); before != 3 || after != 0 {
		t.Fatalf("crossing count before=%d after=%d, want 3 then 0", before, after)
	}
}

func crossings(layout *Layout) int {
	byID := map[string]core.Rect{}
	for _, card := range layout.Cards {
		byID[card.ID] = card.Rect
	}
	n := 0
	for i, a := range layout.Edges {
		for _, b := range layout.Edges[i+1:] {
			aFrom, aTo, bFrom, bTo := byID[a.Link.From], byID[a.Link.To], byID[b.Link.From], byID[b.Link.To]
			if aFrom.X == bFrom.X && aTo.X == bTo.X && (aFrom.Y-bFrom.Y)*(aTo.Y-bTo.Y) < 0 {
				n++
			}
		}
	}
	return n
}

// denseRequest links each of n cards to the eight after it.
func denseRequest(n int) Request {
	r := Request{View: Logical, Orientation: Auto, CardW: 30, CardH: 7, CanvasW: 158, CanvasH: 44}
	for i := range n {
		r.Cards = append(r.Cards, fmt.Sprintf("n%04d", i))
	}
	for i := 1; i < n; i++ {
		for k := 1; k <= 8; k++ {
			r.Links = append(r.Links, Link{From: r.Cards[i], To: r.Cards[(i+k)%n], Badge: "~ LOGICAL"})
		}
	}
	return r
}

// A simplified route still runs from its source to its target, and around the
// cards.
func TestDenseRoutesStayClearAndAttached(t *testing.T) {
	r := denseRequest(50)
	l := Build(r)
	if !l.Simplified || len(l.Edges) != len(r.Links) {
		t.Fatalf("simplified %v, %d edges of %d links", l.Simplified, len(l.Edges), len(r.Links))
	}
	adjacent := func(point Point, rect core.Rect) bool {
		for _, port := range ports(rect) {
			if point == port.p {
				return true
			}
		}
		return false
	}
	drawn := 0
	for i, edge := range l.Edges {
		if edge.Link != r.Links[i] {
			t.Fatalf("edge %d is link %v, want %v", i, edge.Link, r.Links[i])
		}
		if len(edge.Path) < 2 {
			continue
		}
		drawn++
		if !segmentsClear(edge.Path, l.Cards) {
			t.Fatalf("route crosses a card: %v", edge.Link)
		}
		if !adjacent(edge.Path[0], edge.From) || !adjacent(edge.Path[len(edge.Path)-1], edge.To) {
			t.Fatalf("reversed or detached route: %v", edge.Link)
		}
	}
	if drawn == 0 {
		t.Fatal("no route drawn")
	}
	if !reflect.DeepEqual(l, Build(r)) {
		t.Fatal("the same request gave another layout")
	}
}

// Two requests Equal calls the same must have the same layout, and one that
// changes the layout must not be called the same.
func TestRequestEqualMatchesTheLayout(t *testing.T) {
	changes := map[string]func(*Request){
		"canvas":      func(r *Request) { r.CanvasW, r.CanvasH = 40, 200 },
		"orientation": func(r *Request) { r.Orientation = Horizontal },
		"selected":    func(r *Request) { r.Selected = "c" },
		"card":        func(r *Request) { r.CardH++ },
		"cards":       func(r *Request) { r.Cards = append(r.Cards[:4:4], "f") },
		"links":       func(r *Request) { r.Links = r.Links[:2] },
		"badge":       func(r *Request) { r.Links = append([]Link{{"a", "b", true, "~ SYNC"}}, r.Links[1:]...) },
	}
	same := map[View][]string{
		Overview: {"canvas", "orientation", "selected"},
		Physical: {"selected"},
		Logical:  {"orientation", "selected"},
		Focus:    {"canvas", "orientation"},
	}
	for view, unused := range same {
		r := Request{View: view, Orientation: Auto, Selected: "a", CardW: 30, CardH: 7, CanvasW: 158, CanvasH: 44,
			Cards: []string{"a", "b", "c", "d", "e"},
			Links: []Link{{"a", "b", true, "~ ASYNC"}, {"a", "c", true, "~ ASYNC"}, {"c", "d", true, "~ ASYNC"}, {"d", "e", true, "~ ASYNC"}}}
		if !r.Equal(r) {
			t.Fatalf("%s: not equal to itself", view)
		}
		for name, change := range changes {
			o := r
			change(&o)
			want := false
			for _, u := range unused {
				want = want || u == name
			}
			if got := r.Equal(o); got != want {
				t.Errorf("%s: Equal after a change of %s = %v, want %v", view, name, got, want)
			}
			if want && !reflect.DeepEqual(Build(r), Build(o)) {
				t.Errorf("%s: %s changed the layout of an equal request", view, name)
			}
		}
	}
}
