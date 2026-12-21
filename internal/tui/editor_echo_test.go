package tui

import (
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// echoModel is a Model whose Query shows "query { ab }" with the cursor in
// Insert mode before the closing brace, as Neovim's last frame painted it.
func echoModel(t *testing.T) (*Model, *fakeEditor, editorPane) {
	t.Helper()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	f := &fakeEditor{}
	p := &neovimEditor{windows: map[string]int{"query": 1000}, client: f}
	m.neovimEditor = p
	m.request().queryPath = filepath.Join(t.TempDir(), "query.graphql")
	p.active = m.request().queryPath
	m.contentFocus = actEditorQuery
	pane, ok := m.editorPane("query")
	if !ok {
		t.Fatal("no Query pane")
	}
	p.frame = echoFrame(pane, 1, "query { ab }", 10)
	p.state.Mode = "i"
	return m, f, pane
}

func echoFrame(pane editorPane, gen uint64, text string, cursor int) editorFrame {
	cells := uv.NewScreenBuffer(pane.width, pane.height-1)
	uv.NewStyledString(text).Draw(cells, cells.Bounds())
	return editorFrame{gen: gen, cursorGrid: 10, cursorX: cursor,
		grids: map[int]editorGridFrame{10: {cells: &cells, width: pane.width, height: pane.height - 1, win: 1000}}}
}

func typeKey(m *Model, r rune) { m.Update(tea.KeyPressMsg{Code: r, Text: string(r)}) }

// paneRow is the first row of the Query pane as the model paints it.
func paneRow(m *Model, pane editorPane, n int) string {
	frame := m.frameCells()
	row := ""
	for x := pane.x; x < pane.x+n; x++ {
		row += frame.CellAt(x, pane.y).Content
	}
	return row
}

// A character typed in Insert mode shows at once where Neovim will put it,
// before Neovim's frame: the rest of the line moves right and the cursor
// follows. Neovim still receives the key.
func TestEditorEchoShowsTypingBeforeNeovimsFrame(t *testing.T) {
	t.Parallel()
	m, f, pane := echoModel(t)
	typeKey(m, 'c')
	typeKey(m, 'd')
	if got := paneRow(m, pane, 14); got != "query { abcd }" {
		t.Fatalf("Query row %q before Neovim's frame, want the echo %q", got, "query { abcd }")
	}
	if c := m.editorCursor(); c == nil || c.X != pane.x+12 || c.Y != pane.y {
		t.Fatalf("cursor %+v, want after the echo at %d,%d", c, pane.x+12, pane.y)
	}
	if len(f.keys) != 2 || f.keys[0] != "c" || f.keys[1] != "d" {
		t.Fatalf("keys sent to Neovim %q, want c and d", f.keys)
	}
	// Neovim's frame for c alone: c is confirmed, d stays echoed after it.
	m.Update(echoFrame(pane, 2, "query { abc }", 11))
	if got := paneRow(m, pane, 14); got != "query { abcd }" {
		t.Fatalf("Query row %q after Neovim showed c, want %q", got, "query { abcd }")
	}
	// Neovim's frame for both ends the echo: the frame is all that is shown.
	m.Update(echoFrame(pane, 3, "query { abcd }", 12))
	if e := m.neovimEditor.echo; e.text != "" || e.blocked {
		t.Fatalf("echo %+v after Neovim showed everything, want none", e)
	}
	if c := m.editorCursor(); c == nil || c.X != pane.x+12 {
		t.Fatalf("cursor %+v after the frame, want column %d", c, pane.x+12)
	}
}

// A frame that shows something other than the echo ends it, and nothing is
// echoed again until Neovim publishes its state.
func TestEditorEchoEndsWhenNeovimDisagrees(t *testing.T) {
	t.Parallel()
	m, _, pane := echoModel(t)
	typeKey(m, 'c')
	m.Update(echoFrame(pane, 2, "query { abX }", 11)) // say, a mapping replaced c
	if got := paneRow(m, pane, 13); got != "query { abX }" {
		t.Fatalf("Query row %q, want Neovim's frame %q", got, "query { abX }")
	}
	typeKey(m, 'd')
	if got := paneRow(m, pane, 13); got != "query { abX }" {
		t.Fatalf("Query row %q after a key with the echo held off, want %q", got, "query { abX }")
	}
	m.Update(editorState{Mode: "i"})
	typeKey(m, 'e')
	if got := paneRow(m, pane, 14); got != "query { abXe }" {
		t.Fatalf("Query row %q after Neovim's state, want the echo %q", got, "query { abXe }")
	}
}

// Only plain characters in Insert mode are echoed. A mapped or modified key,
// a click or a paste holds the echo off until Neovim's state; Normal mode,
// Response and a line about to scroll sideways are never echoed.
func TestEditorEchoOnlyPredictsPlainInsertTyping(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]func(*Model){
		"bracket": func(m *Model) { typeKey(m, '(') },
		"ctrl":    func(m *Model) { m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}) },
		"click":   func(m *Model) { m.Update(tea.MouseClickMsg{X: 1, Y: 1, Button: tea.MouseLeft}) },
		"paste":   func(m *Model) { m.Update(tea.PasteMsg{Content: "x"}) },
		"normal":  func(m *Model) { m.neovimEditor.state.Mode = "n" },
		"wide row": func(m *Model) {
			pane, _ := m.editorPane("query")
			m.neovimEditor.frame = echoFrame(pane, 1, "query { ab }界", 10)
		},
		"right edge": func(m *Model) { pane, _ := m.editorPane("query"); m.neovimEditor.frame.cursorX = pane.width - 3 },
	} {
		m, _, pane := echoModel(t)
		before(m)
		want := paneRow(m, pane, 13)
		typeKey(m, 'c')
		if got := paneRow(m, pane, 13); got != want {
			t.Errorf("%s: Query row %q after typing, want no echo %q", name, got, want)
		}
	}
}

