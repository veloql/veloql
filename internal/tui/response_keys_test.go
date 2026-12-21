package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func responseCursor(t *testing.T, m *Model) int {
	t.Helper()
	var line int
	editorLua(t, m, `return vim.api.nvim_win_get_cursor(...)[1]`, &line, m.neovimEditor.windows["response"])
	return line
}

// Response is read-only but must still be navigable from the keyboard in both
// editing modes.
func TestResponseKeyboardNavigationInBothModes(t *testing.T) {
	for _, vim := range []bool{false, true} {
		m := editorUsabilityFixture(t)
		m.State.VimMode = vim
		editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
		m.focusTaskEditor("response")
		m.syncEditorPanes()
		if m.focusedEditorPane() != "response" {
			t.Fatalf("vim=%v: response not focused", vim)
		}
		editorLua(t, m, `vim.api.nvim_win_set_cursor(...,{1,0})`, nil, m.neovimEditor.windows["response"])
		step := func(label string, msg tea.KeyPressMsg, want func(before, after int) bool) {
			t.Helper()
			before := responseCursor(t, m)
			m.Update(msg)
			// Native keys arrive through Neovim's input queue, so wait for the effect.
			editorWait(t, m, func() bool { return want(before, responseCursor(t, m)) })
		}
		step("down", tea.KeyPressMsg{Code: tea.KeyDown}, func(b, a int) bool { return a == b+1 })
		step("down", tea.KeyPressMsg{Code: tea.KeyDown}, func(b, a int) bool { return a == b+1 })
		step("up", tea.KeyPressMsg{Code: tea.KeyUp}, func(b, a int) bool { return a == b-1 })
		top := editorTop(t, m, "response")
		m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
		editorWait(t, m, func() bool { return editorTop(t, m, "response") > top })
		top = editorTop(t, m, "response")
		m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
		editorWait(t, m, func() bool { return editorTop(t, m, "response") < top })
		step("end", tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl}, func(b, a int) bool { return a == 500 })
		step("home", tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl}, func(b, a int) bool { return a == 1 })
		if !vim {
			editorLua(t, m, `vim.fn.setreg('"','')`, nil)
			var copied bool
			editorLua(t, m, `return _G.veloql_copy_selection(...)`, &copied, m.focusedEditorDocument())
			if copied {
				t.Fatalf("veloql_copy_selection reported a selection before there was one")
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
			// Keys reach Neovim through its input queue; copy only after the
			// selection exists, or the register is read before it is filled.
			editorWait(t, m, func() bool {
				var mode string
				editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
				return mode == "s" || mode == "v" || mode == "S"
			})
			// With a selection, Ctrl+C copies instead of quitting.
			m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
			if m.quitting {
				t.Fatalf("Ctrl+C with a Response selection quit")
			}
			var reg string
			editorLua(t, m, `return vim.fn.getreg('"')`, &reg)
			if !strings.Contains(reg, "row ") {
				t.Errorf("copy from Response left register %q", reg)
			}
			m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
			if m.bindingsDialog() == nil || m.bindingsDialog().prompt != "find" {
				t.Errorf("/ did not open Response search in default mode")
			}
			m.closeOverlay(m.bindingsDialog())
		}
		if m.focusedEditorPane() != "response" {
			t.Errorf("vim=%v: keys moved focus out of Response", vim)
		}
	}
}
