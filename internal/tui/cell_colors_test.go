package tui

import (
	"testing"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestMissingCellColorsPreservesWideGlyphAndExplicitStyle(t *testing.T) {
	t.Parallel()
	screen := uv.NewScreenBuffer(5, 2)
	style := surface(colors.blue, colors.selection).Bold(true)
	uv.NewStyledString(style.Render("界")).Draw(screen, screen.Bounds())
	before := screen.CellAt(0, 0).Clone()
	fillMissingCellColors(screen, screen.Bounds(), lipgloss.Color(colors.foreground), lipgloss.Color(colors.background))
	if !screen.CellAt(0, 0).Equal(before) || screen.CellAt(0, 0).Width != 2 {
		t.Fatal("normalization changed a wide styled glyph")
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 5; {
			cell := screen.CellAt(x, y)
			if cell == nil || cell.Style.Fg == nil || cell.Style.Bg == nil {
				t.Fatalf("missing color at %d,%d", x, y)
			}
			x += max(1, cell.Width)
		}
	}
}
