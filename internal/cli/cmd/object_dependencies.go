package cmd

import (
	"context"
	"fmt"
	"strconv"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// object dependencies' options.
const (
	optDirection = "direction"
	optDepth     = "depth"
)

// The directions object dependencies follows, --direction's enum.
const (
	dirUses   = "uses"
	dirUsedBy = "used-by"
	dirBoth   = "both"
)

// maxDepth bounds --depth (gossms's D7): each level is a read per object
// reached.
const maxDepth = 5

// objectDependenciesCommand is gossms's object dependencies over pgmo's
// Dependencies and Dependents (pg_depend, pg_shdepend), which fold an
// edge's pieces — a view's rule, a table's constraint — into the objects a
// person names, as SSMS's View Dependencies shows them.
func (d Deps) objectDependenciesCommand(nameArg spec.Arg, typeOpt spec.Option) *spec.Command {
	return &spec.Command{
		Path:    []string{"object", "dependencies"},
		Summary: "Show what an object uses and what uses it, as View Dependencies does",
		Description: "One row per dependency edge, as DROP sees them (pg_depend, and pg_shdepend for roles and " +
			"tablespaces). uses: what <object> depends on — the tables and columns a view reads, a table's " +
			"schema, the function its trigger calls, the table its foreign key references, its owner and the " +
			"roles in its ACL; used-by: what depends on <object> — the views reading a table, the tables whose " +
			"foreign keys reference it, the sequences it owns. --depth n follows the edges n levels out: level 1 " +
			"is <object>'s own, level 2 those of the objects at level 1, and so on; via is the object at the " +
			"level before. An object reached twice is followed once, so a cycle ends; a role or tablespace is " +
			"listed but not followed (its edges are the cluster's). kind is how the edge binds: normal (DROP " +
			"needs CASCADE), auto, internal, extension, owner, privilege… part names the piece of the object the " +
			"edge is on (a column, a trigger, a constraint) and via_part the piece of via. Edges the server " +
			"does not record are not listed: a PL/pgSQL body's references (only a SQL-standard body's are), and " +
			"anything on the objects initdb creates. Every role reads the whole graph.",
		Args: []spec.Arg{nameArg},
		Options: append(ConnectOptions(), typeOpt,
			spec.Option{Name: optDirection, Type: spec.TypeEnum, Enum: []string{dirUses, dirUsedBy, dirBoth},
				Default: dirBoth, Help: "Which edges to follow"},
			spec.Option{Name: optDepth, Type: spec.TypeInt, Default: "1", Help: "Levels to follow, 1 to 5"},
		),
		Class: spec.ClassRead,
		Run:   d.objectDependencies,
		Examples: []string{
			"pgms object dependencies -p dev sales.order_totals --direction uses",
			"pgms object dependencies -p dev sales.orders --direction used-by --depth 3 -o json",
		},
	}
}

// depEdge is one object dependencies row.
type depEdge struct {
	direction string
	level     int
	via       string
	dep       pgmo.Dependency
}

func (d Deps) objectDependencies(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	depth := inv.Values[optDepth].(int)
	if depth < 1 || depth > maxDepth {
		return nil, usageError(fmt.Sprintf("--depth: %d is not between 1 and %d", depth, maxDepth),
			"Give --depth 1 for the object's own edges, up to 5.")
	}
	res := &output.Result{}
	dbase, o, done, err := d.lookupObject(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()

	direction := inv.Values[optDirection].(string)
	var edges []depEdge
	if direction != dirUsedBy {
		edges, err = walkDependencies(ctx, o, depth, dirUses, dbase.Dependencies, edges)
	}
	if err == nil && direction != dirUses {
		edges, err = walkDependencies(ctx, o, depth, dirUsedBy, dbase.Dependents, edges)
	}
	if err != nil {
		return res, readError(err)
	}

	res.Fields = append(objectFields(o),
		output.Field{Key: "direction", Value: direction},
		output.Field{Key: "depth", Value: strconv.Itoa(depth)})
	set := output.Set{Name: "dependencies", Columns: []output.Column{
		{Name: "direction", Type: "text"}, {Name: "level", Type: "int4"}, {Name: "via", Type: "text"},
		{Name: "type", Type: "text"}, {Name: "identity", Type: "text"}, {Name: "kind", Type: "text"},
		{Name: "part", Type: "text", Nullable: true}, {Name: "via_part", Type: "text", Nullable: true},
	}}
	for _, e := range edges {
		set.Rows = append(set.Rows, []*string{ptr(e.direction), ptr(strconv.Itoa(e.level)), ptr(e.via),
			ptr(e.dep.Type), ptr(e.dep.Identity), ptr(string(e.dep.Kind)),
			nonEmpty(piece(e.dep.PartType, e.dep.Part)), nonEmpty(piece(e.dep.OwnPartType, e.dep.OwnPart))})
	}
	set.TotalRowCount = len(set.Rows)
	res.Sets = []output.Set{set}
	return res, nil
}

// piece is a part of an object as pg_identify_object names it, its type
// first ("table column sales.orders.id"); empty for none.
func piece(typ, identity string) string {
	if identity == "" {
		return ""
	}
	return typ + " " + identity
}

// walkDependencies appends to edges, breadth first, every edge read reaches
// from root within depth levels (gossms's D7). Each object is expanded once:
// an edge back to one already reached — a cycle, or two paths to it — is
// listed but not followed again. A shared object (a role, a tablespace) is
// not followed: the database's reads refuse it, and what depends on a role
// is the whole cluster's.
func walkDependencies(ctx context.Context, root *pgmo.SearchResult, depth int, direction string,
	read func(context.Context, pgmo.ObjectAddress) ([]pgmo.Dependency, error), edges []depEdge) ([]depEdge, error) {
	type node struct {
		addr     pgmo.ObjectAddress
		identity string
	}
	seen := map[pgmo.ObjectAddress]bool{root.Address(): true}
	level := []node{{root.Address(), root.Identity}}
	for l := 1; l <= depth && len(level) > 0; l++ {
		var next []node
		for _, n := range level {
			deps, err := read(ctx, n.addr)
			if err != nil {
				return nil, err
			}
			for _, dep := range deps {
				edges = append(edges, depEdge{direction, l, n.identity, dep})
				if a := dep.Address(); !seen[a] && !a.IsShared() {
					seen[a] = true
					next = append(next, node{a, dep.Identity})
				}
			}
		}
		level = next
	}
	return edges, nil
}
