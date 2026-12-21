package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// requireRealEditor skips tests that start a real Neovim when running the fast
// tier (go test -short, make t). make test runs them.
func requireRealEditor(t testing.TB) {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a real Neovim; make test runs it, make t does not")
	}
}

// Exercises host dispatch, the shipped Lua profile, and real multi-grid redraws.
// No schema server or network is required for editor input tests.
func editorUsabilityFixture(t *testing.T, formatters ...string) *Model {
	t.Helper()
	requireRealEditor(t)
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := os.Getenv("VELOQL_NVIM")
	if binary == "" {
		matches, _ := filepath.Glob(filepath.Join(repo, ".cache/neovim/nvim-*/bin/nvim"))
		if len(matches) == 0 {
			if os.Getenv("VELOQL_REQUIRE_EDITOR") == "1" {
				t.Fatal("required editor runtime missing: run make setup-editor or set VELOQL_NVIM")
			}
			t.Skip("provision editor Neovim to run embedded editor integration tests")
		}
		binary = matches[0]
	}
	root := t.TempDir()
	formatter := failingFormatter
	if len(formatters) > 0 {
		formatter = formatters[0]
	}
	var shared *sharedNeovim
	if _, fresh := freshNeovimTests[t.Name()]; shareNeovim() && !fresh {
		shared = sharedNeovimFor(t, binary, filepath.Join(repo, "internal/editor/neovim/init.lua"), formatter)
		root = shared.root
	}
	t.Setenv("VELOQL_EDITOR_ROOT", root)
	t.Setenv("VELOQL_EDITOR_LSP", "off")
	t.Setenv("VELOQL_EDITING", "nonmodal")
	m := New(State{Workspaces: []Workspace{{Name: "Editor audit", Tabs: []Tab{{Name: "One"}, {Name: "Two"}}}}})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	if shared != nil {
		sharedEditorModel(t, shared, m)
	} else {
		if err := m.EnableNeovimEditor(binary, filepath.Join(repo, "internal/editor/neovim/init.lua"), root); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.CloseNeovimEditor)
	}
	m.neovimEditor.formatter.Store(testFormatter(formatter))
	m.syncEditorPanes()
	m.request().responseAvailable = true // This fixture installs response rows below.
	editorLua(t, m, `for _,win in pairs(...) do local b=vim.api.nvim_win_get_buf(win);vim.bo[b].readonly=false;vim.bo[b].modifiable=true;local lines={};for i=1,500 do lines[i]=string.format('row %04d',i) end;vim.api.nvim_buf_set_lines(b,0,-1,false,lines);vim.bo[b].modified=false;if vim.b[b].veloql_readonly then vim.bo[b].readonly=true;vim.bo[b].modifiable=false end end`, nil, m.neovimEditor.windows)
	if !m.prepareDisplayedResponse() {
		t.Fatal("fixture response pair was not ready", m.status)
	}
	editorWait(t, m, func() bool {
		for _, name := range []string{"query", "variables", "response"} {
			found := false
			for _, grid := range m.neovimEditor.frame.grids {
				if grid.win == m.neovimEditor.windows[name] && strings.Contains(ansi.Strip(grid.render()), "row 0001") {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	})
	if shared != nil {
		if err := shared.n.ExecLua(sharedRecordLua, nil); err != nil {
			t.Fatal(err)
		}
	}
	return m
}
func editorLua(t *testing.T, m *Model, src string, out interface{}, args ...interface{}) {
	t.Helper()
	if _, ok := m.neovimEditor.client.(*fakeEditor); ok {
		t.Fatalf("this test runs Lua in Neovim and cannot use the fake: use editorUsabilityFixture\n%s", src)
	}
	drainEditorWriter(t, m)
	if err := rawEditorLua(underlyingClient(m.neovimEditor.client).Conn, src, out, args...); err != nil {
		t.Fatal(err)
	}
}

// drainEditorWriter waits until the host's writer has delivered everything the
// host queued (keys, mouse input, posted calls), so a raw read sees what the
// user did: the host only queues input, it does not write it on Update.
func drainEditorWriter(t testing.TB, m *Model) {
	t.Helper()
	if d, ok := m.neovimEditor.client.(interface{ Drain(time.Duration) bool }); ok && !d.Drain(editorCallDeadline) {
		t.Fatal("the host's editor writer did not drain in 5 s")
	}
}

// editorDocuments reads the selected request's Query, Variables and Headers
// buffers on the raw connection.
func editorDocuments(t *testing.T, m *Model) map[string]string {
	t.Helper()
	q := m.request().queryPath
	var documents map[string]string
	editorLua(t, m, `return _G.veloql_request_documents(...)`, &documents, q, requestDocumentPath(q, "variables.json"), requestDocumentPath(q, "headers.json"))
	return documents
}

// rawEditorLua is how tests read and set up Neovim: on the raw connection, not
// through the host's request guard. A test read made while Neovim briefly
// blocked was handed back unfinished, which a helper turned into t.Fatal ("the
// editor is finishing a command"), and the abandoned read made the host resync
// as if a product request had been deferred. It waits up to 5 s for Neovim to
// be between commands (nvim_get_mode answers even then), so it does not queue
// behind a pending command, and fails rather than hangs if Neovim does not
// answer in 10 s.
func rawEditorLua(n *nvimConn, src string, out interface{}, args ...interface{}) error {
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mode, err := n.Mode()
		if err != nil {
			return err
		}
		if !mode.Blocking {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Neovim waited for the rest of a command for 5 s (mode %q)", mode.Mode)
		}
	}
	done := make(chan error, 1)
	go func() { done <- n.ExecLua(src, out, args...) }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		return errors.New("Neovim did not answer a test read in 10 s")
	}
}
func editorWait(t *testing.T, m *Model, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-m.neovimEditor.redrawReady:
			m.neovimEditor.frame = m.neovimEditor.snapshotFrame()
		default:
		}
		if predicate() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	var details map[string]interface{}
	editorLua(t, m, `return {mode=vim.api.nvim_get_mode().mode,win=vim.api.nvim_get_current_win(),file=vim.api.nvim_buf_get_name(0),modifiable=vim.bo.modifiable}`, &details)
	t.Fatalf("timed out waiting for editor state; status=%s details=%v", m.status, details)
}
func editorTop(t *testing.T, m *Model, name string) int {
	t.Helper()
	var top int
	editorLua(t, m, `return vim.api.nvim_win_call(...,function() return vim.fn.winsaveview().topline end)`, &top, m.neovimEditor.windows[name])
	return top
}
func TestEditorWheelOneRow(t *testing.T) {
	m := editorUsabilityFixture(t)
	for _, name := range []string{"query", "variables", "response"} {
		t.Run(name, func(t *testing.T) {
			pane, _ := m.editorPane(name)
			before := editorTop(t, m, name)
			m.Update(tea.MouseWheelMsg{X: pane.x + 10, Y: pane.y + 2, Button: tea.MouseWheelDown})
			editorWait(t, m, func() bool { return editorTop(t, m, name) > before })
			if got := editorTop(t, m, name); got != before+1 {
				t.Fatalf("one wheel event moved %d rows, want 1", got-before)
			}
			m.Update(tea.MouseWheelMsg{X: pane.x + 10, Y: pane.y + 2, Button: tea.MouseWheelUp})
			editorWait(t, m, func() bool { return editorTop(t, m, name) == before })
		})
	}
}

