package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// editorEcho is typing shown before Neovim's frame shows it. Terminals show a
// reply to a key quickly only when it comes within about a millisecond of the
// key (docs/decisions.md, 2026-11-23); Neovim's frame for a typed character
// takes a few. So a plain character typed in Insert mode is drawn at once
// where Neovim will put it, and each new frame either confirms it (the echo
// moves on to what that frame does not show yet) or ends it.
type editorEcho struct {
	pane     string
	gen      uint64 // the frame the echo is drawn over
	row, col int    // grid cell of the first echoed character
	text     string // the characters typed since that frame
	style    uv.Style
	// blocked holds the echo off after input it cannot predict, such as a
	// key that is not echoed or a click, until Neovim publishes its state.
	blocked bool
	// fresh is set when a key adds a character, until the terminal draws it.
	fresh bool
}

// echoChars are the characters echoed besides letters and digits: none is
// mapped in Insert mode or reindents a line (brackets and quotes are).
const echoChars = " _.,-=$@!:&|"

func echoable(v tea.KeyPressMsg) (byte, bool) {
	k := v.Key()
	if k.Mod&^uv.ModShift != 0 || len(k.Text) != 1 {
		return 0, false
	}
	c := k.Text[0]
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(echoChars, c) >= 0 {
		return c, true
	}
	return 0, false
}

// echoGrid is the focused pane's grid in the painted frame, when the cursor
// is in it.
func (m *Model) echoGrid(pane string) (editorGridFrame, bool) {
	p, frame := m.neovimEditor, m.paintedFrame()
	grid, ok := frame.grids[frame.cursorGrid]
	if !ok || grid.cells == nil || grid.win == 0 || grid.win != p.windows[pane] {
		return editorGridFrame{}, false
	}
	return grid, true
}

// echoKey records a key about to be sent to Neovim: an echoable character
// in Insert mode extends the echo; anything else ends it until Neovim's next
// state.
func (m *Model) echoKey(v tea.KeyPressMsg) {
	p := m.neovimEditor
	e := &p.echo
	c, ok := echoable(v)
	pane := m.focusedEditorPane()
	if mode := p.state.Mode; !ok || e.blocked || pane == "" || pane == "response" || (mode != "i" && mode != "ic") {
		*e = editorEcho{blocked: true}
		return
	}
	frame := m.paintedFrame()
	if e.text == "" || e.gen != frame.gen || e.pane != pane {
		grid, ok := m.echoGrid(pane)
		if !ok {
			*e = editorEcho{blocked: true}
			return
		}
		*e = editorEcho{pane: pane, gen: frame.gen, row: frame.cursorY, col: frame.cursorX}
		e.style = echoStyle(grid, e.row, e.col)
	}
	grid, ok := m.echoGrid(pane)
	if ok && m.tour != nil {
		// The echo writes the row ahead of the frame; it must not write
		// over the tour's card.
		if at, found := m.editorPane(pane); !found || m.tourCovers(-1, at.y+e.row) {
			ok = false
		}
	}
	if !ok || !echoRowPlain(grid, e.row, e.col, len(e.text)+1) {
		*e = editorEcho{blocked: true}
		return
	}
	e.text += string(c)
	e.fresh = true
}

// echoRowPlain reports whether n characters inserted at col shift only
// single-width cells and stay clear of the right edge, where Neovim scrolls
// the window sideways.
func echoRowPlain(grid editorGridFrame, row, col, n int) bool {
	if row < 0 || row >= grid.height || col < 0 || col+n+1 >= grid.width {
		return false
	}
	for x := col; x < grid.width; x++ {
		if c := grid.cells.CellAt(x, row); c == nil || c.Width != 1 {
			return false
		}
	}
	return true
}

// echoStyle is the style of the cell before the cursor: Neovim colors a
// blank inside a comment or a string as the comment or string, and a blank
// between tokens as plain text. At a line's start that cell is the number
// gutter, so the plain text style is used.
func echoStyle(grid editorGridFrame, row, col int) uv.Style {
	if col > 0 && !echoAfterGutter(grid, row, col) {
		if c := grid.cells.CellAt(col-1, row); c != nil && c.Content != "" {
			return c.Style
		}
	}
	style := uv.Style{Fg: paletteColor(colors.foreground), Bg: paletteColor(colors.background)}
	if c := grid.cells.CellAt(col, row); c != nil {
		style.Bg = c.Style.Bg
	}
	return style
}

