package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/tuikittest"
)

// Tree style (gossms 30e0c2b, 9c4c5a4): the lines style projects "/"
// decorations and drops icons per icon style, draws connectors beneath the
// parent's content, and changes neither labels, IDs, expansion nor selection.
func TestExplorerTreeStyleAppearance(t *testing.T) {
	for _, color := range config.AllColorThemes() {
		for _, style := range config.AllIconStyles() {
			t.Run(fmt.Sprintf("%v/%v", color, style), func(t *testing.T) {
				st := newSelectionTree(t)
				a := st.a
				a.cfg.Theme, a.cfg.IconStyle = color, style
				lines := config.DefaultTreeStyle(color) == config.TreeStyleLines
				st.login.data.Filter = nameFilter("a")
				id := st.root.ID()
				a.explorer.rebuild()
				s := tuikittest.NewScreen(40, 20)
				a.explorer.SetBounds(0, 0, 40, 20)
				a.explorer.Draw(s)
				for _, c := range []struct {
					node, parent *explorerNode
					depth        int
				}{{st.root, nil, 0}, {st.roles, st.root, 1}, {st.login, st.roles, 2}, {st.alice, st.login, 3}} {
					n := c.node
					label := n.label
					if n == st.login {
						label += " (filtered)"
					}
					icon := nodeIcon(n.data, style, n.Expanded)
					if lines {
						switch {
						case n == st.root:
							label, icon = "/ "+label, 0
						case style == config.IconStyleSymbols && isFixedExplorerFolder(n.data.Type):
							label, icon = "/"+label, 0
						case style == config.IconStylePortable && hasChildren(n.data.Type):
							label = "/" + label
						}
						if style == config.IconStyleNone || style == config.IconStylePortable {
							icon = 0
						}
					}
					row := a.explorer.row(n, c.depth)
					if row.Label != label || row.Icon != icon || row.IconText != nodeIconText(icon, style) {
						t.Fatalf("row %+v, want label %q icon %q", row, label, icon)
					}
					_, gy, found := s.Find(label)
					if !found {
						t.Fatalf("label %q not drawn\n%s", label, s.Snapshot())
					}
					if lines && c.depth > 0 {
						// The connector sits beneath the parent's first content
						// column; under a root, one column in, as the other rows'
						// content padding is (gossms d5a405d).
						prow := a.explorer.row(c.parent, c.depth-1)
						px, _, _ := s.Find(prow.Label)
						if prow.IconText != "" {
							px -= core.DisplayWidth(prow.IconText) + 1
						} else if prow.Icon != 0 {
							px -= core.RuneWidth(prow.Icon) + 1
						}
						if c.depth == 1 {
							px++
						}
						if r := s.RuneAt(px, gy); r != '├' && r != '└' {
							t.Fatalf("depth %d: no connector at %d\n%s", c.depth, px, s.Snapshot())
						}
					}
					if r := s.RuneAt(2, gy); !lines && c.depth == 0 && r != '-' {
						t.Fatalf("[+] root marker = %q, want '-'\n%s", r, s.Snapshot())
					}
					if !lines && strings.ContainsAny(strings.Join(strings.Split(s.Snapshot(), "\n")[1:19], ""), "├└") {
						t.Fatalf("[+] style drew connectors\n%s", s.Snapshot())
					}
				}
				placeholder := a.explorer.tree.Placeholder(st.login)
				wantIcon := nodeIcon(nodeData{Type: NodeLoading}, style, false)
				if lines && (style == config.IconStyleNone || style == config.IconStylePortable) {
					wantIcon = 0
				}
				if placeholder.Icon != wantIcon {
					t.Fatalf("placeholder icon = %q, want %q", placeholder.Icon, wantIcon)
				}
				if st.root.ID() != id || !st.root.Expanded || !st.roles.Expanded || !st.login.Expanded ||
					st.root.label != "srv" || st.login.label != nodeTypeName(NodeLoginRoles) ||
					st.alice.label != "alice" || len(st.selects) != 0 {
					t.Fatal("appearance changed source labels, IDs, expansion or selection")
				}
			})
		}
	}
}