func editorWheel(m *Model, pane editorPane, button tea.MouseButton, n int) {
	for i := 0; i < n; i++ {
		m.Update(tea.MouseWheelMsg{X: pane.x + 10, Y: pane.y + 2, Button: button})
	}
}
func TestEditorWheelPreservesFocusAndSelection(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("query")
	m.syncEditorPanes()
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return mode == "i"
	})
	editorLua(t, m, `vim.api.nvim_win_set_cursor(0,{10,0})`, nil)
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	editorWait(t, m, func() bool {
		var mode string
		var cursor []int
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)`, &cursor)
		return mode == "s" && cursor[1] == 2
	})
	var before []int
	editorLua(t, m, `return {vim.api.nvim_get_current_win(),vim.fn.getpos('v')[2],vim.fn.getpos('v')[3],vim.api.nvim_win_get_cursor(0)[1],vim.api.nvim_win_get_cursor(0)[2]}`, &before)
	pane, _ := m.editorPane("response")
	editorWheel(m, pane, tea.MouseWheelDown, 10)
	editorWait(t, m, func() bool { return editorTop(t, m, "response") > 1 })
	var after []int
	editorLua(t, m, `return {vim.api.nvim_get_current_win(),vim.fn.getpos('v')[2],vim.fn.getpos('v')[3],vim.api.nvim_win_get_cursor(0)[1],vim.api.nvim_win_get_cursor(0)[2]}`, &after)
	if fmt.Sprint(before) != fmt.Sprint(after) || m.focusedEditorPane() != "query" {
		t.Fatalf("wheel changed focus/selection: %v -> %v", before, after)
	}
}
func TestEditorFocusDoesNotResetViewport(t *testing.T) {
	m := editorUsabilityFixture(t)
	pane, _ := m.editorPane("response")
	editorWheel(m, pane, tea.MouseWheelDown, 15)
	editorWait(t, m, func() bool { return editorTop(t, m, "response") > 1 })
	before := editorTop(t, m, "response")
	m.focusEditorPane("variables")
	m.syncEditorPanes()
	if got := editorTop(t, m, "response"); got != before {
		t.Fatalf("focus reset response viewport %d -> %d", before, got)
	}
}
func TestEditorFooterClickPreservesCursor(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("response")
	m.syncEditorPanes()
	var before []int
	editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)`, &before)
	pane, _ := m.editorPane("response")
	m.Update(tea.MouseClickMsg{X: pane.x + 15, Y: pane.y + pane.height - 1, Button: tea.MouseLeft})
	editorLua(t, m, `vim.cmd('redraw')`, nil)
	var after []int
	editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)`, &after)
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("blank footer click moved cursor: %v -> %v", before, after)
	}
}
func TestEditorResponseNavigation(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("response")
	m.syncEditorPanes()
	for _, cmd := range []string{"down", "page_down", "bottom", "top", "line_select", "copy", "dismiss"} {
		t.Run(cmd, func(t *testing.T) {
			editorLua(t, m, `vim.cmd('stopinsert');vim.cmd('normal! '..string.char(27));vim.api.nvim_win_set_cursor(0,{10,0})`, nil)
			if _, err := m.executeEditorBinding(editorCommand{ID: cmd}); err != nil {
				t.Fatal(err)
			}
			editorLua(t, m, `vim.cmd('redraw')`, nil)
			var mode string
			var cursor []int
			var copied string
			editorWait(t, m, func() bool {
				editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
				editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)`, &cursor)
				editorLua(t, m, `return vim.fn.getreg('"')`, &copied)
				switch cmd {
				case "down":
					return cursor[0] == 11
				case "page_down":
					return cursor[0] > 10
				case "bottom":
					return cursor[0] == 500
				case "top":
					return cursor[0] == 1
				case "line_select":
					return strings.ContainsAny(mode, "vVsS")
				case "copy":
					return copied == "row 0010\n"
				default:
					return mode == "n"
				}
			})
		})
	}
}

