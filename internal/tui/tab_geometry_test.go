package tui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
)

func manyTabsModel(n int) *Model {
	w := Workspace{Name: "Large"}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("Request %04d", i)
		if i%7 == 0 {
			name = fmt.Sprintf("漢字 café %04d", i)
		}
		w.Tabs = append(w.Tabs, Tab{Name: name})
	}
	m := New(State{Workspaces: []Workspace{w}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.focus = tabs
	return m
}

// Reference implementation: re-measure every tab, as the code did before the cache.
func naiveTabWidth(m *Model, i int) int {
	return min(28, min(m.stripWidth(), lipgloss.Width(cleanName(m.current().Tabs[i].Name))+6+tabGap))
}

func TestTabGeometryMatchesMeasurementAfterRenameAndReorder(t *testing.T) {
	m := manyTabsModel(300)
	check := func(label string) {
		t.Helper()
		sum := 0
		for i := range m.current().Tabs {
			if got, want := m.tabWidth(i), naiveTabWidth(m, i); got != want {
				t.Fatalf("%s: tab %d width %d, want %d", label, i, got, want)
			}
			if got := m.tabStart(i); got != sum {
				t.Fatalf("%s: tab %d start %d, want %d", label, i, got, sum)
			}
			sum += naiveTabWidth(m, i)
		}
		if got := m.tabStart(len(m.current().Tabs)); got != sum {
			t.Fatalf("%s: end %d, want %d", label, got, sum)
		}
	}
	check("initial")
	m.current().Tabs[5].Name = "a much longer renamed tab that is clipped to the maximum"
	check("rename")
	tabsList := m.current().Tabs
	tabsList[1], tabsList[2] = tabsList[2], tabsList[1]
	tabsList[10].Name = "x"
	check("reorder")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	check("resize")
	m.current().Tabs = append(m.current().Tabs, Tab{Name: "appended"})
	check("append")
}

func TestJumpAcrossTwoThousandTabsUnderOneMillisecond(t *testing.T) {
	m := manyTabsModel(2000)
	m.selectIndex(0)
	const jumps = 200
	start := time.Now()
	for i := 0; i < jumps; i++ {
		m.selectIndex((i * 977) % 2000)
	}
	per := time.Since(start) / jumps
	t.Logf("%v per jump", per)
	if per >= time.Millisecond {
		t.Fatalf("jump across 2000 tabs took %v; want under 1ms", per)
	}
}
