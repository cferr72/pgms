package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/scripting"
)

// explorer_dependencies.go is the Used by folder (gossms's
// explorer_dependencies.go and detail_browser_dependencies.go at 97294eb):
// the objects that depend on one, each a read-only reference whose Details is
// its definition. gossms has it on tables, views, procedures and functions;
// here a materialized view, foreign table, aggregate, sequence, type, domain
// and foreign server have it too. Not a schema, an extension or a foreign
// data wrapper, whose dependents are the contents the tree already lists. In
// Details the folder is a tab where the object's folders are tabs, else a
// folder row of its record.
//
// PostgreSQL records what a view, a constraint, a default, a trigger or a
// BEGIN ATOMIC function names, not what the text of a PL/pgSQL or
// string-bodied SQL function reads. So the list is never proof that nothing
// uses the object: an empty one is a note saying so, and the grid's status
// line says it under any other.

// usedByGap is what the list leaves out, on the status line of its grid.
const usedByGap = "PL/pgSQL and string-bodied SQL functions are not tracked"

// The notes standing for an empty list. PostgreSQL pins the objects initdb
// creates and records no dependency on them at all.
const (
	usedByNone    = "None recorded (" + usedByGap + ")"
	usedByBuiltin = "Not recorded for a built-in object"
)

// firstNormalObjectID is PostgreSQL's FirstNormalObjectId: a lower OID is
// one of initdb's.
const firstNormalObjectID = 16384

// loadUsedByFolder is the one folder of an object that has only Used by. It
// carries a routine's argument types: overloads share the name.
func loadUsedByFolder(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
	d := node.data
	f := l.folder(NodeUsedBy, d.DBName)
	f.data.Schema, f.data.Name, f.data.Relation = d.Schema, d.Name, d.Type
	f.data.Args, f.data.ArgTypes = d.Args, d.ArgTypes
	f.data.Owner, f.data.System = d.Owner, d.System
	return []*explorerNode{f}, nil
}

// usedByAddress is the catalog address of the object a Used by folder
// belongs to, read by name: the tree's nodes carry no OID.
func usedByAddress(l loaderCtx, folder *explorerNode) (pgmo.ObjectAddress, error) {
	d := folder.data
	k := routineKey{sc: l.sc, dbName: d.DBName, schema: d.Schema, name: d.Name, args: d.Args}
	var obj any
	var err error
	switch d.Relation {
	case NodeFunction:
		obj, err = asAny(findFunction(l.ctx, k))
	case NodeProcedure:
		obj, err = asAny(findProcedure(l.ctx, k))
	case NodeAggregate:
		obj, err = asAny(findAggregate(l.ctx, k))
	case NodeSequence:
		obj, err = asAny(l.database(d.DBName).SequenceByName(l.ctx, d.Schema, d.Name))
	case NodeDataType:
		obj, err = asAny(l.database(d.DBName).TypeByName(l.ctx, d.Schema, d.Name))
	case NodeDomain:
		obj, err = asAny(l.database(d.DBName).DomainByName(l.ctx, d.Schema, d.Name))
	case NodeForeignServer:
		obj, err = asAny(l.database(d.DBName).ForeignServerByName(l.ctx, d.Name))
	default:
		obj, err = relationOf(l, folder)
	}
	if err != nil {
		return pgmo.ObjectAddress{}, err
	}
	a, ok := obj.(interface{ Address() pgmo.ObjectAddress })
	if !ok {
		return pgmo.ObjectAddress{}, fmt.Errorf("a %s has no address", nodeTypeName(d.Relation))
	}
	return a.Address(), nil
}

// loadUsedByChildren lists what depends on the folder's object, one node per
// object however many edges it has, or the note standing for none.
func loadUsedByChildren(l loaderCtx, folder *explorerNode) ([]*explorerNode, error) {
	addr, err := usedByAddress(l, folder)
	if err != nil {
		return nil, err
	}
	deps, err := l.database(folder.data.DBName).Dependents(l.ctx, addr)
	if err != nil {
		return nil, err
	}
	if len(deps) == 0 {
		note := usedByNone
		if addr.OID < firstNormalObjectID {
			note = usedByBuiltin
		}
		return []*explorerNode{{label: note, data: nodeData{Type: NodeError}}}, nil
	}
	var out []*explorerNode
	parts := map[pgmo.ObjectAddress][]string{}
	nodes := map[pgmo.ObjectAddress]*explorerNode{}
	for _, dep := range deps {
		a := dep.Address()
		if nodes[a] == nil {
			nodes[a] = l.usedByNode(folder.data.DBName, dep)
			out = append(out, nodes[a])
		}
		if p := dependencyPart(dep); p != "" && !slices.Contains(parts[a], p) {
			parts[a] = append(parts[a], p)
		}
	}
	for a, n := range nodes {
		n.detail = &nodeDetail{cells: []string{n.label, dependencyTypeName(n.data.DependencyType), strings.Join(parts[a], ", ")}}
	}
	return out, nil
}

