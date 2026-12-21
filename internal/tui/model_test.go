package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func fixture() *Model {
	s := State{}
	for i := 0; i < 20; i++ {
		w := Workspace{Name: fmt.Sprintf("Workspace %d", i)}
		for j := 0; j < 15; j++ {
			w.Tabs = append(w.Tabs, Tab{Name: fmt.Sprintf("Query %d", j)})
		}
		s.Workspaces = append(s.Workspaces, w)
	}
	m := New(s)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	return m
}

func press(m *Model, code rune, mod tea.KeyMod) { m.Update(tea.KeyPressMsg{Code: code, Mod: mod}) }

// pressText types text one printable key at a time, as a terminal sends it.
func pressText(m *Model, text string) {
	for _, r := range text {
		m.Update(printableKey(r, 0))
	}
}
func target(t *testing.T, m *Model, action uiAction, index int) hit {
	t.Helper()
	if action == actNone {
		t.Fatal("target needs an action; an unknown name reads as none")
	}
	_, hits := m.layout()
	for _, h := range hits {
		if h.action == action && h.index == index {
			return h
		}
	}
	t.Fatalf("missing target %s %d", action, index)
	return hit{}
}
func click(m *Model, h hit) { m.Update(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft}) }

func TestWorkspaceOwnsSelectionAndOrder(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.focus = tabs
	m.selectIndex(3)
	m.move(1)
	if m.current().Active != 4 || m.current().Tabs[4].Name != "Query 3" {
		t.Fatal("tab identity lost after reorder")
	}
	m.focus = workspaces
	m.selectIndex(1)
	m.move(1)
	if m.State.Active != 2 || m.current().Name != "Workspace 1" {
		t.Fatal("workspace identity lost after reorder")
	}
	m.selectIndex(0)
	if m.current().Active != 4 || m.current().Tabs[4].Name != "Query 3" {
		t.Fatal("workspace did not restore active tab")
	}
}

func TestKeyboardAndMouseNaming(t *testing.T) {
	t.Parallel()
	m := fixture()
	press(m, 'n', 0)
	m.namePrompt().input.SetValue("  Team  ")
	press(m, tea.KeyEnter, 0)
	if m.current().Name != "Team" || len(m.current().Tabs) != 1 {
		t.Fatal("workspace creation failed")
	}
	click(m, target(t, m, actNewTab, 0))
	m.namePrompt().input.SetValue("Search")
	click(m, target(t, m, actSave, 0))
	if m.current().Active != 1 || m.current().Tabs[1].Name != "Search" {
		t.Fatal("mouse tab creation failed")
	}
	click(m, target(t, m, actTabMenu, m.current().Active))
	click(m, target(t, m, actRenameTab, 0))
	m.namePrompt().input.SetValue(" ")
	press(m, tea.KeyEnter, 0)
	if m.namePrompt() == nil {
		t.Fatal("blank name accepted")
	}
	m.namePrompt().input.SetValue("Changed")
	click(m, target(t, m, actCancel, 0))
	if m.current().Tabs[1].Name != "Search" {
		t.Fatal("cancel changed name")
	}
	press(m, tea.KeyF2, 0)
	m.namePrompt().input.SetValue("Lookup")
	press(m, tea.KeyEnter, 0)
	if m.current().Tabs[1].Name != "Lookup" {
		t.Fatal("rename failed")
	}
	// Ordinary command characters must be routed to text input, not navigation.
	press(m, 'r', 0)
	m.namePrompt().input.SetValue("")
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if m.namePrompt().input.Value() != "q" || m.namePrompt() == nil {
		t.Fatal("prompt did not capture character")
	}
}

func TestScrollRegionsAndPinnedCreation(t *testing.T) {
	t.Parallel()
	m := fixture()
	selectedWorkspace := m.State.Active
	selectedTab := m.current().Active
	plus := target(t, m, actNewTab, 0)
	wsPlus := target(t, m, actNewWorkspace, 0)
	m.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: tea.MouseWheelDown})
	if m.workspaceOffset != 1 || m.tabOffset != 0 {
		t.Fatal("sidebar wheel leaked")
	}
	m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelRight})
	if m.tabOffset != 1 || m.workspaceOffset != 1 {
		t.Fatal("tab wheel leaked")
	}
	m.Update(tea.MouseWheelMsg{X: 40, Y: 8, Button: tea.MouseWheelDown})
	if m.tabOffset != 1 || m.workspaceOffset != 1 {
		t.Fatal("content wheel changed navigation")
	}
	if m.State.Active != selectedWorkspace || m.current().Active != selectedTab {
		t.Fatal("scroll selected items")
	}
	if plus != target(t, m, actNewTab, 0) || wsPlus != target(t, m, actNewWorkspace, 0) {
		t.Fatal("creation buttons scrolled")
	}
	m.focus = tabs
	m.selectIndex(14)
	target(t, m, actTab, 14)
	m.focus = workspaces
	m.selectIndex(19)
	target(t, m, actWorkspace, 19)
}

