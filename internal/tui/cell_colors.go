package tui

import (
	"image/color"

	uv "github.com/charmbracelet/ultraviolet"
)

// Fill only absent colors, preserving component styling and wide glyphs. UV
// owns continuation cells: writing one independently can erase its leading cell.
func fillMissingCellColors(screen uv.Screen, area uv.Rectangle, fg, bg color.Color) {
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; {
			cell := screen.CellAt(x, y)
			if cell == nil {
				cell = &uv.Cell{Content: " ", Width: 1}
			}
			if cell.Style.Bg == nil && bg != nil || cell.Style.Fg == nil && fg != nil {
				cell = cell.Clone()
				if cell.Style.Bg == nil {
					cell.Style.Bg = bg
				}
				if cell.Style.Fg == nil {
					cell.Style.Fg = fg
				}
				screen.SetCell(x, y, cell)
			}
			x += max(1, cell.Width)
		}
	}
}
