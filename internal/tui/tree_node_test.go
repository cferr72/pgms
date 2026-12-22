package tui

import (
	"testing"

	"github.com/radix29/pgms/internal/config"
)

// Every NodeType has a row in nodeKinds: a class and a name. A new type left
// out reads as the zero row — no class, no name, never expandable — which no
// compiler catches.
func TestEveryNodeTypeHasAKind(t *testing.T) {
	for nt := range nodeTypeCount {
		k := kindOf(nt)
		if k.class == 0 || k.name == "" {
			t.Errorf("NodeType %d has no nodeKinds row (class %d, name %q)", nt, k.class, k.name)
		}
		if k.class == kindLeaf || k.class == kindExpandable {
			if k.emoji == 0 || k.symbol == 0 {
				t.Errorf("%s: an object type needs both glyphs, has emoji %q symbol %q", k.name, k.emoji, k.symbol)
			}
		}
	}
}

// Two object types sharing a noun read as one type in the Details pane's Type
// row (gossms's TestEveryNodeTypeIsWired). Folders may share a label.
func TestObjectTypesHaveNounsOfTheirOwn(t *testing.T) {
	seen := map[string]NodeType{}
	for nt := range nodeTypeCount {
		k := kindOf(nt)
		if k.class == kindFolder {
			continue
		}
		if prev, dup := seen[k.name]; dup {
			t.Errorf("node types %d and %d are both named %q", prev, nt, k.name)
		}
		seen[k.name] = nt
	}
}

// An expandable type with no loader shows "Loading..." and then nothing,
// forever; a loader on a leaf is never called. Both directions are checked so
// a new folder and its loader land together.
func TestEveryExpandableTypeHasALoader(t *testing.T) {
	for nt := range nodeTypeCount {
		_, ok := childLoaders[nt]
		if nt == NodeSchemaGroup {
			continue // children from regrouping its folder's (TestSchemaGroupNode)
		}
		if hasChildren(nt) && !ok {
			t.Errorf("%s can have children but has no childLoaders entry", nodeTypeName(nt))
		}
		if !hasChildren(nt) && ok {
			t.Errorf("%s has a loader but hasChildren is false: its expander is never drawn", nodeTypeName(nt))
		}
	}
}

// Every folder a loader builds is a folder type (the folder glyph, an
// expander), and the database's list holds each family once.
func TestDatabaseFoldersAreFolders(t *testing.T) {
	seen := map[NodeType]bool{}
	for _, f := range databaseFolders {
		if !isContainerNode(f) {
			t.Errorf("%s is in databaseFolders but is not a folder", nodeTypeName(f))
		}
		if seen[f] {
			t.Errorf("%s is in databaseFolders twice", nodeTypeName(f))
		}
		seen[f] = true
	}
}

// Text-default pictographs get the emoji variation selector in the Emoji
// style only; a symbol such as the table's ▤ must keep its one-column
// presentation, and no other style asks for emoji.
func TestExplorerEmojiIconPresentation(t *testing.T) {
	if got := nodeIconText('🖥', config.IconStyleEmoji); got != string([]rune{'🖥', 0xFE0F}) {
		t.Errorf("server icon text = %q, want it with VS16", got)
	}
	if got := nodeIconText('▤', config.IconStyleEmoji); got != "" {
		t.Errorf("table icon text = %q, want none", got)
	}
	if got := nodeIconText('🖥', config.IconStyleSymbols); got != "" {
		t.Errorf("Symbols style icon text = %q, want none", got)
	}
}

// A folder draws the folder glyph, open or closed, in every style but None,
// which draws nothing at all.
func TestNodeIconStyles(t *testing.T) {
	folder := nodeData{Type: NodeTables}
	if nodeIcon(folder, config.IconStyleEmoji, false) != '📁' || nodeIcon(folder, config.IconStyleEmoji, true) != '📂' {
		t.Error("Emoji folder glyphs wrong")
	}
	if nodeIcon(folder, config.IconStyleSymbols, true) != '▾' {
		t.Error("Symbols expanded folder glyph wrong")
	}
	if got := nodeIcon(nodeData{Type: NodeTable}, config.IconStyleNone, false); got != 0 {
		t.Errorf("None style icon = %q, want 0", got)
	}
	if got := nodeIcon(nodeData{Type: NodeSetting}, config.IconStylePortable, false); got != '=' {
		t.Errorf("Portable setting icon = %q, want '='", got)
	}
}

// TestCronIconIsNotFolder checks NodeCron ("pg_cron", gossms's "SQL Server
// Agent") gets its own distinct glyph rather than the generic folder icon
// every other container node type falls back to.
func TestCronIconIsNotFolder(t *testing.T) {
	for _, style := range []config.IconStyle{config.IconStyleEmoji, config.IconStyleSymbols, config.IconStylePortable} {
		d := nodeData{Type: NodeCron}
		want := '◷'
		if style == config.IconStyleEmoji {
			want = '⏱'
		}
		for _, expanded := range []bool{false, true} {
			if got := nodeIcon(d, style, expanded); got != want {
				t.Errorf("nodeIcon(NodeCron, %v, %v) = %q, want %q", style, expanded, got, want)
			}
		}
	}
	if got := nodeIcon(nodeData{Type: NodeCron}, config.IconStyleNone, false); got != 0 {
		t.Errorf("nodeIcon(NodeCron, IconStyleNone, false) = %q, want 0 (no icon)", got)
	}
}