func TestMouseReorderAndDragCancellation(t *testing.T) {
	t.Parallel()
	m := fixture()
	click(m, target(t, m, actWorkspace, 0))
	dest := target(t, m, actWorkspace, 3)
	m.Update(tea.MouseMotionMsg{X: dest.x, Y: dest.y, Button: tea.MouseLeft})
	if m.State.Active != 0 || m.drag.target != 4 {
		t.Fatal("drag must only preview before release")
	}
	m.Update(tea.MouseReleaseMsg{X: dest.x, Y: dest.y, Button: tea.MouseLeft})
	if m.State.Active != 3 || m.current().Name != "Workspace 0" {
		t.Fatal("workspace drag lost selection")
	}
	click(m, target(t, m, actTab, 0))
	dest = target(t, m, actTab, 2)
	m.Update(tea.MouseReleaseMsg{X: dest.x + dest.width - 1, Y: dest.y, Button: tea.MouseLeft})
	if m.current().Active != 2 || m.current().Tabs[2].Name != "Query 0" {
		t.Fatal("tab drag failed")
	}
	click(m, target(t, m, actTabMenu, m.current().Active))
	click(m, target(t, m, actTabPrev, 1))
	if m.current().Active != 1 || m.current().Tabs[1].Name != "Query 0" {
		t.Fatal("mouse reorder button failed")
	}
	click(m, target(t, m, actTab, 1))
	press(m, tea.KeyEscape, 0)
	dest = target(t, m, actTab, 0)
	m.Update(tea.MouseReleaseMsg{X: dest.x, Y: dest.y, Button: tea.MouseLeft})
	if m.current().Active != 1 {
		t.Fatal("cancelled drag committed")
	}
}

func TestUnicodeResizeAndHitGeometry(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.current().Name = "漢字 café 👋 long workspace"
	m.current().Tabs[0].Name = "漢字 café 👋 long tab"
	for _, size := range []tea.WindowSizeMsg{{Width: 100, Height: 20}, {Width: 72, Height: 14}, {Width: 150, Height: 40}} {
		m.Update(size)
		content, hits := m.layout()
		rows := strings.Split(content, "\n")
		if len(rows) != size.Height {
			t.Fatal("wrong rendered height")
		}
		for _, row := range rows {
			if lipgloss.Width(row) > size.Width {
				t.Fatalf("overflow: %q", row)
			}
		}
		for _, h := range hits {
			if h.x < 0 || h.x+h.width > size.Width || h.y < 0 || h.y+max(1, h.height) > size.Height {
				t.Fatalf("hit outside terminal: %+v", h)
			}
		}
		target(t, m, actNewTab, 0)
		target(t, m, actNewWorkspace, 0)
	}
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 5})
	content, hits := m.layout()
	if len(hits) != 0 || lipgloss.Width(content) > 30 {
		t.Fatal("tiny terminal not safely clipped")
	}
	if cleanName("\x1b[31m\nName\x07") != "[31mName" {
		t.Fatal("control sequence sanitization failed")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	if !strings.Contains(ansi.Strip(m.View().Content), "Workspaces") {
		t.Fatal("missing workspace heading")
	}
}

