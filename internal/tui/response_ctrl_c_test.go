package tui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Ctrl+C in default-mode Response copies when Neovim reports a selection and
// quits otherwise (docs/spec.md, Input); a failed call never quits.
func TestResponseCtrlCCopiesASelectionOtherwiseQuits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		answer   interface{}
		err      error
		wantQuit bool
	}{
		{"selection", true, nil, false},
		{"no selection", false, nil, true},
		{"call failed", nil, errors.New("Neovim is not answering"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			setVimMode(t, m, false)
			m.focusTaskEditor("response")
			m.syncEditorPanes()
			f.mu.Lock()
			if f.handlers == nil {
				f.handlers = map[string]func([]interface{}) (interface{}, error){}
			}
			f.handlers["veloql_copy_selection"] = func([]interface{}) (interface{}, error) { return c.answer, c.err }
			f.mu.Unlock()
			m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
			if len(f.callsTo("veloql_copy_selection")) != 1 {
				t.Fatalf("Ctrl+C did not ask Neovim for the selection")
			}
			if m.quitting != c.wantQuit {
				t.Fatalf("quitting = %v, want %v (status %q)", m.quitting, c.wantQuit, m.status)
			}
			if m.focusedEditorPane() != "response" && !c.wantQuit {
				t.Fatalf("focus left Response")
			}
		})
	}
}
