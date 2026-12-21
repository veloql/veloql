package tui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditorAutosaveDefersUndoFileUntilCheckpoint(t *testing.T) {
	m := editorUsabilityFixture(t)
	var undoPath string
	editorLua(t, m, `
 local w,other=...
 local b=vim.api.nvim_win_get_buf(w);vim.b[b].veloql_document=true
 vim.bo[b].undolevels=37
 vim.api.nvim_set_current_win(other)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query A { __typename }'})
 _G.veloql_save_buffer(b)
 local ok,err=_G.veloql_checkpoint_buffer(b);assert(ok,err)
 return vim.fn.undofile(vim.api.nvim_buf_get_name(b))
 `, &undoPath, m.neovimEditor.windows["query"], m.neovimEditor.windows["variables"])
	checkpoint, err := os.ReadFile(undoPath)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Automatic, Global bool
		LocalLimit        int
		GlobalLimit       int
		Focus             int
		First, Second     int
	}
	editorLua(t, m, `
 local b=vim.api.nvim_win_get_buf(...)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query B {'});_G.veloql_save_buffer(b)
 local first=vim.api.nvim_buf_call(b,function() return vim.fn.undotree().seq_cur end)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query C {'});_G.veloql_save_buffer(b)
 return {Automatic=vim.bo[b].undofile,Global=vim.go.undofile,LocalLimit=vim.bo[b].undolevels,
 GlobalLimit=vim.go.undolevels,Focus=vim.api.nvim_get_current_win(),First=first,
 Second=vim.api.nvim_buf_call(b,function() return vim.fn.undotree().seq_cur end)}
 `, &state, m.neovimEditor.windows["query"])
	text, err := os.ReadFile(m.request().queryPath)
	if err != nil || string(text) != "query C {\n" {
		t.Fatalf("incomplete source did not autosave before blur: %q, %v", text, err)
	}
	latest, err := os.ReadFile(undoPath)
	if err != nil || !bytes.Equal(latest, checkpoint) {
		t.Fatal("ordinary edits rewrote checkpointed undo", err)
	}
	if state.Automatic || !state.Global || state.LocalLimit != 37 || state.GlobalLimit != 1000 || state.Second != state.First+1 || state.Focus != m.neovimEditor.windows["variables"] {
		t.Fatalf("autosave changed native undo boundaries, limits, loading or focus: %+v", state)
	}
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);local ok,err=_G.veloql_checkpoint_buffer(b);assert(ok,err)`, nil, m.neovimEditor.windows["query"])
	latest, err = os.ReadFile(undoPath)
	if err != nil || bytes.Equal(latest, checkpoint) {
		t.Fatal("explicit checkpoint did not persist the new history", err)
	}
}

func TestEditorUndoRecoveryRequiresMatchingCheckpoint(t *testing.T) {
	m := editorUsabilityFixture(t)
	var result struct {
		Source                string
		UncheckpointedEntries int
		CheckpointedEntries   int
		Undo, Redo            string
	}
	editorLua(t, m, `
 local w=...;vim.cmd('stopinsert');vim.api.nvim_set_current_win(w)
 local b=vim.api.nvim_win_get_buf(w);local path=vim.api.nvim_buf_get_name(b)
 vim.b[b].veloql_document=true
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query A { __typename }'})
 _G.veloql_save_buffer(b);assert(_G.veloql_checkpoint_buffer(b))
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query B { __typename }'})
 _G.veloql_save_buffer(b)
 -- Discard memory without a lifecycle checkpoint, then load the actual
 -- source/older-undo pair. This models lost memory, not a power failure.
 vim.api.nvim_buf_delete(b,{force=true})
 local fresh=vim.fn.bufadd(path);vim.fn.bufload(fresh);vim.api.nvim_set_current_buf(fresh)
 local out={Source=vim.api.nvim_get_current_line(),UncheckpointedEntries=#vim.fn.undotree().entries}
 vim.b[fresh].veloql_document=true
 vim.api.nvim_buf_set_lines(fresh,0,-1,false,{'query C { __typename }'})
 _G.veloql_save_buffer(fresh);assert(_G.veloql_checkpoint_buffer(fresh))
 vim.api.nvim_buf_delete(fresh,{force=true})
 local restored=vim.fn.bufadd(path);vim.fn.bufload(restored);vim.api.nvim_set_current_buf(restored)
 out.CheckpointedEntries=#vim.fn.undotree().entries
 vim.cmd('silent undo');out.Undo=vim.api.nvim_get_current_line()
 vim.cmd('silent redo');out.Redo=vim.api.nvim_get_current_line()
 return out
 `, &result, m.neovimEditor.windows["query"])
	if result.Source != "query B { __typename }" || result.UncheckpointedEntries != 0 {
		t.Fatalf("unexpected recovery from a stale undo checkpoint: %+v", result)
	}
	if result.CheckpointedEntries == 0 || result.Undo != "query B { __typename }" || result.Redo != "query C { __typename }" {
		t.Fatalf("checkpointed native Undo/Redo did not reload: %+v", result)
	}
}

// Observe real libuv synchronization and descriptor cleanup. The injected
// failure stays inside an isolated native editor; successful calls use libuv,
// including the flush: the shared test Neovim stubs fs_fsync and keeps the
// real one in _G.__veloql_test_real_fsync, which the probe wraps instead.
func installEditorCheckpointProbe(t *testing.T, m *Model) {
	t.Helper()
	editorLua(t, m, `
 local open,close,sync=vim.uv.fs_open,vim.uv.fs_close,_G.__veloql_test_real_fsync or vim.uv.fs_fsync
 local files={};_G.checkpoint_open=files;_G.checkpoint_synced={}
 vim.uv.fs_open=function(path,flags,mode,...)
  if path==vim.g.checkpoint_fail and vim.g.checkpoint_stage=='open' then return nil,'injected checkpoint failure' end
  local fd,err=open(path,flags,mode,...)
  if type(fd)=='number' then files[fd]=path end
  return fd,err
 end
 vim.uv.fs_close=function(fd,...)
  local path=files[fd]
  local ok,err=close(fd,...);if ok then files[fd]=nil end
  if ok and path==vim.g.checkpoint_fail and vim.g.checkpoint_stage=='close' then return nil,'injected checkpoint failure' end
  return ok,err
 end
 vim.uv.fs_fsync=function(fd,...)
  local path=files[fd]
  if path then
   _G.checkpoint_synced[path]=(_G.checkpoint_synced[path] or 0)+1
   if path==vim.g.checkpoint_fail and vim.g.checkpoint_stage=='sync' then return nil,'injected checkpoint failure' end
  end
  return sync(fd,...)
 end
 `, nil)
}

func TestEditorCheckpointFailureKeepsOwnerAndRetries(t *testing.T) {
	for _, stage := range []string{"open", "sync", "close"} {
		for _, directory := range []bool{false, true} {
			name := stage + "/file"
			if directory {
				name = stage + "/directory"
			}
			t.Run(name, func(t *testing.T) { checkEditorCheckpointRetry(t, stage, directory) })
		}
	}
}

func checkEditorCheckpointRetry(t *testing.T, stage string, directory bool) {
	t.Helper()
	m := editorUsabilityFixture(t)
	owner := m.request()
	installEditorCheckpointProbe(t, m)
	editorLua(t, m, `local w,stage,directory=...;local path=vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(w));vim.g.checkpoint_fail=directory and vim.fs.dirname(path) or path;vim.g.checkpoint_stage=stage`, nil, m.neovimEditor.windows["query"], stage, directory)
	m.removeTarget(contextMenu{kind: tabs, workspace: 0, index: 0})
	if len(m.current().Tabs) != 2 || owner.disposed || owner.closing || !strings.Contains(m.status, "injected checkpoint failure") {
		t.Fatalf("checkpoint failure released its owner: disposed=%v status=%s", owner.disposed, m.status)
	}
	var open int
	editorLua(t, m, `return vim.tbl_count(_G.checkpoint_open)`, &open)
	if open != 0 {
		t.Fatal("failed synchronization leaked descriptors", open)
	}
	editorLua(t, m, `vim.g.checkpoint_fail=nil`, nil)
	m.removeTarget(contextMenu{kind: tabs, workspace: 0, index: 0})
	if !owner.disposed || len(m.current().Tabs) != 1 {
		t.Fatal("checkpoint retry did not release the saved owner", m.status)
	}
}

func TestEditorNativeWriteCheckpointsBufferedAutosave(t *testing.T) {
	m := editorUsabilityFixture(t)
	installEditorCheckpointProbe(t, m)
	var result struct {
		Buffered, Checkpoint bool
		Open                 int
	}
	editorLua(t, m, `
 local b=vim.api.nvim_win_get_buf(...)
 vim.api.nvim_buf_set_lines(b,0,-1,false,{'query Saved { __typename }'})
 _G.veloql_save_buffer(b)
 local buffered=vim.tbl_count(_G.checkpoint_synced)==0 and not vim.bo[b].modified
 vim.api.nvim_buf_call(b,function() vim.cmd('silent write') end)
 return {Buffered=buffered,Checkpoint=(_G.checkpoint_synced[vim.api.nvim_buf_get_name(b)] or 0)>0,
 Open=vim.tbl_count(_G.checkpoint_open)}
 `, &result, m.neovimEditor.windows["query"])
	if !result.Buffered || !result.Checkpoint || result.Open != 0 {
		t.Fatalf("native :write did not checkpoint buffered source: %+v", result)
	}
}

func TestEditorSaveRecreatesMissingSourceAndMetadata(t *testing.T) {
	m := editorUsabilityFixture(t)
	path := filepath.Join(t.TempDir(), "session.json")
	if err := m.EnableSessionPersistence(path); err != nil {
		t.Fatal(err)
	}
	if err := m.FlushSession(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, m.request().queryPath} {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.executeEditorBinding(editorCommand{ID: "save"}); err != nil {
		t.Fatal("Save did not recreate current source/metadata", err)
	}
	for _, name := range []string{path, m.request().queryPath} {
		if _, err := os.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEditorExplicitSaveCheckpointsWithoutCancellingRequest(t *testing.T) {
	m := editorUsabilityFixture(t)
	installEditorCheckpointProbe(t, m)
	if err := m.EnableSessionPersistence(filepath.Join(t.TempDir(), "session.json")); err != nil {
		t.Fatal(err)
	}
	r := m.request()
	cancelled := false
	r.responsePending = true
	r.responseCancel = func() { cancelled = true }
	failure := errors.New("metadata checkpoint failure")
	syncs := 0
	realSync := m.sessionWriter.sync
	m.sessionWriter.sync = func() error {
		syncs++
		if syncs == 1 {
			return failure
		}
		return realSync()
	}
	if _, err := m.executeEditorBinding(editorCommand{ID: "save"}); !errors.Is(err, failure) {
		t.Fatal("Save did not report the metadata checkpoint failure", err)
	}
	if _, err := m.executeEditorBinding(editorCommand{ID: "save"}); err != nil {
		t.Fatal("Save retry failed", err)
	}
	if cancelled || !r.responsePending || syncs != 2 {
		t.Fatal("Save cancelled request work or skipped checkpoint retry")
	}
	var result struct {
		Open                         int
		Source, Undo, Views          bool
		SourceDir, UndoDir, ViewsDir bool
	}
	editorLua(t, m, `
 local path=vim.api.nvim_buf_get_name(vim.fn.bufnr(...))
 local undo=vim.fn.undofile(path)
 local views=vim.env.VELOQL_EDITOR_ROOT..'/editor-views.json'
 return {Open=vim.tbl_count(_G.checkpoint_open),Source=(_G.checkpoint_synced[path] or 0)>0,
 Undo=(_G.checkpoint_synced[undo] or 0)>0,Views=(_G.checkpoint_synced[views] or 0)>0,
 SourceDir=(_G.checkpoint_synced[vim.fs.dirname(path)] or 0)>0,
 UndoDir=(_G.checkpoint_synced[vim.fs.dirname(undo)] or 0)>0,
 ViewsDir=(_G.checkpoint_synced[vim.fs.dirname(views)] or 0)>0}
 `, &result, r.queryPath)
	if result.Open != 0 || !result.Source || !result.Undo || !result.Views || !result.SourceDir || !result.UndoDir || !result.ViewsDir {
		t.Fatalf("incomplete durable checkpoint: %+v", result)
	}
}

// The probe wraps the real libuv flush, also on the shared test Neovim,
// whose own fs_fsync skips the physical flush: a flush of a closed descriptor
// fails (EBADF) instead of reporting success.
func TestEditorCheckpointProbeObservesTheRealFlush(t *testing.T) {
	m := editorUsabilityFixture(t)
	installEditorCheckpointProbe(t, m)
	var flushed bool
	editorLua(t, m, `return vim.uv.fs_fsync(987654) == true`, &flushed)
	if flushed {
		t.Fatal("the checkpoint probe wraps the stubbed flush, not libuv's: a closed descriptor reported success")
	}
}
