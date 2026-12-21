package tui

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type touchScreen struct{ *uv.RenderBuffer }

func (touchScreen) WidthMethod() uv.WidthMethod { return ansi.GraphemeWidth }

func testFrame(text string) *lipgloss.Canvas {
	c := lipgloss.NewCanvas(12, 3)
	uv.NewStyledString(text).Draw(c, c.Bounds())
	return c
}

// copyFrame leaves the screen as clearing it and drawing the frame did,
// including blanks over earlier text and wide characters, and touches only
// the lines whose cells change, so an unchanged frame costs Render nothing.
func TestCopyFrameTouchesOnlyChangedLines(t *testing.T) {
	before := testFrame("old text\nsecond line\nthird")
	frame := testFrame("ab  世x\n\nthird")

	got := touchScreen{uv.NewRenderBuffer(12, 3)}
	copyFrame(got, before)
	copyFrame(got, frame)
	want := touchScreen{uv.NewRenderBuffer(12, 3)}
	frame.Draw(want, want.Bounds())
	for y := 0; y < 3; y++ {
		for x := 0; x < 12; x++ {
			g, w := got.CellAt(x, y), want.CellAt(x, y)
			if !g.Equal(w) {
				t.Fatalf("cell %d,%d = %+v, want %+v", x, y, g, w)
			}
		}
	}

	got.Touched = make([]*uv.LineData, 3)
	copyFrame(got, frame)
	if n := got.TouchedLines(); n != 0 {
		t.Fatalf("copying an unchanged frame touched %d lines, want 0", n)
	}
	copyFrame(got, testFrame("ab  世y\n\nthird"))
	if n := got.TouchedLines(); n != 1 || got.Touched[0] == nil {
		t.Fatalf("one changed cell on line 0 touched %d lines (line 0: %v), want only line 0", n, got.Touched[0] != nil)
	}
}

// patch writes a row's change only where the screen still shows the cells it
// expects, so an echo never draws over something painted on top, such as a
// dialog; then it writes just that change and the cursor.
func TestTerminalPatchWritesOnlyOverExpectedCells(t *testing.T) {
	var out bytes.Buffer
	screen := uv.NewTerminalScreen(&out, []string{"TERM=xterm-256color"})
	screen.Resize(12, 3)
	ts := &terminalScreen{screen: screen, started: true, shown: true}
	uv.NewStyledString("ab }").Draw(screen, screen.Bounds())
	screen.Render()
	_ = screen.Flush()
	out.Reset()
	cell := func(s string) uv.Cell { return uv.Cell{Content: s, Width: 1} }
	before := []uv.Cell{cell(" "), cell("}")}
	after := []uv.Cell{cell("c"), cell(" "), cell("}")}
	cursor := tea.NewCursor(3, 0)

	ts.patch(2, 0, []uv.Cell{cell("X"), cell("}")}, after, cursor, true)
	if out.Len() != 0 || screen.CellAt(2, 0).Content != " " {
		t.Fatalf("a patch over unexpected cells wrote %q", out.String())
	}
	ts.patch(2, 0, before, after, cursor, true)
	if got := screen.CellAt(2, 0).Content + screen.CellAt(3, 0).Content + screen.CellAt(4, 0).Content; got != "c }" {
		t.Fatalf("patched row %q, want %q", got, "c }")
	}
	if !strings.Contains(out.String(), "c }") || ts.cursor == nil || ts.cursor.X != 3 || ts.cursor.Y != 0 {
		t.Fatalf("patch wrote %q with cursor %+v, want the cells and the cursor at 3,0", out.String(), ts.cursor)
	}
}
