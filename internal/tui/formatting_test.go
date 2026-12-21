package tui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/veloql/veloql/internal/gql"
)

// Fake formatters for real-Neovim tests, by key. editorUsabilityFixture
// installs the one its formatter argument names (gql.Format in the product).
// Each key also gets its own shared Neovim (sharedNeovimFor).
var testFormatters sync.Map

const (
	// failingFormatter, the fixtures' default, leaves every document as it
	// is and reports a failure.
	failingFormatter = "fails"
	// identityFormatter succeeds without changing anything.
	identityFormatter = ""
)

func testFormatter(key string) *formatFunc {
	if f, ok := testFormatters.Load(key); ok {
		format := f.(formatFunc)
		return &format
	}
	format := formatFunc(func(_, text string) (string, error) { return text, gql.ErrUnchanged })
	if key == identityFormatter {
		format = func(_, text string) (string, error) { return text, nil }
	}
	return &format
}

var delayedFormatters struct {
	sync.Mutex
	n int
}

// delayedFormatter registers a formatter that waits delay, then returns
// output, or fails (leaving the text as it was) when ok is false.
func delayedFormatter(t *testing.T, delay time.Duration, output string, ok bool) string {
	t.Helper()
	requireRealEditor(t) // only real-editor tests use a formatter
	delayedFormatters.Lock()
	delayedFormatters.n++
	key := "delayed-" + strings.ReplaceAll(t.Name(), "/", "-") + "-" + string(rune('a'+delayedFormatters.n%26)) + time.Now().Format("150405.000000000")
	delayedFormatters.Unlock()
	testFormatters.Store(key, formatFunc(func(_, text string) (string, error) {
		time.Sleep(delay)
		if !ok {
			return text, gql.ErrUnchanged
		}
		return output, nil
	}))
	return key
}

func waitComposerFormatting(t *testing.T, m *Model) {
	t.Helper()
	editorWait(t, m, func() bool {
		select {
		case ready := <-m.neovimEditor.composerReady:
			m.updateNeovimEditor(ready)
		default:
		}
		return len(m.neovimEditor.composerCallbacks) == 0
	})
}
func formatterDocuments(t *testing.T, m *Model, query string) (string, string) {
	t.Helper()
	q := m.request().queryPath
	v := filepath.Join(filepath.Dir(q), "variables.json")
	editorLua(t, m, `local q,v,text=...;for _,item in ipairs({{q,text},{v,'{}'}}) do local b=vim.fn.bufadd(item[1]);vim.fn.bufload(b);vim.b[b].veloql_document=true;vim.api.nvim_buf_set_lines(b,0,-1,false,vim.split(item[2],'\n',{plain=true}));_G.veloql_save_buffer(b) end`, nil, q, v, query)
	return q, v
}
func waitNativeComposer(t *testing.T, m *Model, id int, authorize bool) string {
	t.Helper()
	editorWait(t, m, func() bool {
		select {
		case ready := <-m.neovimEditor.composerReady:
			if int(ready) != id {
				t.Fatalf("unexpected completion %d", ready)
			}
			return true
		default:
			return false
		}
	})
	var failure string
	editorLua(t, m, `return _G.veloql_composer_commit(...)`, &failure, id, authorize)
	return failure
}

func TestAsyncFormattingResponsivenessAndStaleRevision(t *testing.T) {
	m := editorUsabilityFixture(t, delayedFormatter(t, 400*time.Millisecond, "query Formatted { __typename }", true))
	q, _ := formatterDocuments(t, m, "query Original{__typename}")
	start := time.Now()
	editorLua(t, m, `_G.veloql_format(...)`, nil, q)
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("format RPC blocked: %s", elapsed)
	}
	// Cursor and input operations return while the formatter is still running.
	editorLua(t, m, `local b=vim.fn.bufnr(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'query Typed { __typename }'});_G.veloql_save_buffer(b)`, nil, q)
	editorWait(t, m, func() bool { return time.Since(start) > 550*time.Millisecond })
	docs, err := m.readComposerDocuments()
	if err != nil || docs.Query != "query Typed { __typename }" {
		t.Fatalf("stale formatting overwrote typing: %+v %v", docs, err)
	}
	data, err := os.ReadFile(q)
	if err != nil || !strings.Contains(string(data), "query Typed") {
		t.Fatal("typing not autosaved", err)
	}
}

func TestAsyncFormattingCapturesRevisionAfterSourceSave(t *testing.T) {
	const expected = "query Formatted { __typename }"
	m := editorUsabilityFixture(t, delayedFormatter(t, 400*time.Millisecond, expected, true))
	m.focusEditorPane("query")
	path := m.request().queryPath
	const original = "query Original{__typename}"
	// This is one editing command: its ordinary queued autosave has not run
	// when Format is invoked. Format must save first, then capture its revision.
	editorLua(t, m, `local path,text=...;local b=vim.fn.bufnr(path);vim.api.nvim_buf_set_lines(b,0,-1,false,{text});_G.veloql_format(path)`, nil, path, original)
	data, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(data)) != original {
		t.Fatal("Format did not save typed source before optional work", string(data), err)
	}
	editorWait(t, m, func() bool {
		var text string
		editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, path)
		return text == expected
	})
}

