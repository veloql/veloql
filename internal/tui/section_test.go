package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestTabSectionBlankCellsKeepBackground(t *testing.T) {
	t.Parallel()
	for _, focus := range []region{workspaces, tabs} {
		m := New(DefaultState())
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
		m.focus = focus
		content, hits := m.layout()
		screen := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(content).Draw(screen, screen.Bounds())
		expected := colors.sectionBackground
		if focus == tabs {
			expected = colors.focusedRegionBackground // the focused pane's tint (Panes)
		}
		wr, wg, wb, wa := lipgloss.Color(expected).RGBA()
		for y := 0; y < tabBarHeight; y++ {
			for x := m.sidebarWidth(); x < m.width; x++ {
				item := false
				for _, h := range hits {
					if h.action == actTab && y >= h.y && y < h.y+h.height && x >= h.x && x < h.x+h.width {
						item = true
						break
					}
				}
				if item || x == m.sidebarWidth() && y == tabTop+tabHeight/2 {
					continue // a tab, or pane 2's number (TestEveryPaneShowsItsNumberAndFocusIsAChip)
				}
				cell := screen.CellAt(x, y)
				if cell == nil || cell.Style.Bg == nil {
					t.Fatalf("focus %d: blank section cell (%d,%d) has no background", focus, x, y)
				}
				r, g, b, a := cell.Style.Bg.RGBA()
				if r != wr || g != wg || b != wb || a != wa {
					t.Fatalf("focus %d: section cell (%d,%d) background got %v, want %s", focus, x, y, cell.Style.Bg, expected)
				}
			}
		}
	}
}

func TestSectionDividersMatchAdjacentBackground(t *testing.T) {
	t.Parallel()
	for _, focus := range []region{workspaces, tabs} {
		for _, width := range []int{defaultSidebarWidth, collapsedSidebarWidth} {
			m := New(DefaultState())
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
			m.setSidebarWidth(width)
			m.focus = focus
			screen := uv.NewScreenBuffer(m.width, m.height)
			uv.NewStyledString(m.View().Content).Draw(screen, screen.Bounds())
			wr, wg, wb, wa := lipgloss.Color(colors.background).RGBA()
			check := func(x, y int) {
				t.Helper()
				cell := screen.CellAt(x, y)
				if cell == nil || cell.Style.Bg == nil {
					t.Fatalf("divider cell (%d,%d) has no explicit background", x, y)
				}
				r, g, b, a := cell.Style.Bg.RGBA()
				if r != wr || g != wg || b != wb || a != wa {
					t.Fatalf("focus %d width %d: section color spills into divider at (%d,%d)", focus, width, x, y)
				}
			}
			for y := 0; y < m.height; y++ {
				dividerCell := screen.CellAt(m.sidebarWidth()-1, y)
				neighbor := screen.CellAt(m.sidebarWidth(), y)
				if isPaneNumberChip(neighbor) {
					neighbor = screen.CellAt(m.sidebarWidth()+1, y) // the pane beyond its number chip
				}
				if dividerCell.Style.Bg == nil || neighbor.Style.Bg == nil {
					t.Fatal("unpainted divider or adjacent cell")
				}
				dr, dg, db, da := dividerCell.Style.Bg.RGBA()
				nr, ng, nb, na := neighbor.Style.Bg.RGBA()
				g := m.requestGeometry()
				inputRow := g.y + g.split - 1
				if m.request().variablesCollapsed {
					inputRow++
				}
				if y == inputRow {
					nr, ng, nb, na = lipgloss.Color(colors.background).RGBA()
				}
				if dr != nr || dg != ng || db != nb || da != na {
					t.Fatalf("divider background differs from right pane at row %d", y)
				}
				expected := "▏"
				if neighbor.Content == "▔" {
					expected = dividerJunction
				}
				if neighbor.Content == "▁" {
					expected = lowerDividerJunction
				}
				if screen.CellAt(m.sidebarWidth()-1, y).Content != expected {
					t.Fatalf("sidebar divider missing at row %d", y)
				}
			}
			for x := m.sidebarWidth(); x < m.width; x++ {
				check(x, m.height-2)
			}
		}
	}
}

func TestHelpDialogBackgroundIsUniform(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.pushOverlay(&helpOverlay{m: m})
	screen := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(m.View().Content).Draw(screen, screen.Bounds())
	width, height := 66, 11
	left, top := (m.width-width)/2, (m.height-height)/2
	_, hits := m.layout()

	for y := top; y < top+height; y++ {
		for x := left + 1; x < left+width-1; x++ {
			cell := screen.CellAt(x, y)
			if cell == nil || cell.Style.Bg == nil {
				t.Fatalf("help cell (%d,%d) has an unpainted background", x, y)
			}
			want := lipgloss.Color(colors.panelBackground)
			for _, h := range hits {
				inside := x >= h.x && x < h.x+h.width && y >= h.y && y < h.y+max(1, h.height)
				switch {
				case !inside:
				case h.action == actHelpPage && h.index == m.helpPage:
					want = lipgloss.Color(colors.selection)
				case h.action == actHelpStart && h.index == m.helpChoice: // a focused button
					want = lipgloss.Color(colors.focusedCancel)
				case h.action == actHelpStart: // a button
					want = lipgloss.Color(colors.nameField)
				}
			}
			wr, wg, wb, wa := want.RGBA()
			r, g, b, a := cell.Style.Bg.RGBA()
			if r != wr || g != wg || b != wb || a != wa {
				t.Fatalf("help cell (%d,%d) has a different background", x, y)
			}
		}
	}
}

func TestHelpKeepsSectionDividerColors(t *testing.T) {
	t.Parallel()
	m := fixture()
	before := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(m.View().Content).Draw(before, before.Bounds())
	m.pushOverlay(&helpOverlay{m: m})
	after := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(m.View().Content).Draw(after, after.Bounds())
	check := func(x, y int) {
		t.Helper()
		if !before.CellAt(x, y).Style.Equal(&after.CellAt(x, y).Style) {
			t.Fatalf("help changed divider colors at (%d,%d)", x, y)
		}
	}
	for x := m.sidebarWidth(); x < m.width; x++ {
		check(x, m.height-2)
	}
	check(m.sidebarWidth()-1, 0)
	check(m.sidebarWidth()-1, m.height-1)
}

func TestHelpKeepsActiveItemHighlights(t *testing.T) {
	t.Parallel()
	for _, collapsed := range []bool{false, true} {
		m := fixture()
		if collapsed {
			m.toggleSidebar()
		}
		workspace := target(t, m, actWorkspace, m.State.Active)
		tab := target(t, m, actTab, m.current().Active)
		before := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(m.View().Content).Draw(before, before.Bounds())
		m.pushOverlay(&helpOverlay{m: m})
		after := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(m.View().Content).Draw(after, after.Bounds())
		for _, point := range [][2]int{{workspace.x + 3, workspace.y + 1}, {tab.x + 1, tab.y}} {
			x, y := point[0], point[1]
			if !before.CellAt(x, y).Style.Equal(&after.CellAt(x, y).Style) {
				t.Fatalf("collapsed %t: help removed active highlight at (%d,%d)", collapsed, x, y)
			}
		}
	}
}