func TestModalFocusAndBackgroundIsolation(t *testing.T) {
	t.Parallel()
	m := fixture()
	press(m, tea.KeyF2, 0)
	content, hits := m.layout()
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "╭") || !strings.Contains(plain, "Rename workspace") {
		t.Fatal("rename is not a dialog")
	}
	rows := strings.Split(plain, "\n")
	x, y := (m.width-54)/2, (m.height-11)/2
	if []rune(rows[y])[x] != '╭' || []rune(rows[y])[x+53] != '╮' || []rune(rows[y+10])[x] != '╰' || []rune(rows[y+10])[x+53] != '╯' {
		t.Fatal("dialog frame dimensions do not contain its controls")
	}
	for _, h := range hits {
		if h.action != actSave && h.action != actCancel && h.action != actNameInput {
			t.Fatalf("background target in modal: %+v", h)
		}
	}
	field := target(t, m, actNameInput, 0)
	if field.x <= m.sidebarWidth() || field.y <= 2 || field.y >= m.height-3 {
		t.Fatal("dialog not centered")
	}
	m.namePrompt().input.SetValue("Changed")
	press(m, tea.KeyTab, 0)
	if m.namePrompt().focus != 1 || m.namePrompt().input.Focused() {
		t.Fatal("cancel not focusable")
	}
	press(m, tea.KeyEnter, 0)
	if m.namePrompt() != nil || m.current().Name != "Workspace 0" {
		t.Fatal("focused cancel did not cancel")
	}
	press(m, tea.KeyF2, 0)
	m.namePrompt().input.SetValue("Changed")
	press(m, tea.KeyTab, 0)
	press(m, tea.KeyTab, 0)
	press(m, tea.KeyEnter, 0)
	if m.current().Name != "Changed" {
		t.Fatal("focused primary action did not save")
	}
	press(m, tea.KeyF2, 0)
	m.namePrompt().input.SetValue(" ")
	press(m, tea.KeyEnter, 0)
	if !strings.Contains(ansi.Strip(m.View().Content), "Enter a name to continue") {
		t.Fatal("validation missing from dialog")
	}
}

func TestMinimalSurfaceAndContextMenu(t *testing.T) {
	t.Parallel()
	m := fixture()
	plain := ansi.Strip(m.View().Content)
	if strings.ContainsAny(plain, "[]") || strings.Contains(plain, "Rename  ") {
		t.Fatal("permanent bracket controls remain")
	}
	workspace := target(t, m, actWorkspace, 2)
	m.Update(tea.MouseClickMsg{X: workspace.x + 4, Y: workspace.y, Button: tea.MouseRight})
	if m.contextMenuOpen() == nil || m.contextMenuOpen().index != 2 || m.State.Active != 0 {
		t.Fatal("right click did not target workspace")
	}
	_, hits := m.layout()
	for _, h := range hits {
		if h.action == actWorkspace || h.action == actTab || h.action == actNewTab {
			t.Fatal("menu exposed background targets")
		}
	}
	click(m, target(t, m, actWorkspacePrev, 1))
	if m.State.Active != 0 || m.State.Workspaces[1].Name != "Workspace 2" {
		t.Fatal("contextual move failed")
	}
	press(m, 'm', 0)
	press(m, tea.KeyEnter, 0)
	if m.namePrompt().kind != "rename" {
		t.Fatal("keyboard menu did not open rename dialog")
	}
}

func TestRightClickTabWorkspaceAndPadding(t *testing.T) {
	t.Parallel()
	m := fixture()
	h := target(t, m, actTab, 2)
	m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
	if m.contextMenuOpen() == nil || m.contextMenuOpen().kind != tabs || m.contextMenuOpen().index != 2 || m.current().Active != 0 {
		t.Fatal("inactive tab did not open its own context menu")
	}
	click(m, target(t, m, actRenameTab, 0))
	if m.namePrompt().input.Value() != "Query 2" {
		t.Fatal("menu targets wrong tab")
	}
	m.namePrompt().input.SetValue("Renamed")
	press(m, tea.KeyEnter, 0)
	if m.current().Tabs[2].Name != "Renamed" || m.current().Tabs[0].Name != "Query 0" {
		t.Fatal("rename changed wrong tab")
	}
	h = target(t, m, actTabMenu, 2)
	m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
	if m.contextMenuOpen() == nil || m.contextMenuOpen().kind != tabs {
		t.Fatal("right clicking tab ellipsis did not open menu")
	}
	// Retarget an open menu to a workspace by right-clicking its padded row.
	m.closeOverlay(m.contextMenuOpen())
	h = target(t, m, actWorkspace, 3)
	m.focus = tabs
	press(m, 'm', 0)
	m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
	if m.contextMenuOpen() == nil || m.contextMenuOpen().kind != workspaces || m.contextMenuOpen().index != 3 || m.State.Active != 0 {
		t.Fatal("workspace padding did not retarget context menu")
	}
	click(m, target(t, m, actRenameWorkspace, 0))
	if m.namePrompt().input.Value() != "Workspace 3" {
		t.Fatal("workspace menu targets wrong object")
	}
}

