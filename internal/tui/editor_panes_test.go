package tui

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestEditorPaneFramesStayInsideTheirAreas(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	p := &neovimEditor{windows: map[string]int{}, frame: editorFrame{grids: map[int]editorGridFrame{}, commandGrid: 3, command: surface(colors.foreground, colors.background).Render("/India") + "\n\n", cursorGrid: 3, cursorX: 6}}
	m.neovimEditor = p
	m.request().queryPath = filepath.Join(t.TempDir(), "query.graphql")
	p.active = m.request().queryPath
	m.request().responseAvailable = true // The synthetic grids below contain a response.
	panes := m.editorPanes()
	for i, pane := range panes {
		win := 100 + i
		p.windows[pane.name] = win
		text := surface(colors.foreground, colors.background).Width(pane.width).Height(pane.height - 1).Render(pane.name + " body")
		p.frame.grids[10+i] = editorGridFrame{text: text, width: pane.width, height: pane.height - 1, win: win}
	}
	p.frame.grids[3] = editorGridFrame{width: 58, height: 35}
	m.contentFocus = actEditorResponse
	frame, _ := m.layout()
	cells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(frame).Draw(cells, cells.Bounds())
	for _, pane := range panes {
		for row := pane.y; row < pane.y+pane.height; row++ {
			for col := pane.x; col < pane.x+pane.width; col++ {
				cell := cells.CellAt(col, row)
				if cell == nil || cell.Style.Bg == nil {
					t.Fatalf("unpainted %s cell %d,%d", pane.name, col, row)
				}
			}
		}
		if !strings.Contains(frame, pane.name+" body") {
			t.Fatalf("missing %s frame", pane.name)
		}
	}
	response, _ := m.editorPane("response")
	for i, r := range "/India" {
		if cells.CellAt(response.x+i, response.y+response.height-1).Content != string(r) {
			t.Fatal("native search prompt not at response footer")
		}
	}
	cursor := m.editorCursor()
	if cursor == nil || cursor.X != response.x+6 || cursor.Y != response.y+response.height-1 {
		t.Fatalf("wrong command cursor %+v", cursor)
	}
}
func TestEditorReadonlyResponseRejectsReplacePrompt(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.contentFocus = actEditorResponse
	if _, err := m.executeEditorBinding(editorCommand{ID: "replace"}); err != nil {
		t.Fatal(err)
	}
	if m.bindingsDialog() != nil || m.status != "Response is read-only" {
		t.Fatal("readonly response opened replace")
	}
	if _, err := m.executeEditorBinding(editorCommand{ID: "find"}); err != nil {
		t.Fatal(err)
	}
	if m.bindingsDialog() == nil || m.bindingsDialog().prompt != "find" {
		t.Fatal("readonly response did not allow find")
	}
}

func TestEditorRedrawPublishesCompleteLatestFrame(t *testing.T) {
	t.Parallel()
	p := &neovimEditor{redrawReady: make(chan struct{}, 1), styles: map[int]uv.Style{}, grids: map[int]*uv.ScreenBuffer{}, gridWindows: map[int]int{}, gridAnchors: map[int]editorGridFrame{}}
	line := func(text string) []interface{} {
		return []interface{}{"grid_line", []interface{}{1, 0, 0, []interface{}{[]interface{}{text, 0}}}}
	}
	p.redrawGeneric([][]interface{}{{"grid_resize", []interface{}{1, 4, 1}}, line("A"), {"flush"}})
	if got := ansi.Strip(p.snapshotFrame().grids[1].render()); !strings.HasPrefix(got, "A") {
		t.Fatalf("initial complete frame=%q", got)
	}
	p.redrawGeneric([][]interface{}{line("B")})
	if got := ansi.Strip(p.snapshotFrame().grids[1].render()); !strings.HasPrefix(got, "A") {
		t.Fatalf("published partial redraw=%q", got)
	}
	p.redrawGeneric([][]interface{}{{"flush"}})
	if got := ansi.Strip(p.snapshotFrame().grids[1].render()); !strings.HasPrefix(got, "B") {
		t.Fatalf("latest complete redraw=%q", got)
	}
	if len(p.redrawReady) != 1 {
		t.Fatal("intermediate redraw notifications accumulated")
	}
}

