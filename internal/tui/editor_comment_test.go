package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestEditorJSONCCommentShortcut(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.openEnvironmentEditor()
	editorLua(t, m, `vim.api.nvim_buf_set_lines(0,0,-1,false,{'  "local": {}'});vim.api.nvim_win_set_cursor(0,{1,4})`, nil)
	handled, _ := m.routeEditorBinding(tea.KeyPressMsg{Code: '_', Mod: tea.ModCtrl})
	if !handled {
		t.Fatal("legacy Ctrl+_ did not resolve Toggle comment")
	}
	var text string
	editorLua(t, m, `return vim.api.nvim_get_current_line()`, &text)
	if text != `  // "local": {}` {
		t.Fatalf("JSONC comment = %q; want // after indentation", text)
	}
}

func TestEditorCommentSelectionRoundTrip(t *testing.T) {
	for _, modal := range []bool{false, true} {
		for _, environments := range []bool{false, true} {
			name := map[bool]string{false: "nonmodal", true: "vim"}[modal] + "/" + map[bool]string{false: "graphql", true: "jsonc"}[environments]
			t.Run(name, func(t *testing.T) {
				m := editorUsabilityFixture(t)
				m.State.VimMode = modal
				editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, modal)
				prefix := "#"
				original := "query Example {\n  viewer {\n \t \n\tname\n  }\n}"
				if environments {
					m.openEnvironmentEditor()
					prefix = "//"
					original = "{\n  \"local\": {\n \t \n\t\"limit\": 25\n  }\n}"
				} else {
					m.contentFocus = actEditorQuery
					m.focusEditorPane("query")
				}
				editorLua(t, m, `
 local text,modal=...
 vim.cmd('stopinsert');vim.cmd('normal! '..string.char(27))
 vim.api.nvim_buf_set_lines(0,0,-1,false,vim.split(text,'\n',{plain=true}))
 _G.veloql_save_buffer(vim.api.nvim_get_current_buf())
 vim.api.nvim_win_set_cursor(0,{2,2});vim.cmd('normal! v')
 vim.api.nvim_win_set_cursor(0,{5,2})
 if not modal then vim.cmd('normal! '..string.char(7)) end
 `, nil, original, modal)
				type selectionState struct {
					Mode   string `msgpack:"mode"`
					Cursor []int  `msgpack:"cursor"`
					Anchor []int  `msgpack:"anchor"`
				}
				state := func() selectionState {
					var result selectionState
					editorLua(t, m, `return {mode=vim.api.nvim_get_mode().mode,cursor=vim.api.nvim_win_get_cursor(0),anchor=vim.fn.getpos('v')}`, &result)
					return result
				}
				// startinsert/Select transitions finish when Neovim returns to its
				// event loop, after the setup RPC has returned.
				selectionMode := map[bool]string{false: "s", true: "v"}[modal]
				editorWait(t, m, func() bool { return state().Mode == selectionMode })
				text := func() string {
					var result string
					editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')`, &result)
					return result
				}
				before := state()
				lines := strings.Split(original, "\n")
				for _, row := range []int{1, 3, 4} {
					indent := len(lines[row]) - len(strings.TrimLeft(lines[row], " \t"))
					lines[row] = lines[row][:indent] + prefix + " " + lines[row][indent:]
				}
				commented := strings.Join(lines, "\n")
				for i, want := range []string{commented, original} {
					key := tea.KeyPressMsg{Code: '/', Mod: tea.ModCtrl}
					if i == 1 {
						key.Code = '_' // The baseline terminal's legacy spelling.
					}
					if handled, _ := m.routeEditorBinding(key); !handled {
						t.Fatal("comment shortcut was not handled")
					}
					if got := text(); got != want {
						t.Fatalf("toggle %d: got %q, want %q", i+1, got, want)
					}
					if state().Mode != before.Mode {
						t.Fatalf("toggle %d changed selection mode: before=%+v, after=%+v", i+1, before, state())
					}
					if environments {
						m.validateEnvironmentEditor()
						if m.environmentEditorOpen().error != "" {
							t.Fatal("JSONC diagnostics after toggle:", m.environmentEditorOpen().error)
						}
					}
				}
				if after := state(); !reflect.DeepEqual(before, after) {
					t.Fatalf("selection did not round-trip: before=%+v, after=%+v", before, after)
				}
				editorLua(t, m, `vim.cmd('normal! '..string.char(27));vim.cmd('undo')`, nil)
				if text() != commented {
					t.Fatal("one Undo did not restore the commented selection")
				}
				editorLua(t, m, `vim.cmd('redo')`, nil)
				if text() != original {
					t.Fatal("Redo did not restore exact original source")
				}
			})
		}
	}
}

func TestEditorVimCommentRespectsExistingBinding(t *testing.T) {
	t.Parallel()
	overrides := map[string]string{"hover": "ctrl+/"}
	if err := validateEditorBindings(true, overrides); err != nil {
		t.Fatal("new comment default invalidated existing Vim binding:", err)
	}
	command, _ := resolveEditorBinding(true, overrides, "normal", "ctrl+/", true)
	if command == nil || command.ID != "hover" {
		t.Fatal("new comment default stole customized shortcut")
	}
}

func TestEditorCommentProtectsJSONAndResponses(t *testing.T) {
	for _, modal := range []bool{false, true} {
		m := editorUsabilityFixture(t)
		m.State.VimMode = modal
		editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, modal)
		for _, pane := range []string{"variables", "headers", "response"} {
			if pane == "headers" {
				m.requestAction(actRequestInputHeaders, 0)
				m.syncEditorPanes()
			}
			m.contentFocus = uiActionNamed("editor-" + pane)
			m.focusEditorPane(pane)
			var before, after string
			const read = `return table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')`
			editorLua(t, m, read, &before)
			if pane == "response" && !modal {
				// Default-mode Response is at pane level: Ctrl+/ is no key there.
				m.Update(tea.KeyPressMsg{Code: '/', Mod: tea.ModCtrl})
			} else if handled, _ := m.routeEditorBinding(tea.KeyPressMsg{Code: '/', Mod: tea.ModCtrl}); !handled {
				t.Fatal("comment shortcut was not handled")
			}
			editorLua(t, m, read, &after)
			if before != after {
				t.Fatalf("comment changed protected %s source", pane)
			}
			if pane != "response" && m.status != "JSON does not support comments" {
				t.Fatalf("missing strict JSON explanation: %s", m.status)
			}
		}
	}
}
