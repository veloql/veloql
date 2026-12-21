package tui

import (
	ed "github.com/veloql/veloql/internal/editor"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestEditorIdentitySymlinkAndDisposal(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	m := New(DefaultState())
	n := 0
	if err := m.ensureQueryEditorFile(link, &n); err != nil {
		t.Fatal(err)
	}
	owner := m.request()
	canonical, err := filepath.EvalSymlinks(owner.queryPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{owner.queryPath, canonical} {
		if m.findRequestByPath(path) != owner {
			t.Fatalf("unregistered alias %s", path)
		}
		m.receiveEditorOperations(path, "query Named { x }")
	}
	if len(owner.operations) != 1 {
		t.Fatal("canonical notification ignored")
	}
	if m.findRequestByPath(filepath.Join(real, "unknown", "query.graphql")) != nil {
		t.Fatal("accepted unknown identity")
	}
	m.removeTarget(contextMenu{kind: tabs, workspace: 0, index: 0})
	if !owner.disposed || len(m.requestPaths) != 0 {
		t.Fatal("closed owner remains indexed")
	}
	m.receiveEditorOperations(canonical, "query Stale { x }")
	if owner.operations[0] != "Named" {
		t.Fatal("late event reached disposed owner")
	}
	if _, err := os.Stat(canonical); err != nil {
		t.Fatal("close deleted source", err)
	}
}

func TestEditorCloseWorkspaceSaveFailureIsAtomic(t *testing.T) {
	m := editorUsabilityFixture(t)
	first := m.request()
	path := first.queryPath
	// A directory in place of a source file gives a real native write failure.
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Remove(path)
		_ = os.WriteFile(path, saved, 0600)
		// The assertion below verifies unsaved text survives. Teardown must not
		// ask native :update to reconcile the intentionally replaced test file.
		editorLua(t, m, `local b=vim.fn.bufnr(...);if b>=0 then vim.bo[b].modified=false end`, nil, path)
	}()
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'unsaved source'});vim.bo[b].modified=true`, nil, m.neovimEditor.windows["query"])
	before := len(m.State.Workspaces[0].Tabs)
	m.removeTarget(contextMenu{kind: workspaces, index: 0})
	if len(m.State.Workspaces[0].Tabs) != before || layoutOf(m.State.Workspaces[0].Tabs[0].Host) != first || first.disposed {
		t.Fatal("failed save partially removed workspace")
	}
	if !strings.Contains(m.status, "save request") {
		t.Fatal("missing save error", m.status)
	}
	var text string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, path)
	if text != "unsaved source" {
		t.Fatal("failed close lost edits", text)
	}
}

func TestEditorCloseReleaseFailureKeepsOwnersRetryable(t *testing.T) {
	for _, workspace := range []bool{false, true} {
		t.Run(map[bool]string{false: "tab", true: "workspace"}[workspace], func(t *testing.T) {
			m := editorUsabilityFixture(t)
			first := m.request()
			m.current().Active = 1
			m.syncEditorPanes()
			second := m.request()
			var source string
			editorLua(t, m, `local b=vim.fn.bufnr(...);vim.bo[b].modified=true;_G.veloql_save_buffer(b);return table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')`, &source, first.queryPath)
			editorLua(t, m, `
 local fail_at=...
 local original=_G.veloql_release_requests
 _G.restore_release_requests=original;_G.close_release_calls=0
 _G.veloql_release_requests=function(paths)
  _G.close_release_calls=_G.close_release_calls+1
  if _G.close_release_calls==fail_at then error('injected native release failure') end
  return original(paths)
 end
 `, nil, map[bool]int{false: 1, true: 2}[workspace])
			target := contextMenu{kind: tabs, workspace: 0, index: 1}
			if workspace {
				target.kind, target.index = workspaces, 0
			}
			m.removeTarget(target)
			editorLua(t, m, `_G.veloql_release_requests=_G.restore_release_requests`, nil)
			if len(m.State.Workspaces) != 1 || len(m.current().Tabs) != 2 || first.disposed || second.disposed {
				t.Fatal("native release failure removed or disposed a host owner")
			}
			if !strings.Contains(m.status, "injected native release failure") || m.findRequestByPath(first.queryPath) != first || m.findRequestByPath(second.queryPath) != second {
				t.Fatal("native release failure hid the error or lost owner identity", m.status)
			}
			// A workspace failure may follow an already released first owner.
			// Its checkpointed source/history remains reloadable for a retry.
			m.current().Active = 0
			m.syncEditorPanes()
			var restored string
			editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &restored, first.queryPath)
			if restored != source {
				t.Fatal("partial native release lost checkpointed source")
			}
			m.removeTarget(target)
			if m.status != "Closed · z reopens" || !second.disposed || workspace && !first.disposed {
				t.Fatal("native Close failure was not retryable", m.status)
			}
		})
	}
}

