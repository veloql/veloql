package tui

import (
	tea "charm.land/bubbletea/v2"
	"testing"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// paint writes text-only styles straight to cells. Those cells must be the
// ones drawing style.Render(text) there gives, inside and outside a dialog.
func TestPaintCellsMatchStyleRender(t *testing.T) {
	t.Parallel()
	styles := map[string]lipgloss.Style{
		"plain":     lipgloss.NewStyle(),
		"surface":   surface(colors.foreground, colors.background),
		"fg only":   lipgloss.NewStyle().Foreground(paletteColor(colors.blue)),
		"bg only":   lipgloss.NewStyle().Background(paletteColor(colors.selection)),
		"bold":      surface(colors.secondary, colors.sidebarBackground).Bold(true),
		"attrs":     surface(colors.foreground, colors.panelBackground).Italic(true).Faint(true).Blink(true),
		"reverse":   surface(colors.onAccentButton, colors.blue).Bold(true).Reverse(true),
		"underline": surface(colors.foreground, colors.focusedCancel).Underline(true),
		"padded":    surface(colors.foreground, colors.background).Padding(0, 1),
	}
	texts := []string{"", "x", "  Cancel  ", "workspaces", "中文 tab", "café", "café", "👍 ok", "a\tb", "\x1b[1mbold\x1b[m"}
	for name, style := range styles {
		for _, text := range texts {
			for _, bounded := range []bool{false, true} {
				m := fixture()
				m.Update(tea.WindowSizeMsg{Width: 40, Height: 4})
				direct := m.newScene(false)
				rendered := scene{width: 40, height: 4, canvas: lipgloss.NewCanvas(40, 4)}
				if bounded {
					bounds := uv.Rect(1, 1, 38, 2)
					direct.contentBounds, rendered.contentBounds = &bounds, &bounds
				}
				direct.paint(2, 1, text, style, actNone, 0)
				// The Render path: what paint did for every style before.
				rendered.paintRendered(2, 1, text, style)
				for y := 0; y < 4; y++ {
					for x := 0; x < 40; x++ {
						a, b := direct.canvas.CellAt(x, y), rendered.canvas.CellAt(x, y)
						if !a.Equal(b) {
							t.Fatalf("%s %q bounded=%v: cell %d,%d = %+v, Render gives %+v", name, text, bounded, x, y, a, b)
						}
					}
				}
			}
		}
	}
}