func TestAsyncFormattingFailureVisibleWithUnacceptedCompletion(t *testing.T) {
	m := editorUsabilityFixture(t, delayedFormatter(t, 400*time.Millisecond, "", false))
	m.focusEditorPane("query")
	const original = "query Example { __typename }"
	path, _ := formatterDocuments(t, m, original)
	editorLua(t, m, `local path=...;vim.api.nvim_win_set_cursor(0,{1,8});_G.veloql_format(path);vim.fn.complete(7,{'ExampleCandidate'})`, nil, path)
	var popup bool
	editorLua(t, m, `return vim.fn.pumvisible()==1`, &popup)
	if !popup {
		t.Fatal("fixture did not show an unaccepted completion")
	}
	var failure string
	editorWait(t, m, func() bool {
		select {
		case failure = <-m.neovimEditor.failures:
			return strings.Contains(failure, "Formatting")
		default:
			return false
		}
	})
	m.updateNeovimEditor(editorError(failure))
	if !strings.Contains(m.status, "Formatting") {
		t.Fatal("formatter error did not reach the host status", m.status)
	}
	var text string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, path)
	editorLua(t, m, `return vim.fn.pumvisible()==1`, &popup)
	if text != original || !popup {
		t.Fatal("reporting formatter failure accepted/dismissed a completion or changed source", text, popup)
	}
}

// The two editing modes are two tests, so make integration can run them on
// different shards (each is the longest test of a shard).
func TestAsyncComposerFinalOnlyUndoAndGuards(t *testing.T) {
	asyncComposerFinalOnlyUndoAndGuards(t, false)
}
func TestAsyncComposerFinalOnlyUndoAndGuardsVim(t *testing.T) {
	asyncComposerFinalOnlyUndoAndGuards(t, true)
}

func asyncComposerFinalOnlyUndoAndGuards(t *testing.T, modal bool) {
	const expected = "query Final {\n  __typename\n}"
	m := editorUsabilityFixture(t, delayedFormatter(t, 100*time.Millisecond, expected, true))
	original := "query Original{__typename}"
	q, v := formatterDocuments(t, m, original)
	editorLua(t, m, `local modal,wins=...;_G.veloql_set_vim_mode(modal);_G.veloql_focus_pane(wins.response);_G.format_frames={};_G.format_publish=_G.veloql_publish;_G.veloql_publish=function() table.insert(_G.format_frames,table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(wins and vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(wins.query))),0,-1,false),'\n')) end`, nil, modal, m.neovimEditor.windows)
	var id int
	start := time.Now()
	editorLua(t, m, `return _G.veloql_composer_apply(...)`, &id, q, v, original, "{}", "query Generated{__typename}", `{"id":null}`)
	if id == 0 || time.Since(start) > 150*time.Millisecond {
		t.Fatal("Composer did not prepare promptly")
	}
	docs, _ := m.readComposerDocuments()
	if docs.Query != original || docs.Variables != "{}" {
		t.Fatal("intermediate text displayed", docs)
	}
	var second int
	editorLua(t, m, `return _G.veloql_composer_apply(...)`, &second, q, v, original, "{}", "query Other{__typename}", "{}")
	if second != 0 {
		t.Fatal("queued a second inclusion edit")
	}
	if failure := waitNativeComposer(t, m, id, true); failure != "" {
		t.Fatal(failure)
	}
	docs, _ = m.readComposerDocuments()
	if docs.Query != expected || docs.Variables != `{"id":null}` {
		var nativeFailure string
		select {
		case nativeFailure = <-m.neovimEditor.failures:
		default:
		}
		t.Fatalf("final pair missing: %+v; native error=%q", docs, nativeFailure)
	}
	var frames []string
	editorLua(t, m, `_G.veloql_publish=_G.format_publish;return _G.format_frames`, &frames)
	for _, frame := range frames {
		if frame != expected && frame != original {
			t.Fatal("published intermediate", frame)
		}
	}
	var win int
	editorLua(t, m, `return vim.api.nvim_get_current_win()`, &win)
	if win != m.neovimEditor.windows["response"] {
		t.Fatal("stole focus")
	}
	for _, item := range []struct{ path, before, after string }{{q, original, expected}, {v, "{}", `{"id":null}`}} {
		var text string
		editorLua(t, m, `vim.api.nvim_buf_call(vim.fn.bufnr(...),function() vim.cmd('undo') end);return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, item.path)
		if text != item.before {
			t.Fatalf("undo: %q != %q", text, item.before)
		}
		editorLua(t, m, `vim.api.nvim_buf_call(vim.fn.bufnr(...),function() vim.cmd('redo') end);return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, item.path)
		if text != item.after {
			t.Fatal("redo lost final text", text)
		}
	}
	// Changedtick invalidates even edit+undo back to the identical source.
	editorLua(t, m, `return _G.veloql_composer_apply(...)`, &id, q, v, expected, `{"id":null}`, "query Generated{__typename}", "{}")
	editorLua(t, m, `local b=vim.fn.bufnr(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{"new":true}'});vim.api.nvim_buf_call(b,function() vim.cmd('undo') end)`, nil, v)
	if failure := waitNativeComposer(t, m, id, true); failure != "Query changed; try again" {
		t.Fatal("stale pair applied", failure)
	}
	docs, _ = m.readComposerDocuments()
	if docs.Query != expected || docs.Variables != `{"id":null}` {
		t.Fatal("guard changed documents", docs)
	}
}

