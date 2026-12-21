package tui

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestEditorGeometryLeavesRootGridStable(t *testing.T) {
	m := editorUsabilityFixture(t)
	check := func() {
		t.Helper()
		var dimensions []int
		editorLua(t, m, `local w=...;return {vim.o.columns,vim.o.lines,vim.api.nvim_win_get_width(w),vim.api.nvim_win_get_height(w)}`, &dimensions, m.neovimEditor.windows["query"])
		pane, ok := m.editorPane("query")
		if !ok || len(dimensions) != 4 || dimensions[0] != m.width || dimensions[1] != m.height || dimensions[2] != pane.width || dimensions[3] != pane.height-1 {
			t.Fatalf("root or external pane dimensions disagree: native=%v terminal=%dx%d pane=%+v", dimensions, m.width, m.height, pane)
		}
	}
	check()
	toggleSidebarFromPaneLevel(t, m)
	check()
	toggleSidebarFromPaneLevel(t, m)
	check()
	m.resizingRequest = actRequestHorizontal
	g := m.requestGeometry()
	m.resizeRequest(g.x+g.query+2, g.y+2)
	m.syncEditorPanes()
	check()
	m.resizingRequest = actNone
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	check()
}

func TestEditorDividerResizeNeverBlank(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.View()
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	for _, offset := range []int{8, -5, 12, 0} {
		m.Update(tea.MouseMotionMsg{X: g.x + g.query + offset, Y: g.y + 3, Button: tea.MouseLeft})
		pane, _ := m.editorPane("query")
		rows := strings.Split(m.View().Content, "\n")
		text := ansi.Strip(ansi.Cut(rows[pane.y], pane.x, pane.x+pane.width))
		if !strings.Contains(text, "row 0001") {
			t.Fatalf("query blank during resize offset=%d: %q", offset, text)
		}
	}
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
}

func TestEditorDividerDragDrainLatency(t *testing.T) {
	m := editorUsabilityFixture(t)
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	m.View()
	var updateTime, viewTime time.Duration
	start := time.Now()
	count := 150
	if editorResizeRaceBuild() {
		count = 30
	}
	for i := 0; i < count; i++ {
		stage := time.Now()
		m.Update(tea.MouseMotionMsg{X: g.x + g.query + i%20 - 10, Y: g.y + 3, Button: tea.MouseLeft})
		updateTime += time.Since(stage)
		stage = time.Now()
		m.View()
		viewTime += time.Since(stage)
	}
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	m.View()
	elapsed := time.Since(start)
	t.Logf("%d divider updates, render and reversal: %s (Update %s, View %s)", count, elapsed, updateTime, viewTime)
	if !editorResizeRaceBuild() && elapsed > time.Second {
		t.Fatalf("divider drag input backlog: %s", elapsed)
	}
}

func editorResizeRaceBuild() bool {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				return true
			}
		}
	}
	return false
}

