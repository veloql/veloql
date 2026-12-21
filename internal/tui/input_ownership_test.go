package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type routingView struct {
	Top, Left int
}

func nativeRoutingViews(t *testing.T, m *Model) map[string]routingView {
	t.Helper()
	if f, ok := m.neovimEditor.client.(*fakeEditor); ok {
		views := map[string]routingView{}
		for name := range m.neovimEditor.windows {
			top, left := f.view(name)
			views[name] = routingView{Top: top + 1, Left: left}
		}
		return views
	}
	var views map[string]routingView
	editorLua(t, m, `local result={};for name,win in pairs(...) do result[name]=vim.api.nvim_win_call(win,function() local v=vim.fn.winsaveview();return {Top=v.topline,Left=v.leftcol} end) end;return result`, &views, m.neovimEditor.windows)
	return views
}

func TestWheelOwnershipAcrossAllNativeViews(t *testing.T) {
	for _, vim := range []bool{false, true} {
		for _, headers := range []bool{false, true} {
			for _, http := range []bool{false, true} {
				t.Run(fmt.Sprintf("vim=%t/headers=%t/http=%t", vim, headers, http), func(t *testing.T) {
					m := editorUsabilityFixture(t)
					m.State.VimMode = vim
					editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
					if headers {
						m.request().inputView = 1
					}
					if http {
						m.request().responseView = 1
					}
					m.syncEditorPanes()
					editorLua(t, m, `for name,win in pairs(...) do local b=vim.api.nvim_win_get_buf(win);local ro=vim.bo[b].readonly;local mod=vim.bo[b].modifiable;vim.bo[b].readonly=false;vim.bo[b].modifiable=true;local lines={};for i=1,500 do lines[i]=(name=='query' and '# ' or '')..string.format('row %04d ',i)..string.rep('x',300) end;vim.api.nvim_buf_set_lines(b,0,-1,false,lines);vim.bo[b].modified=false;vim.bo[b].readonly=ro;vim.bo[b].modifiable=mod end`, nil, m.neovimEditor.windows)
					lower := "variables"
					if headers {
						lower = "headers"
					}
					panes := []string{"query", lower, "response"}
					for _, focus := range append([]string{""}, panes...) {
						if focus == "" {
							m.contentFocus = actNone
						} else {
							m.focusEditorPane(focus)
							m.syncEditorPanes()
						}
						for _, name := range panes {
							pane, _ := m.editorPane(name)
							for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelRight, tea.MouseWheelLeft} {
								editorLua(t, m, `for _,win in pairs(...) do vim.api.nvim_win_set_cursor(win,{90,40});vim.api.nvim_win_call(win,function()vim.fn.winrestview({topline=90,leftcol=20})end) end`, nil, m.neovimEditor.windows)
								before := nativeRoutingViews(t, m)
								contentFocus, navFocus := m.contentFocus, m.focus
								m.Update(tea.MouseWheelMsg{X: pane.x + 6, Y: pane.y, Button: direction})
								after := nativeRoutingViews(t, m)
								for _, observed := range panes {
									want := before[observed]
									if observed == name {
										switch direction {
										case tea.MouseWheelDown:
											want.Top++
										case tea.MouseWheelUp:
											want.Top--
										case tea.MouseWheelRight:
											want.Left++
										case tea.MouseWheelLeft:
											want.Left--
										}
									}
									if after[observed] != want {
										t.Fatalf("focus=%q target=%s direction=%v polluted %s: before=%+v after=%+v want=%+v", focus, name, direction, observed, before[observed], after[observed], want)
									}
								}
								if m.contentFocus != contentFocus || m.focus != navFocus {
									t.Fatal("wheel changed focus")
								}
							}
						}
					}
				})
			}
		}
	}
}