func TestEditorCloseLastWorkspacePreservesPreferences(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.State.VimMode = true
	m.State.EnvironmentPreview = true
	m.State.UI = &savedUI{SidebarSize: 17, ContentFocus: "editor-query"}
	ui := m.State.UI
	m.sidebarSize = 17
	m.neovimEditor.bindings = editorBindingProfiles{
		Nonmodal: map[string]string{"save": "f12"},
		Vim:      map[string]string{"vim_undo": "z"},
		Global:   map[string]string{"request_preview": "alt+p"},
	}
	if err := m.neovimEditor.saveEditorPreferences(true); err != nil {
		t.Fatal(err)
	}
	editorLua(t, m, `_G.veloql_set_vim_mode(true)`, nil)
	old := m.request()
	m.removeTarget(contextMenu{kind: workspaces, index: 0})
	if !old.disposed || !m.State.VimMode || !m.State.EnvironmentPreview || m.State.UI != ui || m.sidebarSize != 17 {
		t.Fatal("last workspace close reset globals")
	}
	if m.current().Name != "Local" || m.current().Tabs[0].Name != "Query 1" {
		t.Fatal("missing valid replacement shell")
	}
	m.syncEditorPanes()
	var nonmodal bool
	editorLua(t, m, `return vim.g.veloql_nonmodal`, &nonmodal)
	if nonmodal {
		t.Fatal("native mode disagrees with preserved Vim preference")
	}
	if m.neovimEditor.bindings.Vim["vim_undo"] != "z" || m.neovimEditor.bindings.Nonmodal["save"] != "f12" || m.neovimEditor.bindings.Global["request_preview"] != "alt+p" {
		t.Fatal("last workspace Close reset custom bindings")
	}
	root := m.neovimEditor.root
	session := filepath.Join(root, "session.json")
	if err := m.EnableSessionPersistence(session); err != nil {
		t.Fatal(err)
	}
	if err := m.FlushSession(); err != nil {
		t.Fatal(err)
	}
	var binary string
	editorLua(t, m, `return vim.v.progpath`, &binary)
	m.CloseNeovimEditor()
	saved, err := Load(session)
	if err != nil {
		t.Fatal(err)
	}
	next := New(saved)
	next.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := next.EnableNeovimEditor(binary, filepath.Join(repo, "internal/editor/neovim/init.lua"), root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.CloseNeovimEditor)
	next.syncEditorPanes()
	editorLua(t, next, `return vim.g.veloql_nonmodal`, &nonmodal)
	if nonmodal || !next.State.VimMode || !next.State.EnvironmentPreview || next.sidebarSize != 17 ||
		next.neovimEditor.bindings.Vim["vim_undo"] != "z" || next.neovimEditor.bindings.Nonmodal["save"] != "f12" || next.neovimEditor.bindings.Global["request_preview"] != "alt+p" {
		t.Fatalf("last-workspace restart: nonmodal=%v vim=%v preview=%v sidebar=%d bindings=%+v", nonmodal, next.State.VimMode, next.State.EnvironmentPreview, next.sidebarSize, next.neovimEditor.bindings)
	}
}

