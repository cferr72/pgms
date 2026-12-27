package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Every Properties page that can write goes through the gate (gossms's
// prop_page_requires_test.go, 2274b0c). A page that can write and never asks
// what permits it opens fully editable for a role that will be refused on
// Apply. gossms declares the rights on the page and reads them there; here a
// load passes its result through gated or one of its kin, as ownership needs
// the owner the load reads, so the package is parsed: a load returning an
// apply does it through one of them, or is listed below with the reason.

// pageGates are the functions a load's writable result goes through.
var pageGates = []string{"gated", "gatedBy", "ownerGated", "privilegesGated"}

// ungatedPages are the functions whose load returns an apply ungated.
var ungatedPages = map[string]string{
	"pageUserMappingOptions": "the server shows the options only to a role that may alter them, and a page with them withheld writes nothing",

	"pageSettings": "gated per parameter by the server's own answer (docs/db-rules.md)",
}

// packageFuncs parses the package's non-test files: every function and
// method declared, by name.
func packageFuncs(t *testing.T) []*ast.FuncDecl {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []*ast.FuncDecl
	fset := token.NewFileSet()
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				out = append(out, fn)
			}
		}
	}
	return out
}

// isIdent reports whether e is the identifier name.
func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// calledName is the plain function e calls, "" for anything else.
func calledName(e ast.Expr) string {
	if call, ok := e.(*ast.CallExpr); ok {
		if id, ok := call.Fun.(*ast.Ident); ok {
			return id.Name
		}
	}
	return ""
}

// isPageLoad reports a page load's signature: a form, a propApply, an error.
func isPageLoad(ft *ast.FuncType) bool {
	return ft.Results != nil && len(ft.Results.List) == 3 && isIdent(ft.Results.List[1].Type, "propApply")
}

// ungatedReturn reports whether a load's body returns an apply that did not
// come from a gate. Functions inside it return for themselves.
func ungatedReturn(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			switch len(n.Results) {
			case 1:
				found = found || !slices.Contains(pageGates, calledName(n.Results[0]))
			case 3:
				found = found || !isIdent(n.Results[1], "nil")
			default: // A bare return of named results: nothing to read.
				found = true
			}
		}
		return true
	})
	return found
}

func TestEveryWritablePropPageIsGated(t *testing.T) {
	loads := 0
	ungated := map[string]bool{}
	for _, fn := range packageFuncs(t) {
		name := fn.Name.Name
		if slices.Contains(pageGates, name) {
			continue
		}
		check := func(ft *ast.FuncType, body *ast.BlockStmt) {
			if isPageLoad(ft) {
				loads++
				if ungatedReturn(body) {
					ungated[name] = true
				}
			}
		}
		check(fn.Type, fn.Body)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit:
				check(n.Type, n.Body)
			case *ast.CompositeLit:
				if !isIdent(n.Type, "propPage") {
					break
				}
				// A load that is not written in place is one this test cannot follow.
				if !slices.ContainsFunc(n.Elts, func(e ast.Expr) bool {
					kv, ok := e.(*ast.KeyValueExpr)
					if !ok || !isIdent(kv.Key, "load") {
						return false
					}
					_, lit := kv.Value.(*ast.FuncLit)
					return lit
				}) {
					t.Errorf("%s builds a propPage whose load is not a function literal", name)
				}
			case *ast.CallExpr:
				if isIdent(n.Fun, "gated") && len(n.Args) < 5 {
					t.Errorf("%s calls gated with no right", name)
				}
			}
			return true
		})
	}
	for name := range ungated {
		if ungatedPages[name] == "" {
			t.Errorf("%s returns an apply past the gate: return it through one of %v, or list it in ungatedPages with the reason", name, pageGates)
		}
	}
	for name := range ungatedPages {
		if !ungated[name] {
			t.Errorf("ungatedPages names %s, which returns no ungated apply", name)
		}
	}
	if loads < 50 {
		t.Errorf("only %d page loads found: the scan has stopped finding them", loads)
	}
}

// propPageConstructors is every function returning a dialog's pages.
func propPageConstructors(t *testing.T) []string {
	t.Helper()
	var found []string
	for _, fn := range packageFuncs(t) {
		if fn.Recv != nil || fn.Type.Results == nil || len(fn.Type.Results.List) != 1 {
			continue
		}
		if arr, ok := fn.Type.Results.List[0].Type.(*ast.ArrayType); ok && isIdent(arr.Elt, "propPage") {
			found = append(found, fn.Name.Name)
		}
	}
	slices.Sort(found)
	return found
}