func TestEditorWheelBurstsAndBounds(t *testing.T) {
	m := editorUsabilityFixture(t)
	for _, name := range []string{"query", "variables", "response"} {
		t.Run(name, func(t *testing.T) {
			pane, _ := m.editorPane(name)
			editorWheel(m, pane, tea.MouseWheelDown, 25)
			editorWait(t, m, func() bool { return editorTop(t, m, name) == 26 })
			editorWheel(m, pane, tea.MouseWheelUp, 25)
			editorWait(t, m, func() bool { return editorTop(t, m, name) == 1 })
			editorWheel(m, pane, tea.MouseWheelUp, 5)
			editorWheel(m, pane, tea.MouseWheelDown, 1)
			editorWait(t, m, func() bool { return editorTop(t, m, name) == 2 })
			editorWheel(m, pane, tea.MouseWheelDown, 510)
			editorWait(t, m, func() bool { return editorTop(t, m, name) == 500 })
			editorWheel(m, pane, tea.MouseWheelUp, 1)
			editorWait(t, m, func() bool { return editorTop(t, m, name) == 499 })
		})
	}
}
func TestEditorResponseViewAndTabRestoration(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("response")
	m.syncEditorPanes()
	editorLua(t, m, `vim.api.nvim_win_set_cursor(0,{100,4});vim.fn.winrestview({topline=90})`, nil)
	before := editorTop(t, m, "response")
	m.request().responseView = 1
	m.syncEditorPanes()
	m.request().responseView = 0
	m.syncEditorPanes()
	if got := editorTop(t, m, "response"); got != before {
		t.Fatalf("JSON/HTTP switch lost viewport %d -> %d", before, got)
	}
	m.current().Active = 1
	m.syncEditorPanes()
	m.current().Active = 0
	m.syncEditorPanes()
	if got := editorTop(t, m, "response"); got != before {
		t.Fatalf("tab switch lost viewport %d -> %d", before, got)
	}
	m.request().responseCollapsed = true
	m.syncEditorPanes()
	m.request().responseCollapsed = false
	m.syncEditorPanes()
	if got := editorTop(t, m, "response"); got != before {
		t.Fatalf("collapse/expand lost viewport %d -> %d", before, got)
	}
}

func TestEditorDragStaysInOriginPane(t *testing.T) {
	m := editorUsabilityFixture(t)
	pane, _ := m.editorPane("query")
	m.Update(tea.MouseClickMsg{X: pane.x + 8, Y: pane.y + 1, Button: tea.MouseLeft})
	editorWait(t, m, func() bool {
		var c []int
		editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)`, &c)
		return c[0] == 2
	})
	m.Update(tea.MouseMotionMsg{X: 0, Y: pane.y + 4, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 0, Y: pane.y + 4, Button: tea.MouseLeft})
	var c []int
	var mode string
	editorWait(t, m, func() bool {
		editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)`, &c)
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return strings.ContainsAny(mode, "sSvV")
	})
	if c[0] != 5 {
		t.Fatalf("drag crossing divider lost query selection endpoint: %v", c)
	}
	if m.focusedEditorPane() != "query" {
		t.Fatal("drag changed focus")
	}
}

