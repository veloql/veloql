package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestTabFocusRoundTripPreservesCellsAfterWheel(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	m.composerEnabled = true
	m.composer().collapsed = true
	m.current().Tabs[0].Name = "Request 0000"
	for i := 1; i < 10; i++ {
		m.current().Tabs = append(m.current().Tabs, Tab{Name: fmt.Sprintf("Request %04d", i)})
	}
	m.focus = tabs
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.View()
	for _, button := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
		m.Update(tea.MouseWheelMsg{X: 45, Y: 0, Button: button})
		m.View()
	}
	before := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(m.View().Content).Draw(before, before.Bounds())
	for _, x := range []int{4, 24} {
		m.Update(tea.MouseClickMsg{X: x, Y: 0, Button: tea.MouseLeft})
		m.View()
		m.Update(tea.MouseReleaseMsg{X: x, Y: 0, Button: tea.MouseLeft})
		m.View()
	}
	after := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(m.View().Content).Draw(after, after.Bounds())
	for x := 0; x < m.width; x++ {
		if !before.CellAt(x, 0).Equal(after.CellAt(x, 0)) {
			t.Fatalf("tab cell %d changed on focus round trip: before=%#v after=%#v", x, before.CellAt(x, 0), after.CellAt(x, 0))
		}
	}
}

// Compare the virtualized strip against a stable, fully composed line. Visible
// names must be exactly the requested tab boundary, including at item boundaries.
func TestScrollingKeepsLabelPositions(t *testing.T) {
	t.Parallel()
	for _, width := range []int{72, 100} {
		m := fixture()
		m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		m.current().Tabs = []Tab{{Name: "Request 000"}, {Name: "漢字 café 👋"}, {Name: "A"}, {Name: "a longer request label"}, {Name: "Search"}, {Name: "Look up"}, {Name: "Last request"}}
		var full strings.Builder
		for i := range m.current().Tabs {
			w := m.tabWidth(i) - tabGap
			full.WriteString(padded(" "+m.current().Tabs[i].Name, w-3) + "    ")
		}
		reference := viewport.New(viewport.WithWidth(m.stripWidth()), viewport.WithHeight(tabHeight))
		reference.SetContent(full.String() + strings.Repeat(" ", m.stripWidth()))
		for offset := 0; offset <= m.maxTabOffset(); offset++ {
			m.tabOffset = offset
			content, _ := m.layout()
			row := strings.Split(ansi.Strip(content), "\n")[tabTop+tabHeight/2]
			got := ansi.Cut(row, m.sidebarWidth()+4, m.sidebarWidth()+4+m.stripWidth())
			reference.SetXOffset(m.tabStart(offset))
			want := strings.Split(ansi.Strip(reference.View()), "\n")[tabHeight/2]
			if got != want {
				t.Fatalf("width %d offset %d: got %q, want %q", width, offset, got, want)
			}
		}
	}
}

func TestTabWheelCachedFrameMatchesFreshCells(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	m.current().Tabs[0].Name = "Request 0000"
	for i := 0; i < 2000; i++ {
		m.current().Tabs = append(m.current().Tabs, Tab{Name: "漢字 café request"})
	}
	for _, composerEnabled := range []bool{false, true} {
		m.composerEnabled = composerEnabled
		m.composer().collapsed = true
		for _, width := range []int{72, 100, 140} {
			m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
			for _, scenario := range []struct {
				focus  region
				offset int
			}{{tabs, 0}, {tabs, 80}, {workspaces, 0}, {workspaces, 80}} {
				focus := scenario.focus
				m.focus = focus
				m.scroll(scenario.offset - m.tabOffset)
				m.View()
				for _, button := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelUp, tea.MouseWheelDown} {
					m.Update(tea.MouseWheelMsg{X: m.sidebarWidth() + 10, Y: 0, Button: button})
					cached := uv.NewScreenBuffer(m.width, m.height)
					uv.NewStyledString(m.View().Content).Draw(cached, cached.Bounds())
					fresh := uv.NewScreenBuffer(m.width, m.height)
					content, _ := m.layout()
					uv.NewStyledString(content).Draw(fresh, fresh.Bounds())
					for y := 0; y < m.height; y++ {
						for x := 0; x < m.width; x++ {
							if !cached.CellAt(x, y).Equal(fresh.CellAt(x, y)) {
								t.Fatalf("width %d focus %d cell %d,%d differs: %#v vs %#v", width, focus, x, y, cached.CellAt(x, y), fresh.CellAt(x, y))
							}
						}
					}
				}
			}
		}
	}
}
