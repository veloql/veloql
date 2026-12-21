package tui

import (
	"path/filepath"
	"testing"
	"time"
)

// Neovim 0.12's LSP runtime loses a buffer's detach once a language server
// attached to it has exited and the buffer is then edited: its buffer callback
// is dropped, but the buffer stays marked as attached, so a client started for
// it afterwards is never detached when the buffer is wiped. When that client's
// server exits, its cleanup touches the wiped buffer, the Lua error opens a
// hit-enter prompt, and Neovim answers no request until a key is pressed. The
// profile restarts a buffer's server (schema updates) and the host evicts
// buffers without detaching them first, so the profile detaches every client
// itself when a buffer unloads.
func TestEditorWipeDetachesALanguageServerStartedAfterARestart(t *testing.T) {
	m := editorUsabilityFixture(t)
	n := guardRaw(m)
	path := filepath.Join(t.TempDir(), "restart.graphql")
	lua := func(code string, result interface{}, args ...interface{}) {
		t.Helper()
		if err := n.ExecLua(code, result, args...); err != nil {
			t.Fatal(err)
		}
	}
	var ids []int
	lua(`local b = vim.fn.bufadd(...); vim.fn.bufload(b)
		vim.api.nvim_buf_set_lines(b, 0, -1, false, { 'query { a }' })
		return { b, vim.lsp.start({ name = 'wipe-first', cmd = { 'sh', '-c', 'sleep 0.1' }, root_dir = vim.fs.dirname(...) }, { bufnr = b, attach = true }) }`,
		&ids, path)
	if len(ids) != 2 || ids[1] == 0 {
		t.Fatalf("could not start the first language server: %v", ids)
	}
	buf, first := ids[0], ids[1]
	// The first server exits and its client is cleaned up.
	deadline := time.Now().Add(5 * time.Second)
	for gone := false; !gone; {
		lua(`return vim.lsp.get_client_by_id(...) == nil`, &gone, first)
		if !gone && time.Now().After(deadline) {
			t.Fatal("the first language server never exited")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// An edit, a second server for the same buffer, then the buffer is wiped
	// without detaching it, as eviction does.
	lua(`local b = ...
		vim.api.nvim_buf_set_lines(b, 0, -1, false, { 'query { b }' })
		vim.lsp.start({ name = 'wipe-second', cmd = { 'sh', '-c', 'sleep 0.3' }, root_dir = '/tmp' }, { bufnr = b })
		vim.v.errmsg = ''
		vim.api.nvim_buf_delete(b, { force = true })`, nil, buf)
	time.Sleep(800 * time.Millisecond) // the second server exits and its cleanup runs
	mode, err := n.Mode()
	if err != nil {
		t.Fatal(err)
	}
	if mode.Blocking {
		n.Input("<CR>")
		var errmsg string
		n.ExecLua(`return vim.v.errmsg`, &errmsg)
		t.Fatalf("Neovim is blocked in mode %q after the second server exited: %s", mode.Mode, errmsg)
	}
	var errmsg string
	lua(`return vim.v.errmsg`, &errmsg)
	if errmsg != "" {
		t.Fatalf("the second server's exit raised: %s", errmsg)
	}
}