func TestEditorLongLinesScrollWithoutWrapping(t *testing.T) {
	for _, modal := range []bool{false, true} {
		t.Run(fmt.Sprintf("modal=%v", modal), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			m.State.VimMode = modal
			editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, modal)
			for _, name := range []string{"query", "variables", "headers", "json", "http"} {
				t.Run(name, func(t *testing.T) {
					paneName := name
					m.request().inputView = 0
					m.request().responseView = 0
					if name == "headers" {
						m.request().inputView = 1
					}
					if name == "json" || name == "http" {
						paneName = "response"
					}
					if name == "http" {
						m.request().responseView = 1
					}
					m.focusEditorPane(paneName)
					m.syncEditorPanes()
					pane, _ := m.editorPane(paneName)
					win := m.neovimEditor.windows[paneName]
					editorLua(t, m, `local win,text=...;local b=vim.api.nvim_win_get_buf(win);local readonly=vim.bo[b].readonly;vim.bo[b].readonly=false;vim.bo[b].modifiable=true;vim.api.nvim_buf_set_lines(b,0,-1,false,{text,'second line','third line'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b);vim.bo[b].readonly=readonly;vim.bo[b].modifiable=not readonly;vim.api.nvim_win_set_cursor(win,{1,0});vim.api.nvim_win_call(win,function() vim.fn.winrestview({topline=1,leftcol=0,skipcol=0}) end)`, nil, win, strings.Repeat("abcdefghij 😀 界 ", 100))
					var wrap bool
					editorLua(t, m, `return vim.wo[...].wrap`, &wrap, win)
					if wrap {
						t.Fatal("editor has wrapping enabled")
					}
					var view map[string]int
					for _, step := range []struct {
						button tea.MouseButton
						left   int
					}{{tea.MouseWheelRight, 1}, {tea.MouseWheelRight, 2}, {tea.MouseWheelLeft, 1}, {tea.MouseWheelLeft, 0}} {
						editorWheel(m, pane, step.button, 1)
						editorLua(t, m, `return vim.api.nvim_win_call(...,vim.fn.winsaveview)`, &view, win)
						if view["leftcol"] != step.left {
							t.Fatalf("horizontal wheel must finish synchronously: %v want column %d", view, step.left)
						}
					}
					editorWheel(m, pane, tea.MouseWheelDown, 1)
					editorLua(t, m, `return vim.api.nvim_win_call(...,vim.fn.winsaveview)`, &view, win)
					if view["topline"] != 2 || view["skipcol"] != 0 {
						t.Fatalf("long line wrapped instead of scrolling one document row: %v", view)
					}
					editorWheel(m, pane, tea.MouseWheelUp, 1)
					editorLua(t, m, `return vim.api.nvim_win_call(...,vim.fn.winsaveview)`, &view, win)
					if view["topline"] != 1 {
						t.Fatalf("vertical reversal did not restore long line: %v", view)
					}
					editorLua(t, m, `vim.api.nvim_win_set_cursor(...,{1,0})`, nil, win)
					if _, err := m.executeEditorBinding(editorCommand{ID: "end"}); err != nil {
						t.Fatal(err)
					}
					editorWait(t, m, func() bool {
						editorLua(t, m, `return vim.api.nvim_win_call(...,vim.fn.winsaveview)`, &view, win)
						return view["leftcol"] > pane.width
					})
					// Switching tabs/views and pane reconfiguration must retain nowrap.
					m.syncEditorPanes()
					editorLua(t, m, `return vim.wo[...].wrap`, &wrap, win)
					if wrap {
						t.Fatal("pane reconfiguration enabled wrapping")
					}
				})
			}
		})
	}
}

func TestEditorRenderedScrollRows(t *testing.T) {
	m := editorUsabilityFixture(t)
	pane, _ := m.editorPane("response")
	for _, vim := range []bool{false, true} {
		m.State.VimMode = vim
		editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
		editorWheel(m, pane, tea.MouseWheelDown, 20)
		top := 1 + 20
		if vim {
			top += 20
		}
		editorWait(t, m, func() bool {
			for _, grid := range m.neovimEditor.frame.grids {
				if grid.win == m.neovimEditor.windows["response"] {
					return strings.Contains(ansi.Strip(strings.Split(grid.render(), "\n")[0]), fmt.Sprintf("row %04d", top))
				}
			}
			return false
		})
		frame, _ := m.layout()
		cells := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(frame).Draw(cells, cells.Bounds())
		for y := 0; y < pane.height-1; y++ {
			var row strings.Builder
			for x := 0; x < pane.width; x++ {
				cell := cells.CellAt(pane.x+x, pane.y+y)
				if cell == nil || cell.Style.Bg == nil {
					t.Fatalf("unpainted scrolled cell %d,%d", x, y)
				}
				row.WriteString(cell.Content)
			}
			if !strings.Contains(row.String(), fmt.Sprintf("row %04d", top+y)) {
				t.Fatalf("corrupt scrolled row %d: %s", top+y, row.String())
			}
		}
	}
}
func TestEditorResizePreservesSelection(t *testing.T) {
	for _, vimMode := range []bool{false, true} {
		t.Run(fmt.Sprint(vimMode), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			if vimMode {
				if _, err := m.executeEditorBinding(editorCommand{ID: "vim"}); err != nil {
					t.Fatal(err)
				}
			}
			m.focusEditorPane("response")
			m.syncEditorPanes()
			for _, size := range [][2]int{{100, 30}, {72, 14}, {140, 42}} {
				editorLua(t, m, `vim.api.nvim_win_set_cursor(0,{10,0})`, nil)
				// Real input processes pending mode transitions before making the visual
				// selection. :normal! through RPC can race stopinsert even without resize.
				if _, err := m.neovimEditor.client.Input("\x1bvll"); err != nil {
					t.Fatal(err)
				}
				editorWait(t, m, func() bool {
					var mode string
					editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
					return mode == "v"
				})
				var before, after []int
				editorLua(t, m, `return {vim.fn.getpos('v')[2],vim.fn.getpos('v')[3],vim.api.nvim_win_get_cursor(0)[1],vim.api.nvim_win_get_cursor(0)[2]}`, &before)
				if fmt.Sprint(before) != "[10 1 10 2]" {
					t.Fatalf("native input did not establish selection: %v", before)
				}
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				editorLua(t, m, `return {vim.fn.getpos('v')[2],vim.fn.getpos('v')[3],vim.api.nvim_win_get_cursor(0)[1],vim.api.nvim_win_get_cursor(0)[2]}`, &after)
				var mode string
				editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
				if fmt.Sprint(before) != fmt.Sprint(after) || mode != "v" {
					t.Fatalf("resize %v changed readonly selection %v -> %v (%s)", size, before, after, mode)
				}
			}
		})
	}
}