func TestEditorSnapshotsReuseUnchangedImmutableGrids(t *testing.T) {
	t.Parallel()
	p := &neovimEditor{redrawReady: make(chan struct{}, 1), styles: map[int]uv.Style{}, grids: map[int]*uv.ScreenBuffer{}, gridWindows: map[int]int{}, gridAnchors: map[int]editorGridFrame{}}
	line := func(id int, text string) []interface{} {
		return []interface{}{"grid_line", []interface{}{id, 0, 0, []interface{}{[]interface{}{text, 0}}}}
	}
	p.redrawGeneric([][]interface{}{{"grid_resize", []interface{}{1, 4, 1}}, {"grid_resize", []interface{}{2, 4, 1}}, line(1, "A"), line(2, "B"), {"flush"}})
	first := p.snapshotFrame()
	p.redrawGeneric([][]interface{}{line(2, "C"), {"flush"}})
	next := p.snapshotFrame()
	if first.grids[1].cells != next.grids[1].cells {
		t.Fatal("unchanged grid was allocated again")
	}
	if first.grids[2].cells == next.grids[2].cells {
		t.Fatal("changed grid reused a mutable snapshot")
	}
	if !strings.HasPrefix(first.grids[2].render(), "B") || !strings.HasPrefix(next.grids[2].render(), "C") {
		t.Fatal("native grid update mutated a previously published frame")
	}
}

func TestEditorGridResizePreservesExistingCells(t *testing.T) {
	t.Parallel()
	p := &neovimEditor{redrawReady: make(chan struct{}, 1), styles: map[int]uv.Style{}, grids: map[int]*uv.ScreenBuffer{}, gridWindows: map[int]int{}, gridAnchors: map[int]editorGridFrame{}}
	p.redrawGeneric([][]interface{}{{"grid_resize", []interface{}{1, 4, 2}}, {"grid_line", []interface{}{1, 0, 0, []interface{}{[]interface{}{"A", 0}, []interface{}{"B"}}}}, {"flush"}})
	initial := p.snapshotFrame()
	for _, size := range [][2]int{{4, 2}, {7, 3}, {3, 1}, {3, 1}} {
		p.redrawGeneric([][]interface{}{{"grid_resize", []interface{}{1, size[0], size[1]}}, {"flush"}})
		next := p.snapshotFrame().grids[1]
		if next.cells.CellAt(0, 0).Content != "A" || next.cells.CellAt(1, 0).Content != "B" {
			t.Fatalf("resize %v discarded untouched cells", size)
		}
		if next.width > 4 && next.cells.CellAt(6, 2).Content != " " {
			t.Fatal("new resize cells not initialized")
		}
	}
	if initial.grids[1].cells.Width() != 4 || initial.grids[1].cells.CellAt(1, 0).Content != "B" {
		t.Fatal("resize changed an earlier immutable snapshot")
	}
	p.redrawGeneric([][]interface{}{{"grid_clear", []interface{}{1}}, {"flush"}})
	if p.snapshotFrame().grids[1].cells.CellAt(0, 0).Content != " " {
		t.Fatal("explicit grid_clear did not clear cells")
	}
}

func TestEditorOverlaysCannotCoverPaneFooter(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	p := &neovimEditor{windows: map[string]int{}, frame: editorFrame{grids: map[int]editorGridFrame{}, commandGrid: 3, command: "/KeepFooter", cursorGrid: 3, cursorX: 5}}
	m.neovimEditor = p
	m.request().queryPath = filepath.Join(t.TempDir(), "query.graphql")
	p.active = m.request().queryPath
	m.contentFocus = actEditorResponse
	m.request().responseAvailable = true // The synthetic grids below contain a response.
	for i, pane := range m.editorPanes() {
		id, win := 10+i, 100+i
		p.windows[pane.name] = win
		p.frame.grids[id] = editorGridFrame{text: strings.Repeat("x", pane.width), width: pane.width, height: pane.height - 1, win: win}
		if pane.name == "response" {
			p.frame.grids[20] = editorGridFrame{text: "OVERLAY\nOUTSIDE\nOUTSIDE", width: 7, height: 3, anchor: id, row: pane.height - 2}
		}
	}
	text, _ := m.layout()
	pane, _ := m.editorPane("response")
	row := strings.Split(text, "\n")[pane.y+pane.height-1]
	if !strings.HasPrefix(ansi.Strip(ansi.Cut(row, pane.x, pane.x+pane.width)), "/KeepFooter") {
		t.Fatal("popup escaped content viewport and covered footer")
	}
}

