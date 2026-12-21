package tui

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// The 256-color ramp setting is process-wide, like the terminal's color depth.
// Tests that change it stay serial: they must not call t.Parallel, and they
// restore the setting on cleanup, before any parallel test resumes.
func setColorProfile(t *testing.T, m *Model, profile colorprofile.Profile) {
	t.Helper()
	m.Update(tea.ColorProfileMsg{Profile: profile})
	t.Cleanup(func() { useANSI256Ramp.Store(false) })
}

// renderedCells passes a frame through the same profile conversion Bubble Tea
// applies on output, then reads the resulting cells back.
func renderedCells(t *testing.T, m *Model, profile colorprofile.Profile) *uv.ScreenBuffer {
	t.Helper()
	content, _ := m.layout()
	var out bytes.Buffer
	w := &colorprofile.Writer{Forward: &out, Profile: profile}
	if _, err := w.WriteString(content); err != nil {
		t.Fatal(err)
	}
	cells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(out.String()).Draw(&cells, cells.Bounds())
	return &cells
}

func cellBg(t *testing.T, cells *uv.ScreenBuffer, x, y int) color256 {
	t.Helper()
	c := cells.CellAt(x, y)
	if c == nil || c.Style.Bg == nil {
		t.Fatalf("no background at %d,%d", x, y)
	}
	if index, ok := c.Style.Bg.(ansi.IndexedColor); ok {
		return color256(index)
	}
	t.Fatalf("background at %d,%d is %T %v, not an indexed color", x, y, c.Style.Bg, c.Style.Bg)
	return 0
}

type color256 int

func tabCellX(t *testing.T, m *Model, index int) (int, int) {
	t.Helper()
	_, hits := m.layout()
	for _, h := range hits {
		if h.action == actTab && h.index == index {
			return h.x + 1, h.y
		}
	}
	t.Fatalf("no tab %d", index)
	return 0, 0
}

// Focused and unfocused tab regions drew the same index (237) in 256 colors.
func TestFocusedAndUnfocusedTabsDifferIn256Colors(t *testing.T) {
	m := fixture() // tab 0 is active; tab 1 is inactive
	setColorProfile(t, m, colorprofile.ANSI256)
	x, y := tabCellX(t, m, 1)
	m.focus = tabs
	focused := cellBg(t, renderedCells(t, m, colorprofile.ANSI256), x, y)
	m.focus = workspaces
	unfocused := cellBg(t, renderedCells(t, m, colorprofile.ANSI256), x, y)
	if focused == unfocused {
		t.Fatalf("inactive tab is %d whether or not the tab region has focus", focused)
	}
}

// The other collisions the review measured: focused region vs dialog panel,
// selection vs divider, and every palette role pair that must stay distinct.
func TestRampKeepsDistinctRolesDistinct(t *testing.T) {
	roles := [][2]string{
		{colors.background, colors.focusedRegionBackground}, {colors.focusedRegionBackground, colors.panelBackground},
		{colors.panelBackground, colors.selection}, {colors.selection, colors.divider}, {colors.divider, colors.tabBackground},
		{colors.tabBackground, colors.focusedTabBackground}, {colors.background, colors.selection}, {colors.background, colors.divider},
		{colors.foreground, colors.secondary}, {colors.secondary, colors.blue},
	}
	useANSI256Ramp.Store(true)
	defer useANSI256Ramp.Store(false)
	for _, pair := range roles {
		a, b := paletteColor(pair[0]), paletteColor(pair[1])
		if a == b {
			t.Errorf("%s and %s share 256-color index %v", pair[0], pair[1], a)
		}
	}
	// Luminance order of the grays is preserved, so shading still reads as depth.
	order := []string{colors.background, colors.focusedRegionBackground, colors.panelBackground, colors.selection, colors.divider, colors.tabBackground, colors.focusedTabBackground}
	last := -1
	for _, hex := range order {
		var index int
		if _, err := fmt.Sscan(ansi256Ramp[hex], &index); err != nil || index <= last {
			t.Errorf("%s maps to %q; want an index above %d", hex, ansi256Ramp[hex], last)
		}
		last = index
	}
}

// The truecolor palette is accepted and must not move.
func TestTruecolorPaletteUnchanged(t *testing.T) {
	useANSI256Ramp.Store(false)
	for hex := range ansi256Ramp {
		if got, want := paletteColor(hex), lipgloss.Color(hex); got != want {
			t.Errorf("%s resolved to %v in truecolor", hex, got)
		}
	}
	m := fixture()
	setColorProfile(t, m, colorprofile.TrueColor)
	x, y := tabCellX(t, m, 1)
	cells := renderedCells(t, m, colorprofile.TrueColor)
	if got := cells.CellAt(x, y).Style.Bg; got != lipgloss.Color(colors.tabBackground) && got != lipgloss.Color(colors.focusedTabBackground) {
		t.Errorf("inactive tab background %v is no longer a palette color", got)
	}
	if strings.Contains(m.View().Content, "48;5;") {
		t.Error("truecolor frame contains indexed backgrounds")
	}
}