func TestModalWheelCaptureAcrossBackgroundRegions(t *testing.T) {
	for _, kind := range []string{"help", "name", "menu", "bindings", "method", "operation", "environment-picker", "environment-editor", "response-details"} {
		t.Run(kind, func(t *testing.T) {
			m := editorUsabilityFixture(t)
			for i := 0; i < 40; i++ {
				m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: fmt.Sprint(i), Tabs: []Tab{{Name: "Only"}}})
				m.current().Tabs = append(m.current().Tabs, Tab{Name: fmt.Sprint(i)})
			}
			switch kind {
			case "help":
				m.pushOverlay(&helpOverlay{m: m})
			case "name":
				m.startName(actNewTab)
			case "menu":
				m.openMenu(hit{x: 50, y: 1, width: 10, height: 1, action: actTab, index: 0})
			case "bindings":
				m.openEditorBindings()
			case "method":
				m.request().methodDropdown = true
			case "operation":
				m.request().operations = []string{"One", "Two"}
				m.request().dropdown = true
			case "environment-picker":
				m.openEnvironmentPicker(0)
			case "environment-editor":
				m.openEnvironmentEditor()
			case "response-details":
				m.openResponseDetails()
			}
			before := nativeRoutingViews(t, m)
			for _, point := range [][2]int{{4, 5}, {40, 0}, {139, 38}} {
				for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelLeft, tea.MouseWheelRight} {
					m.Update(tea.MouseWheelMsg{X: point[0], Y: point[1], Button: direction})
					if m.workspaceOffset != 0 || m.tabOffset != 0 || m.State.Active != 0 || m.current().Active != 0 {
						t.Fatal("modal wheel moved background navigation")
					}
					for name, view := range nativeRoutingViews(t, m) {
						if view != before[name] {
							t.Fatalf("modal wheel reached background/native pane %s", name)
						}
					}
				}
			}
		})
	}
}

func TestNativeDragCaptureDoesNotCaptureWheelTargets(t *testing.T) {
	m := hostFixture(t)
	for i := 0; i < 60; i++ { // more one-row entries than the list shows
		m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: strings.Repeat("W", i+1), Tabs: []Tab{{Name: "Only"}}})
	}
	query, _ := m.editorPane("query")
	response, _ := m.editorPane("response")
	m.Update(tea.MouseClickMsg{X: query.x + 8, Y: query.y + 1, Button: tea.MouseLeft})
	before := nativeRoutingViews(t, m)
	m.Update(tea.MouseWheelMsg{X: response.x + 8, Y: response.y + 1, Button: tea.MouseWheelDown})
	after := nativeRoutingViews(t, m)
	if after["query"] != before["query"] || after["response"].Top != before["response"].Top+1 {
		t.Fatal("selection drag redirected another pane's wheel")
	}
	m.Update(tea.MouseReleaseMsg{X: 4, Y: 5, Button: tea.MouseLeft})
	if m.neovimEditor.mousePane != "" {
		t.Fatal("cross-pane release retained native mouse capture")
	}
	m.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: tea.MouseWheelDown})
	if m.workspaceOffset != 1 {
		t.Fatal("released native drag retained workspace wheel input")
	}
}

func TestComposerTreeInfoAndNavigationWheelOwnership(t *testing.T) {
	m := hostFixture(t)
	loadComposerSchema(t, m)
	m.height = 14
	m.composerDocument(`query A { user(id:"1") { id name friends { id } } }`, 1, 1, false)
	m.syncEditorPanes()
	m.layout()
	c := m.composer()
	if c.tree == nil {
		t.Fatal("Composer fixture has no tree")
	}
	c.infoText = strings.Repeat("Scrollable authored schema documentation.\n", 100)
	c.info.SetContent(c.infoText)
	for i := 0; i < 40; i++ {
		m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: fmt.Sprint(i), Tabs: []Tab{{Name: "Only"}}})
		m.current().Tabs = append(m.current().Tabs, Tab{Name: fmt.Sprint(i)})
	}
	g := m.requestGeometry()
	points := []struct {
		name string
		x, y int
	}{
		{"tree", m.sidebarWidth() + 1, g.y + 1},
		{"info", m.sidebarWidth() + 1, g.y + m.composerSplit() + 1},
		{"workspaces", 4, 5},
		{"tabs", m.sidebarWidth() + 10, 0},
	}
	native := nativeRoutingViews(t, m)
	for _, point := range points {
		for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
			c.tree.SetViewportYOffset(1)
			c.info.SetYOffset(4)
			m.workspaceOffset, m.tabOffset = 4, 4
			before := []int{c.tree.ViewportYOffset(), c.info.YOffset(), m.workspaceOffset, m.tabOffset}
			selected, focus := c.selected, m.contentFocus
			m.Update(tea.MouseWheelMsg{X: point.x, Y: point.y, Button: direction})
			after := []int{c.tree.ViewportYOffset(), c.info.YOffset(), m.workspaceOffset, m.tabOffset}
			for index, name := range []string{"tree", "info", "workspaces", "tabs"} {
				want := before[index]
				if name == point.name {
					if direction == tea.MouseWheelDown {
						want++
					} else {
						want--
					}
				}
				if after[index] != want {
					t.Fatalf("%s wheel polluted %s: before=%v after=%v", point.name, name, before, after)
				}
			}
			if c.selected != selected || m.contentFocus != focus {
				t.Fatal("wheel changed Composer selection/focus")
			}
			for name, view := range nativeRoutingViews(t, m) {
				if view != native[name] {
					t.Fatalf("%s wheel reached native pane %s", point.name, name)
				}
			}
		}
	}
}