func TestInsertionPreviewMatchesDrop(t *testing.T) {
	t.Parallel()
	for _, kind := range []region{workspaces, tabs} {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("region-%d-after-%t", kind, after), func(t *testing.T) {
				m := fixture()
				action := "workspace"
				if kind == tabs {
					action = "tab"
				}
				click(m, target(t, m, uiActionNamed(action), 0))
				dest := target(t, m, uiActionNamed(action), 2)
				x, y := dest.x+1, dest.y
				if after {
					if kind == tabs {
						x = dest.x + dest.width - 1
					}
				} else if kind == workspaces {
					// A one-row entry has no halves: moving down, the row
					// before the boundary takes the entry after it.
					y--
				}
				m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
				boundary := 2
				if after {
					boundary++
				}
				if m.drag.target != boundary {
					t.Fatalf("got insertion boundary %d, want %d", m.drag.target, boundary)
				}
				rows := strings.Split(ansi.Strip(m.View().Content), "\n")
				if kind == tabs {
					lineX := dest.x - 1
					if after {
						lineX = dest.x + dest.width + tabGap - 1
					}
					if []rune(rows[tabTop])[lineX] != '│' {
						t.Fatal("tab insertion line missing from gap")
					}
				} else {
					lineY := 2 + boundary*workspaceHeight - m.workspaceOffset
					if !strings.Contains(rows[lineY], strings.Repeat("─", m.sidebarWidth()-7)) {
						t.Fatal("workspace insertion line missing from padding")
					}
				}
				m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
				want := boundary - 1
				if kind == tabs {
					if m.current().Active != want || m.current().Tabs[want].Name != "Query 0" {
						t.Fatal("tab drop disagreed with insertion line")
					}
				} else if m.State.Active != want || m.current().Name != "Workspace 0" {
					t.Fatal("workspace drop disagreed with insertion line")
				}
				if m.drag != nil {
					t.Fatal("drop preview survived release")
				}
			})
		}
	}
}

func TestSpacingAndRemovedFocusLine(t *testing.T) {
	t.Parallel()
	m := fixture()
	a, b := target(t, m, actTab, 0), target(t, m, actTab, 1)
	if b.x-a.x-a.width != tabGap {
		t.Fatal("tab spacing missing")
	}
	w1, w2 := target(t, m, actWorkspace, 0), target(t, m, actWorkspace, 1)
	if w1.x != 0 || w1.width != m.sidebarWidth()-1 || w1.height != workspaceHeight || w2.y-w1.y != workspaceHeight {
		t.Fatal("workspace padding missing")
	}
	press(m, tea.KeyTab, 0)
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	if a.y != 0 || a.height != 1 || tabBarHeight != 1 {
		t.Fatal("tab bar is not a single row")
	}
	if strings.Contains(rows[tabBarHeight], "▔") {
		t.Fatal("tab bar still has a bottom divider")
	}
	if target(t, m, actRequestUrl, 0).y != a.y+a.height {
		t.Fatal("toolbar is not immediately after tabs")
	}
}

func TestDragGapBackwardsAndOutside(t *testing.T) {
	t.Parallel()
	m := fixture()
	click(m, target(t, m, actTab, 0))
	gap := target(t, m, actTab, 1)
	m.Update(tea.MouseMotionMsg{X: gap.x + gap.width, Y: 0, Button: tea.MouseLeft})
	if m.drag.target != 2 {
		t.Fatal("gap is not a drop target")
	}
	m.Update(tea.MouseMotionMsg{X: m.width - 1, Y: 5, Button: tea.MouseLeft})
	if m.drag.target != -1 {
		t.Fatal("invalid drop retained indicator")
	}
	m.Update(tea.MouseReleaseMsg{X: m.width - 1, Y: 5, Button: tea.MouseLeft})
	if m.current().Active != 0 {
		t.Fatal("outside drop reordered")
	}
	click(m, target(t, m, actTab, 3))
	dest := target(t, m, actTab, 1)
	m.Update(tea.MouseReleaseMsg{X: dest.x + 1, Y: dest.y, Button: tea.MouseLeft})
	if m.current().Active != 1 || m.current().Tabs[1].Name != "Query 3" {
		t.Fatal("backwards tab drop failed")
	}
	m.focus = workspaces
	click(m, target(t, m, actWorkspace, 3))
	dest = target(t, m, actWorkspace, 1)
	m.Update(tea.MouseReleaseMsg{X: dest.x + 2, Y: dest.y, Button: tea.MouseLeft})
	if m.State.Active != 1 || m.current().Name != "Workspace 3" {
		t.Fatal("backwards workspace drop failed")
	}
}
