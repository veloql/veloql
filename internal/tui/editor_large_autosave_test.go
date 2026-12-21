package tui

import (
	"os"
	"strings"
	"testing"
)

// A document of 256 KiB or more autosaves when typing pauses (300 ms), not on
// every key: writing it costs milliseconds a key. Leaving Insert, leaving the
// buffer and every flush still save it at once; a smaller document still saves
// on every change (docs/spec.md, "Responsiveness and resource ownership").
func TestEditorLargeDocumentAutosavesWhenTypingPauses(t *testing.T) {
	m := editorUsabilityFixture(t)
	editorLua(t, m, `_G.veloql_set_vim_mode(true)`, nil)
	query, _ := m.editorPane("query")
	editorLua(t, m, `local w=...;_G.veloql_focus_pane(w)
 local lines={};for i=1,20000 do lines[i]=string.format('# line %05d padded',i) end
 vim.api.nvim_buf_set_lines(0,0,-1,false,lines);_G.veloql_save_buffer(0,true)`, nil, m.neovimEditor.windows["query"])
	// modified reports whether the current buffer still differs from disk
	// 50 ms after the last key, well inside the pause.
	modified := func() bool {
		var dirty bool
		editorLua(t, m, `vim.wait(50);return vim.bo.modified`, &dirty)
		return dirty
	}
	if _, err := m.neovimEditor.client.Input("<C-\\><C-n>ggIx"); err != nil {
		t.Fatal(err)
	}
	if !modified() {
		t.Fatal("a 400 KiB Query was written on the key; want the write after the pause")
	}
	editorWait(t, m, func() bool {
		data, _ := os.ReadFile(query.path)
		return strings.HasPrefix(string(data), "x# line 00001")
	})
	if modified() {
		t.Fatal("the Query is still modified after its autosave")
	}
	if _, err := m.neovimEditor.client.Input("y<Esc>"); err != nil {
		t.Fatal(err)
	}
	if modified() {
		t.Fatal("leaving Insert did not save the large Query at once")
	}
	if data, _ := os.ReadFile(query.path); !strings.HasPrefix(string(data), "xy# line 00001") {
		t.Fatalf("disk after leaving Insert: %q", string(data)[:20])
	}

	variables, _ := m.editorPane("variables")
	editorLua(t, m, `local w=...;_G.veloql_focus_pane(w);vim.api.nvim_buf_set_lines(0,0,-1,false,{'{}'});_G.veloql_save_buffer(0,true)`, nil, m.neovimEditor.windows["variables"])
	if _, err := m.neovimEditor.client.Input("<C-\\><C-n>ggI "); err != nil {
		t.Fatal(err)
	}
	if modified() {
		t.Fatal("a small document waited for the pause; want its save on the key")
	}
	if data, _ := os.ReadFile(variables.path); strings.TrimSpace(string(data)) != "{}" || !strings.HasPrefix(string(data), " ") {
		t.Fatalf("small document on disk: %q", data)
	}
}

// Send saves a large document that is waiting for its typing pause.
func TestEditorSendSavesAPendingLargeDocument(t *testing.T) {
	m := editorUsabilityFixture(t)
	editorLua(t, m, `_G.veloql_set_vim_mode(true)`, nil)
	query, _ := m.editorPane("query")
	editorLua(t, m, `local w=...;_G.veloql_focus_pane(w)
 local lines={};for i=1,20000 do lines[i]=string.format('# line %05d padded',i) end
 vim.api.nvim_buf_set_lines(0,0,-1,false,lines);_G.veloql_save_buffer(0,true)`, nil, m.neovimEditor.windows["query"])
	if _, err := m.neovimEditor.client.Input("<C-\\><C-n>ggIx"); err != nil {
		t.Fatal(err)
	}
	var dirty bool
	editorLua(t, m, `vim.wait(20);return vim.bo.modified`, &dirty)
	if !dirty {
		t.Fatal("the edit was saved before Send; the test needs it pending")
	}
	documents, err := m.neovimEditor.readSendDocuments(m.request().queryPath)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(query.path)
	if !strings.HasPrefix(documents["query"], "x# line 00001") || !strings.HasPrefix(string(data), "x# line 00001") {
		t.Fatalf("Send read %q, disk has %q", documents["query"][:14], string(data)[:14])
	}
}
