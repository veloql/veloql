package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func TestRightClickDoesNotActivateTab(t *testing.T) {
	t.Parallel()
	m := fixture()
	h := target(t, m, actTab, 2)
	m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
	if m.contextMenuOpen() == nil {
		t.Fatal("context menu did not open")
	}
	if m.current().Active != 0 {
		t.Fatalf("right-click activated tab %d; wanted active tab 0", m.current().Active)
	}
}

func TestContextActionsPreserveActiveItem(t *testing.T) {
	t.Parallel()
	for _, kind := range []region{tabs, workspaces} {
		m := fixture()
		action := "tab"
		prefix := "tab"
		if kind == workspaces {
			action = "workspace"
			prefix = "workspace"
		}
		h := target(t, m, uiActionNamed(action), 2)
		m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
		click(m, target(t, m, uiActionNamed("rename-"+prefix), 0))
		m.namePrompt().input.SetValue("Renamed")
		press(m, tea.KeyEnter, 0)
		if kind == tabs {
			if m.current().Tabs[2].Name != "Renamed" || m.current().Active != 0 {
				t.Fatal("tab rename activated or targeted the wrong item")
			}
		} else if m.State.Workspaces[2].Name != "Renamed" || m.State.Active != 0 {
			t.Fatal("workspace rename activated or targeted wrong item")
		}
		// Move an inactive neighbor across the selected item. Its numeric index
		// must change while its identity remains the selected object.
		h = target(t, m, uiActionNamed(action), 1)
		m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
		click(m, target(t, m, uiActionNamed(prefix+"-prev"), 1))
		if kind == tabs {
			if m.current().Active != 1 || m.current().Tabs[1].Name != "Query 0" {
				t.Fatal("contextual tab reorder lost active identity")
			}
		} else if m.State.Active != 1 || m.current().Name != "Workspace 0" {
			t.Fatal("contextual workspace reorder lost active identity")
		}
	}
}

func TestWorkspacePaddingIsInsideSelection(t *testing.T) {
	t.Parallel()
	m := fixture()
	h := target(t, m, actWorkspace, 0)
	canvas := lipgloss.NewCanvas(m.width, m.height).Compose(lipgloss.NewLayer(m.View().Content))
	for y := h.y; y < h.y+h.height; y++ {
		for _, x := range []int{0, m.sidebarWidth() - 2} {
			cell := canvas.CellAt(x, y)
			if cell == nil || cell.Style.Bg == nil {
				t.Fatal("padding has no row surface")
			}
			r, g, b, _ := cell.Style.Bg.RGBA()
			wr, wg, wb, _ := lipgloss.Color(colors.selection).RGBA()
			if r != wr || g != wg || b != wb {
				t.Fatal("selection does not fill internal padding")
			}
		}
	}
}

func TestRightClickDoesNotActivateWorkspace(t *testing.T) {
	t.Parallel()
	m := fixture()
	h := target(t, m, actWorkspace, 2)
	m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
	if m.contextMenuOpen() == nil {
		t.Fatal("context menu did not open")
	}
	if m.State.Active != 0 {
		t.Fatalf("right-click activated workspace %d; wanted active workspace 0", m.State.Active)
	}
}

func TestDuplicateContextActions(t *testing.T) {
	t.Parallel()
	for _, kind := range []region{tabs, workspaces} {
		m := fixture()
		prefix := "tab"
		if kind == workspaces {
			prefix = "workspace"
		}
		// Insert before the active item to check identity preservation.
		m.State.Active = 2
		m.current().Active = 2
		m.request().url.SetValue("https://example.test/graphql")
		m.current().Environment = "Production"
		h := target(t, m, uiActionNamed(prefix), 0)
		m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
		click(m, target(t, m, uiActionNamed("duplicate-"+prefix), 3))
		if m.contextMenuOpen() != nil || m.status != "Duplicated" {
			t.Fatal("duplicate action did not finish")
		}
		if kind == workspaces {
			if m.State.Active != 3 || m.current().Name != "Workspace 2" || m.State.Workspaces[1].Name != "Workspace 0 copy" {
				t.Fatal("workspace duplication changed selection or order")
			}
			m.State.Workspaces[1].Tabs[0].Name = "Independent"
			if m.State.Workspaces[0].Tabs[0].Name == "Independent" {
				t.Fatal("duplicate shares tabs")
			}
		} else if m.current().Active != 3 || m.current().Tabs[1].Name != "Query 0 copy" {
			t.Fatal("tab duplication changed selection or order")
		}
		if err := m.State.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDuplicateMenuKeyboardAndClose(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.openMenu(target(t, m, actTab, 0))
	press(m, tea.KeyUp, 0)
	if m.contextMenuOpen().selected != 4 {
		t.Fatal("menu did not wrap to Close")
	}
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyEnter, 0)
	if m.current().Tabs[1].Name != "Query 0 copy" {
		t.Fatal("keyboard duplicate failed")
	}
	m.openMenu(target(t, m, actTab, 1))
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyEnter, 0)
	if m.current().Tabs[1].Name == "Query 0 copy" {
		t.Fatal("keyboard Close failed")
	}
}

func TestRepeatedDuplicateNamesAndMetadata(t *testing.T) {
	t.Parallel()
	m := fixture()
	r := m.request()
	r.url.SetValue("https://example.test/graphql")
	r.savedOperation = "Selected"
	r.queryWidth = 40
	for n := 0; n < 2; n++ {
		if err := m.duplicateTarget(contextMenu{kind: tabs}); err != nil {
			t.Fatal(err)
		}
	}
	copy := &m.current().Tabs[1]
	if copy.Name != "Query 0 copy 2" || layoutOf(copy.Host) == r || layoutOf(copy.Host).url.Value() != r.url.Value() || layoutOf(copy.Host).savedOperation != "Selected" || layoutOf(copy.Host).queryWidth != 40 {
		t.Fatal("copy name or metadata incorrect")
	}
	layoutOf(copy.Host).url.SetValue("changed")
	if r.url.Value() != "https://example.test/graphql" {
		t.Fatal("copy shares URL input")
	}
}
