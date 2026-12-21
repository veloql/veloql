package tui

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"io"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// The frame pipeline paints cells into a retained canvas; it replaced one that
// built a string per frame and parsed it back into cells. The accepted look
// must not change: testdata/frames holds the frames the string pipeline produced for
// these scenes, and every cell the new pipeline presents must equal the cell
// the terminal was given then: content, width and style.
//
// VELOQL_UPDATE_FRAMES=1 rewrites the goldens. Do that only on purpose, for an
// accepted visual change, never to make this test pass.

type frameScene struct {
	name  string
	build func(t *testing.T) *Model
}

func hostScene(width, height, tabs int, setup func(m *Model)) func(t *testing.T) *Model {
	return func(t *testing.T) *Model {
		m := perfModel(tabs)
		if width != 100 || height != 30 {
			m.Update(tea.WindowSizeMsg{Width: width, Height: height})
		}
		if setup != nil {
			setup(m)
		}
		return m
	}
}

func editorScene(setup func(t *testing.T, m *Model, f *fakeEditor)) func(t *testing.T) *Model {
	return func(t *testing.T) *Model {
		m, f := fakeEditorModel(t)
		if setup != nil {
			setup(t, m, f)
		}
		return m
	}
}

func frameScenes() []frameScene {
	return []frameScene{
		{"host-200-tabs", hostScene(100, 30, 200, nil)},
		{"host-200-tabs-last-active", hostScene(100, 30, 200, func(m *Model) {
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
		})},
		{"host-collapsed-sidebar", hostScene(100, 30, 200, func(m *Model) { m.setSidebarWidth(1) })},
		{"host-workspaces-focus", hostScene(100, 30, 200, func(m *Model) { m.focus = workspaces })},
		{"host-monochrome", hostScene(100, 30, 200, func(m *Model) { m.monochrome = true })},
		{"host-many-workspaces", hostScene(100, 30, 3, func(m *Model) {
			for i := 0; i < 40; i++ {
				m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: fmt.Sprintf("Workspace %02d", i), Tabs: []Tab{{Name: "One"}}})
			}
			m.State.Active = 20
			m.workspaceOffset = 30
		})},
		{"host-sidebar-half-row", hostScene(100, 30, 3, func(m *Model) {
			for i := 0; i < 40; i++ {
				m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: fmt.Sprintf("Workspace %02d", i), Environment: "Staging", Tabs: []Tab{{Name: "One"}}})
			}
			m.State.Active = 5
			m.workspaceOffset = 7 // the first visible workspace shows only its environment row
			m.focus = workspaces
		})},
		{"host-sidebar-names", hostScene(100, 30, 3, func(m *Model) {
			m.State.Workspaces = append(m.State.Workspaces,
				Workspace{Name: "A workspace name far too long for the sidebar to show whole", Environment: "An environment name far too long as well", Tabs: []Tab{{Name: "One"}}},
				Workspace{Name: "工作区 漢字 wide", Environment: "本番", Tabs: []Tab{{Name: "One"}}},
				Workspace{Name: "", Tabs: []Tab{{Name: "One"}}})
			m.State.Active = len(m.State.Workspaces) - 2
		})},
		{"host-sidebar-hover", hostScene(100, 30, 3, func(m *Model) {
			m.supportsHover, m.pointerKnown = true, true
			m.pointer = tea.Mouse{X: 5, Y: 2}
		})},
		{"host-sidebar-collapsed-scrolled", hostScene(100, 30, 3, func(m *Model) {
			for i := 0; i < 40; i++ {
				m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: fmt.Sprintf("w%02d", i), Tabs: []Tab{{Name: "One"}}})
			}
			m.setSidebarWidth(1)
			m.State.Active = 9
			m.workspaceOffset = 25
		})},
		{"host-tabs-hover-tabs-focus", hostScene(100, 30, 200, func(m *Model) {
			m.focus = tabs
			m.supportsHover, m.pointerKnown = true, true
			m.pointer = tea.Mouse{X: 40, Y: 0}
		})},
		{"host-tabs-scrolled", hostScene(100, 30, 200, func(m *Model) {
			m.current().Tabs[7].Name = "漢字 wide tab name"
			m.current().Active = 9
			m.tabOffset = 5
		})},
		{"host-too-small", hostScene(60, 10, 3, nil)},
		{"host-wide-200x50", hostScene(200, 50, 200, nil)},
		{"host-help", hostScene(100, 30, 200, func(m *Model) { m.openHelp() })},
		{"host-new-tab", hostScene(100, 30, 200, func(m *Model) {
			m.startNameTarget("new-tab", contextMenu{kind: tabs, index: m.current().Active, workspace: m.State.Active})
		})},
		{"host-context-menu", hostScene(100, 30, 200, func(m *Model) {
			m.openMenu(hit{x: 30, y: 0, width: 10, action: actTab, index: 1, height: 1})
		})},
		{"host-ansi256", func(t *testing.T) *Model {
			useANSI256Ramp.Store(true)
			t.Cleanup(func() { useANSI256Ramp.Store(false) })
			m := hostScene(100, 30, 20, func(m *Model) { m.focus = workspaces })(t)
			return m
		}},
		{"editor", editorScene(nil)},
		{"editor-vim", editorScene(func(t *testing.T, m *Model, _ *fakeEditor) { setVimMode(t, m, true) })},
		{"editor-query-focus", editorScene(func(_ *testing.T, m *Model, _ *fakeEditor) {
			m.focusEditorPane("query")
			m.syncEditorPanes()
		})},
		{"editor-headers-http", editorScene(func(_ *testing.T, m *Model, _ *fakeEditor) {
			m.request().inputView = 1
			m.request().responseView = 1
			m.syncEditorPanes()
		})},
		{"editor-text", editorScene(func(_ *testing.T, m *Model, f *fakeEditor) {
			m.focusEditorPane("query")
			m.syncEditorPanes()
			f.setText("query", "query Films {", "  allFilms { films { title 漢字 } }", "}")
		})},
		{"editor-help", editorScene(func(_ *testing.T, m *Model, _ *fakeEditor) { m.openHelp() })},
		{"editor-bindings", editorScene(func(_ *testing.T, m *Model, _ *fakeEditor) { m.openEditorBindings() })},
		{"editor-environment", editorScene(func(_ *testing.T, m *Model, _ *fakeEditor) { m.openEnvironmentEditor() })},
	}
}