func TestDeferredNativeWheelDoesNotFenceComposerViewports(t *testing.T) {
	m := hostFixture(t)
	loadComposerSchema(t, m)
	m.height = 14
	m.composerDocument(`query A { user(id:"1") { id name friends { id } } }`, 1, 1, false)
	m.syncEditorPanes()
	c := m.composer()
	c.infoText = strings.Repeat("Authored documentation row.\n", 100)
	m.layout()
	c.tree.SetViewportYOffset(1)
	c.info.SetYOffset(4)
	m.contentFocus = actEditorResponse
	m.pollEditorFrames() // the redraws of the setup have arrived; only the wheel is deferred
	q := &m.neovimEditor.activation
	q.pending = true
	response, _ := m.editorPane("response")
	m.Update(tea.MouseWheelMsg{X: response.x + 3, Y: response.y, Button: tea.MouseWheelDown})
	g := m.requestGeometry()
	for _, y := range []int{g.y + 1, g.y + m.composerSplit() + 1} {
		for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
			tree, info, selected := c.tree.ViewportYOffset(), c.info.YOffset(), c.selected
			m.Update(tea.MouseWheelMsg{X: m.sidebarWidth() + 1, Y: y, Button: direction})
			wantTree, wantInfo, delta := tree, info, 1
			if direction == tea.MouseWheelUp {
				delta = -1
			}
			if y == g.y+1 {
				wantTree += delta
			} else {
				wantInfo += delta
			}
			if c.tree.ViewportYOffset() != wantTree || c.info.YOffset() != wantInfo || c.selected != selected || m.contentFocus != actEditorResponse || len(q.deferred) != 1 {
				t.Fatal("Composer viewport waited for native replay or changed another input owner")
			}
		}
	}
}

func TestComposerWheelsMoveTheirOwnViewports(t *testing.T) {
	m := hostFixture(t)
	loadComposerSchema(t, m)
	m.height = 14
	m.composerDocument(`query A { user(id:"1") { id name friends { id } } }`, 1, 1, false)
	m.syncEditorPanes()
	c := m.composer()
	c.infoText = strings.Repeat("Authored documentation row.\n", 100)
	m.layout()
	c.tree.SetViewportYOffset(1)
	c.info.SetYOffset(4)
	m.contentFocus = actRequestComposer
	m.neovimEditor.activation.running = true
	g := m.requestGeometry()
	m.Update(tea.MouseWheelMsg{X: m.sidebarWidth() + 1, Y: g.y + 1, Button: tea.MouseWheelDown})
	m.Update(tea.MouseWheelMsg{X: m.sidebarWidth() + 1, Y: g.y + m.composerSplit() + 1, Button: tea.MouseWheelDown})
	if c.tree.ViewportYOffset() != 2 || c.info.YOffset() != 5 {
		t.Fatalf("Composer wheels: tree offset %d, Info offset %d; want 2 and 5", c.tree.ViewportYOffset(), c.info.YOffset())
	}
}

func TestUnchangedHeaderDiagnosticsDoNotRepublishState(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.request().inputView = 1
	m.syncEditorPanes()
	pane, _ := m.editorPane("headers")
	editorLua(t, m, `local b=vim.fn.bufnr(...);_G.header_diagnostic_events=0;vim.api.nvim_create_autocmd('DiagnosticChanged',{buffer=b,callback=function()_G.header_diagnostic_events=_G.header_diagnostic_events+1 end});vim.api.nvim_buf_set_lines(b,0,-1,false,{'{"X-A":"one","x-a":"two"}'})`, nil, pane.path)
	for i := 0; i < 3; i++ {
		if err := m.validateEditorHeaderDiagnostics(pane.path); err != nil {
			t.Fatal(err)
		}
	}
	var events int
	editorLua(t, m, `return _G.header_diagnostic_events`, &events)
	if events != 1 {
		t.Fatalf("unchanged Headers revision emitted %d DiagnosticChanged events, want 1", events)
	}
	editorLua(t, m, `local b=vim.fn.bufnr(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{}'})`, nil, pane.path)
	for i := 0; i < 3; i++ {
		if err := m.validateEditorHeaderDiagnostics(pane.path); err != nil {
			t.Fatal(err)
		}
	}
	editorLua(t, m, `return _G.header_diagnostic_events`, &events)
	if events != 2 {
		t.Fatalf("corrected Headers did not clear diagnostics once: events=%d want 2", events)
	}
}