func TestEditorRepeatedLineSelection(t *testing.T) {
	m := editorUsabilityFixture(t)
	for _, name := range []string{"response", "query"} {
		t.Run(name, func(t *testing.T) {
			m.focusEditorPane(name)
			m.syncEditorPanes()
			editorLua(t, m, `vim.api.nvim_win_set_cursor(0,{10,0})`, nil)
			var before int
			editorLua(t, m, `return vim.b.changedtick`, &before)
			for i := 0; i < 2; i++ {
				if _, err := m.executeEditorBinding(editorCommand{ID: "line_select"}); err != nil {
					t.Fatal(err)
				}
				editorWait(t, m, func() bool {
					var mode string
					editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
					return mode == "S" || mode == "s"
				})
			}
			var after int
			editorLua(t, m, `return vim.b.changedtick`, &after)
			if before != after {
				t.Fatalf("select line changed text: tick %d -> %d", before, after)
			}
		})
	}
}

// A trackpad can reverse direction before Neovim has consumed the previous
// mouse input. Do not insert RPC state reads between these wheel messages.
func TestEditorWheelRapidReversal(t *testing.T) {
	for _, vim := range []bool{false, true} {
		t.Run(fmt.Sprintf("vim=%v", vim), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			m.State.VimMode = vim
			editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
			m.focusEditorPane("response")
			m.syncEditorPanes()
			pane, _ := m.editorPane("response")
			events := []tea.MouseButton{tea.MouseWheelUp, tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelDown, tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelDown}
			for cycle := 0; cycle < 20; cycle++ {
				editorLua(t, m, `vim.api.nvim_win_call(...,function() vim.api.nvim_win_set_cursor(0,{1,0});vim.fn.winrestview({topline=1,skipcol=0}) end)`, nil, m.neovimEditor.windows["response"])
				for _, button := range events {
					editorWheel(m, pane, button, 1)
				}
				editorWait(t, m, func() bool { return editorTop(t, m, "response") == 3 })
				for poll := 0; poll < 5; poll++ {
					time.Sleep(10 * time.Millisecond)
					if got := editorTop(t, m, "response"); got != 3 {
						t.Fatalf("cycle %d: viewport drifted after reversal sequence: got %d want 3", cycle, got)
					}
				}
			}
		})
	}
}

func TestEditorWheelEventTargets(t *testing.T) {
	m := editorUsabilityFixture(t)
	query, _ := m.editorPane("query")
	response, _ := m.editorPane("response")
	// Pin the editor busy while these real-time input messages arrive. The
	// mouse RPC is api-fast, so it still queues events during this native wait.
	started := make(chan struct{}, 1)
	if err := underlyingClient(m.neovimEditor.client).Conn.RegisterHandler("veloql_test_busy", func() { started <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- underlyingClient(m.neovimEditor.client).ExecLua(`vim.rpcnotify(vim.g.veloql_channel,'veloql_test_busy');vim.wait(150,function() return false end,5)`, nil)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("editor did not enter busy state")
	}
	editorWheel(m, query, tea.MouseWheelDown, 1)
	editorWheel(m, response, tea.MouseWheelDown, 1)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool { return editorTop(t, m, "response") > 1 })
	q, r := editorTop(t, m, "query"), editorTop(t, m, "response")
	if q != 2 || r != 2 {
		t.Fatalf("queued wheel events lost original targets: query=%d response=%d, want 2/2", q, r)
	}
}