// presentedCells is the frame the terminal is given for m.
// presentedCells is what a terminal screen receives: the screen cleared,
// then the model's painted cells copied, as present does.
func presentedCells(m *Model) uv.ScreenBuffer {
	cells := uv.NewScreenBuffer(m.width, m.height)
	cells.Method = ansi.GraphemeWidth
	_, frame := presentFrame(m)
	frame.Draw(cells, cells.Bounds())
	return cells
}

func TestFramesMatchTheGoldenFrames(t *testing.T) {
	update := os.Getenv("VELOQL_UPDATE_FRAMES") == "1"
	for _, sc := range frameScenes() {
		t.Run(sc.name, func(t *testing.T) {
			m := sc.build(t)
			path := filepath.Join("testdata", "frames", sc.name+".ansi.gz")
			if update {
				writeGzip(t, path, m.View().Content)
				return
			}
			golden := uv.NewScreenBuffer(m.width, m.height)
			uv.NewStyledString(readGzip(t, path)).Draw(golden, golden.Bounds())
			got := presentedCells(m)
			if diffs := cellDiffs(golden, got); len(diffs) > 0 {
				t.Fatalf("%d cells differ from the recorded frame, first %d:\n%s", len(diffs), min(len(diffs), 8), joinLines(diffs[:min(len(diffs), 8)]))
			}
		})
	}
}

func cellDiffs(want, got uv.ScreenBuffer) []string {
	var diffs []string
	if want.Width() != got.Width() || want.Height() != got.Height() {
		return []string{fmt.Sprintf("size %dx%d, want %dx%d", got.Width(), got.Height(), want.Width(), want.Height())}
	}
	for y := 0; y < want.Height(); y++ {
		for x := 0; x < want.Width(); x++ {
			w, g := want.CellAt(x, y), got.CellAt(x, y)
			if (w == nil) != (g == nil) || w != nil && !w.Equal(g) {
				diffs = append(diffs, fmt.Sprintf("(%d,%d) got %s, want %s", x, y, describeCell(g), describeCell(w)))
			}
		}
	}
	return diffs
}

func describeCell(c *uv.Cell) string {
	if c == nil {
		return "nil"
	}
	return fmt.Sprintf("%q w%d %+v", c.Content, c.Width, c.Style)
}

func joinLines(lines []string) string {
	var b bytes.Buffer
	for _, l := range lines {
		b.WriteString("  " + l + "\n")
	}
	return b.String()
}

func writeGzip(t *testing.T, path, content string) {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	io.WriteString(z, content)
	z.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readGzip(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden %s: %v (record frames with VELOQL_UPDATE_FRAMES=1)", path, err)
	}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