func TestAsyncComposerRollsBackPartialMutation(t *testing.T) {
	m := editorUsabilityFixture(t, identityFormatter)
	q, v := formatterDocuments(t, m, "query Original{__typename}")
	var id int
	editorLua(t, m, `return _G.veloql_composer_apply(...)`, &id, q, v, "query Original{__typename}", "{}", "query Final{__typename}", `{"id":null}`)
	editorLua(t, m, `local v=...;local original=vim.api.nvim_buf_set_text;_G.restore_set_text=original;vim.api.nvim_buf_set_text=function(b,...) if b==vim.fn.bufnr(v) then error('injected Variables failure') end;return original(b,...) end`, nil, v)
	failure := waitNativeComposer(t, m, id, true)
	editorLua(t, m, `vim.api.nvim_buf_set_text=_G.restore_set_text`, nil)
	if !strings.Contains(failure, "injected Variables failure") {
		t.Fatal(failure)
	}
	docs, _ := m.readComposerDocuments()
	if docs.Query != "query Original{__typename}" || docs.Variables != "{}" {
		t.Fatal("partial mutation published", docs)
	}
}

func TestAsyncComposerFormatterFailurePreservesGeneratedText(t *testing.T) {
	// A failure, and a formatter slower than the 2 s deadline.
	for _, delay := range []time.Duration{0, 3 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			m := editorUsabilityFixture(t, delayedFormatter(t, delay, "", false))
			q, v := formatterDocuments(t, m, "query Original{__typename}")
			var id int
			editorLua(t, m, `return _G.veloql_composer_apply(...)`, &id, q, v, "query Original{__typename}", "{}", "query Incomplete {", "{}")
			if failure := waitNativeComposer(t, m, id, true); failure != "" {
				t.Fatal(failure)
			}
			docs, err := m.readComposerDocuments()
			if err != nil || docs.Query != "query Incomplete {" {
				t.Fatal("formatter failure discarded source", docs, err)
			}
		})
	}
}

func TestAsyncFormattingCloseDoesNotApplyToReopenedBuffer(t *testing.T) {
	m := editorUsabilityFixture(t, delayedFormatter(t, 400*time.Millisecond, "query Stale { __typename }", true))
	q, _ := formatterDocuments(t, m, "query Original{__typename}")
	editorLua(t, m, `_G.veloql_format(...)`, nil, q)
	m.removeTarget(contextMenu{kind: tabs, index: 0, workspace: 0})
	m.syncEditorPanes()
	var text string
	editorLua(t, m, `local b=vim.fn.bufadd(...);vim.fn.bufload(b);return table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')`, &text, q)
	start := time.Now()
	editorWait(t, m, func() bool { return time.Since(start) > 550*time.Millisecond })
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, q)
	if text != "query Original{__typename}" {
		t.Fatal("old incarnation formatted reopened buffer", text)
	}
}

// A late completion popup that opens after a blur must not make a running
// Format's result vanish. Neovim stays in Insert when the host leaves the
// pane, so a slow LSP reply can open a popup after the blur. The test forces
// that popup while the formatter is still running.
func TestFormatSurvivesBlurWithLatePopup(t *testing.T) {
	const expected = "query Formatted { __typename }"
	m := editorUsabilityFixture(t, delayedFormatter(t, 400*time.Millisecond, expected, true))
	m.focusEditorPane("query")
	path, _ := formatterDocuments(t, m, "query Original{__typename}")
	editorLua(t, m, `local b=vim.fn.bufnr(...);vim.api.nvim_set_current_buf(b);vim.api.nvim_win_set_cursor(0,{1,8});vim.cmd('startinsert')`, nil, path)
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return mode == "i"
	})
	editorLua(t, m, `_G.veloql_format(...)`, nil, path) // the Format command
	m.Update(tea.BlurMsg{})
	// The late reply: open a popup now, as the LSP completion callback would.
	editorLua(t, m, `pcall(vim.fn.complete,7,{'ExampleCandidate'})`, nil)
	editorWait(t, m, func() bool {
		var text string
		editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, path)
		return text == expected
	})
	var popup bool
	editorLua(t, m, `return vim.fn.pumvisible()==1`, &popup)
	if popup {
		t.Fatal("a completion popup is still open after blur")
	}
}