// The terminal patch for the newest echoed character is that row's cells
// before and after it, from the echo's start, with the cursor after it.
func TestEditorEchoPatchIsTheNewestCharacter(t *testing.T) {
	t.Parallel()
	m, _, pane := echoModel(t)
	typeKey(m, 'c')
	x, y, before, after, cursor, ok := m.echoPatch()
	text := func(cells []uv.Cell) (s string) {
		for _, c := range cells[:min(4, len(cells))] {
			s += c.Content
		}
		return s
	}
	if !ok || x != pane.x+10 || y != pane.y || text(before) != " }  " || text(after) != "c } " || cursor == nil || cursor.X != pane.x+11 {
		t.Fatalf("patch at %d,%d %q -> %q cursor %+v ok %v; want at %d,%d \" }  \" -> \"c } \" cursor %d",
			x, y, text(before), text(after), cursor, ok, pane.x+10, pane.y, pane.x+11)
	}
	if _, _, _, _, _, again := m.echoPatch(); again {
		t.Fatal("the same character patched twice")
	}
}

// The echo takes the color Neovim will give the character: a blank inside a
// comment or a string carries that color, so typing after it predicts the
// comment color; at a line's start (after the number gutter), in
// indentation and after a blank between tokens it is plain text. A wrong
// guess repaints the character when Neovim's frame arrives.
func TestEditorEchoStyleFollowsTheTextBeforeIt(t *testing.T) {
	t.Parallel()
	gutter := uv.Style{Fg: paletteColor(colors.secondary)}
	comment := uv.Style{Fg: paletteColor(colors.hint)}
	keyword := uv.Style{Fg: paletteColor(colors.blue)}
	normal := uv.Style{Fg: paletteColor(colors.foreground), Bg: paletteColor(colors.background)}
	row := func(parts ...any) editorGridFrame {
		cells := uv.NewScreenBuffer(40, 1)
		x := 0
		for i := 0; i < len(parts); i += 2 {
			for _, r := range parts[i].(string) {
				cells.SetCell(x, 0, &uv.Cell{Content: string(r), Width: 1, Style: parts[i+1].(uv.Style)})
				x++
			}
		}
		for ; x < 40; x++ { // Neovim fills the rest of the row
			cells.SetCell(x, 0, &uv.Cell{Content: " ", Width: 1, Style: normal})
		}
		return editorGridFrame{cells: &cells, width: 40, height: 1}
	}
	for _, c := range []struct {
		name string
		grid editorGridFrame
		col  int
		want uv.Style
	}{
		{"after a blank in a comment", row(" 79 ", gutter, "# ", comment), 6, comment},
		{"after a word in a comment", row(" 79 ", gutter, "# ab", comment), 8, comment},
		{"at a line's start", row(" 80 ", gutter), 4, normal},
		{"in indentation", row(" 81 ", gutter, "  ", normal), 6, normal},
		{"after a blank between tokens", row(" 82 ", gutter, "query", keyword, " ", normal), 10, normal},
	} {
		if got := echoStyle(c.grid, 0, c.col); !got.Equal(&c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
