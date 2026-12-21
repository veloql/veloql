package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func queryStateViewFixture(t *testing.T) (*Model, editorState) {
	t.Helper()
	return queryStateViewFixtureOn(t, hostFixture(t))
}

// realQueryStateViewFixture is for tests that also read Neovim state.
func realQueryStateViewFixture(t *testing.T) (*Model, editorState) {
	t.Helper()
	return queryStateViewFixtureOn(t, editorUsabilityFixture(t))
}

func queryStateViewFixtureOn(t *testing.T, m *Model) (*Model, editorState) {
	t.Helper()
	m.contentFocus = actEditorQuery
	m.syncEditorPanes()
	path := m.request().queryPath
	state := editorState{Path: path, QueryPath: path, QueryText: "query ViewState { __typename }", Mode: "i", QueryLine: 1}
	m.Update(state)
	m.View()
	return m, state
}

func TestEditorIdenticalQueryStateReusesView(t *testing.T) {
	for _, composer := range []string{"disabled", "expanded", "collapsed"} {
		t.Run(composer, func(t *testing.T) {
			m, state := queryStateViewFixture(t)
			if composer != "disabled" {
				loadComposerSchema(t, m)
				m.composer().collapsed = composer == "collapsed"
				state.QueryColumn++
				m.Update(state)
			}
			before := m.View()
			_, command := m.Update(state)
			if command == nil {
				t.Fatal("state observer was not rearmed")
			}
			if got := m.View(); got.Content != before.Content {
				t.Fatal("identical Query notification recomposed the current frame")
			}
			assertEditorViewMatchesFreshLayout(t, m, before.Content)
		})
	}
}

func TestEditorQueryEditsReuseHiddenHostView(t *testing.T) {
	for _, composer := range []string{"disabled", "collapsed"} {
		t.Run(composer, func(t *testing.T) {
			m, state := realQueryStateViewFixture(t)
			if composer == "collapsed" {
				loadComposerSchema(t, m)
				m.composer().collapsed = true
				state.QueryColumn++
				m.Update(state)
			}
			before := m.View()
			state.QueryText = "query Edited { __typename }"
			state.QueryColumn++
			_, command := m.Update(state)
			got := m.View()
			if command == nil || got.Content != before.Content {
				t.Fatal("Query edit recomposed an unchanged host view before native redraw")
			}
			if m.request().savedOperation != "Edited" || m.request().syntax.Text != state.QueryText {
				t.Fatal("view reuse skipped current source/operation processing")
			}
			if composer == "collapsed" && m.composer().document.Operation.Name != "Edited" {
				t.Fatal("hidden Composer retained its earlier operation")
			}
			assertEditorViewMatchesFreshLayout(t, m, got.Content)
			// Retaining pixels must not retain a valid AST for invalid new source.
			state.QueryText += " invalid suffix"
			m.Update(state)
			got = m.View()
			if m.request().syntax.AST != nil || len(m.request().operations) != 0 {
				t.Fatal("view reuse bypassed full-source validation")
			}
			assertEditorViewMatchesFreshLayout(t, m, got.Content)
			// A native frame followed by state before View must still paint the
			// new text; the state notification cannot certify older pixels.
			editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'query Edited { __typename }'});vim.cmd('redraw')`, nil, m.neovimEditor.windows["query"])
			editorWait(t, m, func() bool {
				for _, grid := range m.neovimEditor.frame.grids {
					if grid.win == m.neovimEditor.windows["query"] && strings.Contains(ansi.Strip(grid.render()), "query Edited {") {
						return true
					}
				}
				return false
			})
			m.Update(m.neovimEditor.frame)
			state.QueryText = "query Edited { __typename }"
			m.Update(state)
			got = m.View()
			if !strings.Contains(ansi.Strip(got.Content), "query Edited {") {
				t.Fatal("Query state hid an unrendered native frame")
			}
			assertEditorViewMatchesFreshLayout(t, m, got.Content)
		})
	}
}

func TestEditorQueryEditsInvalidateVisibleHostChanges(t *testing.T) {
	for _, change := range []string{"expanded Composer", "show operation selector", "hide operation selector", "unrendered dialog"} {
		t.Run(change, func(t *testing.T) {
			m, state := queryStateViewFixture(t)
			switch change {
			case "expanded Composer":
				loadComposerSchema(t, m)
				state.QueryColumn++
				m.Update(state)
			case "hide operation selector":
				state.QueryText = "query One { __typename } query Two { __typename }"
				m.Update(state)
			}
			before := m.View()
			if change == "unrendered dialog" {
				m.Update(tea.KeyPressMsg{Code: tea.KeyF9})
			}
			state.QueryText = "query Edited { __typename }"
			if change == "show operation selector" {
				state.QueryText += " query Other { __typename }"
			}
			m.Update(state)
			got := m.View()
			if got.Content == before.Content {
				t.Fatal("Query edit hid a visible host change")
			}
			assertEditorViewMatchesFreshLayout(t, m, got.Content)
		})
	}
}

func TestEditorNoopKeepsUnrenderedHostChanges(t *testing.T) {
	for _, notification := range []string{"ack", "query"} {
		t.Run(notification, func(t *testing.T) {
			m, state := queryStateViewFixture(t)
			before := m.View()
			m.Update(tea.KeyPressMsg{Code: tea.KeyF9})
			if m.bindingsDialog() == nil {
				t.Fatal("binding dialog did not open")
			}
			// No View between the host mutation and the advisory notification.
			if notification == "ack" {
				m.Update(sessionAck{})
			} else {
				m.Update(state)
			}
			got := m.View()
			if got.Content == before.Content {
				t.Fatal("advisory notification hid the unrendered dialog")
			}
			assertEditorViewMatchesFreshLayout(t, m, got.Content)
		})
	}
}

func TestEditorChangedQueryStateInvalidatesView(t *testing.T) {
	for _, field := range []string{"source", "cursor", "mode", "diagnostics", "service"} {
		t.Run(field, func(t *testing.T) {
			m, state := queryStateViewFixture(t)
			switch field {
			case "source":
				state.QueryText = "query One { __typename } query Two { __typename }"
			case "cursor":
				state.QueryColumn++
			case "mode":
				state.Mode = "n"
			case "diagnostics":
				state.Errors++
			case "service":
				state.LSP = true
			}
			m.Update(state)
			got := m.View()
			assertEditorViewMatchesFreshLayout(t, m, got.Content)
		})
	}
}

func TestEditorIdenticalHeadersStateStillValidatesLiveText(t *testing.T) {
	m, state := realQueryStateViewFixture(t)
	m.request().inputView = 1
	m.focusEditorPane("headers")
	m.syncEditorPanes()
	pane, ok := m.editorPane("headers")
	if !ok {
		t.Fatal("missing Headers pane")
	}
	state.Path = pane.path
	m.neovimEditor.state = state
	// The notification has no Headers text. Identical metadata cannot establish
	// that its live buffer is unchanged, unlike Query's complete source snapshot.
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'{"X":true}'})
 _G.veloql_save_buffer(b)
 vim.diagnostic.reset(vim.api.nvim_create_namespace('veloql-header-semantics'),b)`, nil, m.neovimEditor.windows["headers"])
	m.Update(state)
	var count int
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);return #vim.diagnostic.get(b,{namespace=vim.api.nvim_create_namespace('veloql-header-semantics')})`, &count, m.neovimEditor.windows["headers"])
	if count != 1 {
		t.Fatalf("identical Headers metadata skipped semantic validation: %d diagnostics", count)
	}
}

