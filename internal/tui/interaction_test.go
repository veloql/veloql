package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestTabWheelAcrossStripHeight(t *testing.T) {
	t.Parallel()
	for _, y := range []int{0} {
		m := fixture()
		m.Update(tea.MouseWheelMsg{X: 40, Y: y, Button: tea.MouseWheelRight})
		if m.tabOffset == 0 {
			t.Fatalf("horizontal wheel over tab strip row %d did not scroll", y)
		}
	}
}

func TestHoverIconsAndPointerShapes(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.ModeReportMsg{Mode: ansi.ModeMouseAnyEvent, Value: ansi.ModeReset})
	if m.View().MouseMode != tea.MouseModeAllMotion {
		t.Fatal("hover reporting disabled")
	}
	if n := strings.Count(ansi.Strip(m.View().Content), "⋯"); n != 0 {
		t.Fatalf("got %d menu icons before hover, want none", n)
	}
	for _, action := range []string{"workspace", "tab"} {
		h := target(t, m, uiActionNamed(action), 1)
		m.Update(tea.MouseMotionMsg{X: h.x + 1, Y: h.y, Button: tea.MouseNone})
		if n := strings.Count(ansi.Strip(m.View().Content), "⋯"); n != 1 {
			t.Fatalf("hover shows %d menus", n)
		}
		if m.pointerShape != "pointer" {
			t.Fatal("item has wrong pointer")
		}
	}
	m.Update(tea.MouseMotionMsg{X: 40, Y: 8, Button: tea.MouseNone})
	if m.pointerShape != "default" {
		t.Fatal("empty content has wrong pointer")
	}
	press(m, tea.KeyF2, 0)
	h := target(t, m, actNameInput, 0)
	m.Update(tea.MouseMotionMsg{X: h.x, Y: h.y, Button: tea.MouseNone})
	if m.pointerShape != "text" {
		t.Fatal("input needs a text pointer")
	}
	m.Update(tea.BlurMsg{})
	if m.pointerKnown || m.pointerShape != "default" {
		t.Fatal("blur left stale hover")
	}
}

func TestRemoveMenuPreservesSelectionAndValidState(t *testing.T) {
	t.Parallel()
	for _, kind := range []region{workspaces, tabs} {
		for _, index := range []int{0, 2, 4} {
			t.Run(fmt.Sprintf("%d-%d", kind, index), func(t *testing.T) {
				m := fixture()
				m.State.Active = 2
				m.current().Active = 2
				action, prefix := "workspace", "workspace"
				if kind == tabs {
					action, prefix = "tab", "tab"
				}
				h := target(t, m, uiActionNamed(action), index)
				m.Update(tea.MouseClickMsg{X: h.x + 1, Y: h.y, Button: tea.MouseRight})
				click(m, target(t, m, uiActionNamed("remove-"+prefix), 4))
				if err := m.State.Validate(); err != nil {
					t.Fatal(err)
				}
				name, want := m.current().Name, "Workspace 2"
				if kind == tabs {
					name, want = m.current().Tabs[m.current().Active].Name, "Query 2"
				}
				if index == 2 {
					if kind == tabs {
						want = "Query 3"
					} else {
						want = "Workspace 3"
					}
				}
				if name != want {
					t.Fatalf("selected %q, want %q", name, want)
				}
				if m.contextMenuOpen() != nil || m.drag != nil {
					t.Fatal("removal left stale interaction")
				}
			})
		}
	}
	m := New(DefaultState())
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	for _, kind := range []region{tabs, workspaces} {
		m.removeTarget(contextMenu{kind: kind})
		if err := m.State.Validate(); err != nil {
			t.Fatal(err)
		}
		m.View()
	}
}

func TestKeyboardRemoveMenu(t *testing.T) {
	t.Parallel()
	m := fixture()
	press(m, 'm', 0)
	for i := 0; i < 4; i++ {
		press(m, tea.KeyDown, 0)
	}
	press(m, tea.KeyEnter, 0)
	if len(m.State.Workspaces) != 19 || m.current().Name != "Workspace 1" {
		t.Fatal("keyboard removal failed")
	}
}

func TestTabScrollingBoundariesAndClippedHits(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.current().Tabs[0].Name = "漢字 café 👋"
	m.focus = tabs
	m.scroll(1)
	h := target(t, m, actTab, 1)
	if h.x != m.sidebarWidth()+4 {
		t.Fatal("first visible tab did not start whole at the left edge")
	}
	for _, offset := range []int{1, m.maxTabOffset() - 1, m.maxTabOffset()} {
		m.tabOffset = offset
		_, hits := m.layout()
		for _, h := range hits {
			if strings.HasPrefix(h.action.String(), "tab") && (h.x < m.sidebarWidth()+4 || h.x+h.width > m.sidebarWidth()+4+m.stripWidth()) {
				t.Fatalf("clipped hit escaped strip: %+v", h)
			}
		}
		target(t, m, actNewTab, 0)
	}
	m.scroll(10000)
	if m.tabOffset != m.maxTabOffset() {
		t.Fatal("overscrolled right")
	}
	target(t, m, actTab, len(m.current().Tabs)-1)
	m.scroll(-10000)
	if m.tabOffset != 0 {
		t.Fatal("overscrolled left")
	}
	// Native wheel bursts retain every tab of displacement and don't activate tabs.
	for i := 0; i < 20; i++ {
		m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelDown})
	}
	if m.tabOffset != min(20, m.maxTabOffset()) || m.current().Active != 0 {
		t.Fatal("wheel burst lost displacement or changed selection")
	}
	m.focus = workspaces
	m.scroll(10000)
	if m.workspaceOffset != len(m.State.Workspaces)*workspaceHeight-m.listHeight() {
		t.Fatal("overscrolled down")
	}
	m.scroll(-10000)
	if m.workspaceOffset != 0 {
		t.Fatal("overscrolled up")
	}
}

func TestClickPanePaddingChangesFocusWithoutSelection(t *testing.T) {
	t.Parallel()
	m := fixture()
	first := target(t, m, actTab, 0)
	for _, point := range []tea.Mouse{
		{X: m.width - 2, Y: 0},                 // Container padding.
		{X: first.x + first.width, Y: first.y}, // Gap between tabs.
		{X: 40, Y: 8},                          // Empty content pane.
	} {
		m.focus = workspaces
		m.Update(tea.MouseClickMsg{X: point.X, Y: point.Y, Button: tea.MouseLeft})
		if m.focus != tabs || m.State.Active != 0 || m.current().Active != 0 {
			t.Fatal("main pane click failed to focus without selecting")
		}
		m.Update(tea.MouseClickMsg{X: 2, Y: 1, Button: tea.MouseLeft})
		if m.focus != workspaces || m.State.Active != 0 || m.current().Active != 0 {
			t.Fatal("sidebar padding click failed to focus without selecting")
		}
	}
}
