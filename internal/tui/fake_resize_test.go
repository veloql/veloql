package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// viewCells draws the model's current frame into a cell buffer.
func viewCells(m *Model) *uv.ScreenBuffer {
	buf := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(m.View().Content).Draw(&buf, buf.Bounds())
	return &buf
}

// cellsText reads n cells of one row, as the terminal would show them.
func cellsText(buf *uv.ScreenBuffer, x, y, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if c := buf.CellAt(x+i, y); c != nil {
			b.WriteString(c.Content)
		}
	}
	return b.String()
}

// Dragging a divider never blanks a pane: every frame shows the first row of
// text at the pane's origin (checked on cells, not on the encoded string).
// The fake holds each redraw back, as a real Neovim lags behind the resize, so
// the frame drawn while the new size is still pending is checked too, and again
// once the redraw lands.
func TestFakeDividerResizeNeverBlank(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	f.holdRedraws()
	m.View()
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	check := func(when string, offset int) {
		t.Helper()
		pane, _ := m.editorPane("query")
		if got := cellsText(viewCells(m), pane.x, pane.y, len("row 0001")); got != "row 0001" {
			t.Fatalf("query blank %s offset=%d: first cells %q", when, offset, got)
		}
	}
	lagged := false
	for _, offset := range []int{8, -5, 12, 0} {
		m.Update(tea.MouseMotionMsg{X: g.x + g.query + offset, Y: g.y + 3, Button: tea.MouseLeft})
		pane, _ := m.editorPane("query")
		if grid := m.neovimEditor.frame.grids[pane2grid(m, "query")]; grid.width != pane.width {
			lagged = true // the pane moved and its grid has not caught up
		}
		check("while the redraw is pending", offset)
		f.releaseRedraws()
		check("after the redraw lands", offset)
	}
	if !lagged {
		t.Fatal("the fake never lagged behind the resize, so the pending frame was not exercised")
	}
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
}

// After a divider drag settles, every editor grid has its pane's size and text.
func TestFakeDividerResizeSettledFrame(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: g.x + g.query + 8, Y: g.y + 3, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query + 8, Y: g.y + 3, Button: tea.MouseLeft})
	for _, name := range []string{"query", "variables", "response"} {
		pane, _ := m.editorPane(name)
		grid, ok := m.neovimEditor.frame.grids[pane2grid(m, name)]
		if !ok || grid.width != pane.width || grid.height != pane.height-1 || firstRowCell(m, name) != "row 0001" {
			t.Fatalf("%s grid %dx%d does not match its %dx%d pane (first row %q)", name, grid.width, grid.height, pane.width, pane.height-1, firstRowCell(m, name))
		}
	}
}

// Both editors keep at least a usable height at the vertical divider's limits.
func TestFakeVerticalDividerKeepsBothEditorsAtLimits(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	h := target(t, m, actRequestVertical, 0)
	m.Update(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
	for _, y := range []int{0, 1000, h.y} {
		m.Update(tea.MouseMotionMsg{X: h.x, Y: y, Button: tea.MouseLeft})
		for _, name := range []string{"query", "variables"} {
			if pane, ok := m.editorPane(name); !ok || pane.height < 2 {
				t.Fatalf("%s disappeared at divider y=%d", name, y)
			}
		}
	}
	m.Update(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
}

// Resizing sends window geometry only: no pane reconfiguration, no session
// save, no focus change, and the editor ends at the dragged width.
func TestFakeDividerGeometryDoesNotReinitializeOrSave(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	configures, saves := len(f.callsTo("veloql_configure_panes")), len(f.callsTo("veloql_save_session"))
	beforeFocus := m.contentFocus
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	for _, offset := range []int{8, -6, 0} {
		m.Update(tea.MouseMotionMsg{X: g.x + g.query + offset, Y: g.y + 3, Button: tea.MouseLeft})
		var width int
		for _, c := range f.configs {
			if c["name"] == "query" {
				width = c["width"].(int)
			}
		}
		if width != g.query+offset {
			t.Fatalf("editor width %d after drag, want %d", width, g.query+offset)
		}
	}
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	if got := len(f.callsTo("veloql_configure_panes")) - configures; got != 0 {
		t.Fatalf("resize reconfigured panes %d times", got)
	}
	if got := len(f.callsTo("veloql_save_session")) - saves; got != 0 {
		t.Fatalf("resize saved the session %d times", got)
	}
	if m.contentFocus != beforeFocus {
		t.Fatalf("resize changed focus: %s -> %s", beforeFocus, m.contentFocus)
	}
}

// Divider drags with the editor disabled-composer layout render the same as a
// fresh layout at every step.
func TestFakeDividerRenderingMatchesFreshLayout(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	checkEditorDividerRenderingMatchesFreshLayout(t, m)
}
