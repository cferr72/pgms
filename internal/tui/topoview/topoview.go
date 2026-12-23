// Package topoview places the cards of the Replication Topology graph and
// routes the links between them. It works on rectangles in canvas cells: the
// caller sizes the cards, and draws the Layout that Build returns. It knows
// nothing of PostgreSQL, the screen or pgms' App.
package topoview

import (
	"slices"

	"github.com/radix29/tuikit/core"
)

// View is a way of looking at the graph; it decides how cards are placed.
type View string

const (
	Overview View = "overview" // the physical groups and the links between them
	Physical View = "physical" // trees of physical replication
	Logical  View = "logical"  // the servers logical replication links
	Focus    View = "focus"    // the selected card between its neighbours
)

// Orientation is the direction the Physical trees grow in.
type Orientation string

const (
	Auto       Orientation = "auto" // whichever overflows the canvas less
	Vertical   Orientation = "vertical"
	Horizontal Orientation = "horizontal"
)

// Point is a cell of the canvas.
type Point struct{ X, Y int }

// Link is a directed link between two cards.
type Link struct {
	From, To string // card IDs
	Physical bool
	// Badge is the link's label, ASCII; the "~ " of an inferred one counts for
	// the room between cards and is not drawn.
	Badge string
}

// Card is a placed card.
type Card struct {
	ID   string
	Rect core.Rect
}

// Edge is a routed link. A link no route could be found for has no Path, and
// one with no room for its badge no BadgeText.
type Edge struct {
	Link      Link
	From, To  core.Rect
	Path      []Point // corners, source to target
	Badge     Point
	BadgeText string
}

// Layout is a graph placed and routed; Cards and Edges keep the request's
// order.
type Layout struct {
	Cards []Card
	Edges []Edge
	// Simplified is set when detailed routing went over its budget.
	Simplified bool
	// Orientation is the one used, never Auto; Physical only.
	Orientation Orientation
	W, H        int
}

// Request is what to lay out.
type Request struct {
	View        View
	Orientation Orientation
	Selected    string // Focus's card
	Cards       []string
	Links       []Link // between Cards only
	// CardW and CardH size every card, CanvasW and CanvasH the visible part of
	// the canvas.
	CardW, CardH, CanvasW, CanvasH int
}

// Equal reports whether o asks for the layout r does, so that r's can be used
// again: a field the view does not look at does not count.
func (r Request) Equal(o Request) bool {
	if r.View != o.View || r.CardW != o.CardW || r.CardH != o.CardH ||
		!slices.Equal(r.Cards, o.Cards) || !slices.Equal(r.Links, o.Links) {
		return false
	}
	switch r.View {
	case Overview:
		return true
	case Focus:
		return r.Selected == o.Selected
	case Physical:
		if r.Orientation != o.Orientation {
			return false
		}
	}
	return r.CanvasW == o.CanvasW && r.CanvasH == o.CanvasH
}

// Build places the cards and routes the links.
func Build(r Request) *Layout {
	layout := &Layout{}
	w, h := r.CardW, r.CardH
	vertical := r.Orientation != Horizontal
	var coords map[string]Point
	if r.View == Physical {
		coords = placeTree(r.Cards, r.Links, w, h, r.CanvasW, r.CanvasH, vertical)
		if r.Orientation == Auto {
			other := placeTree(r.Cards, r.Links, w, h, r.CanvasW, r.CanvasH, false)
			aw, ah := extent(coords, w, h)
			bw, bh := extent(other, w, h)
			a, b := overflow(aw, ah, r.CanvasW, r.CanvasH), overflow(bw, bh, r.CanvasW, r.CanvasH)
			if b < a || b == a && bw*bh < aw*ah {
				coords = other
				vertical = false
			}
		}
		layout.Orientation = Vertical
		if !vertical {
			layout.Orientation = Horizontal
		}
	} else {
		coords = placeCards(r.Cards, r.Links, w, h, r.CanvasW, r.CanvasH, r.View, r.Selected)
	}
	byID := make(map[string]core.Rect, len(r.Cards))
	for _, id := range r.Cards {
		p := coords[id]
		byID[id] = core.Rect{X: p.X, Y: p.Y, W: w, H: h}
		layout.Cards = append(layout.Cards, Card{ID: id, Rect: byID[id]})
	}
	for _, link := range r.Links {
		layout.Edges = append(layout.Edges, Edge{Link: link, From: byID[link.From], To: byID[link.To]})
	}
	routeEdges(layout, r.View == Physical, vertical)
	layout.W, layout.H = extent(coords, w, h)
	for _, edge := range layout.Edges {
		for _, p := range edge.Path {
			layout.W = max(layout.W, p.X+1)
			layout.H = max(layout.H, p.Y+1)
		}
		layout.W = max(layout.W, edge.Badge.X+core.DisplayWidth(edge.BadgeText))
	}
	return layout
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func overlap(a, b core.Rect) bool {
	return a.X < b.Right() && b.X < a.Right() && a.Y < b.Bottom() && b.Y < a.Bottom()
}
