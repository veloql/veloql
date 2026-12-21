package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFakeEditorModelRendersPanes(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	for _, name := range []string{"query", "variables", "response"} {
		pane, ok := m.editorPane(name)
		if !ok {
			t.Fatalf("%s pane is not laid out", name)
		}
		if m.neovimEditor.windows[name] == 0 {
			t.Fatalf("%s has no window", name)
		}
		grid, ok := m.neovimEditor.frame.grids[pane2grid(m, name)]
		if !ok || grid.cells == nil || grid.cells.CellAt(0, 0) == nil || grid.cells.CellAt(0, 0).Content != "r" {
			t.Fatalf("%s grid has no first row", name)
		}
		_ = pane
	}
	if len(f.callsTo("veloql_configure_panes")) == 0 {
		t.Fatal("host never configured panes")
	}
}

func pane2grid(m *Model, name string) int {
	for id, g := range m.neovimEditor.frame.grids {
		if g.win == m.neovimEditor.windows[name] && g.win != 0 {
			return id
		}
	}
	return -1
}

func TestFakeEditorReceivesOneScrollPerWheelEvent(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	pane, _ := m.editorPane("query")
	m.Update(tea.MouseWheelMsg{X: pane.x + 10, Y: pane.y + 2, Button: tea.MouseWheelDown})
	if got := f.scrolls; len(got) != 1 || got[0].Pane != "query" || got[0].Direction != "down" {
		t.Fatalf("scrolls = %+v, want one down on query", got)
	}
	grid := m.neovimEditor.frame.grids[pane2grid(m, "query")]
	if cell := grid.cells.CellAt(len("row 000"), 0); cell == nil || cell.Content != "2" {
		t.Fatalf("first row cell = %v, want the row scrolled to 0002", cell)
	}
}
