package planview

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
)

// kv is one label and value of a details list.
type kv struct{ Key, Value string }

// explainProperties heads the keys EXPLAIN reported, below the derived
// figures (gossms's "XML attributes").
const explainProperties = "EXPLAIN properties"

// closeButtonLabel is the Node Properties header's close action, the
// pane-local counterpart of Object Explorer's [x].
const closeButtonLabel = "[x]"

// paneHeader is a Properties or Summary caption row; action, when non-empty,
// is the right-aligned button label.
func paneHeader(rect core.Rect, title, action string) controls.HeaderBar {
	header := controls.HeaderBar{Left: title, LeftStyle: theme.StyleMenuBar(), ActionLabel: action}
	header.SetBounds(rect.X, rect.Y, rect.W, rect.H)
	return header
}

// drawPaneHeader paints a Properties or Summary caption row.
func drawPaneHeader(s tcell.Screen, rect core.Rect, title, action string) {
	header := paneHeader(rect, title, action)
	header.Draw(s)
}

// detailsHeader is the Node Properties caption row; its [x] action hides
// the pane. Draw and the mouse route share it, so the press lands on the
// button that was drawn.
func (p *operatorPage) detailsHeader() *controls.HeaderBar {
	header := paneHeader(p.detailsHeaderRect, "Node Properties", closeButtonLabel)
	header.OnAction = func() { p.view.setPropertiesShown(false) }
	return &header
}

func (v *PlanView) releaseDetailsMouse() {
	v.operators.details.CancelMouseDrag()
	if zone, held := v.operators.drag.Owner(); held && zone == pzDetails {
		v.operators.drag.Cancel()
	}
}

func (v *PlanView) currentDetails() []kv {
	return detailKVs(v.selectedNode(), v.currentStatement())
}

func (v *PlanView) rebuildDetails() {
	v.releaseDetailsMouse()
	var rows []propsheet.Row
	v.detailRows = nil
	for _, kv := range v.currentDetails() {
		if kv.Key == explainProperties && kv.Value == "" {
			rows = append(rows, propsheet.Section(explainProperties))
			v.detailRows = append(v.detailRows, nil)
		} else {
			row := propsheet.Static(kv.Key, kv.Value)
			rows = append(rows, row)
			v.detailRows = append(v.detailRows, row)
		}
	}
	v.operators.details = propsheet.NewForm(rows...)
	v.operators.details.SetAutoLabelWidth(true)
	v.operators.details.SetFrameRight(true)
	v.operators.details.SetPane(true)
	v.operators.layoutDetails()
}

func (v *PlanView) drawDetails(s tcell.Screen) {
	v.operators.details.Draw(s)
	v.operators.detailsHeader().Draw(s)
	v.operators.split.Draw(s)
}

