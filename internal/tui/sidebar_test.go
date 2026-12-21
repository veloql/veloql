package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSidebarCollapseAndRestore(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.current().Name = "Local"
	m.tabOffset = 2
	click(m, target(t, m, actSidebarToggle, 0))
	if !m.sidebarCollapsed() || m.sidebarWidth() != collapsedSidebarWidth || m.tabOffset != 2 {
		t.Fatal("collapse changed navigation or did not use the rail")
	}
	content := ansi.Strip(m.View().Content)
	rows := strings.Split(content, "\n")
	for i, label := range []string{"vel", "oql"} {
		footer := string([]rune(rows[m.height-2+i])[:m.sidebarWidth()-1])
		if footer != "  "+label+"  " {
			t.Fatalf("collapsed wordmark is not centered: %q", footer)
		}
	}
	if strings.Contains(content, "Local") || !strings.Contains(content, "┌─────┐") || !strings.Contains(content, "│  L  │") {
		t.Fatalf("collapsed workspace did not render as a boxed initial: %q", strings.Split(content, "\n")[:5])
	}
	for _, name := range []string{"new-workspace", "sidebar-toggle"} {
		target(t, m, uiActionNamed(name), 0)
	}
	if strings.Contains(content, "⋯ menu") {
		t.Fatal("obsolete sidebar menu remains")
	}
	pressText(m, "b")
	if m.sidebarWidth() != 24 || m.sidebarCollapsed() {
		t.Fatal("keyboard did not restore expanded sidebar")
	}
}

func TestSidebarDragResizeAndCollapsedNavigation(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.ModeReportMsg{Mode: ansi.ModeMouseAnyEvent, Value: ansi.ModeReset})
	divider := target(t, m, actSidebarResize, 0)
	m.Update(tea.MouseMotionMsg{X: divider.x, Y: 6, Button: tea.MouseNone})
	if m.pointerShape != "ew-resize" {
		t.Fatal("divider lacks resize cursor")
	}
	click(m, divider)
	m.Update(tea.MouseMotionMsg{X: 31, Y: 6, Button: tea.MouseLeft})
	if m.sidebarWidth() != 32 || m.drag != nil {
		t.Fatal("divider did not resize independently of reordering")
	}
	m.Update(tea.MouseMotionMsg{X: 8, Y: 6, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 8, Y: 6, Button: tea.MouseLeft})
	if !m.sidebarCollapsed() || m.resizingSidebar {
		t.Fatal("small manual resize did not finish collapsed")
	}
	click(m, target(t, m, actWorkspace, 1))
	if m.State.Active != 1 {
		t.Fatal("rail workspace selection failed")
	}
	h := target(t, m, actWorkspace, 1)
	m.Update(tea.MouseMotionMsg{X: h.x + 3, Y: h.y + 1, Button: tea.MouseNone})
	if strings.Contains(ansi.Strip(m.View().Content), "⋯") {
		t.Fatal("hover replaced a collapsed initial with menu dots")
	}
	click(m, hit{x: h.x + 3, y: h.y + 1})
	if m.contextMenuOpen() != nil {
		t.Fatal("left-click opened a hidden collapsed menu")
	}
	m.Update(tea.MouseClickMsg{X: h.x + 3, Y: h.y + 1, Button: tea.MouseRight})
	if m.contextMenuOpen() == nil || m.contextMenuOpen().index != 1 {
		t.Fatal("rail workspace menu failed")
	}
	press(m, tea.KeyEscape, 0)
	m.Update(tea.MouseWheelMsg{X: 2, Y: 5, Button: tea.MouseWheelDown})
	if m.workspaceOffset != 1 {
		t.Fatal("rail wheel did not scroll")
	}
	click(m, target(t, m, actSidebarToggle, 0))
	if m.sidebarWidth() != defaultSidebarWidth {
		t.Fatal("expand did not restore the width the drag started from")
	}
	// Resizing and expanding must keep a useful content area on small terminals.
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 14})
	click(m, target(t, m, actSidebarResize, 0))
	m.Update(tea.MouseReleaseMsg{X: 100, Y: 5, Button: tea.MouseLeft})
	if m.sidebarWidth() != 32 {
		t.Fatal("sidebar swallowed the content area")
	}
	for _, line := range strings.Split(m.View().Content, "\n") {
		if lipgloss.Width(line) > 72 {
			t.Fatal("resizing escaped terminal bounds")
		}
	}
}

func TestCapturedSidebarDragAvoidsHitLayout(t *testing.T) {
	for _, hover := range []bool{false, true} {
		t.Run(map[bool]string{false: "basic", true: "hover"}[hover], func(t *testing.T) {
			m := manyTabs()
			m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
			m.supportsHover = hover
			m.tabOffset = 50
			workspace, tab := m.State.Active, m.current().Active
			divider := target(t, m, actSidebarResize, 0)
			click(m, divider)
			allocations := testing.AllocsPerRun(10, func() {
				m.Update(tea.MouseMotionMsg{X: 24, Y: 6, Button: tea.MouseLeft})
			})
			t.Logf("captured motion allocations: %.0f", allocations)
			if allocations > 64 {
				t.Errorf("captured divider rebuilds unrelated hit layout: %.0f allocations", allocations)
			}
			m.Update(tea.MouseReleaseMsg{X: 24, Y: 6, Button: tea.MouseLeft})
			if m.resizingSidebar || m.sidebarWidth() != 25 || m.tabOffset != 50 || m.State.Active != workspace || m.current().Active != tab || m.focus != workspaces {
				t.Fatal("captured sidebar resize changed navigation or failed to release")
			}
		})
	}
}

// Owner decision (2026-11-23): expanding the sidebar returns the width it had
// before it collapsed, whether it collapsed by its control, by b or by a drag.
func TestSidebarExpandRestoresThePreviousWidth(t *testing.T) {
	t.Parallel()
	m := fixture()
	click(m, target(t, m, actSidebarResize, 0))
	m.Update(tea.MouseReleaseMsg{X: 31, Y: 6, Button: tea.MouseLeft})
	if m.sidebarWidth() != 32 {
		t.Fatalf("dragged to width %d, want 32", m.sidebarWidth())
	}
	click(m, target(t, m, actSidebarToggle, 0))
	if !m.sidebarCollapsed() {
		t.Fatal("the control did not collapse the sidebar")
	}
	click(m, target(t, m, actSidebarToggle, 0))
	if m.sidebarWidth() != 32 {
		t.Fatalf("expanded to width %d, want the width before collapsing, 32", m.sidebarWidth())
	}
	click(m, target(t, m, actSidebarResize, 0))
	m.Update(tea.MouseReleaseMsg{X: 8, Y: 6, Button: tea.MouseLeft})
	if !m.sidebarCollapsed() {
		t.Fatal("the drag did not collapse the sidebar")
	}
	pressText(m, "b")
	if m.sidebarWidth() != 32 {
		t.Fatalf("b expanded to width %d after a drag shut it, want 32", m.sidebarWidth())
	}
}
