package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestHorizontalRulesMeetSidebarDivider(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{72, 14}, {100, 20}, {160, 45}} {
		for _, sidebar := range []int{collapsedSidebarWidth, defaultSidebarWidth} {
			for _, focus := range []region{workspaces, tabs} {
				m := New(DefaultState())
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				m.setSidebarWidth(sidebar)
				m.focus = focus
				content, _ := m.layout()
				screen := uv.NewScreenBuffer(m.width, m.height)
				uv.NewStyledString(content).Draw(screen, screen.Bounds())
				g := m.requestGeometry()
				for _, y := range []int{g.y + g.split - 2, m.height - 2} {
					rule, join := "▔", dividerJunction
					if y == g.y+g.split-2 {
						rule, join = "▁", lowerDividerJunction
					}
					junction := screen.CellAt(g.x-1, y)
					if junction.Content != join || junction.Width != 1 {
						t.Fatalf("horizontal rule has no edge-aligned junction at %d,%d: %+v", g.x-1, y, junction)
					}
					next := screen.CellAt(g.x, y)
					if next.Content != rule {
						t.Fatal("junction doesn't meet horizontal rule")
					}
					r, g, b, a := junction.Style.Bg.RGBA()
					nr, ng, nb, na := next.Style.Bg.RGBA()
					if r != nr || g != ng || b != nb || a != na {
						t.Fatal("junction background introduces a gutter")
					}
					r, g, b, a = junction.Style.Fg.RGBA()
					nr, ng, nb, na = lipgloss.Color(colors.divider).RGBA()
					if r != nr || g != ng || b != nb || a != na {
						t.Fatal("junction changed divider color")
					}
					for _, dy := range []int{-1, 1} {
						if screen.CellAt(m.sidebarWidth()-1, y+dy).Content != "▏" {
							t.Fatal("junction broke vertical continuity")
						}
					}
				}
				h := target(t, m, actSidebarResize, 0)
				if h.x != m.sidebarWidth()-1 || h.width != 1 || h.height != m.height {
					t.Fatal("junction changed sidebar drag target")
				}
			}
		}
	}
}