// detailKVs builds n's ordered key/value pairs: what the node is, its share of
// the statement, the planner's estimate beside what it did, its own time and
// buffers, and its warnings — the figures explain derives — then, under the
// explainProperties heading, every key EXPLAIN reported. nil for no node.
func detailKVs(n *explain.Node, st *explain.Statement) []kv {
	if n == nil {
		return nil
	}
	var kvs []kv
	add := func(k, v string) { kvs = append(kvs, kv{k, v}) }

	add("Operation", n.DisplayOp())
	add("Node ID", strconv.Itoa(n.ID))
	if obj := nodeObject(n); obj != "" {
		add("Object", obj)
	}
	switch {
	case n.SubplanName != "":
		add("Subplan", n.SubplanName)
	case n.ParentRelationship != "":
		add("Parent Relationship", n.ParentRelationship)
	}
	if st != nil {
		add("Cost %", fmt.Sprintf("%.1f%%", n.Cost(st.TotalCost())*100))
		if share, ok := st.TimeShare(n); ok {
			add("Time %", fmt.Sprintf("%.1f%%", share*100))
		}
	}
	add("Cost", fmt.Sprintf("%.2f..%.2f (own %.2f)", n.StartupCost, n.TotalCost, n.OwnCost()))
	add("Estimated Rows", explain.FormatCount(int64(math.Round(n.PlanRows)))+" per loop")
	switch {
	case n.Analyzed && n.ActualLoops == 0:
		add("Actual Rows", "never executed")
	case n.Analyzed:
		add("Actual Rows", fmt.Sprintf("%s (%s per loop × %d loops)",
			explain.FormatCount(n.ActualRowsTotal()), formatRows(n.ActualRows), n.ActualLoops))
		if r, ok := n.EstimateRatio(); ok {
			add("Row Estimate", estimateText(r))
		}
	}
	if n.Timed() && n.Executed() {
		add("Own Time", explain.FormatDuration(n.ExclusiveTime))
		add("Total Time", explain.FormatDuration(n.InclusiveTime))
	}
	if n.Processes > 1 {
		add("Processes", fmt.Sprintf("%d", n.Processes))
	}
	if n.NodeType == "Gather" || n.NodeType == "Gather Merge" {
		w := fmt.Sprintf("%d planned", n.WorkersPlanned)
		if n.Analyzed {
			w += fmt.Sprintf(", %d launched", n.WorkersLaunched)
		}
		add("Workers", w)
	}
	if b := buffersText(n.ExclusiveBuffers); b != "" {
		add("Own Buffers", b)
	}
	add("Width", fmt.Sprintf("%d bytes", n.PlanWidth))
	if isParallel(n) {
		add("Parallel", "Yes")
	} else {
		add("Parallel", "No")
	}
	warn := "—"
	if len(n.Warnings) > 0 {
		warn = strings.Join(n.Warnings, "; ")
	}
	add("Warnings", warn)
	// Every key EXPLAIN reported, in document order, under its own heading:
	// the derived figures above restate some of them, but the raw keys are
	// what a user compares with psql's output.
	for i, p := range n.Properties {
		if i == 0 {
			add(explainProperties, "")
		}
		add(p.Key, explain.PropertyText(p.Value))
	}
	return kvs
}

// formatRows writes rows per loop, an average: whole when it is one (and
// always before 18, which rounds it), else two decimals as 18 writes it.
func formatRows(r float64) string {
	if r == math.Trunc(r) {
		return explain.FormatCount(int64(r))
	}
	return fmt.Sprintf("%.2f", r)
}

// estimateText says how far the row estimate was off: "exact", or "49×
// under" / "20× over" (EstimateRatio's sense).
func estimateText(r float64) string {
	switch {
	case r == 1:
		return "exact"
	case r > 1:
		return trimFactor(r) + "× under"
	default:
		return trimFactor(1/r) + "× over"
	}
}

// trimFactor writes a factor with one decimal below ten, whole above.
func trimFactor(f float64) string {
	if f < 10 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0")
	}
	return explain.FormatCount(int64(math.Round(f)))
}

// buffersText writes buffer counts as EXPLAIN's text does: "shared hit=3
// read=1, temp written=8", the positive counts only; "" for none.
func buffersText(b pgmo.PlanBuffers) string {
	var parts []string
	for _, g := range []struct {
		name   string
		counts [][2]any
	}{
		{"shared", [][2]any{{"hit", b.SharedHit}, {"read", b.SharedRead}, {"dirtied", b.SharedDirtied}, {"written", b.SharedWritten}}},
		{"local", [][2]any{{"hit", b.LocalHit}, {"read", b.LocalRead}, {"dirtied", b.LocalDirtied}, {"written", b.LocalWritten}}},
		{"temp", [][2]any{{"read", b.TempRead}, {"written", b.TempWritten}}},
	} {
		s := g.name
		for _, c := range g.counts {
			if v := c[1].(int64); v > 0 {
				s += fmt.Sprintf(" %s=%d", c[0], v)
			}
		}
		if s != g.name {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

// detailLines renders detailKVs as "Label : Value" lines, labels padded so the
// colons align, the explainProperties heading on a line of its own; the text
// Copy Node Details puts on the clipboard.
func detailLines(n *explain.Node, st *explain.Statement) []string {
	kvs := detailKVs(n, st)
	width := 0
	for _, kv := range kvs {
		if kv.Key != explainProperties {
			width = max(width, core.DisplayWidth(kv.Key))
		}
	}
	var lines []string
	for _, kv := range kvs {
		if kv.Key == explainProperties && kv.Value == "" {
			lines = append(lines, explainProperties)
		} else {
			lines = append(lines, core.PadRight(kv.Key, width)+" : "+kv.Value)
		}
	}
	return lines
}

// formatDetailsText renders detailLines as Copy-ready plain text.
func formatDetailsText(n *explain.Node, st *explain.Statement) string {
	return strings.Join(detailLines(n, st), "\n")
}