// reloadUsedBy reads sc's Used by lists again after a write pgMS made: a
// create, drop, rename or edit of any object can change any of them, and
// which is not known here. A collapsed folder reads on its next expand, a
// list or definition only cached in Details on its next showing.
func (oe *ObjectExplorer) reloadUsedBy(sc *dbconn.ServerConn) {
	oe.app.detailBrowser.batchInvalidations(oe.app, func() {
		oe.app.detailBrowser.InvalidateWhere(oe.app, func(n *explorerNode) bool {
			return (n.data.Type == NodeUsedBy || n.data.Type == NodeUsedByObject) && resolveConn(n) == sc
		})
		var hits []*explorerNode
		var walk func(*explorerNode)
		walk = func(n *explorerNode) {
			if n.data.Type == NodeUsedBy {
				if n.Loaded || n.Expanded {
					hits = append(hits, n)
				}
				return
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		for _, r := range oe.tree.Roots() {
			if r.data.conn == sc {
				walk(r)
			}
		}
		for _, n := range hits {
			oe.Reload(n)
		}
	})
}

// usedByNode is the reference to dep's object: labelled as its own node
// would be, or by pgmo's identity when it has no name of its own (a
// publication's entry) or its name does not tell it apart: an operator goes by
// its operand types too, a class or family by its access method.
func (l loaderCtx) usedByNode(dbName string, dep pgmo.Dependency) *explorerNode {
	switch dep.Catalog {
	case "pg_operator", "pg_opclass", "pg_opfamily":
		dep.Schema, dep.Name = "", ""
	}
	label := dep.Name
	switch {
	case dep.Name == "":
		label = dep.Identity
	case dep.Schema != "":
		label = dep.Schema + "." + dep.Name
	}
	args := strings.Join(dep.ArgumentTypeNames, ", ")
	switch {
	case dep.ArgumentTypes != nil:
		label += "(" + args + ")"
	case dep.Name == "":
		args = dep.Identity // tells it apart in nodeKey
	}
	n := l.node(label, NodeUsedByObject, dep.Schema, dep.Name, dbName)
	n.data.Args, n.data.ArgTypes, n.data.DependencyType = args, dep.ArgumentTypes, dep.Type
	return n
}

// dependencyPart names the piece of the dependent holding the reference: a
// foreign key, a trigger, a column's default. "" for the whole object, and
// for a view's _RETURN rule, which is its query.
func dependencyPart(dep pgmo.Dependency) string {
	if dep.Part == "" {
		return ""
	}
	if t := dependencyNodeType(dep.Type); dep.PartType == "rule" && (t == NodeView || t == NodeMaterializedView) {
		return ""
	}
	part := strings.TrimSuffix(dep.Part, " on "+dep.Identity)
	return dep.PartType + " " + strings.TrimPrefix(part, dep.Identity+".")
}

// dependencyNodeTypes maps pg_identify_object's type names to the node
// types whose icon, name and definition a reference takes. A domain reads as
// a type there.
var dependencyNodeTypes = map[string]NodeType{
	"table":                NodeTable,
	"view":                 NodeView,
	"materialized view":    NodeMaterializedView,
	"foreign table":        NodeForeignTable,
	"function":             NodeFunction,
	"procedure":            NodeProcedure,
	"aggregate":            NodeAggregate,
	"sequence":             NodeSequence,
	"type":                 NodeDataType,
	"statistics object":    NodeStatistic,
	"event trigger":        NodeEventTrigger,
	"foreign-data wrapper": NodeForeignDataWrapper,
}

// dependencyNodeType is the node type of a reference's object, or
// NodeUsedByObject for a kind the tree has no node of (an operator, a cast).
func dependencyNodeType(typ string) NodeType {
	if t, ok := dependencyNodeTypes[typ]; ok {
		return t
	}
	return NodeUsedByObject
}

// dependencyTypeName is a reference's Type cell.
func dependencyTypeName(typ string) string {
	if t := dependencyNodeType(typ); t != NodeUsedByObject {
		return nodeTypeName(t)
	}
	if typ == "" {
		return ""
	}
	return strings.ToUpper(typ[:1]) + typ[1:]
}

// usedByDefinitionText is a reference's definition: what the object's own
// Details shows where that is a definition, else its CREATE script (a
// table's, with the foreign key or trigger that refers here), else a SQL
// comment saying there is none. Called off the UI goroutine with a snapshot.
func usedByDefinitionText(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode) (string, error) {
	d := node.data
	d.Type = dependencyNodeType(d.DependencyType)
	object := &explorerNode{label: node.label, data: d}
	switch d.Type {
	case NodeView, NodeMaterializedView:
		return viewDefinitionText(ctx, sc, object)
	case NodeFunction, NodeProcedure, NodeEventTrigger:
		return moduleDefinitionText(ctx, sc, object)
	}
	f, ok := scriptFamilies[d.Type]
	if !ok {
		return "-- No definition to show for this " + cmp.Or(d.DependencyType, "object") + ".", nil
	}
	text, err := scripting.Script(ctx, sc.Server, f.family, scripting.Create, scriptTarget(d))
	if d.Type == NodeDataType && errors.Is(err, pgmo.ErrNotFound) {
		text, err = scripting.Script(ctx, sc.Server, scripting.Domain, scripting.Create, scriptTarget(d))
	}
	if err != nil {
		return definitionErrorText(err), err
	}
	return strings.TrimSpace(text), nil
}