func TestEditorResidencyLRUUndoViewAndReadonly(t *testing.T) {
	m := editorUsabilityFixture(t)
	first := m.request()
	win := m.neovimEditor.windows["query"]
	// Establish a saved base, then a separate native undo step.
	editorLua(t, m, `local w=...;vim.cmd('stopinsert');local b=vim.api.nvim_win_get_buf(w);local lines={};for i=1,100 do lines[i]=string.rep('x',160)..i end;vim.api.nvim_buf_set_lines(b,0,-1,false,lines);_G.veloql_save_buffer(b)`, nil, win)
	var baseSequence int
	editorLua(t, m, `return vim.api.nvim_win_call(...,function() return vim.fn.undotree().seq_cur end)`, &baseSequence, win)
	editorLua(t, m, `local w=...;local b=vim.api.nvim_win_get_buf(w);vim.api.nvim_buf_set_lines(b,0,1,false,{'edited'});vim.api.nvim_win_call(w,function() vim.fn.winrestview({lnum=45,col=70,topline=35,leftcol=30}) end)`, nil, win)
	var before map[string]int
	var editedSequence int
	editorLua(t, m, `return vim.api.nvim_win_call(...,function() return vim.fn.undotree().seq_cur end)`, &editedSequence, win)
	editorLua(t, m, `return vim.api.nvim_win_call(...,vim.fn.winsaveview)`, &before, win)
	first.composer = newComposerState()
	first.composer.text = "release me"
	first.operationDocument = "release query"
	var staleSource string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &staleSource, first.queryPath)
	for i := 0; i < 5; i++ {
		m.current().Tabs = append(m.current().Tabs, Tab{Name: "Extra"})
		m.current().Active = len(m.current().Tabs) - 1
		m.syncEditorPanes()
	}
	if len(m.neovimEditor.lifecycle.owners) != 4 {
		t.Fatalf("resident owners=%d", len(m.neovimEditor.lifecycle.owners))
	}
	if _, ok := m.neovimEditor.lifecycle.owners[first]; ok {
		t.Fatal("LRU owner was retained")
	}
	var oldbuf int
	editorLua(t, m, `return vim.fn.bufnr(...)`, &oldbuf, first.queryPath)
	if oldbuf != -1 {
		t.Fatal("evicted buffer retained", oldbuf)
	}
	if first.operationDocument != "" || first.composer.text != "" {
		t.Fatal("eviction retained Go text caches")
	}
	m.updateNeovimEditor(editorState{Path: first.queryPath, QueryPath: first.queryPath, QueryText: staleSource, Mode: "n"})
	if first.operationDocument != "" || first.syntax != nil {
		t.Fatal("late native notification recreated an evicted owner's analysis")
	}
	// Eviction preserves identity and source, and activation lazily reloads it.
	if m.findRequestByPath(first.queryPath) != first {
		t.Fatal("eviction disposed identity")
	}
	m.current().Active = 0
	m.syncEditorPanes()
	win = m.neovimEditor.windows["query"]
	var after map[string]int
	editorLua(t, m, `return vim.api.nvim_win_call(...,vim.fn.winsaveview)`, &after, win)
	for _, key := range []string{"lnum", "col", "topline", "leftcol"} {
		if before[key] != after[key] {
			t.Fatalf("view %s: %d -> %d", key, before[key], after[key])
		}
	}
	var text string
	editorLua(t, m, `local w,seq=...;vim.api.nvim_win_call(w,function() vim.cmd('silent undo '..seq) end);return vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(w),0,1,false)[1]`, &text, win, baseSequence)
	if !strings.HasPrefix(text, strings.Repeat("x", 160)) {
		t.Fatal("native undo not restored", text)
	}
	editorLua(t, m, `local w,seq=...;vim.api.nvim_win_call(w,function() vim.cmd('silent undo '..seq) end);return vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(w),0,1,false)[1]`, &text, win, editedSequence)
	if text != "edited" {
		t.Fatal("native redo history not restored", text)
	}
	var guarded bool
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);return vim.bo[b].readonly and not vim.bo[b].modifiable`, &guarded, m.neovimEditor.windows["response"])
	if !guarded {
		t.Fatal("response lost readonly guards after reload")
	}
}

func TestEditorOversizedInactiveEvicted(t *testing.T) {
	m := editorUsabilityFixture(t)
	old := m.request()
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{string.rep('x',33*1024*1024)});vim.bo[b].modified=true`, nil, m.neovimEditor.windows["query"])
	m.current().Active = 1
	m.syncEditorPanes()
	if _, ok := m.neovimEditor.lifecycle.owners[old]; ok {
		t.Fatal("oversized inactive owner retained")
	}
	info, err := os.Stat(old.queryPath)
	if err != nil || info.Size() < 33<<20 {
		t.Fatal("oversized source not flushed", info, err)
	}
}