func TestEditorWheelSynchronous(t *testing.T) {
	for _, vim := range []bool{false, true} {
		t.Run(fmt.Sprintf("vim=%v", vim), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			m.State.VimMode = vim
			editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
			for _, name := range []string{"query", "variables", "response"} {
				t.Run(name, func(t *testing.T) {
					m.focusEditorPane(name)
					m.syncEditorPanes()
					pane, _ := m.editorPane(name)
					// Focus through actual pointer input so Neovim processes its
					// Insert-entry request, rather than polling a pending API flag.
					m.Update(tea.MouseClickMsg{X: pane.x + 12, Y: pane.y + 2, Button: tea.MouseLeft})
					m.Update(tea.MouseReleaseMsg{X: pane.x + 12, Y: pane.y + 2, Button: tea.MouseLeft})
					editorWait(t, m, func() bool {
						var mode string
						editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
						if !vim && name != "response" {
							return mode == "i"
						}
						return mode == "n"
					})
					top := 1
					for _, step := range []struct {
						button tea.MouseButton
						count  int
					}{{tea.MouseWheelUp, 20}, {tea.MouseWheelDown, 20}, {tea.MouseWheelUp, 20}, {tea.MouseWheelDown, 1}, {tea.MouseWheelUp, 1}, {tea.MouseWheelDown, 1}} {
						for i := 0; i < step.count; i++ {
							editorWheel(m, pane, step.button, 1)
							if step.button == tea.MouseWheelUp {
								top = max(1, top-1)
							} else {
								top++
							}
							if got := editorTop(t, m, name); got != top {
								t.Fatalf("wheel must finish before Update returns: got %d want %d", got, top)
							}
						}
					}
					var mode string
					editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
					if !vim && name != "response" && mode != "i" {
						t.Fatalf("scroll interrupted typing: mode=%s", mode)
					}
				})
			}
		})
	}
}

func TestEditorWheelDoesNotDependOnRedrawGrid(t *testing.T) {
	m := editorUsabilityFixture(t)
	pane, _ := m.editorPane("response")
	// The host can still be displaying the previous frame while a new grid is
	// being delivered. The window is already available and owns the viewport.
	m.neovimEditor.frame = editorFrame{}
	editorWheel(m, pane, tea.MouseWheelDown, 1)
	if got := editorTop(t, m, "response"); got != 2 {
		t.Fatalf("wheel dropped while redraw was pending: top=%d", got)
	}
	editorWheel(m, pane, tea.MouseWheelUp, 1)
	if got := editorTop(t, m, "response"); got != 1 {
		t.Fatalf("reversal dropped while redraw was pending: top=%d", got)
	}
}

func TestEditorLongSwipeDrainLatency(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("response")
	m.syncEditorPanes()
	pane, _ := m.editorPane("response")
	m.View()
	started := time.Now()
	var inputTime, viewTime time.Duration
	for i := 0; i < 150; i++ {
		tick := time.Now()
		editorWheel(m, pane, tea.MouseWheelDown, 1)
		inputTime += time.Since(tick)
		tick = time.Now()
		m.View() // Bubble Tea calls View after every input, not only rendered frames.
		viewTime += time.Since(tick)
	}
	editorWheel(m, pane, tea.MouseWheelUp, 1)
	m.View()
	elapsed := time.Since(started)
	if got := editorTop(t, m, "response"); got != 150 {
		t.Fatalf("reversal lost: top=%d want 150", got)
	}
	t.Logf("150-event swipe plus reversal drained in %s (input=%s view=%s)", elapsed, inputTime, viewTime)
	if elapsed > time.Second {
		t.Fatalf("swipe blocks the following reversal for %s (want <1s)", elapsed)
	}
}

func TestEditorWheelReusesOnlyUnchangedView(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("composer=%v", enabled), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			if enabled {
				loadComposerSchema(t, m)
				m.syncEditorPanes()
				editorLua(t, m, `local w=...;local b=vim.api.nvim_win_get_buf(w);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{ user(id:"1") { name } }'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b);vim.api.nvim_win_set_cursor(w,{1,0})`, nil, m.neovimEditor.windows["query"])
				m.refreshComposerDocument(true)
			}
			checkEditorWheelReusesOnlyUnchangedView(t, m)
		})
	}
}
func checkEditorWheelReusesOnlyUnchangedView(t *testing.T, m *Model) {
	t.Helper()
	pane, _ := m.editorPane("response")
	before := m.View()
	editorWheel(m, pane, tea.MouseWheelDown, 1)
	if got := m.View(); got.Content != before.Content {
		t.Fatal("wheel recomposed a frame before native redraw changed it")
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case <-m.neovimEditor.redrawReady:
			frame := m.neovimEditor.snapshotFrame()
			m.Update(frame)
			view := m.View()
			row := strings.Split(ansi.Strip(view.Content), "\n")[pane.y]
			if strings.Contains(row, "row 0002") {
				assertEditorViewMatchesFreshLayout(t, m, view.Content)
				m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
				m.View()
				return
			}
		case <-deadline:
			t.Fatal("native redraw failed to invalidate cached editor view")
		}
	}
}