func TestEditorRepeatedQueryStateRefreshesHostOperationContext(t *testing.T) {
	m, state := queryStateViewFixture(t)
	loadComposerSchema(t, m)
	state.QueryText = "query One { __typename }\nquery Two { __typename }"
	m.Update(state)
	m.View()
	click(m, target(t, m, actRequestOperation, 0))
	click(m, target(t, m, actRequestOption, 1))
	m.View()
	m.Update(state)
	if document := m.composer().document; document == nil || document.Operation == nil || document.Operation.Name != "Two" {
		t.Fatal("identical native state skipped the changed host operation context")
	}
	pressText(m, "4")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.View()
	m.Update(state)
	if document := m.composer().document; document == nil || document.Operation == nil || document.Operation.Name != "One" {
		t.Fatal("returning to Query did not follow its native cursor context")
	}
}

func TestEditorIdenticalQueryStateUsesRegisteredPathAliases(t *testing.T) {
	m, state := queryStateViewFixture(t)
	alias := filepath.Join(t.TempDir(), "session-link")
	if err := os.Symlink(m.neovimEditor.root, alias); err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(m.neovimEditor.root, m.request().queryPath)
	if err != nil {
		t.Fatal(err)
	}
	m.request().queryPath = filepath.Join(alias, relative)
	m.registerEditorRequest(m.request())
	m.syncEditorPanes()
	m.Update(state) // Native paths still name the original, canonical document.
	before := m.View()
	m.Update(state)
	if got := m.View(); got.Content != before.Content {
		t.Fatal("registered alias prevented identical Query state reuse")
	}
	assertEditorViewMatchesFreshLayout(t, m, before.Content)
}
