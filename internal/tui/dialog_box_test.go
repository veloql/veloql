package tui

import (
	"testing"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// A dialog box paints the cells of its Lip Gloss rendering, whether it is
// rendered or reused, over a frame that is not blank and clipped at the
// screen's edges.
func TestDialogBoxPaintsItsRenderedCells(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width, m.height = 90, 30
	for _, c := range []struct{ x, y, w, h int }{{4, 3, 64, 20}, {13, 9, 54, 11}, {0, 0, 90, 30}, {70, 25, 40, 10}, {4, 3, 64, 20}} {
		for _, border := range []string{colors.dialogBorder, colors.blue} {
			want := lipgloss.NewCanvas(m.width, m.height)
			got := lipgloss.NewCanvas(m.width, m.height)
			for _, canvas := range []*lipgloss.Canvas{want, got} {
				uv.NewStyledString(surface(colors.blue, colors.background).Render("xyz")).Draw(canvas, uv.Rect(c.x+1, c.y+1, 3, 1))
			}
			box := surface(colors.foreground, colors.panelBackground).Border(lipgloss.RoundedBorder()).BorderForeground(paletteColor(border)).BorderBackground(paletteColor(colors.panelBackground)).Width(c.w).Height(c.h)
			rendered := box.Render("")
			uv.NewStyledString(rendered).Draw(want, uv.Rect(c.x, c.y, lipgloss.Width(rendered), lipgloss.Height(rendered)))
			s := scene{width: m.width, height: m.height, canvas: got, styles: map[paintStyleKey]uv.Style{}}
			m.openDialog(&s, nil, c.x, c.y, c.w, c.h, border)
			for y := 0; y < m.height; y++ {
				for x := 0; x < m.width; x++ {
					w, g := want.CellAt(x, y), got.CellAt(x, y)
					if (w == nil) != (g == nil) || (w != nil && !w.Equal(g)) {
						t.Fatalf("box %+v border %s: (%d, %d) is %q %v, want %q %v", c, border, x, y, cellContent(g), g, cellContent(w), w)
					}
				}
			}
		}
	}
}

func cellContent(c *uv.Cell) string {
	if c == nil {
		return "<nil>"
	}
	return c.Content
}

// Each palette row fits inside the box: its keys end one cell before the
// right border, whole, never cut to an ellipsis.
func TestPaletteRowsKeepTheirKeysInsideTheBox(t *testing.T) {
	m := hostFixture(t)
	m.openPalette(false)
	d := m.overlays[len(m.overlays)-1].(*paletteDialog)
	x, y, width, _, _ := d.geometry()
	frame := m.frameCells()
	for i, item := range d.visible()[:3] {
		p := item.(paletteItem)
		row := y + 3 + i
		right := x + width - 3
		var got string
		for c := right - lipgloss.Width(p.keys) + 1; c <= right; c++ {
			got += frame.CellAt(c, row).Content
		}
		if got != p.keys {
			t.Errorf("row %q: keys ending at column %d read %q, want %q", p.title, right, got, p.keys)
		}
		if border := frame.CellAt(x+width-1, row).Content; border != "│" {
			t.Errorf("row %q: right border cell is %q", p.title, border)
		}
	}
}