func assertEditorViewMatchesFreshLayout(t *testing.T, m *Model, content string) {
	t.Helper()
	fresh, _ := m.layout()
	actual, expected := uv.NewScreenBuffer(m.width, m.height), uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(content).Draw(actual, actual.Bounds())
	uv.NewStyledString(fresh).Draw(expected, expected.Bounds())
	for y := 0; y < m.height; y++ {
		for x := 0; x < m.width; x++ {
			if !actual.CellAt(x, y).Equal(expected.CellAt(x, y)) {
				t.Fatalf("cached frame differs from fresh layout at %d,%d: %#v vs %#v", x, y, actual.CellAt(x, y), expected.CellAt(x, y))
			}
		}
	}
}

func TestEditorProgramSwipeDrainLatency(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("response")
	m.syncEditorPanes()
	pane, _ := m.editorPane("response")
	// Race instrumentation deliberately makes cell rendering much slower.
	// Keep the event-loop correctness check there; measure the sustained
	// 500-event performance budget in ordinary builds.
	count, race := 500, false
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				race = true
				count = 30
			}
		}
	}
	limit := 2 * time.Second
	if race {
		limit = 0
	}
	elapsed := runWheelBurst(t, m, pane.x+10, pane.y+2, count, limit)
	top := editorTop(t, m, "response")
	wantTop := min(500, count+1) - 1
	if top != wantTop {
		t.Fatalf("program lost reversal: top=%d want %d", top, wantTop)
	}
	t.Logf("actual Bubble Tea event loop and input reader: %d wheels plus reversal in %s (race=%v)", count, elapsed, race)
}

func TestEditorProgramSwipeWithComposerDrainLatency(t *testing.T) {
	m := editorUsabilityFixture(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	var query strings.Builder
	query.WriteString("query Hello {\n  user(id: \"1\") {\n")
	for i := 0; i < 600; i++ {
		fmt.Fprintf(&query, "    item%d: id\n", i)
	}
	query.WriteString("  }\n}")
	editorLua(t, m, `local wins,text=...;local b=vim.api.nvim_win_get_buf(wins.query);vim.api.nvim_buf_set_lines(b,0,-1,false,vim.split(text,'\n',{plain=true}));vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b);_G.veloql_composer_enabled=true;vim.api.nvim_win_set_cursor(wins.query,{1,0});_G.veloql_publish()`, nil, m.neovimEditor.windows, query.String())
	m.refreshComposerDocument(true)
	m.focusEditorPane("query")
	m.syncEditorPanes()
	pane, _ := m.editorPane("query")
	// Race instrumentation deliberately makes cell rendering much slower.
	// Keep the event-loop correctness check there; measure the sustained
	// 500-event performance budget in ordinary builds.
	count, race := 500, false
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				race = true
				count = 30
			}
		}
	}
	limit := 2 * time.Second
	if race {
		limit = 0
	}
	elapsed := runWheelBurst(t, m, pane.x+10, pane.y+2, count, limit)
	top := editorTop(t, m, "query")
	wantTop := count
	if top != wantTop {
		t.Fatalf("program lost reversal: top=%d want %d", top, wantTop)
	}
	t.Logf("actual Bubble Tea event loop and input reader: %d wheels plus reversal in %s (race=%v)", count, elapsed, race)
}

func TestEditorWheelCursorDoesNotPublishComposerSelection(t *testing.T) {
	m := editorUsabilityFixture(t)
	var counts []int
	editorLua(t, m, `local win=...;_G.veloql_composer_enabled=true;vim.api.nvim_set_current_win(win);vim.api.nvim_win_set_cursor(win,{1,0})
 local publish=_G.veloql_publish
 local count=0
 _G.veloql_publish=function() count=count+1 end
 for i=1,50 do
  _G.veloql_scroll(win,'down')
  -- Neovim can deliver CursorMoved after the noautocmd command returns.
  vim.api.nvim_exec_autocmds('CursorMoved',{buffer=vim.api.nvim_win_get_buf(win)})
 end
 local wheel=count
 local query_path=vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(win))
 local anchored=_G.veloql_composer_documents(query_path,vim.fs.joinpath(vim.fs.dirname(query_path),'variables.json')).Line
 local cursor=vim.api.nvim_win_get_cursor(win)
 vim.api.nvim_win_set_cursor(win,{cursor[1]+1,cursor[2]})
 vim.api.nvim_exec_autocmds('CursorMoved',{buffer=vim.api.nvim_win_get_buf(win)})
 _G.veloql_publish=publish
 return {wheel,count,anchored,cursor[1]}`, &counts, m.neovimEditor.windows["query"])
	if counts[0] != 0 || counts[1] != 1 || counts[2] != 1 || counts[3] <= 1 {
		t.Fatalf("wheel movement should preserve Composer selection; deliberate cursor movement should publish: %v", counts)
	}
}

