package tui

import (
	"net/http"
	"net/http/httptest"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Basic terminals deliver Ctrl+Enter as plain Enter, so Send must also answer
// to Ctrl+J (a plain LF byte) and F5 without any Kitty key reporting.
func TestSendAnswersToCtrlJAndF5(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()
	keys := map[string]tea.KeyPressMsg{
		"ctrl+j": {Code: 'j', Mod: tea.ModCtrl},
		"f5":     {Code: tea.KeyF5},
	}
	for _, vim := range []bool{false, true} {
		for name, key := range keys {
			for _, focus := range []string{"", "request-url", "editor-query", "editor-variables", "request-composer"} {
				m := editorUsabilityFixture(t)
				m.State.VimMode = vim
				editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
				editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'{}'})`, nil, m.neovimEditor.windows["variables"])
				m.request().url.SetValue(server.URL)
				m.setContentFocus(uiActionNamed(focus))
				m.syncEditorPanes()
				_, cmd := m.Update(key)
				if cmd == nil || !m.request().responsePending {
					t.Errorf("%s did not send (vim=%v focus=%q): status %q", name, vim, focus, m.status)
				}
			}
		}
	}
}

func TestSendAliasesAreCommands(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		for id, want := range map[string]string{"send_ctrl_j": "ctrl+j", "send_f5": "f5"} {
			found := false
			for _, c := range editorCommands(vim) {
				if c.ID == id {
					found = c.Keys == want && c.Context == "anywhere"
				}
			}
			if !found {
				t.Errorf("vim=%v: command %s with key %s missing", vim, id, want)
			}
		}
		if c, _ := resolveEditorBinding(vim, nil, "insert", "f5", true); c == nil || c.ID != "send_f5" {
			t.Errorf("vim=%v: F5 resolves to %+v", vim, c)
		}
	}
	if c, _ := resolveEditorBinding(false, nil, "editor", "ctrl+e", true); c == nil || c.ID != "complete_alt" {
		t.Errorf("complete_alt not on Ctrl+E: %+v", c)
	}
}