func TestOperationWheelUsesNormalMouseDispatch(t *testing.T) {
	m := hostFixture(t)
	r := m.request()
	r.operations = nil
	for i := 0; i < 80; i++ {
		r.operations = append(r.operations, fmt.Sprintf("Operation%02d", i))
	}
	r.dropdown = true
	m.contentFocus = actRequestOperation
	option := target(t, m, actRequestOption, 0)
	before := nativeRoutingViews(t, m)
	for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
		m.Update(tea.MouseWheelMsg{X: option.x + 1, Y: option.y, Button: direction})
		want := 1
		if direction == tea.MouseWheelUp {
			want = 0
		}
		if r.operationOffset != want || r.operation != 0 || m.contentFocus != actRequestOperation {
			t.Fatal("operation wheel did not scroll only its list through Model.Update")
		}
		for name, view := range nativeRoutingViews(t, m) {
			if view != before[name] {
				t.Fatalf("operation wheel leaked to native %s", name)
			}
		}
	}
}

func TestRequestChoicesCaptureWheelsBeforeComposer(t *testing.T) {
	for _, method := range []bool{false, true} {
		m := hostFixture(t)
		loadComposerSchema(t, m)
		m.height = 14
		m.composerDocument(`query A { user(id:"1") { id name } }`, 1, 1, false)
		m.syncEditorPanes()
		c := m.composer()
		c.infoText = strings.Repeat("Authored documentation row.\n", 100)
		m.layout()
		c.tree.SetViewportYOffset(1)
		c.info.SetYOffset(4)
		m.request().methodDropdown, m.request().dropdown = method, !method
		m.request().operations = []string{"A", "B"}
		m.contentFocus = actRequestOperation
		if method {
			m.contentFocus = actRequestMethod
		}
		g := m.requestGeometry()
		for _, y := range []int{g.y + 1, g.y + m.composerSplit() + 1} {
			m.Update(tea.MouseWheelMsg{X: m.sidebarWidth() + 1, Y: y, Button: tea.MouseWheelDown})
			if c.tree.ViewportYOffset() != 1 || c.info.YOffset() != 4 {
				t.Fatalf("method=%t/y=%d: request dropdown leaked a wheel to Composer: tree=%d info=%d dropdown=%t methodDropdown=%t", method, y, c.tree.ViewportYOffset(), c.info.YOffset(), m.request().dropdown, m.request().methodDropdown)
			}
		}
	}
}

func TestHelpCapturePrecedesAnOpenRequestChoice(t *testing.T) {
	t.Parallel()
	m := manyTabs()
	r := m.request()
	for i := 0; i < 80; i++ {
		r.operations = append(r.operations, fmt.Sprintf("Operation%02d", i))
	}
	r.dropdown = true
	m.contentFocus = actRequestOperation
	option := target(t, m, actRequestOption, 0)
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if m.helpDialogOpen() == nil {
		t.Fatal("F1 did not open help over the choice list")
	}
	m.Update(tea.MouseWheelMsg{X: option.x + 1, Y: option.y, Button: tea.MouseWheelDown})
	if r.operationOffset != 0 || m.workspaceOffset != 0 || m.tabOffset != 0 {
		t.Fatal("help wheel reached the underlying request choices or navigation")
	}
}

func TestNativeWheelTargetsRemainImmediateWhileNativeWorkRuns(t *testing.T) {
	m := hostFixture(t)
	m.contentFocus = actEditorQuery
	m.neovimEditor.activation.running = true
	for _, name := range []string{"query", "response", "variables", "response", "query"} {
		pane, _ := m.editorPane(name)
		before := nativeRoutingViews(t, m)
		m.Update(tea.MouseWheelMsg{X: pane.x + 5, Y: pane.y, Button: tea.MouseWheelDown})
		for observed, view := range nativeRoutingViews(t, m) {
			want := before[observed]
			if observed == name {
				want.Top++
			}
			if view != want {
				t.Fatalf("held or redirected %s wheel: %s=%+v want=%+v", name, observed, view, want)
			}
		}
	}
	if input := deferredInputs(m); len(input) != 0 || m.contentFocus != actEditorQuery {
		t.Fatalf("native wheel became deferred input %v or changed focus", deferredInputs(m))
	}
}