// Rows past the end of a document are blank in every editor window, as
// Query's are; Neovim's default draws a "~" on each.
func TestEditorRowsPastTheEndAreBlank(t *testing.T) {
	m := editorUsabilityFixture(t)
	for name, win := range m.neovimEditor.windows {
		var eob string
		editorLua(t, m, `return vim.api.nvim_get_option_value('fillchars', {win = ...}):match('eob:([^,]*)') or '~'`, &eob, win)
		if eob != " " {
			t.Errorf("%s window draws %q past the end, want a blank", name, eob)
		}
	}
}

// The read-only dialogs (Response details, Resolved request, Request
// history) read as sheets, not editors: text from the pane's first column
// with no line numbers or sign column, the dialog's panel background, no
// Neovim ruler, and a height that fits the text (ten rows at least).
func TestReadOnlyDialogsDropTheEditorChrome(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.openResponseDetails()
	pane, ok := m.editorPane("environments")
	if !ok {
		t.Fatal("no dialog pane")
	}
	editorWait(t, m, func() bool { return strings.Contains(cellsAt(m.frameCells(), pane.x, pane.y, pane.width), "Not sent") })
	f := m.frameCells()
	if got := cellsAt(f, pane.x, pane.y, 8); got != "Not sent" {
		t.Fatalf("the first row reads %q, want the text from the first column", got)
	}
	for _, at := range [][2]int{{pane.x, pane.y}, {pane.x + pane.width - 1, pane.y + 1}, {pane.x, pane.y + pane.height - 1}} {
		if cell := f.CellAt(at[0], at[1]); cell == nil || cell.Style.Bg == nil || !sameColor(cell.Style.Bg, colors.panelBackground) {
			t.Fatalf("cell %v is %+v, want the panel background", at, cell)
		}
	}
	if footer := strings.TrimSpace(cellsAt(f, pane.x, pane.y+pane.height-1, pane.width)); footer != "" {
		t.Fatalf("the command row reads %q, want no ruler", footer)
	}
	if _, _, _, h := m.environmentEditorGeometry(); h != 10 {
		t.Fatalf("the dialog is %d rows for two lines of text, want 10", h)
	}
}

// A sheet's marks and GraphQL/JSON regions reach the document as highlight
// extmarks, so the dialog colors what Go marked and the editor's tokenizer
// colors embedded code.
func TestSheetMarksReachTheDocument(t *testing.T) {
	m := editorUsabilityFixture(t)
	s := &sheet{}
	s.add(sheetSpan{"200 OK", sheetGood}, sheetSpan{" · 3 ms", ""})
	s.add(sheetSpan{"query Q { id }", ""})
	s.add(sheetSpan{`{"id": "1"}`, ""})
	s.regions = []sheetRegion{{1, 1, "graphql"}, {2, 2, "json"}}
	m.openSheet("sheet-test.txt", "Sheet", s)
	var groups map[string]string
	editorLua(t, m, `local b=vim.fn.bufnr(...);local out={}
for _,e in ipairs(vim.api.nvim_buf_get_extmarks(b,vim.api.nvim_create_namespace('veloql-sheet'),0,-1,{details=true})) do
  out[e[2]..':'..e[3]]=e[4].hl_group end
return out`, &groups, filepath.Join(m.neovimEditor.root, "sheet-test.txt"))
	// Rows 1 and 2 take the tokenizer's groups: query's Structure, the
	// JSON string's String.
	for at, want := range map[string]string{"0:0": sheetGood, "1:0": "Structure", "2:8": "String"} {
		if groups[at] != want {
			t.Errorf("row:col %s has group %q, want %s (all: %v)", at, groups[at], want, groups)
		}
	}
}

// The environment editor says whether the file is valid and how many
// environments it defines, names the error when it is not, and marks the
// environment the current workspace uses.
func TestEnvironmentEditorShowsItsStateAndTheWorkspacesEnvironment(t *testing.T) {
	m := editorUsabilityFixture(t)
	if err := os.WriteFile(m.environmentsPath(), []byte("{\n  \"Local\": {\"a\": 1},\n  \"Staging\": {\"a\": 2}\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "Staging"
	refreshEnvironmentCache(t, m)
	m.openEnvironmentEditor()
	findCells(t, m.frameCells(), m.width, m.height, "✓ 2 environments")
	var marked []int
	editorLua(t, m, `local b=vim.fn.bufnr(...);local rows={}
for _,e in ipairs(vim.api.nvim_buf_get_extmarks(b,vim.api.nvim_create_namespace('veloql-environment-mark'),0,-1,{details=true})) do
  if e[4].virt_text then rows[#rows+1]=e[2] end end
return rows`, &marked, m.environmentsPath())
	if len(marked) != 1 || marked[0] != 2 {
		t.Fatalf("marked rows %v, want row 2 (Staging)", marked)
	}
	m.environmentEditorOpen().error = "Environments: invalid JSON at line 3"
	x, y := findCells(t, m.frameCells(), m.width, m.height, "Environments: invalid JSON at line 3")
	if cell := m.frameCells().CellAt(x, y); !sameColor(cell.Style.Fg, colors.errorText) {
		t.Fatalf("the error is %+v, want the error color", cell.Style)
	}
	m.closeEnvironmentEditor()
}
