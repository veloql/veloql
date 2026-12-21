package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// pendingFake is the fake editor with a request handed back unfinished, as
// the guarded client reports it (requestsPending).
type pendingFake struct {
	*fakeEditor
	pending bool
}

func (p *pendingFake) requestsPending() bool { return p.pending }

// Closing the selected tab: the flush succeeds, the release is handed back
// unfinished (Neovim started waiting for a key in between). The tab stays and
// so does its document: it is still installed and takes keys. An earlier version cleared
// the installed document with nothing held, so every key was refused
// ("Request editor unavailable") until the editor settled.
func TestCloseWithADeferredReleaseKeepsTheDocumentTakingKeys(t *testing.T) {
	m, f := fakeEditorModel(t)
	m.focusEditorPane("query")
	path, count := m.request().queryPath, len(m.current().Tabs)
	w := &pendingFake{fakeEditor: f}
	m.neovimEditor.client = w
	f.handlers = map[string]func([]interface{}) (interface{}, error){
		"veloql_release_requests": func([]interface{}) (interface{}, error) {
			w.pending = true
			return nil, errEditorDeferred
		},
	}
	m.removeTarget(contextMenu{kind: tabs, index: m.current().Active, workspace: m.State.Active})
	if len(m.current().Tabs) != count || m.request().queryPath != path {
		t.Fatalf("the tab was closed although its release did not run")
	}
	if p := m.neovimEditor; p.active != path || !m.editorShowsDocument() {
		t.Fatalf("after the deferred release the installed document is %q (holding %t), want the tab's own %q", p.active, p.holding, path)
	}
	keys := len(f.keys)
	m.Update(tea.KeyPressMsg{Code: 'z', Text: "z"})
	if len(f.keys) != keys+1 || f.keys[keys] != "z" {
		t.Fatalf("the key after the deferred release was not forwarded (status %q)", m.status)
	}
}