func TestWheelWaitsForTheSelectedRequestOwner(t *testing.T) {
	m := hostFixture(t)
	m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: "Next", Tabs: []Tab{{Name: "New"}}})
	m.contentFocus, m.focus = actNone, workspaces
	m.neovimEditor.activation.running = true
	oldPath := m.request().queryPath
	query, _ := m.editorPane("query")
	before := nativeRoutingViews(t, m)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.State.Active != 1 || m.neovimEditor.active != oldPath {
		t.Fatal("selection did not advance ahead of installed native ownership")
	}
	m.Update(tea.MouseWheelMsg{X: query.x + 5, Y: query.y, Button: tea.MouseWheelDown})
	if nativeRoutingViews(t, m)["query"] != before["query"] || len(deferredInputs(m)) != 1 {
		t.Fatal("wheel for the newly selected request reached the previous owner's window")
	}
}

func TestEnvironmentWheelAppliesImmediately(t *testing.T) {
	for _, kind := range []string{"environments", "request-preview", "response-details"} {
		for _, width := range []int{41, 140} {
			t.Run(fmt.Sprintf("%s/width=%d", kind, width), func(t *testing.T) {
				m := hostFixture(t)
				m.width = width
				switch kind {
				case "environments":
					m.openEnvironmentEditor()
				case "request-preview":
					seedDocuments(t, m, map[string]string{m.request().queryPath: "query { __typename }", requestDocumentPath(m.request().queryPath, "variables.json"): "{}", requestDocumentPath(m.request().queryPath, "headers.json"): "{}"})
					m.openRequestPreview()
				case "response-details":
					m.openResponseDetails()
				}
				if m.environmentEditorOpen() == nil {
					t.Fatal("dialog did not open", m.status)
				}
				m.neovimEditor.activation.running = true
				pane, _ := m.editorPane("environments")
				seedScrolledWindow(t, m, "environments", 90, 20, `local win=...;local b=vim.api.nvim_win_get_buf(win);local ro,mod=vim.bo[b].readonly,vim.bo[b].modifiable;vim.bo[b].readonly=false;vim.bo[b].modifiable=true;local rows={};for i=1,500 do rows[i]='// row '..i..string.rep('x',300) end;vim.api.nvim_buf_set_lines(b,0,-1,false,rows);vim.bo[b].readonly=ro;vim.bo[b].modifiable=mod;vim.api.nvim_win_set_cursor(win,{90,40});vim.api.nvim_win_call(win,function()vim.fn.winrestview({topline=90,leftcol=20})end)`)
				before := nativeRoutingViews(t, m)["environments"]
				for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelRight, tea.MouseWheelLeft} {
					m.Update(tea.MouseWheelMsg{X: pane.x + 5, Y: pane.y, Button: direction})
					switch direction {
					case tea.MouseWheelDown:
						before.Top++
					case tea.MouseWheelUp:
						before.Top--
					case tea.MouseWheelRight:
						before.Left++
					case tea.MouseWheelLeft:
						before.Left--
					}
					if nativeRoutingViews(t, m)["environments"] != before {
						t.Error("dialog wheel did not apply its direction immediately")
					}
				}
				for _, point := range [][2]int{{0, 0}, {width - 1, 0}, {width - 1, m.height - 1}} {
					m.Update(tea.MouseWheelMsg{X: point[0], Y: point[1], Button: tea.MouseWheelDown})
					if m.workspaceOffset != 0 || m.tabOffset != 0 || nativeRoutingViews(t, m)["environments"] != before {
						t.Error("dialog background wheel escaped capture")
					}
				}
				if input := deferredInputs(m); len(input) != 0 {
					t.Fatalf("dialog wheels were queued: %v", input)
				}
			})
		}
	}
}

