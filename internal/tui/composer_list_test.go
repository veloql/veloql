package tui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/veloql/veloql/internal/composer"
)

func listFixture(count, height int) *composerList {
	rows := make([]*composerNode, count)
	for i := range rows {
		rows[i] = &composerNode{row: &composer.Row{Key: fmt.Sprint(i)}, label: fmt.Sprintf("row %02d", i), enumerator: "│ "}
	}
	text := surface(colors.foreground, colors.background)
	return newComposerList(rows, 12, height, composerListStyles{node: text, root: text.Bold(true), selected: surface(colors.blue, colors.selection), enumerator: surface(colors.divider, colors.background), indenter: surface(colors.divider, colors.background)})
}

// Q9: moving keeps two rows of context around the selection; the wheel
// scrolls without moving it; offsets clamp to the rows.
func TestComposerListScrollsAroundTheSelection(t *testing.T) {
	t.Parallel()
	l := listFixture(30, 6)
	for range 4 {
		l.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if l.YOffset() != 4 || l.ViewportYOffset() != 1 {
		t.Fatalf("after 4 downs: selected %d top %d, want 4 and 1", l.YOffset(), l.ViewportYOffset())
	}
	l.SetViewportYOffset(100)
	if l.YOffset() != 4 || l.ViewportYOffset() != 24 {
		t.Fatalf("a wheel past the end: selected %d top %d, want 4 and 24", l.YOffset(), l.ViewportYOffset())
	}
	l.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if l.YOffset() != 3 || l.ViewportYOffset() != 1 {
		t.Fatalf("up from an offscreen selection: selected %d top %d, want 3 and 1", l.YOffset(), l.ViewportYOffset())
	}
	l.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if l.YOffset() != 29 || l.ViewportYOffset() != 24 {
		t.Fatalf("End: selected %d top %d", l.YOffset(), l.ViewportYOffset())
	}
	// The selected row has the selection colors in every cell of its line.
	screen := uv.NewScreenBuffer(12, 6)
	uv.NewStyledString(l.View()).Draw(screen, screen.Bounds())
	for x := 2; x < 12; x++ {
		if cell := screen.CellAt(x, 5); cell.Style.Bg == nil || fmt.Sprint(cell.Style.Bg) != fmt.Sprint(paletteColor(colors.selection)) {
			t.Fatalf("selected row cell %d background %v", x, cell.Style.Bg)
		}
	}
	if cell := screen.CellAt(2, 4); fmt.Sprint(cell.Style.Bg) == fmt.Sprint(paletteColor(colors.selection)) {
		t.Fatal("an unselected row has the selection background")
	}
}