func TestEditorFramesCannotCrossRequestOwners(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	m.request().queryPath = filepath.Join(t.TempDir(), "current.graphql")
	p := &neovimEditor{active: "other.graphql", windows: map[string]int{"query": 100}, frame: editorFrame{grids: map[int]editorGridFrame{10: {text: "Other request source", width: 30, height: 1, win: 100}}}}
	m.neovimEditor = p
	frame, _ := m.layout()
	if strings.Contains(ansi.Strip(frame), "Other request source") {
		t.Fatal("previous owner's source painted under the current selection")
	}
	p.active = m.request().queryPath
	p.windows["query"] = 101
	frame, _ = m.layout()
	if strings.Contains(ansi.Strip(frame), "Other request source") {
		t.Fatal("delayed previous window frame crossed the owner transition")
	}
	p.frame.grids[11] = editorGridFrame{text: "Current source", width: 30, height: 1, win: 101}
	frame, _ = m.layout()
	if !strings.Contains(ansi.Strip(frame), "Current source") {
		t.Fatal("matching owner/window frame was not shown")
	}
}

// A snapshot copies the rows that changed into a buffer no live frame holds:
// not the one the host paints and not one still on its way to the host. Once
// the host takes a frame, the buffers only older frames used are reused, so a
// steady stream of one-row redraws allocates no grid copies.
func TestEditorSnapshotReusesBuffersTheHostReleased(t *testing.T) {
	p := newReplayEditor()
	line := func(row int, text string) []interface{} {
		return []interface{}{"grid_line", []interface{}{2, row, 0, []interface{}{[]interface{}{text, 0}}}}
	}
	snapshot := func(events ...[]interface{}) editorFrame {
		p.redrawGeneric(append(events, []interface{}{"flush"}))
		<-p.redrawReady
		return p.snapshotFrame()
	}
	rowText := func(f editorFrame, row int) string {
		return f.grids[2].cells.CellAt(0, row).Content
	}
	held := snapshot([]interface{}{"grid_resize", []interface{}{2, 70, 38}}, line(0, "A"), line(5, "a"))
	p.takeFrame(held)
	// Two frames on their way while the host paints held: none may share a
	// changed buffer with another.
	first := snapshot(line(0, "B"))
	second := snapshot(line(0, "C"), line(5, "c"))
	for _, c := range []struct {
		name       string
		f          editorFrame
		row0, row5 string
	}{{"held", held, "A", "a"}, {"first", first, "B", "a"}, {"second", second, "C", "c"}} {
		if got0, got5 := rowText(c.f, 0), rowText(c.f, 5); got0 != c.row0 || got5 != c.row5 {
			t.Fatalf("%s frame rows 0 and 5 = %q %q, want %q %q", c.name, got0, got5, c.row0, c.row5)
		}
	}
	p.takeFrame(first)
	p.takeFrame(second)
	var before, after runtime.MemStats
	const n = 50
	total := uint64(0)
	for i := 0; i < n; i++ {
		p.redrawGeneric([][]interface{}{line(i%38, string(rune('a'+i%26))), {"flush"}})
		<-p.redrawReady
		runtime.ReadMemStats(&before)
		f := p.snapshotFrame()
		p.takeFrame(f)
		runtime.ReadMemStats(&after)
		total += after.TotalAlloc - before.TotalAlloc
		if got := rowText(f, i%38); got != string(rune('a'+i%26)) {
			t.Fatalf("redraw %d: row %d = %q", i, i%38, got)
		}
	}
	if per := total / n; per >= 1024 {
		t.Fatalf("a one-row snapshot allocated %d bytes, want under 1 KB", per)
	}
}

// The cursor follows the editor's mode the way editors draw it: a bar while
// inserting or on the command line, an underline in Replace, a block
// otherwise, and steady. Forcing a blink repainted a cell every 600 ms and
// overrode the terminal's own preference.
func TestEditorCursorShapeFollowsTheMode(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	p := &neovimEditor{windows: map[string]int{}, frame: editorFrame{grids: map[int]editorGridFrame{3: {width: 58, height: 35}}, commandGrid: 3, cursorGrid: 3, cursorX: 2}}
	m.neovimEditor = p
	m.request().queryPath = filepath.Join(t.TempDir(), "query.graphql")
	p.active = m.request().queryPath
	m.contentFocus = actEditorQuery
	for mode, want := range map[string]tea.CursorShape{
		"n": tea.CursorBlock, "v": tea.CursorBlock, "V": tea.CursorBlock, "no": tea.CursorBlock,
		"i": tea.CursorBar, "ic": tea.CursorBar, "c": tea.CursorBar, "s": tea.CursorBlock,
		"R": tea.CursorUnderline, "Rv": tea.CursorUnderline,
	} {
		p.state.Mode = mode
		c := m.editorCursor()
		if c == nil || c.Shape != want || c.Blink {
			t.Errorf("mode %q: cursor %+v, want shape %v steady", mode, c, want)
		}
	}
}
