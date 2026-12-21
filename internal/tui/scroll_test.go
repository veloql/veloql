package tui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func manyTabs() *Model {
	m := fixture()
	m.current().Tabs = nil
	for i := 0; i < 200; i++ {
		m.current().Tabs = append(m.current().Tabs, Tab{Name: fmt.Sprintf("Request %03d", i)})
	}
	return m
}

func TestWheelMovesImmediatelyAndRoundTrips(t *testing.T) {
	t.Parallel()
	for _, y := range []int{0, tabTop, tabBarHeight - 1} {
		m := manyTabs()
		m.focus = tabs
		m.scroll(40)
		// Target the spacing between tabs, not an item hit.
		h := target(t, m, actTab, 41)
		x := h.x - 1
		for i := 0; i < 100; i++ {
			m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelRight})
			if m.tabOffset != 41 {
				t.Fatalf("row %d, cycle %d: right moved to %d, want 41", y, i, m.tabOffset)
			}
			_, cmd := m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelLeft})
			if m.tabOffset != 40 {
				t.Fatalf("row %d, cycle %d: reversal moved to %d, want 40", y, i, m.tabOffset)
			}
			if cmd != nil {
				if _, ok := cmd().(tea.RawMsg); !ok {
					t.Fatal("scrolling scheduled work after a round trip")
				}
			}
			m.View()
			if m.tabOffset != 40 {
				t.Fatal("rendering changed scroll position")
			}
		}
		if m.current().Active != 0 {
			t.Fatal("scrolling changed selection")
		}
	}
}

func TestWheelBurstsAxesAndModalIsolation(t *testing.T) {
	t.Parallel()
	m := manyTabs()
	for i := 0; i < 20; i++ {
		m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelRight})
	}
	if m.tabOffset != 20 {
		t.Fatal("lost burst travel")
	}
	m.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: tea.MouseWheelDown})
	if m.tabOffset != 20 || m.workspaceOffset != 1 {
		t.Fatal("scroll axes leaked")
	}
	m.Update(tea.MouseWheelMsg{X: 40, Y: tabBarHeight, Button: tea.MouseWheelRight})
	if m.tabOffset != 20 {
		t.Fatal("wheel below the bar scrolled tabs")
	}
	m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelUp})
	if m.tabOffset != 19 {
		t.Fatal("vertical wheel over the bar did not scroll horizontally")
	}
	m.startName(actNewTab)
	m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelRight})
	if m.tabOffset != 19 {
		t.Fatal("modal leaked wheel input")
	}
}

func TestScrollControlsAndLimits(t *testing.T) {
	t.Parallel()
	m := manyTabs()
	click(m, target(t, m, actScrollRight, 0))
	if m.tabOffset != 1 {
		t.Fatal("chevron should move one tab")
	}
	m.focus = tabs
	distance := max(1, (m.stripWidth()-1)/m.tabWidth(0))
	press(m, tea.KeyPgDown, 0)
	if m.tabOffset != 1+distance {
		t.Fatal("page down did not page")
	}
	m.scroll(100000)
	if m.tabOffset != m.maxTabOffset() {
		t.Fatal("right limit not reached")
	}
	last := len(m.current().Tabs) - 1
	h := target(t, m, actTab, last)
	if h.width != m.tabWidth(last)-tabGap {
		t.Fatal("right limit left the final label clipped")
	}
	// Reversing at an edge must respond to the very next event.
	m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelLeft})
	if m.tabOffset != m.maxTabOffset()-1 {
		t.Fatal("reversal at right edge failed")
	}
	m.scroll(-100000)
	if m.tabOffset != 0 {
		t.Fatal("left limit not reached")
	}
	m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelRight})
	if m.tabOffset != 1 {
		t.Fatal("reversal at left edge failed")
	}
}

func BenchmarkManyTabWheelAndView(b *testing.B) {
	m := manyTabs()
	m.scroll(80)
	direction := tea.MouseWheelRight
	b.ReportAllocs()
	for b.Loop() {
		m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: direction})
		m.View()
		// Reverse through the interior on every event; never measure a clamp.
		if direction == tea.MouseWheelRight {
			direction = tea.MouseWheelLeft
		} else {
			direction = tea.MouseWheelRight
		}
	}
}