func TestEditorDividerRenderingMatchesFreshLayout(t *testing.T) {
	for _, state := range []string{"disabled", "expanded", "collapsed"} {
		t.Run(state, func(t *testing.T) {
			var m *Model
			if state == "disabled" {
				m = editorUsabilityFixture(t)
			} else {
				m = composerResizeFixture(t)
				if state == "collapsed" {
					m.composer().collapsed = true
					m.syncEditorPanes()
				}
			}
			checkEditorDividerRenderingMatchesFreshLayout(t, m)
		})
	}
}
func checkEditorDividerRenderingMatchesFreshLayout(t *testing.T, m *Model) {
	t.Helper()
	for _, direction := range []string{"sidebar-resize", "request-horizontal", "request-vertical"} {
		h := target(t, m, uiActionNamed(direction), 0)
		m.Update(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
		m.View()
		for _, delta := range []int{6, -3, 0} {
			x, y := h.x, h.y
			if direction == "request-horizontal" || direction == "sidebar-resize" {
				x += delta
			} else {
				y += delta
			}
			m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
			assertEditorViewMatchesFreshLayout(t, m, m.View().Content)
		}
		m.Update(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
	}
}

func TestEditorProgramDividerDragDrainLatency(t *testing.T) {
	m := editorUsabilityFixture(t)
	g := m.requestGeometry()
	editorLua(t, m, `vim.g.program_resize_calls=0;local resize=_G.veloql_resize_panes;_G.veloql_resize_panes=function(...)vim.g.program_resize_calls=vim.g.program_resize_calls+1;return resize(...)end`, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	program := NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithWindowSize(140, 42), tea.WithoutSignals())
	done := make(chan error, 1)
	go func() { _, err := program.Run(); done <- err }()
	count := 300
	if editorResizeRaceBuild() {
		count = 30
	}
	start := time.Now()
	program.Send(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	for i := 0; i < count; i++ {
		program.Send(tea.MouseMotionMsg{X: g.x + g.query + i%20 - 10, Y: g.y + 3, Button: tea.MouseLeft})
	}
	program.Send(tea.MouseReleaseMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	program.Send(tea.Quit())
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		program.Kill()
		t.Fatal("divider input did not drain")
	}
	elapsed := time.Since(start)
	t.Logf("program drained %d drag events and reversal in %s", count, elapsed)
	if m.resizingRequest != actNone || m.requestGeometry().query != g.query {
		t.Fatal("release/reversal not applied")
	}
	var width int
	editorLua(t, m, `return vim.api.nvim_win_get_width(...)`, &width, m.neovimEditor.windows["query"])
	var applied int
	editorLua(t, m, `return vim.g.program_resize_calls`, &applied)
	if applied < count-1 {
		t.Fatalf("program exited with queued drag input: native resize calls=%d want at least %d", applied, count-1)
	}
	if width != g.query {
		t.Fatalf("native width=%d want=%d", width, g.query)
	}
	if !editorResizeRaceBuild() && elapsed > 2*time.Second {
		t.Fatalf("divider program backlog: %s", elapsed)
	}
}

func TestEditorDividerGeometryDoesNotReinitializeOrSave(t *testing.T) {
	m := editorUsabilityFixture(t)
	editorLua(t, m, `vim.g.resize_reinitializations=0;vim.g.resize_saves=0;vim.api.nvim_create_autocmd({'FileType','BufEnter'},{callback=function()vim.g.resize_reinitializations=vim.g.resize_reinitializations+1 end});local original=_G.veloql_save_session;_G.veloql_save_session=function()vim.g.resize_saves=vim.g.resize_saves+1;return original() end`, nil)
	beforeFocus := m.contentFocus
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	for _, offset := range []int{8, -6, 0} {
		m.Update(tea.MouseMotionMsg{X: g.x + g.query + offset, Y: g.y + 3, Button: tea.MouseLeft})
		var width int
		editorLua(t, m, `return vim.api.nvim_win_get_width(...)`, &width, m.neovimEditor.windows["query"])
		if width != g.query+offset {
			t.Fatalf("native resize not synchronous: %d want %d", width, g.query+offset)
		}
	}
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	var counts []int
	editorLua(t, m, `return {vim.g.resize_reinitializations,vim.g.resize_saves}`, &counts)
	if counts[0] != 0 || counts[1] != 0 || m.contentFocus != beforeFocus {
		t.Fatalf("resize repeated lifecycle work or changed focus: %v %s -> %s", counts, beforeFocus, m.contentFocus)
	}
}

func TestEditorDividerResizeSettledFrame(t *testing.T) {
	m := editorUsabilityFixture(t)
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: g.x + g.query + 8, Y: g.y + 3, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query + 8, Y: g.y + 3, Button: tea.MouseLeft})
	editorWait(t, m, func() bool {
		for _, name := range []string{"query", "variables", "response"} {
			pane, _ := m.editorPane(name)
			found := false
			for _, grid := range m.neovimEditor.frame.grids {
				if grid.win == m.neovimEditor.windows[name] && grid.width == pane.width && grid.height == pane.height-1 && strings.Contains(ansi.Strip(grid.render()), "row 0001") {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	})
}

func TestEditorVerticalDividerKeepsBothEditorsAtLimits(t *testing.T) {
	m := editorUsabilityFixture(t)
	h := target(t, m, actRequestVertical, 0)
	m.Update(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
	for _, y := range []int{0, 1000, h.y} {
		m.Update(tea.MouseMotionMsg{X: h.x, Y: y, Button: tea.MouseLeft})
		for _, name := range []string{"query", "variables"} {
			pane, ok := m.editorPane(name)
			if !ok || pane.height < 2 {
				t.Fatalf("%s disappeared at divider y=%d", name, y)
			}
		}
	}
	m.Update(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
}

func TestEditorFooterStaysInsideShrinkingPane(t *testing.T) {
	for _, modal := range []bool{false, true} {
		for _, name := range []string{"query", "variables", "response", "http"} {
			t.Run(fmt.Sprintf("%s/modal=%v", name, modal), func(t *testing.T) {
				m := editorUsabilityFixture(t)
				m.State.VimMode = modal
				editorLua(t, m, `_G.veloql_set_vim_mode(...);vim.opt.ruler=true`, nil, modal)
				paneName := name
				if name == "http" {
					paneName = "response"
					m.request().responseView = 1
					m.syncEditorPanes()
					editorLua(t, m, `_G.veloql_set_response(...,'row 0001')`, nil, m.request().responseDocumentPath())
				}
				m.focusEditorPane(paneName)
				m.syncEditorPanes()
				footer := func() string {
					pane, _ := m.editorPane(paneName)
					rows := strings.Split(m.View().Content, "\n")
					return ansi.Strip(ansi.Cut(rows[pane.y+pane.height-1], pane.x, pane.x+pane.width))
				}
				editorWait(t, m, func() bool { return strings.Contains(footer(), "1,1") })
				g := m.requestGeometry()
				m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
				m.View()
				offset := -20
				if paneName == "response" {
					offset = 20
				}
				for _, distance := range []int{20, 50} {
					delta := distance
					if offset < 0 {
						delta = -distance
					}
					m.Update(tea.MouseMotionMsg{X: g.x + g.query + delta, Y: g.y + 3, Button: tea.MouseLeft})
					if text := footer(); !strings.Contains(text, "1,1") || !strings.HasSuffix(text, "Top ") && name != "http" {
						t.Fatalf("ruler shifted out of shrinking viewport: %q", text)
					}
				}
				m.Update(tea.MouseReleaseMsg{X: g.x + g.query + offset, Y: g.y + 3, Button: tea.MouseLeft})
				editorWait(t, m, func() bool {
					pane, _ := m.editorPane(paneName)
					for _, grid := range m.neovimEditor.frame.grids {
						if grid.win == m.neovimEditor.windows[paneName] && grid.width == pane.width {
							return strings.Contains(footer(), "1,1")
						}
					}
					return false
				})
			})
		}
	}
}

func TestComposerPaneResizeDrainLatency(t *testing.T) {
	for _, action := range []string{"request-horizontal", "request-vertical", "request-composer-divider", "request-composer-info-divider"} {
		t.Run(action, func(t *testing.T) {
			m := composerResizeFixture(t)
			h := target(t, m, uiActionNamed(action), 0)
			m.Update(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			m.View()
			count := 30
			if editorResizeRaceBuild() {
				count = 5
			}
			start := time.Now()
			var updateTime, viewTime time.Duration
			for i := 0; i < count; i++ {
				x, y := h.x, h.y
				if action == "request-composer-info-divider" || action == "request-vertical" {
					y += i%6 - 3
				} else {
					x += i%6 - 3
				}
				stage := time.Now()
				m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
				updateTime += time.Since(stage)
				stage = time.Now()
				m.View()
				viewTime += time.Since(stage)
			}
			m.Update(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			m.View()
			elapsed := time.Since(start)
			t.Logf("%d resize events: %s (Update=%s View=%s)", count, elapsed, updateTime, viewTime)
			if !editorResizeRaceBuild() && elapsed > time.Second {
				t.Fatalf("Composer pane resize backlog: %s", elapsed)
			}
		})
	}
}

func composerResizeFixture(t *testing.T) *Model {
	t.Helper()
	m := editorUsabilityFixture(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	var text strings.Builder
	text.WriteString("query Hello {\n  user(id: \"1\") {\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&text, "    item%d: id\n", i)
	}
	text.WriteString("  }\n}")
	editorLua(t, m, `local win,text=...;local b=vim.api.nvim_win_get_buf(win);vim.api.nvim_buf_set_lines(b,0,-1,false,vim.split(text,'\n',{plain=true}));vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b);vim.api.nvim_win_set_cursor(win,{100,5});_G.veloql_composer_enabled=true`, nil, m.neovimEditor.windows["query"], text.String())
	m.refreshComposerDocument(true)

	return m
}

func TestComposerProgramPaneResizeDrainLatency(t *testing.T) {
	for _, action := range []string{"request-horizontal", "request-vertical", "request-composer-divider", "request-composer-info-divider"} {
		t.Run(action, func(t *testing.T) {
			m := composerResizeFixture(t)
			h := target(t, m, uiActionNamed(action), 0)
			selected := m.composer().selected
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			program := NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithWindowSize(140, 42), tea.WithoutSignals())
			done := make(chan error, 1)
			go func() { _, err := program.Run(); done <- err }()
			count := 150
			if editorResizeRaceBuild() {
				count = 10
			}
			start := time.Now()
			program.Send(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			for i := 0; i < count; i++ {
				x, y := h.x, h.y
				if action == "request-vertical" || action == "request-composer-info-divider" {
					y += i%6 - 3
				} else {
					x += i%6 - 3
				}
				program.Send(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
			}
			program.Send(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			program.Send(tea.QuitMsg{})
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(15 * time.Second):
				program.Kill()
				t.Fatal("resize input stalled")
			}
			elapsed := time.Since(start)
			if m.resizingRequest != actNone || m.composer().selected != selected {
				t.Fatal("resize lost release or selection")
			}
			t.Logf("%d resize events plus reversal/release: %s", count, elapsed)
			if !editorResizeRaceBuild() && elapsed > 2*time.Second {
				t.Fatalf("resize input backlog: %s", elapsed)
			}
		})
	}
}

func TestEditorSidebarReleaseKeepsAnUnchangedFrame(t *testing.T) {
	m := hostFixture(t)
	h := target(t, m, actSidebarResize, 0)
	m.Update(tea.MouseClickMsg{X: h.x, Y: 6, Button: tea.MouseLeft})
	m.View()
	m.Update(tea.MouseMotionMsg{X: h.x + 1, Y: 6, Button: tea.MouseLeft})
	before := m.View()
	m.Update(tea.MouseReleaseMsg{X: h.x + 1, Y: 6, Button: tea.MouseLeft})
	after := m.View()
	if after.Content != before.Content {
		t.Fatal("an unchanged sidebar release changed the frame")
	}
	if m.resizingSidebar {
		t.Fatal("cached release retained gesture ownership")
	}
	// Release can carry the final movement without an intervening motion event.
	h = target(t, m, actSidebarResize, 0)
	before = m.View()
	m.Update(tea.MouseClickMsg{X: h.x, Y: 6, Button: tea.MouseLeft})
	if m.View().Content != before.Content {
		t.Fatal("an unchanged sidebar press changed the frame")
	}
	m.Update(tea.MouseReleaseMsg{X: h.x + 4, Y: 6, Button: tea.MouseLeft})
	if m.sidebarWidth() != h.x+5 {
		t.Fatal("final release movement reused stale geometry")
	}
	m.View()
	// A press that transfers focus or closes a menu is a visible change.
	m.focus = tabs
	m.View()
	h = target(t, m, actSidebarResize, 0)
	before = m.View()
	m.Update(tea.MouseClickMsg{X: h.x, Y: 6, Button: tea.MouseLeft})
	if m.View().Content == before.Content || m.focus != workspaces {
		t.Fatal("sidebar press reused stale navigation focus")
	}
	m.Update(tea.MouseReleaseMsg{X: h.x, Y: 6, Button: tea.MouseLeft})
	m.View()
	m.request().methodDropdown = true
	m.View()
	m.Update(tea.MouseClickMsg{X: h.x, Y: 6, Button: tea.MouseLeft})
	if m.request().methodDropdown {
		t.Fatal("sidebar press retained an open dropdown")
	}
	m.View()
	m.Update(tea.MouseReleaseMsg{X: h.x, Y: 6, Button: tea.MouseLeft})
	m.View()
}

func TestDuplicateWindowSizePreservesDividerGesture(t *testing.T) {
	m := hostFixture(t)
	g := m.requestGeometry()
	m.Update(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	if m.resizingRequest == actNone {
		t.Fatal("divider did not capture the gesture")
	}
	m.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	if m.resizingRequest == actNone {
		t.Fatal("duplicate size report cancelled the gesture")
	}
	m.Update(tea.MouseMotionMsg{X: g.x + g.query + 5, Y: g.y + 3, Button: tea.MouseLeft})
	if m.requestGeometry().query != g.query+5 {
		t.Fatal("gesture stopped after duplicate size report")
	}
	m.Update(tea.MouseReleaseMsg{X: g.x + g.query + 5, Y: g.y + 3, Button: tea.MouseLeft})
}

// toggleSidebarFromPaneLevel presses b, the sidebar pane key (Input spec;
// Ctrl+B reaches Neovim), and fails if the sidebar did not change.
func toggleSidebarFromPaneLevel(t *testing.T, m *Model) {
	t.Helper()
	before := m.sidebarWidth()
	m.contentFocus, m.focus = actNone, tabs
	m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.sidebarWidth() == before {
		t.Fatalf("b did not toggle the sidebar (width %d)", before)
	}
}
