package tui

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

const sessionCorpus = "testdata/redraw/session.json"

// TestRecordSessionCorpus regenerates the session corpus: set
// VELOQL_RECORD_REDRAW=1. It drives the shipped profile through the real host,
// so the events are exactly what the host decoder receives in use. Re-record on
// every Neovim bump and review the diff.
func TestRecordSessionCorpus(t *testing.T) {
	if os.Getenv("VELOQL_RECORD_REDRAW") == "" {
		t.Skip("set VELOQL_RECORD_REDRAW=1 to re-record the corpus")
	}
	var mu sync.Mutex
	var events []interface{}
	m := editorUsabilityFixture(t)
	p := m.neovimEditor
	client := underlyingClient(p.client)
	// Record the events as Neovim sent them, and still draw them through the
	// production decoder. Attaching the UI again, as the host does at 40x12
	// before sizing it, makes Neovim send the whole screen from the start.
	size := p.snapshotFrame()
	if err := client.Conn.RegisterHandler("redraw", func(batch ...[]interface{}) {
		mu.Lock()
		for _, e := range batch {
			events = append(events, corpusScalar(e))
		}
		mu.Unlock()
		p.redrawGeneric(batch)
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.Conn.DetachUI(); err != nil {
		t.Fatal(err)
	}
	if err := client.Conn.AttachUI(40, 12, map[string]interface{}{"rgb": true, "ext_linegrid": true, "ext_multigrid": true}); err != nil {
		t.Fatal(err)
	}
	if err := client.Conn.TryResizeUI(size.width, size.height); err != nil {
		t.Fatal(err)
	}
	barrier := make(chan struct{}, 1)
	if err := client.Conn.RegisterHandler("corpus_barrier", func() { barrier <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	mark := func(name string) {
		t.Helper()
		// A notification sent after a forced redraw arrives after every redraw
		// event that redraw produced, so the mark lands between steps.
		editorLua(t, m, `vim.cmd('redraw');vim.rpcnotify(vim.g.veloql_channel,'corpus_barrier')`, nil)
		select {
		case <-barrier:
		case <-time.After(3 * time.Second):
			t.Fatalf("no redraw barrier after %s", name)
		}
		mu.Lock()
		events = append(events, []interface{}{"MARK", name})
		mu.Unlock()
	}
	var version string
	editorLua(t, m, `local v=vim.version();return v.major..'.'..v.minor..'.'..v.patch`, &version)
	mark("nvim " + version)
	mark("panes")

	response, _ := m.editorPane("response")
	editorWheel(m, response, tea.MouseWheelDown, 3)
	mark("scroll")

	m.focusEditorPane("query")
	m.syncEditorPanes()
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return mode == "i"
	})
	mark("focus")
	m.Update(tea.KeyPressMsg{Code: 'Z', Text: "Z"})
	mark("type")
	if _, err := client.Input("界😀"); err != nil {
		t.Fatal(err)
	}
	mark("wide")
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);local ns=vim.api.nvim_create_namespace('corpus');vim.api.nvim_set_hl(0,'VeloqlCorpus',{fg=0xff0000,bg=0x0000ff,bold=true,italic=true,undercurl=true,sp=0x00ff00});vim.api.nvim_buf_set_extmark(b,ns,1,0,{end_col=3,hl_group='VeloqlCorpus'})`, nil, m.neovimEditor.windows["query"])
	mark("highlight")
	editorLua(t, m, `vim.fn.complete(1,{'alpha','beta'})`, nil)
	mark("completion")
	if _, err := client.Input("<C-e>"); err != nil {
		t.Fatal(err)
	}
	mark("dismiss")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	mark("resize")

	mu.Lock()
	defer mu.Unlock()
	data, err := json.MarshalIndent(events, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionCorpus, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
