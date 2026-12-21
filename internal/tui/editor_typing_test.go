package tui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestEditorNativeEditAndAutosaveShareQueryText(t *testing.T) {
	m := editorUsabilityFixture(t)
	editorLua(t, m, `
 local w=...;_G.veloql_set_vim_mode(true);_G.veloql_composer_enabled=true
 vim.api.nvim_set_current_win(w)
 local b=vim.api.nvim_win_get_buf(w)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query Audit { __typename }'})
 _G.veloql_save_buffer(b);_G.veloql_publish()
 `, nil, m.neovimEditor.windows["query"])
	if _, err := m.neovimEditor.client.Input("<C-\\><C-n>gg0" + strings.Repeat("l", 11) + "i"); err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return strings.HasPrefix(mode, "i")
	})
	editorLua(t, m, `
 local notify=vim.rpcnotify;_G.query_publications=0
 vim.rpcnotify=function(channel,event,...)
  local a={...}
  if event=='veloql_state' and a[10] then _G.query_publications=_G.query_publications+1 end
  return notify(channel,event,...)
 end
 `, nil)
	if _, err := m.neovimEditor.client.Input("x"); err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool {
		data, _ := os.ReadFile(m.request().queryPath)
		return strings.Contains(string(data), "query Auditx {")
	})
	var publications int
	// Force the post-save observation too, even if its scheduled event is pending.
	editorLua(t, m, `_G.veloql_publish();return _G.query_publications`, &publications)
	if publications != 1 {
		t.Fatalf("one native edit transmitted the full Query %d times", publications)
	}
	// Saving unchanged text advances the native guard revision, not content.
	editorLua(t, m, `_G.veloql_save_buffer(vim.api.nvim_get_current_buf(),true);_G.veloql_publish();return _G.query_publications`, &publications)
	if publications != 1 {
		t.Fatal("save-only revision retransmitted unchanged text", publications)
	}
	// External reloads still invalidate the content snapshot.
	if err := os.WriteFile(m.request().queryPath, []byte("query Reloaded { __typename }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	editorLua(t, m, `vim.cmd('stopinsert');vim.cmd('edit!');_G.veloql_publish();return _G.query_publications`, &publications)
	if publications != 2 {
		t.Fatal("buffer reload did not publish exactly one new snapshot", publications)
	}
}

func TestEditorManagedSelectionAutosavePreservesUndoRedo(t *testing.T) {
	m := editorUsabilityFixture(t)
	editorLua(t, m, `
 local w=...;_G.veloql_set_vim_mode(false);vim.api.nvim_set_current_win(w)
 local b=vim.api.nvim_win_get_buf(w);vim.b[b].veloql_document=true
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'abcdef'})
 vim.cmd('let &l:undolevels=&l:undolevels');_G.veloql_save_buffer(b)
 `, nil, m.neovimEditor.windows["query"])
	if _, err := m.neovimEditor.client.Input("<C-\\><C-n>i"); err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return strings.HasPrefix(mode, "i")
	})
	editorLua(t, m, `vim.api.nvim_win_set_cursor(...,{1,6})`, nil, m.neovimEditor.windows["query"])
	for _, step := range []struct{ keys, want string }{
		{"<S-Left><S-Left>X", "abcdX"},
		{"<C-z>", "abcdef"},
		{"<C-y>", "abcdX"},
	} {
		if _, err := m.neovimEditor.client.Input(step.keys); err != nil {
			t.Fatal(err)
		}
		editorWait(t, m, func() bool {
			var text string
			editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')`, &text)
			saved, err := os.ReadFile(m.request().queryPath)
			return err == nil && text == step.want && string(saved) == step.want+"\n"
		})
	}
}

func TestEditorAutosaveKeepsRedoAcrossMatchingCheckpoint(t *testing.T) {
	m := editorUsabilityFixture(t)
	var text string
	editorLua(t, m, `
 local w=...;vim.cmd('stopinsert');vim.api.nvim_set_current_win(w)
 local b=vim.api.nvim_win_get_buf(w);vim.b[b].veloql_document=true
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query A { __typename }'})
 _G.veloql_save_buffer(b)
 local ok,err=_G.veloql_checkpoint_buffer(b);assert(ok,err)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query B { __typename }'})
 _G.veloql_save_buffer(b)
 vim.cmd('silent undo');_G.veloql_save_buffer(b)
 assert(vim.api.nvim_get_current_line()=='query A { __typename }','Undo did not restore checkpoint')
 vim.cmd('silent redo');_G.veloql_save_buffer(b)
 return vim.api.nvim_get_current_line()
 `, &text, m.neovimEditor.windows["query"])
	if text != "query B { __typename }" {
		t.Fatal("autosave reloaded an older matching checkpoint and discarded Redo:", text)
	}
}

func TestEditorForwardedKeyReusesOnlyUnchangedView(t *testing.T) {
	for _, composer := range []bool{false, true} {
		for _, modal := range []bool{false, true} {
			t.Run(fmt.Sprintf("composer=%v/vim=%v", composer, modal), func(t *testing.T) {
				m := editorUsabilityFixture(t)
				if composer {
					loadComposerSchema(t, m)
				}
				m.State.VimMode = modal
				m.contentFocus = actEditorQuery
				m.syncEditorPanes()
				editorLua(t, m, `
 local win,modal=...
 _G.veloql_set_vim_mode(modal)
 vim.api.nvim_set_current_win(win)
 local b=vim.api.nvim_win_get_buf(win)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query Audit { __typename }'})
 vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b)
 vim.api.nvim_win_set_cursor(win,{1,11})
 `, nil, m.neovimEditor.windows["query"], modal)
				if _, err := m.neovimEditor.client.Input("<C-\\><C-n>i"); err != nil {
					t.Fatal(err)
				}
				editorWait(t, m, func() bool {
					var mode string
					editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
					return strings.HasPrefix(mode, "i") && strings.Contains(ansi.Strip(m.View().Content), "query Audit {")
				})
				// Leaving Insert mode moves the native cursor left. Place it
				// after the operation name only once Insert mode is established.
				editorLua(t, m, `vim.api.nvim_win_set_cursor(...,{1,11})`, nil, m.neovimEditor.windows["query"])
				before := m.View()
				m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
				if got := m.View(); got.Content != before.Content {
					t.Fatal("forwarded input recomposed the unchanged native scene")
				}
				deadline := time.After(3 * time.Second)
				for {
					select {
					case <-m.neovimEditor.redrawReady:
						m.Update(m.neovimEditor.snapshotFrame())
					case state := <-m.neovimEditor.states:
						m.Update(state)
					case <-deadline:
						var state any
						editorLua(t, m, `return {mode=vim.api.nvim_get_mode().mode,line=vim.api.nvim_get_current_line(),cursor=vim.api.nvim_win_get_cursor(0)}`, &state)
						t.Fatal("typed input never reached the native redraw", state)
					}
					view := m.View()
					if strings.Contains(ansi.Strip(view.Content), "query Auditx {") {
						assertEditorViewMatchesFreshLayout(t, m, view.Content)
						break
					}
				}
				// A host command changes the view immediately, even in Query focus.
				m.Update(tea.KeyPressMsg{Code: tea.KeyF9})
				if m.bindingsDialog() == nil {
					t.Fatal("host dialog command reused the native-input-only cache")
				}
				m.View()
			})
		}
	}
}
