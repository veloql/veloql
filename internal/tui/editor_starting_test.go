package tui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// canvasRowText is the text of row y between x0 and x1 in a painted frame.
func canvasRowText(m *Model, x0, x1, y int) string {
	canvas := m.frameCells()
	var b strings.Builder
	for x := x0; x < x1; x++ {
		if c := canvas.CellAt(x, y); c != nil {
			b.WriteString(c.Content)
		}
	}
	return b.String()
}

// The launcher draws its first frame before Neovim is ready (decision
// 2026-11-22): with the start held, the host paints a whole frame, the editor
// panes in their background and Query with a starting notice; once Neovim
// is ready the panes show its grids.
func TestEditorStartDrawsBeforeNeovimIsReady(t *testing.T) {
	requireRealEditor(t)
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("VELOQL_NVIM") == "" {
		t.Setenv("VELOQL_EDITOR_RUNTIME", filepath.Join(repo, ".cache/neovim"))
	}
	gate := make(chan struct{})
	var release sync.Once
	editorStartGate = func() { <-gate }
	m := New(State{Workspaces: []Workspace{{Name: "Start", Tabs: []Tab{{Name: "Request 0000"}}}}})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	if err := m.StartEditors(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.CloseNeovimEditor)
	t.Cleanup(func() { release.Do(func() { close(gate) }); editorStartGate = nil })

	painted := make(chan struct{})
	go func() { m.frameCells(); close(painted) }()
	select {
	case <-painted:
	case <-time.After(2 * time.Second):
		t.Fatal("painting a frame waited for the held Neovim start")
	}
	if !m.neovimEditor.editorStarting() {
		t.Fatal("the start finished while it was held")
	}
	query, ok := m.editorPane("query")
	if !ok || query.width < len(editorStartingLabel) {
		t.Fatalf("no Query pane to check: %+v", query)
	}
	row := query.y + max(0, (query.height-1)/2)
	if got := strings.TrimSpace(canvasRowText(m, query.x, query.x+query.width, row)); got != editorStartingLabel {
		t.Fatalf("Query row %d while starting: %q, want %q", row, got, editorStartingLabel)
	}
	if !strings.Contains(canvasRowText(m, 0, 140, tabTop+tabHeight/2), "Request 0000") {
		t.Fatal("the first frame has no tab strip")
	}
	canvas := m.frameCells()
	var panes [maxEditorPanes]editorPane
	for _, pane := range m.appendEditorPanes(panes[:0]) {
		for y := pane.y; y < pane.y+pane.height; y++ {
			for x := pane.x; x < pane.x+pane.width; x++ {
				if c := canvas.CellAt(x, y); c == nil || c.Style.Bg == nil {
					t.Fatalf("%s cell (%d,%d) has no background while starting", pane.name, x, y)
				}
			}
		}
	}

	// A resize while starting is painted at once and reaches Neovim once it
	// is ready, as the resize it was.
	resized := make(chan struct{})
	go func() { m.Update(tea.WindowSizeMsg{Width: 150, Height: 40}); close(resized) }()
	select {
	case <-resized:
	case <-time.After(2 * time.Second):
		t.Fatal("a resize waited for the held Neovim start")
	}
	if m.width != 150 || m.height != 40 {
		t.Fatalf("painted size %dx%d while starting, want 150x40", m.width, m.height)
	}
	release.Do(func() { close(gate) })
	m.Update(m.waitEditorStart()())
	query, _ = m.editorPane("query")
	editorWait(t, m, func() bool {
		for _, g := range m.neovimEditor.snapshotFrame().grids {
			if g.win == m.neovimEditor.windows["query"] && g.win != 0 && g.cells != nil && g.width == query.width {
				return !strings.Contains(canvasRowText(m, query.x, query.x+query.width, query.y+max(0, (query.height-1)/2)), editorStartingLabel)
			}
		}
		return false
	})
}

// A start that fails after the launcher stopped waiting ends the program, and
// main reports its error.
func TestEditorStartFailureEndsTheProgram(t *testing.T) {
	m := New(State{Workspaces: []Workspace{{Name: "Start", Tabs: []Tab{{Name: "Request 0000"}}}}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if err := m.startNeovim(filepath.Join(t.TempDir(), "no-nvim"), "", t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	m.deferUntilStarted = true // as StartEditors leaves it
	_, cmd := m.Update(m.waitEditorStart()())
	if cmd == nil {
		t.Fatal("a failed start did not end the program")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("a failed start did not end the program")
	}
	if m.EditorStartError() == nil {
		t.Fatal("no start error for main to report")
	}
	if err := m.neovimEditor.client.Call("nvim_get_mode", nil); err == nil {
		t.Fatal("a call after a failed start succeeded")
	}
}