// In the lines style Symbols slashes only the fixed folders and keeps the
// objects' glyphs, a schema group's included; Portable slashes whatever
// expands and draws no icon.
func TestExplorerLinesSymbolsSlashOnlyFixedFolders(t *testing.T) {
	for _, color := range []config.ColorTheme{config.ThemeMC, config.ThemeMCRetro} {
		for _, style := range []config.IconStyle{config.IconStyleSymbols, config.IconStylePortable} {
			t.Run(fmt.Sprintf("%v/%v", color, style), func(t *testing.T) {
				st := newSelectionTree(t)
				st.a.cfg.Theme, st.a.cfg.IconStyle = color, style
				for _, c := range []struct {
					label  string
					data   nodeData
					folder bool
				}{
					{"Databases", nodeData{Type: NodeDatabases}, true},
					{"Tables", nodeData{Type: NodeTables}, true},
					{"Roles", nodeData{Type: NodeRoles}, true},
					{"appdb", nodeData{Type: NodeDatabase, DBName: "appdb", conn: st.sc}, false},
					{"orders", nodeData{Type: NodeTable}, false},
					{"alice", nodeData{Type: NodeLoginRole}, false},
					{"public", nodeData{Type: NodeSchemaGroup, GroupOf: NodeTables}, false},
					{"id", nodeData{Type: NodeColumn}, false},
				} {
					n := &explorerNode{label: c.label, data: c.data}
					expandable := hasChildren(c.data.Type)
					for _, expanded := range []bool{false, true} {
						n.Expanded = expanded
						row := st.a.explorer.row(n, 1)
						label, icon := c.label, nodeIcon(c.data, style, expanded)
						if style == config.IconStylePortable {
							icon = 0
							if expandable {
								label = "/" + label
							}
						} else if c.folder {
							label, icon = "/"+label, 0
						}
						if row.Label != label || row.Icon != icon || row.HasKids != expandable || n.label != c.label {
							t.Fatalf("%s expanded=%t: row=%+v, want label=%q icon=%q",
								c.label, expanded, row, label, icon)
						}
						if !c.folder && style == config.IconStyleSymbols && row.Icon == 0 {
							t.Fatalf("%s lost its Symbols glyph", c.label)
						}
					}
				}
			})
		}
	}
}

// A tree-style switch rebuilds in place: the horizontal scroll at its tail
// and the selection survive it.
func TestExplorerTreeStyleRebuildKeepsHorizontalTail(t *testing.T) {
	st := newSelectionTree(t)
	a := st.a
	a.cfg.Theme, a.cfg.IconStyle = config.ThemeMC, config.IconStylePortable
	a.explorer.SetBounds(0, 0, 22, 12)
	parent := st.root
	for depth := 1; depth <= 6; depth++ {
		n := &explorerNode{label: "short", data: nodeData{Type: NodeRoles, conn: st.sc}}
		if depth == 6 {
			n.label = strings.Repeat("x", 39) + "Z"
			n.data.Type = NodeColumn
		}
		parent.Expanded = true
		a.explorer.SetChildren(parent, []*explorerNode{n})
		parent = n
	}
	st.selectNode(t, st.root)
	s := tuikittest.NewScreen(22, 12)
	for _, color := range []config.ColorTheme{config.ThemeDark, config.ThemeMC} {
		for range 20 {
			a.explorer.HandleMouse(tcell.NewEventMouse(10, 7, tcell.WheelRight, tcell.ModNone))
		}
		a.explorer.Draw(s)
		if s.RuneAt(20, 7) != 'Z' {
			t.Fatalf("fixture did not reach horizontal tail\n%s", s.Snapshot())
		}
		a.cfg.Theme = color
		a.explorer.rebuild()
		a.explorer.Draw(s)
		if s.RuneAt(20, 7) != 'Z' || a.explorer.Selected() != st.root || len(st.selects) != 0 {
			t.Fatalf("tree-style rebuild discarded tail or changed selection\n%s", s.Snapshot())
		}
	}
}

// In the lines style a press on an expandable child's connector toggles it;
// a press on its text only selects.
func TestExplorerLinesConnectorToggles(t *testing.T) {
	st := newSelectionTree(t)
	a := st.a
	a.cfg.Theme, a.cfg.IconStyle = config.ThemeMC, config.IconStyleNone
	a.explorer.SetBounds(0, 0, 40, 20)
	a.explorer.tree.Load = func(*explorerNode) {}
	a.explorer.rebuild()
	s := tuikittest.NewScreen(40, 20)
	a.explorer.Draw(s)
	x, y, ok := s.Find("Login Roles")
	if !ok {
		t.Fatalf("Login Roles not drawn\n%s", s.Snapshot())
	}
	at := time.Unix(1700000000, 0)
	click := func(x int) {
		at = at.Add(2 * core.DoubleClickInterval)
		for _, b := range []tcell.ButtonMask{tcell.Button1, tcell.ButtonNone} {
			ev := tcell.NewEventMouse(x, y, b, tcell.ModNone)
			ev.SetEventTime(at)
			a.explorer.HandleMouse(ev)
		}
	}
	click(x + 1)
	if a.explorer.Selected() != st.login || !st.login.Expanded {
		t.Fatalf("a text press must only select (expanded=%v)", st.login.Expanded)
	}
	click(x - 3) // the connector
	if st.login.Expanded {
		t.Fatalf("a connector press must collapse\n%s", s.Snapshot())
	}
	click(x - 3)
	if !st.login.Expanded {
		t.Fatal("a second connector press must expand")
	}
}