func TestEditorRepeatedDisposalReleasesOwnedResources(t *testing.T) {
	m := editorUsabilityFixture(t)
	for i := 0; i < 12; i++ {
		old := m.request()
		closedWindows := map[int]bool{}
		for _, win := range m.neovimEditor.windows {
			closedWindows[win] = true
		}
		m.removeTarget(contextMenu{kind: tabs, workspace: 0, index: m.current().Active})
		m.syncEditorPanes()
		var count int
		editorLua(t, m, `local root=...;local n=0;for _,b in ipairs(vim.api.nvim_list_bufs()) do if vim.api.nvim_buf_get_name(b):sub(1,#root+1)==root..'/' then n=n+1 end end;return n`, &count, filepath.Dir(old.queryPath))
		if count != 0 {
			t.Fatalf("cycle %d retained %d closed buffers", i, count)
		}
		if m.findRequestByPath(old.queryPath) != nil {
			t.Fatal("closed path retained")
		}
		if len(m.neovimEditor.lifecycle.owners) != 1 {
			t.Fatal("closed Go cache entry retained")
		}
		p := m.neovimEditor
		editorWait(t, m, func() bool {
			for _, grid := range p.frame.grids {
				if closedWindows[grid.win] {
					return false
				}
			}
			return true
		})
		p.queryMu.Lock()
		queryEntries := len(p.queryTexts)
		p.queryMu.Unlock()
		if queryEntries != len(m.request().pathKeys) || len(m.requestPaths) != len(m.request().pathKeys) {
			t.Fatalf("cycle %d retained closed path/text registrations: paths=%d texts=%d active=%d", i, len(m.requestPaths), queryEntries, len(m.request().pathKeys))
		}
		if len(p.composerOwners) != 0 || len(p.composerCallbacks) != 0 || len(m.requestWorkers) != 0 {
			t.Fatalf("cycle %d retained disposed request work", i)
		}
	}
}

func TestCloseStopsLanguageServerBeforeInitialization(t *testing.T) {
	m := editorUsabilityFixture(t)
	script := filepath.Join(t.TempDir(), "slow-language-server")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var id int
	editorLua(t, m, `
 local script,win=...
 local start,enabled=vim.lsp.start,vim.g.veloql_language_service
 local id
 vim.lsp.start=function(config,opts)
   config.name='veloql-slow-test';config.cmd={script}
   id=start(config,opts);return id
 end
 vim.g.veloql_language_service=true
 _G.veloql_start(vim.api.nvim_win_get_buf(win))
 vim.lsp.start,vim.g.veloql_language_service=start,enabled
 return id
 `, &id, script, m.neovimEditor.windows["query"])
	t.Cleanup(func() {
		editorLua(t, m, `local client=vim.lsp.get_client_by_id(...);if client then client:stop(true) end`, nil, id)
	})
	m.removeTarget(contextMenu{kind: tabs, workspace: m.State.Active, index: m.current().Active})
	editorWait(t, m, func() bool {
		var stopped bool
		editorLua(t, m, `local client=vim.lsp.get_client_by_id(...);return not client or client:is_stopped()`, &stopped, id)
		return stopped
	})
}

// Evicting an inactive request checkpoints it first. A document unchanged
// since it was loaded or last checkpointed already matches its file and undo
// file, so eviction writes and synchronizes nothing for it; an edited one is
// still checkpointed. Measured: the needless syncs cost about 100 ms of every
// tab switch while Neovim, and so the new tab, waited.
func TestEditorEvictionOfAnUnchangedRequestSyncsNothing(t *testing.T) {
	m := editorUsabilityFixture(t) // edits the first tab's documents
	edited := m.request()
	m.current().Active = 1
	m.syncEditorPanes()
	viewed := m.request() // loaded and shown, never changed
	m.current().Active = 0
	m.syncEditorPanes()
	editorLua(t, m, `local S=require('veloql.state');_G.test_syncs=0;local sync=S.sync_path
		S.sync_path=function(...) _G.test_syncs=_G.test_syncs+1;return sync(...) end`, nil)
	evict := func(r *requestLayout) {
		t.Helper()
		var result editorTrimResult
		plan := []map[string]interface{}{{"path": filepath.Dir(r.queryPath), "pinned": false}}
		if err := m.neovimEditor.client.Call(ed.FnTrimRequests, &result, plan, 0, int64(0)); err != nil || result.Failure != "" || len(result.Released) != 1 {
			t.Fatalf("eviction: %+v, %v; want the request released", result, err)
		}
	}
	evict(viewed)
	var syncs int
	editorLua(t, m, `return _G.test_syncs`, &syncs)
	if syncs != 0 {
		t.Fatalf("evicting a request that was only viewed made %d syncs, want none", syncs)
	}
	m.current().Active = 1
	m.syncEditorPanes()
	editorLua(t, m, `local b=vim.fn.bufnr(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'query Edited { x }'})`, nil, edited.queryPath)
	evict(edited)
	editorLua(t, m, `return _G.test_syncs`, &syncs)
	if syncs == 0 {
		t.Fatal("evicting an edited request synchronized nothing")
	}
	if got, err := os.ReadFile(edited.queryPath); err != nil || strings.TrimSpace(string(got)) != "query Edited { x }" {
		t.Fatalf("edited source %q, %v; want the edit saved", got, err)
	}
}
