package tui

import (
	tea "charm.land/bubbletea/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditorAutosavesWhileTyping(t *testing.T) {
	m := editorUsabilityFixture(t)
	editorLua(t, m, `_G.veloql_set_vim_mode(true)`, nil)
	for _, name := range []string{"query", "variables"} {
		pane, _ := m.editorPane(name)
		editorLua(t, m, `local w=...;_G.veloql_focus_pane(w);vim.api.nvim_buf_set_lines(0,0,-1,false,{''})`, nil, m.neovimEditor.windows[name])
		_, err := m.neovimEditor.client.Input("<C-\\><C-n>iunsaved")
		if err != nil {
			t.Fatal(err)
		}
		editorWait(t, m, func() bool { data, _ := os.ReadFile(pane.path); return strings.TrimSpace(string(data)) == "unsaved" })
		// API fixture edits can leave an undo entry with identical text. Walk
		// native entries until text changes, then require disk to match it.
		for attempt := 0; attempt < 4; attempt++ {
			var before int
			editorLua(t, m, `return vim.fn.undotree().seq_cur`, &before)
			if _, err := m.neovimEditor.client.Input("<Esc>u"); err != nil {
				t.Fatal(err)
			}
			editorWait(t, m, func() bool {
				var after int
				editorLua(t, m, `return vim.fn.undotree().seq_cur`, &after)
				return after < before
			})
			var text string
			editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')`, &text)
			if text != "unsaved" {
				break
			}
		}
		editorWait(t, m, func() bool {
			var text string
			editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')`, &text)
			data, _ := os.ReadFile(pane.path)
			return text != "unsaved" && strings.TrimSuffix(string(data), "\n") == text
		})
		if _, err := m.neovimEditor.client.Input("<C-r>"); err != nil {
			t.Fatal(err)
		}
		editorWait(t, m, func() bool { data, _ := os.ReadFile(pane.path); return strings.TrimSpace(string(data)) == "unsaved" })
	}
}
func TestEditorReopeningDoesNotReplaceFiles(t *testing.T) {
	m := hostFixture(t)
	path := m.request().queryPath
	want := []byte("query Saved { x }\n")
	if err := os.WriteFile(path, want, 0600); err != nil {
		t.Fatal(err)
	}
	m.request().queryPath = ""
	m.neovimEditor.nextID = 0

	if err := m.ensureEditorFile(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(want) {
		t.Fatalf("saved query replaced: %q %v", data, err)
	}
	if m.request().queryPath != path {
		t.Fatal("tab no longer points to its files")
	}
}
func TestEditorVimQuitCannotClosePane(t *testing.T) {
	m := editorUsabilityFixture(t)
	editorLua(t, m, `_G.veloql_set_vim_mode(true);_G.veloql_focus_pane(...)`, nil, m.neovimEditor.windows["query"])
	var alive bool
	editorLua(t, m, `local w=...;pcall(vim.cmd,'q!');return vim.api.nvim_win_is_valid(w)`, &alive, m.neovimEditor.windows["query"])
	if !alive {
		t.Fatal(":q! closed the embedded Query pane")
	}
}
func TestRequestStateSurvivesRestart(t *testing.T) {
	t.Parallel()
	m := fixture()
	r := m.request()
	r.url.SetValue("https://example.test/graphql")
	r.method = 1
	r.responseView = 1
	r.variablesCollapsed = true
	r.operations = []string{"First", "Second"}
	r.operation = 1
	path := filepath.Join(t.TempDir(), "session.json")
	if err := Save(path, m.State); err != nil {
		t.Fatal(err)
	}
	state, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	restored := New(state).request()
	if restored.url.Value() != r.url.Value() || restored.method != 1 || restored.responseView != 1 || !restored.variablesCollapsed {
		t.Fatalf("request settings did not restore")
	}
}

func TestEditorFilesAndViewsSurviveRestart(t *testing.T) {
	m := editorUsabilityFixture(t)
	root := m.neovimEditor.root
	binary := os.Getenv("VELOQL_NVIM")
	if binary == "" {
		matches, _ := filepath.Glob(filepath.Join("../../.cache/neovim", "nvim-*/bin/nvim"))
		binary, _ = filepath.Abs(matches[0])
	}
	profile, _ := filepath.Abs("../editor/neovim/init.lua")
	r := m.request()
	dir := filepath.Dir(r.queryPath)
	r.url.SetValue("https://saved.test/graphql")
	r.responseView = 1
	r.method = 1
	editorLua(t, m, `local w=...;local b=vim.api.nvim_win_get_buf(w);vim.api.nvim_buf_set_lines(b,0,-1,false,{'query First { x }','query Second { y }'});_G.veloql_save_buffer(b)`, nil, m.neovimEditor.windows["query"])
	r.updateOperations("query First { x }\nquery Second { y }")
	r.operation = 1
	editorLua(t, m, `local w=...;vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(w),0,-1,false,{'{"saved":true}'});_G.veloql_save_buffer(vim.api.nvim_win_get_buf(w))`, nil, m.neovimEditor.windows["variables"])
	wantJSON := "{\n  \"saved\": true\n}\n"
	finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", "{\"saved\":true}\n"))
	r.inputView = 1
	m.syncEditorPanes()
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{"X-Saved":"yes"}'});_G.veloql_save_buffer(b)`, nil, m.neovimEditor.windows["headers"])
	// Use the native view, which includes cursor and horizontal offset.
	editorLua(t, m, `local w=...;vim.api.nvim_win_call(w,function()vim.api.nvim_win_set_cursor(w,{2,6});vim.fn.winrestview({topline=2,lnum=2,col=6}) end)`, nil, m.neovimEditor.windows["query"])
	statePath := filepath.Join(root, "session.json")
	if err := m.EnableSessionPersistence(statePath); err != nil {
		t.Fatal(err)
	}
	if err := m.FlushSession(); err != nil {
		t.Fatal(err)
	}
	// Ordinary edits after the last checkpoint must be recoverable from the
	// shutdown checkpoint, even though autosave already cleared modified.
	var checkpointSequence int
	editorLua(t, m, `return vim.api.nvim_win_call(...,function() return vim.fn.undotree().seq_cur end)`, &checkpointSequence, m.neovimEditor.windows["query"])
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);vim.api.nvim_buf_set_lines(b,1,2,false,{'query Second { z }'});_G.veloql_save_buffer(b)`, nil, m.neovimEditor.windows["query"])
	m.CloseNeovimEditor()
	state, err := Load(statePath)
	if err != nil {
		t.Fatal(err)
	}
	restored := New(state)
	restored.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	if err := restored.EnableNeovimEditor(binary, profile, root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restored.CloseNeovimEditor)
	restored.syncEditorPanes()
	next := restored.request()
	if next.queryPath != r.queryPath || next.url.Value() != r.url.Value() || next.method != 1 || next.responseView != 1 || next.inputView != 1 || next.savedOperation != "Second" {
		t.Fatal("request identity/settings lost on restart")
	}
	for name, want := range map[string]string{"query.graphql": "query First { x }\nquery Second { z }\n", "variables.json": "{\"saved\":true}\n"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != want {
			t.Fatalf("%s: %q %v", name, data, err)
		}
	}
	stored, err := os.ReadFile(filepath.Join(dir, responseFile))
	if _, body, _ := strings.Cut(string(stored), "\n"); err != nil || body != wantJSON {
		t.Fatalf("stored response: %q %v", stored, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "headers.json"))
	if err != nil {
		t.Fatal(err)
	}
	headers, err := parseEditorHeaders(string(data))
	if err != nil || headers.Get("X-Saved") != "yes" || headers.Get("Accept") != defaultRequestHeaders("GET").Get("Accept") {
		t.Fatalf("saved header overrides/defaults not restored: %s %v", data, err)
	}
	var cursor []int
	editorLua(t, restored, `return vim.api.nvim_win_get_cursor(...)`, &cursor, restored.neovimEditor.windows["query"])
	if len(cursor) != 2 || cursor[0] != 2 || cursor[1] != 6 {
		t.Fatalf("cursor lost: %v", cursor)
	}
	var undoSequence int
	editorLua(t, restored, `return vim.api.nvim_win_call(...,function()return vim.fn.undotree().seq_last end)`, &undoSequence, restored.neovimEditor.windows["query"])
	if undoSequence == 0 {
		t.Fatal("native undo history did not survive restart")
	}
	var history struct{ Undo, Redo string }
	editorLua(t, restored, `local w,seq=...;return vim.api.nvim_win_call(w,function()
 vim.cmd('silent undo '..seq);local before=table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')
 vim.cmd('silent redo');return {Undo=before,Redo=table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')}
 end)`, &history, restored.neovimEditor.windows["query"], checkpointSequence)
	if history.Undo != "query First { x }\nquery Second { y }" || history.Redo != "query First { x }\nquery Second { z }" {
		t.Fatalf("shutdown lost Undo/Redo for autosaved edits after the last checkpoint: %+v", history)
	}
	var response string
	editorLua(t, restored, `return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false),'\n')`, &response, restored.neovimEditor.windows["response"])
	// The HTTP view shows the stored body below its status and header lines.
	if response != strings.TrimSuffix(wantJSON, "\n") {
		t.Fatalf("HTTP response not restored: %q", response)
	}
}

func TestEditorVimExitKeysStayEmbedded(t *testing.T) {
	for _, keys := range []string{":q!<CR>", ":qa!<CR>", ":wq<CR>", ":x<CR>", ":xa!<CR>", ":silent qa!<CR>", ":write | qa!<CR>", ":cq<CR>", ":close<CR>", ":only<CR>", ":bd!<CR>", "ZZ", "ZQ", "<C-w>c", "<C-w>o"} {
		t.Run(keys, func(t *testing.T) {
			m := editorUsabilityFixture(t)
			editorLua(t, m, `_G.veloql_set_vim_mode(true);_G.veloql_focus_pane(...)`, nil, m.neovimEditor.windows["query"])
			if _, err := m.neovimEditor.client.Input("<C-\\><C-n>" + keys + "<Esc><CR>:let g:veloql_guard_marker = 1<CR>"); err != nil {
				t.Fatal(err)
			}
			editorWait(t, m, func() bool {
				var marker int
				editorLua(t, m, `return vim.g.veloql_guard_marker or 0`, &marker)
				return marker == 1
			})
			for name, w := range m.neovimEditor.windows {
				var alive bool
				editorLua(t, m, `return vim.api.nvim_win_is_valid(...)`, &alive, w)
				if !alive {
					t.Fatalf("%s closed by %s", name, keys)
				}
			}
		})
	}
}

func TestDuplicateCopiesLiveDocumentsIndependently(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	r.url.SetValue("https://example.test/graphql")
	r.method = 1
	m.current().Environment = "Production"
	for _, name := range []string{"query", "variables", "headers"} {
		pane, _ := m.editorPane(name)
		text := "query Copy { __typename }"
		if name != "query" {
			text = `{"value":"source"}`
		}
		editorLua(t, m, `local path,text=...;local b=vim.fn.bufnr(path);vim.api.nvim_buf_set_lines(b,0,-1,false,{text})`, nil, pane.path, text)
	}
	sourcePath := r.queryPath
	storeResponse(t, filepath.Dir(sourcePath), `{"copied":true}`)
	for _, kind := range []region{tabs, workspaces} {
		if err := m.duplicateTarget(contextMenu{kind: kind, index: 0, workspace: 0}); err != nil {
			t.Fatal(err)
		}
		var copied Tab
		var workspaceID string
		if kind == tabs {
			copied = m.current().Tabs[1]
			workspaceID = m.current().ID
		} else {
			w := m.State.Workspaces[1]
			if w.Environment != "Production" || len(w.Tabs) != len(m.current().Tabs) {
				t.Fatal("workspace settings not copied")
			}
			copied, workspaceID = w.Tabs[0], w.ID
		}
		if copied.ID == m.current().Tabs[0].ID || layoutOf(copied.Host) == r || layoutOf(copied.Host).url.Value() != r.url.Value() || layoutOf(copied.Host).method != 1 {
			t.Fatal("duplicate identity or metadata incorrect")
		}
		dir := filepath.Join(m.neovimEditor.root, "workspaces", workspaceID, copied.ID)
		for _, name := range []string{"query.graphql", "variables.json", "headers.json", responseFile} {
			want, err := os.ReadFile(filepath.Join(filepath.Dir(sourcePath), name))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, name)
			got, err := os.ReadFile(path)
			if err != nil || string(got) != string(want) {
				t.Fatalf("%s copy differs: %q %v", name, got, err)
			}
			if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			original, _ := os.ReadFile(filepath.Join(filepath.Dir(sourcePath), name))
			if string(original) != string(want) {
				t.Fatal("editing copy changed source")
			}
		}
	}
}