// echoAfterGutter reports whether every cell before col is the number
// gutter: digits and blanks in one style.
func echoAfterGutter(grid editorGridFrame, row, col int) bool {
	first := grid.cells.CellAt(0, row)
	if first == nil {
		return false
	}
	for x := 0; x < col; x++ {
		c := grid.cells.CellAt(x, row)
		if c == nil || !c.Style.Equal(&first.Style) {
			return false
		}
		if c.Content != " " && (len(c.Content) != 1 || c.Content[0] < '0' || c.Content[0] > '9') {
			return false
		}
	}
	return true
}

// blockEcho ends the echo after input it cannot predict.
func (p *neovimEditor) blockEcho() { p.echo = editorEcho{blocked: true} }

// takeEchoFrame moves the echo onto a new frame from Neovim: the characters
// the frame shows where the echo drew them are confirmed, and the rest stay
// echoed. A frame that shows anything else ends the echo.
func (p *neovimEditor) takeEchoFrame(f editorFrame) {
	e := &p.echo
	if e.text == "" {
		return
	}
	grid, ok := f.grids[f.cursorGrid]
	if !ok || grid.cells == nil || grid.win == 0 || grid.win != p.windows[e.pane] || f.cursorY != e.row {
		p.blockEcho()
		return
	}
	shown := f.cursorX - e.col
	if shown < 0 || shown > len(e.text) {
		p.blockEcho()
		return
	}
	for i := 0; i < shown; i++ {
		if c := grid.cells.CellAt(e.col+i, e.row); c == nil || c.Content != e.text[i:i+1] {
			p.blockEcho()
			return
		}
	}
	e.gen, e.col, e.text = f.gen, e.col+shown, e.text[shown:]
	if e.text == "" {
		*e = editorEcho{}
	}
}

// echoRow is row e.row of the grid, from e.col to the grid's right edge,
// with the first n echoed characters inserted at e.col. echoKey echoes only
// on rows of single-width cells.
func (e *editorEcho) echoRow(grid editorGridFrame, n int) []uv.Cell {
	row := make([]uv.Cell, 0, grid.width-e.col)
	for i := 0; i < n; i++ {
		row = append(row, uv.Cell{Content: e.text[i : i+1], Width: 1, Style: e.style})
	}
	for x := e.col; len(row) < grid.width-e.col; x++ {
		row = append(row, *grid.cells.CellAt(x, e.row))
	}
	return row
}

// echoShown reports whether the painted frame carries the echo for pane.
func (m *Model) echoShown(pane string) (editorGridFrame, bool) {
	e := &m.neovimEditor.echo
	if e.text == "" || e.pane != pane || e.gen != m.paintedFrame().gen {
		return editorGridFrame{}, false
	}
	return m.echoGrid(pane)
}

// paintEcho draws the echo over the pane's grid cells in screen, whose
// origin is the pane's top-left cell.
func (m *Model) paintEcho(screen uv.Screen, x, y int, pane string) {
	grid, ok := m.echoShown(pane)
	if !ok {
		return
	}
	e := &m.neovimEditor.echo
	for i, c := range e.echoRow(grid, len(e.text)) {
		screen.SetCell(x+e.col+i, y+e.row, &c)
	}
}

// echoPatch is the change the newest echoed character makes to the screen:
// the cursor row's cells from the echo's start, before and after, and the
// cursor after it. ok is false when no key added a character since the last
// patch.
func (m *Model) echoPatch() (x, y int, before, after []uv.Cell, cursor *tea.Cursor, ok bool) {
	e := &m.neovimEditor.echo
	if !e.fresh {
		return 0, 0, nil, nil, nil, false
	}
	e.fresh = false
	pane, found := m.editorPane(e.pane)
	grid, shown := m.echoShown(e.pane)
	if !found || !shown {
		return 0, 0, nil, nil, nil, false
	}
	cursor = m.editorCursor()
	if cursor == nil {
		return 0, 0, nil, nil, nil, false
	}
	return pane.x + e.col, pane.y + e.row, e.echoRow(grid, len(e.text)-1), e.echoRow(grid, len(e.text)), cursor, true
}
