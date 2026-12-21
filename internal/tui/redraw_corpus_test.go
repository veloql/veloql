package tui

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	nvim "github.com/neovim/go-client/nvim"
)

// A redraw corpus is a JSON array of redraw events recorded from a real Neovim
// attached with the same UI options as the host, plus {"MARK": name} entries
// that label points in the scenario. Replaying it needs no Neovim process.
const hideShowCorpus = "testdata/redraw/hide-show.json"

func corpusScalar(v interface{}) interface{} {
	switch n := v.(type) {
	case nvim.Window:
		return int64(n)
	case nvim.Buffer:
		return int64(n)
	case nvim.Tabpage:
		return int64(n)
	case []interface{}:
		out := make([]interface{}, len(n))
		for i := range n {
			out[i] = corpusScalar(n[i])
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(n))
		for k, e := range n {
			out[k] = corpusScalar(e)
		}
		return out
	}
	return v
}

// TestRecordHideShowCorpus regenerates the corpus: set VELOQL_RECORD_REDRAW=1.
// Hiding the current window (tabnew) and returning to it is how real Neovim
// emits win_hide followed by a later show.
func TestRecordHideShowCorpus(t *testing.T) {
	if os.Getenv("VELOQL_RECORD_REDRAW") == "" {
		t.Skip("set VELOQL_RECORD_REDRAW=1 to re-record the corpus")
	}
	repo, _ := filepath.Abs("../..")
	matches, _ := filepath.Glob(filepath.Join(repo, ".cache/neovim/nvim-*/bin/nvim"))
	if len(matches) == 0 {
		t.Fatal("no provisioned Neovim")
	}
	c, err := startNvimConn(matches[0], []string{"--embed", "-u", "NONE", "-i", "NONE", "-n", "--noplugin"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var events []interface{}
	c.RegisterHandler("redraw", func(batch ...[]interface{}) {
		for _, e := range batch {
			events = append(events, corpusScalar(e))
		}
	})
	if err := c.AttachUI(40, 12, map[string]interface{}{"rgb": true, "ext_linegrid": true, "ext_multigrid": true}); err != nil {
		t.Fatal(err)
	}
	step := func(mark, lua string) {
		events = append(events, []interface{}{"MARK", mark})
		if err := c.ExecLua(lua, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	step("populate", `vim.api.nvim_buf_set_lines(0,0,-1,false,{'main-window-text'});local b=vim.api.nvim_create_buf(true,false);vim.api.nvim_buf_set_lines(b,0,-1,false,{'external-text'});vim.api.nvim_open_win(b,false,{external=true,width=20,height=4})`)
	step("hide", `vim.cmd('tabnew')`)
	step("show", `vim.cmd('tabprevious')`)
	data, err := json.MarshalIndent(events, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hideShowCorpus, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type corpusReplay struct {
	p    *neovimEditor
	segs map[string][][]interface{}
	last string
}

func loadCorpus(t *testing.T, path string) [][]interface{} {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	dec := json.NewDecoder(file)
	dec.UseNumber()
	var raw []interface{}
	if err := dec.Decode(&raw); err != nil {
		t.Fatal(err)
	}
	var fix func(v interface{}) interface{}
	fix = func(v interface{}) interface{} {
		switch n := v.(type) {
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return i
			}
			f, _ := n.Float64()
			return f
		case []interface{}:
			for i := range n {
				n[i] = fix(n[i])
			}
		case map[string]interface{}:
			for k := range n {
				n[k] = fix(n[k])
			}
		}
		return v
	}
	events := make([][]interface{}, len(raw))
	for i, e := range raw {
		events[i] = fix(e).([]interface{})
	}
	return events
}

func newReplayEditor() *neovimEditor {
	return &neovimEditor{redrawReady: make(chan struct{}, 1), styles: map[int]uv.Style{}, grids: map[int]*uv.ScreenBuffer{}, gridWindows: map[int]int{}, gridAnchors: map[int]editorGridFrame{}}
}

// replayUntil feeds events to a fresh editor up to (not including) the named
// MARK, or through the end when stop is empty.
func replayUntil(t *testing.T, events [][]interface{}, stop string) *neovimEditor {
	t.Helper()
	p := newReplayEditor()
	var batch [][]interface{}
	for _, e := range events {
		if e[0] == "MARK" {
			if e[1] == stop {
				break
			}
			continue
		}
		batch = append(batch, e)
		if e[0] == "flush" {
			p.redrawGeneric(batch)
			batch = nil
		}
	}
	return p
}

// frameHasText reports whether some row of the grid's cells reads exactly
// want once trailing blanks are dropped. It compares cells, not an encoded
// string.
func frameHasText(p *neovimEditor, grid int, want string) bool {
	g, ok := p.snapshotFrame().grids[grid]
	if !ok || g.cells == nil {
		return false
	}
	for y := 0; y < g.height; y++ {
		var row strings.Builder
		for x := 0; x < g.width; x++ {
			if c := g.cells.CellAt(x, y); c != nil {
				row.WriteString(c.Content)
			}
		}
		if strings.TrimRight(row.String(), " ") == want {
			return true
		}
	}
	return false
}

// Neovim documents that a hidden window "can be shown again later", and it does
// not resend the grid contents when it does.
func TestHiddenWindowGridSurvivesUntilShownAgain(t *testing.T) {
	t.Parallel()
	events := loadCorpus(t, hideShowCorpus)
	if !frameHasText(replayUntil(t, events, "hide"), 2, "main-window-text") {
		t.Fatal("corpus precondition: main window grid 2 is not drawn before it is hidden")
	}
	if replayUntil(t, events, "show").snapshotFrame().grids[2].cells != nil {
		t.Fatal("hidden window grid is still drawn")
	}
	if !frameHasText(replayUntil(t, events, ""), 2, "main-window-text") {
		t.Fatal("window shown again lost its contents because win_hide discarded the grid")
	}
}

func TestDestroyedWindowGridIsForgotten(t *testing.T) {
	t.Parallel()
	p := newReplayEditor()
	line := []interface{}{"grid_line", []interface{}{2, 0, 0, []interface{}{[]interface{}{"gone", 0}}}}
	p.redrawGeneric([][]interface{}{{"grid_resize", []interface{}{2, 8, 1}}, line, {"flush"}})
	for _, name := range []string{"win_close", "grid_destroy"} {
		p.redrawGeneric([][]interface{}{{name, []interface{}{2}}, {"flush"}})
		if _, ok := p.snapshotFrame().grids[2]; ok {
			t.Fatalf("%s left the grid in the frame", name)
		}
		if _, ok := p.grids[2]; ok {
			t.Fatalf("%s kept grid state", name)
		}
		p.redrawGeneric([][]interface{}{{"grid_resize", []interface{}{2, 8, 1}}, line, {"flush"}})
	}
}

// The session corpus was recorded from the shipped profile driven through the
// real host (see redraw_record_test.go). Window ids and sizes below are facts of
// that recording; re-recording on a Neovim bump must keep them or update both.
const (
	corpusQueryWin     = 1002
	corpusVariablesWin = 1003
	corpusResponseWin  = 1004
)

func gridOfWindow(t *testing.T, f editorFrame, win int) (int, editorGridFrame) {
	t.Helper()
	for id, g := range f.grids {
		if g.win == win && g.cells != nil {
			return id, g
		}
	}
	t.Fatalf("no drawn grid for window %d", win)
	return 0, editorGridFrame{}
}

// rowText reads one grid row from cells, dropping trailing blanks.
func rowText(g editorGridFrame, y int) string {
	var row strings.Builder
	for x := 0; x < g.width; x++ {
		if c := g.cells.CellAt(x, y); c != nil {
			row.WriteString(c.Content)
		}
	}
	return strings.TrimRight(row.String(), " ")
}

func sessionAt(t *testing.T, mark string) editorFrame {
	t.Helper()
	return replayUntil(t, loadCorpus(t, sessionCorpus), mark).snapshotFrame()
}

func TestSessionCorpusDrawsThreeWindows(t *testing.T) {
	t.Parallel()
	f := sessionAt(t, "panes")
	for win, size := range map[int][2]int{corpusQueryWin: {57, 21}, corpusVariablesWin: {57, 9}, corpusResponseWin: {58, 34}} {
		_, g := gridOfWindow(t, f, win)
		if g.width != size[0] || g.height != size[1] || rowText(g, 0) != "    1 row 0001" || rowText(g, 1) != "    2 row 0002" {
			t.Errorf("window %d grid is %dx%d with rows %q, %q", win, g.width, g.height, rowText(g, 0), rowText(g, 1))
		}
	}
	if root := f.grids[1]; root.width != 140 || root.height != 42 {
		t.Errorf("root grid is %dx%d, want 140x42", root.width, root.height)
	}
}

// One scroll of three wheel events moves only the Response window (grid_scroll
// plus the lines Neovim draws into the vacated rows).
func TestSessionCorpusScrollMovesOnlyResponse(t *testing.T) {
	t.Parallel()
	f := sessionAt(t, "scroll")
	want := map[int]string{corpusQueryWin: "    1 row 0001", corpusVariablesWin: "    1 row 0001", corpusResponseWin: "    4 row 0004"}
	for win, text := range want {
		_, g := gridOfWindow(t, f, win)
		if got := rowText(g, 0); got != text {
			t.Errorf("window %d first row = %q, want %q", win, got, text)
		}
	}
	_, g := gridOfWindow(t, f, corpusResponseWin)
	if got := rowText(g, g.height-1); got != "   37 row 0037" {
		t.Errorf("response last row = %q, want the row scrolled in from below", got)
	}
}

func TestSessionCorpusTypingMovesCursorAndText(t *testing.T) {
	t.Parallel()
	before, after := sessionAt(t, "focus"), sessionAt(t, "type")
	if after.cursorX != before.cursorX+1 || after.cursorY != before.cursorY {
		t.Errorf("cursor %d,%d -> %d,%d, want one cell right", before.cursorX, before.cursorY, after.cursorX, after.cursorY)
	}
	id, g := gridOfWindow(t, after, corpusQueryWin)
	if after.cursorGrid != id {
		t.Errorf("cursor is on grid %d, want the query grid %d", after.cursorGrid, id)
	}
	if c := g.cells.CellAt(6, 0); c == nil || c.Content != "Z" {
		t.Errorf("cell 6,0 = %v, want the typed Z", c)
	}
}

// Wide glyphs occupy two cells; Neovim sends an empty string for the right
// half and the decoder must not erase the glyph with it.
func TestSessionCorpusWideGlyphsKeepTheirWidth(t *testing.T) {
	t.Parallel()
	f := sessionAt(t, "wide")
	_, g := gridOfWindow(t, f, corpusQueryWin)
	if got := rowText(g, 0); got != "    1 Z界😀row 0001" {
		t.Fatalf("row = %q", got)
	}
	for x, want := range map[int]string{7: "界", 9: "😀"} {
		if c := g.cells.CellAt(x, 0); c == nil || c.Content != want || c.Width != 2 {
			t.Errorf("cell %d,0 = %+v, want %s with width 2", x, c, want)
		}
		if c := g.cells.CellAt(x+1, 0); c == nil || c.Content != "" || c.Width != 0 {
			t.Errorf("cell %d,0 = %+v, want the empty right half", x+1, c)
		}
	}
	if f.cursorX != 11 {
		t.Errorf("cursor column = %d, want 11 after two wide glyphs", f.cursorX)
	}
}

// Highlight attributes reach the cells: colors, bold, italic, undercurl and
// its special color.
func TestSessionCorpusHighlightReachesCells(t *testing.T) {
	t.Parallel()
	f := sessionAt(t, "highlight")
	_, g := gridOfWindow(t, f, corpusQueryWin)
	for x := 6; x <= 8; x++ {
		s := g.cells.CellAt(x, 1).Style
		if s.Fg != color.Color(color.RGBA{255, 0, 0, 255}) || s.Bg != color.Color(color.RGBA{0, 0, 255, 255}) {
			t.Errorf("cell %d,1 colors = %v on %v, want red on blue", x, s.Fg, s.Bg)
		}
		if s.Attrs&uv.AttrBold == 0 || s.Attrs&uv.AttrItalic == 0 {
			t.Errorf("cell %d,1 attrs = %b, want bold and italic", x, s.Attrs)
		}
		if s.Underline != uv.UnderlineCurly || s.UnderlineColor != color.Color(color.RGBA{0, 255, 0, 255}) {
			t.Errorf("cell %d,1 underline = %v in %v, want green undercurl", x, s.Underline, s.UnderlineColor)
		}
	}
	if s := g.cells.CellAt(9, 1).Style; s.Attrs != 0 || s.Underline != 0 {
		t.Errorf("cell 9,1 outside the range is styled: %+v", s)
	}
}

func TestSessionCorpusCompletionFloatAnchorsAndCloses(t *testing.T) {
	t.Parallel()
	queryGrid, _ := gridOfWindow(t, sessionAt(t, "completion"), corpusQueryWin)
	open := sessionAt(t, "completion")
	var floats []editorGridFrame
	for _, g := range open.grids {
		if g.anchor != 0 {
			floats = append(floats, g)
		}
	}
	if len(floats) != 1 || floats[0].anchor != queryGrid || floats[0].z <= 0 || rowText(floats[0], 0) != " alpha" || rowText(floats[0], 1) != " beta" {
		t.Fatalf("completion floats = %+v, want one anchored to grid %d listing alpha and beta", floats, queryGrid)
	}
	for id, g := range sessionAt(t, "dismiss").grids {
		if g.anchor != 0 {
			t.Errorf("grid %d is still anchored after the menu closed", id)
		}
	}
}

func TestSessionCorpusResizeReflowsEveryGrid(t *testing.T) {
	t.Parallel()
	f := sessionAt(t, "resize")
	for id, want := range map[int][2]int{1: {100, 30}, 3: {100, 30}} {
		if g := f.grids[id]; g.width != want[0] || g.height != want[1] {
			t.Errorf("grid %d is %dx%d, want %dx%d", id, g.width, g.height, want[0], want[1])
		}
	}
	for win, want := range map[int][2]int{corpusQueryWin: {37, 12}, corpusVariablesWin: {37, 6}, corpusResponseWin: {38, 22}} {
		if _, g := gridOfWindow(t, f, win); g.width != want[0] || g.height != want[1] {
			t.Errorf("window %d is %dx%d, want %dx%d", win, g.width, g.height, want[0], want[1])
		}
	}
}

// A corpus that stops covering a kind of event stops guarding that decoder
// path, so re-recording must keep every kind the decoder handles.
func TestRedrawCorpusCoversTheDecodedEvents(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, path := range []string{hideShowCorpus, sessionCorpus} {
		for _, e := range loadCorpus(t, path) {
			seen[e[0].(string)] = true
		}
	}
	for _, name := range []string{"default_colors_set", "hl_attr_define", "grid_resize", "grid_clear", "grid_line", "grid_scroll", "grid_cursor_goto", "grid_destroy", "msg_set_pos", "win_pos", "win_external_pos", "win_float_pos", "win_hide", "win_close"} {
		if !seen[name] {
			t.Errorf("no recorded %s event: the corpus does not exercise it", name)
		}
	}
}

// Neovim can define a highlight before it sends the default colors, and a
// highlight that sets only a foreground uses the default background, whatever
// it is when the cell is drawn. Found by P4's Response colors: digits drawn
// with Number, defined at startup, had no background.
func TestHighlightDefinedBeforeDefaultColorsUsesThem(t *testing.T) {
	t.Parallel()
	p := newReplayEditor()
	p.redrawGeneric([][]interface{}{
		{"hl_attr_define", []interface{}{48, map[string]interface{}{"foreground": 0xE0E2EA}, map[string]interface{}{}, []interface{}{}}},
		{"default_colors_set", []interface{}{0xD4D7DF, 0x111214, 0xFF0000, 0, 0}},
		{"grid_resize", []interface{}{2, 4, 1}},
		{"grid_line", []interface{}{2, 0, 0, []interface{}{[]interface{}{"7", 48}, []interface{}{"x", 0}}}},
		{"flush"},
	})
	g := p.snapshotFrame().grids[2]
	for x, want := range []int{0xE0E2EA, 0xD4D7DF} {
		c := g.cells.CellAt(x, 0)
		if c == nil || c.Style.Bg == nil || c.Style.Fg == nil {
			t.Fatalf("cell %d has no colors: %+v", x, c)
		}
		fr, fg, fb, _ := c.Style.Fg.RGBA()
		br, bg, bb, _ := c.Style.Bg.RGBA()
		if got := int(fr>>8)<<16 | int(fg>>8)<<8 | int(fb>>8); got != want {
			t.Errorf("cell %d foreground %06x, want %06x", x, got, want)
		}
		if got := int(br>>8)<<16 | int(bg>>8)<<8 | int(bb>>8); got != 0x111214 {
			t.Errorf("cell %d background %06x, want the default 111214", x, got)
		}
	}
}
