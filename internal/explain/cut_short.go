package explain

import "strings"

// cut_short.go tells a node that returned fewer rows than estimated because
// nothing asked it for more from one the planner overestimated
// (Node.EstimateRatio). EXPLAIN does not say which: it is read off the nodes
// above.

// cutByLimit reports a Limit above the node got its rows before the node's
// ended: no node between has read all its input first (a Sort's input costs
// its full price, unspent 0), and the Limit returned the rows it planned. One
// that came up short read its input to the end.
func (n *Node) cutByLimit() bool {
	for c := n; c.unspent > 0 && c.Parent != nil && !c.IsSubplan(); c = c.Parent {
		if p := c.Parent; p.NodeType == "Limit" {
			return p.ActualRows >= p.PlanRows
		}
	}
	return false
}

// cutShort reports a node above, other than a Limit, may have stopped reading
// the node, with none between that reads all its input first.
func (n *Node) cutShort() bool {
	for c := n; c.Parent != nil; c = c.Parent {
		if c.stoppedByParent() {
			return true
		}
		if c.IsSubplan() || !c.streamed() {
			return false
		}
	}
	return false
}

// stoppedByParent reports the node's parent may have stopped reading it.
func (n *Node) stoppedByParent() bool {
	p := n.Parent
	if n.IsSubplan() {
		return n.stoppedByExpression()
	}
	outer := n.ParentRelationship == "Outer"
	switch p.NodeType {
	case "Merge Join":
		// It ends with the input that ends first, unless it must return every
		// row of the other. Which one that was EXPLAIN does not say, so a
		// short input has no verdict on either side.
		switch p.JoinType {
		case "Full":
			return false
		case "Left", "Anti":
			return !outer
		case "Right", "Right Anti":
			return outer
		}
		return true
	case "Hash Join":
		// With nothing in the hash table no outer row can join: at most the
		// first was read.
		if !outer || p.JoinType == "Left" || p.JoinType == "Full" || p.JoinType == "Anti" {
			return false
		}
		for _, c := range p.Children {
			if c.ParentRelationship == "Inner" {
				return c.Executed() && c.ActualRowsTotal() == 0
			}
		}
	case "Nested Loop":
		// The inner side is left at an outer row's first match, where one is
		// enough. Without a match it was read to its end.
		if outer {
			return false
		}
		unique, _ := p.Properties.Get("Inner Unique")
		switch {
		case p.JoinType == "Anti":
			for _, c := range p.Children {
				if c.ParentRelationship == "Outer" {
					return c.ActualRowsTotal() > p.ActualRowsTotal()
				}
			}
		case p.JoinType == "Semi", unique == true:
			return p.ActualRows > 0
		}
	}
	return false
}

// stoppedByExpression reports the expression that calls the node, a SubPlan
// or an InitPlan, may have stopped at its first row, as EXISTS does. Only 17
// and later write EXISTS, and an InitPlan's never is, so any that returned at
// most a row counts; a CTE and a hashed SubPlan are read to the end.
func (n *Node) stoppedByExpression() bool {
	if n.ActualRows > 1 || strings.HasPrefix(n.SubplanName, "CTE ") {
		return false
	}
	for _, kv := range n.Parent.Properties {
		if mentions(kv.Value, func(s string) bool { return strings.Contains(s, "(hashed "+n.SubplanName+")") }) {
			return false
		}
	}
	// Before 18 a mean below a half reads 0: rows in some loops, or in none.
	return n.ActualRows > 0 || n.ActualLoops > 1 && !n.fractionalRows()
}

// fractionalRows reports the server wrote the rows per loop with decimals, as
// 18 and later do.
func (n *Node) fractionalRows() bool {
	v, _ := n.Properties.Get("Actual Rows")
	return strings.Contains(valueText(v), ".")
}

// streamed reports the node's parent hands its rows on as it reads them, so
// that a node stopping the parent stops the node too. Not so an input read
// whole before the first row leaves (a Sort's, a Hash's), nor a Nested Loop's
// inner side run many times, whose mean only the last run could lower.
func (n *Node) streamed() bool {
	p := n.Parent
	switch p.NodeType {
	case "Limit", "Materialize", "Subquery Scan", "Result", "ProjectSet", "Append", "Merge Append",
		"Gather", "Gather Merge", "Unique", "Group", "LockRows", "Incremental Sort", "Merge Join":
		return true
	case "Aggregate":
		return p.Strategy == "Sorted"
	case "Hash Join":
		return n.ParentRelationship == "Outer"
	case "Nested Loop":
		return n.ParentRelationship == "Outer" || n.ActualLoops <= 1
	}
	return false
}