func TestWheelOwnershipOnSeparatorsAndCollapsedPanes(t *testing.T) {
	for _, collapsed := range []string{"", "query", "response", "composer"} {
		t.Run(collapsed, func(t *testing.T) {
			m := editorUsabilityFixture(t)
			if collapsed == "composer" {
				m.composerEnabled = true
				m.composer().collapsed = true
			}
			m.request().queryCollapsed = collapsed == "query"
			m.request().responseCollapsed = collapsed == "response"
			m.syncEditorPanes()
			g := m.requestGeometry()
			points := [][2]int{{g.x + g.query, 8}, {m.width - 1, m.height - 1}}
			switch collapsed {
			case "query":
				points = append(points, [2]int{g.x + 1, 8})
			case "response":
				points = append(points, [2]int{g.responseX() + 1, 8})
			case "composer":
				points = append(points, [2]int{m.sidebarWidth() + 1, 8})
			default:
				points = append(points, [2]int{g.x + 3, g.y + g.split - 1})
			}
			before := nativeRoutingViews(t, m)
			for _, point := range points {
				m.Update(tea.MouseWheelMsg{X: point[0], Y: point[1], Button: tea.MouseWheelDown})
				for name, view := range nativeRoutingViews(t, m) {
					if view != before[name] {
						t.Fatalf("separator/collapsed wheel reached %s at %v", name, point)
					}
				}
			}
		})
	}
}

// seedDocuments puts text in the editor's buffers for the given paths.
func seedDocuments(t *testing.T, m *Model, documents map[string]string) {
	t.Helper()
	if f, ok := m.neovimEditor.client.(*fakeEditor); ok {
		for path, text := range documents {
			f.edit(path, text)
		}
		return
	}
	editorLua(t, m, `for path,text in pairs(...) do local b=vim.fn.bufadd(path);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{text}) end`, nil, documents)
}

// seedScrolledWindow fills a window with long rows and scrolls it to a row and
// column, on whichever backend the fixture uses. lua is the real-Neovim form.
func seedScrolledWindow(t *testing.T, m *Model, pane string, top, left int, lua string) {
	t.Helper()
	if f, ok := m.neovimEditor.client.(*fakeEditor); ok {
		f.mu.Lock()
		f.top[pane], f.left[pane] = top-1, left
		f.mu.Unlock()
		return
	}
	editorLua(t, m, lua, nil, m.neovimEditor.windows[pane])
}

// deferredInputs lists the input messages (keys, mouse, wheel, paste) queued
// behind a scene that is being painted. The queue also holds editorFrame
// messages, which is correct and not input.
func deferredInputs(m *Model) []tea.Msg {
	var input []tea.Msg
	for _, msg := range m.neovimEditor.activation.deferred {
		switch msg.(type) {
		case tea.KeyMsg, tea.MouseMsg, tea.PasteMsg:
			input = append(input, msg)
		}
	}
	return input
}

func TestDeferredInputsIgnoresFramesAndCountsInput(t *testing.T) {
	m := hostFixture(t)
	m.neovimEditor.activation.deferred = []tea.Msg{editorFrame{}, tea.MouseWheelMsg{Button: tea.MouseWheelDown}, editorFrame{}, tea.KeyPressMsg{Code: 'a'}}
	if got := deferredInputs(m); len(got) != 2 {
		t.Fatalf("deferredInputs = %v, want the wheel and the key", got)
	}
	m.neovimEditor.activation.deferred = []tea.Msg{editorFrame{}}
	if got := deferredInputs(m); len(got) != 0 {
		t.Fatalf("deferredInputs counted a frame: %v", got)
	}
}

// Composer Info wraps between words: a word never continues on the next row.
func TestComposerInfoWrapsBetweenWords(t *testing.T) {
	m := hostFixture(t)
	loadComposerSchema(t, m)
	m.composerDocument(`query A { user(id:"1") { id } }`, 1, 1, false)
	m.syncEditorPanes()
	m.layout()
	c := m.composer()
	c.infoText = "Browse people, exercise slow requests, or generate a large response."
	m.configureComposerViewports()
	width := c.info.Width()
	words := map[string]bool{}
	for _, w := range strings.Fields(c.infoText) {
		words[strings.Trim(w, ",.")] = true
	}
	for i, line := range strings.Split(ansi.Strip(c.info.View()), "\n") {
		if lipgloss.Width(line) > width {
			t.Fatalf("row %d is %d cells, wider than %d", i, lipgloss.Width(line), width)
		}
		for _, w := range strings.Fields(line) {
			if !words[strings.Trim(w, ",.")] {
				t.Fatalf("row %d %q splits a word (%q), Info width %d", i, line, w, width)
			}
		}
	}
}
