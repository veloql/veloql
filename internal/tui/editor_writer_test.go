package tui

import (
	"errors"
	ed "github.com/veloql/veloql/internal/editor"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
)

// Update never waits for Neovim on the key, wheel and mouse
// paths. With Neovim stalled for 400 ms in busy Lua, a burst of typed keys,
// wheel events over Response and a closing click in Query each return from
// Update at once (p99 under 1 ms), and the keys reach the document in the
// order typed once Neovim answers again.
func TestEditorUpdateDoesNotWaitForAStalledEditor(t *testing.T) {
	m := editorUsabilityFixture(t)
	query, _ := m.editorPane("query")
	response, _ := m.editorPane("response")
	m.Update(tea.MouseClickMsg{X: query.x + 2, Y: query.y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: query.x + 2, Y: query.y + 1, Button: tea.MouseLeft})
	editorLua(t, m, `local w=...;vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(w),0,-1,false,{''});vim.api.nvim_win_set_cursor(w,{1,0})`, nil, m.neovimEditor.windows["query"])
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "i" && !mode.Blocking })

	started := make(chan struct{}, 1)
	if err := guardRaw(m).RegisterHandler("veloql_test_stall", func() { started <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	stalled := make(chan error, 1)
	go func() {
		stalled <- guardRaw(m).ExecLua(`vim.rpcnotify(vim.g.veloql_channel,'veloql_test_stall');vim.uv.sleep(400)`, nil)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("Neovim never started the stall")
	}

	const text = "the quick brown fox jumps over the lazy dog"
	var msgs []tea.Msg
	for i, r := range text {
		msgs = append(msgs, guardKey(string(r)))
		if i%4 == 0 {
			button := tea.MouseWheelDown
			if i%8 == 0 {
				button = tea.MouseWheelUp
			}
			msgs = append(msgs, tea.MouseWheelMsg{X: response.x + 2, Y: response.y + 1, Button: button})
		}
	}
	// A click past the end of the first line leaves the cursor where the
	// keys left it.
	end := tea.Mouse{X: query.x + query.width - 2, Y: query.y, Button: tea.MouseLeft}
	msgs = append(msgs, tea.MouseClickMsg(end), tea.MouseReleaseMsg(end))

	durations := make([]time.Duration, 0, len(msgs))
	for _, msg := range msgs {
		begin := time.Now()
		m.Update(msg)
		durations = append(durations, time.Since(begin))
	}
	ended := false
	select {
	case err := <-stalled:
		ended = true
		if err != nil {
			t.Fatal(err)
		}
	default:
	}
	slices.Sort(durations)
	p99 := durations[(len(durations)*99)/100]
	if p99 >= time.Millisecond {
		t.Fatalf("Update p99 %s over %d messages during a 400 ms stall (slowest %s); want under 1 ms", p99, len(durations), durations[len(durations)-1])
	}
	t.Logf("Update p99 %s, slowest %s, over %d messages", p99, durations[len(durations)-1], len(durations))
	if ended {
		t.Fatal("the stall ended before the burst did, so the burst did not run against a stalled editor")
	}
	if err := <-stalled; err != nil {
		t.Fatal(err)
	}
	guardWaitLines(t, m, text)
}

// Desktop mode: Enter and the arrows are bindings that feed keys. While a
// request handed back unfinished could still run they were refused ("New
// line / accept suggestion not run: ..."). The host now sends their keys as
// ordinary keys through the writer, so they apply in order with typing.
func TestDesktopKeysApplyInOrderBehindAPendingDeferral(t *testing.T) {
	m := editorUsabilityFixture(t)
	if m.State.VimMode {
		t.Fatal("the fixture is not in desktop mode")
	}
	query, _ := m.editorPane("query")
	m.Update(tea.MouseClickMsg{X: query.x + 2, Y: query.y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: query.x + 2, Y: query.y + 1, Button: tea.MouseLeft})
	editorLua(t, m, `local w=...;vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(w),0,-1,false,{'abcd'});vim.api.nvim_win_set_cursor(w,{1,2})`, nil, m.neovimEditor.windows["query"])
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "i" && !mode.Blocking })

	// A request handed back at the deadline while Neovim is busy.
	underlyingClient(m.neovimEditor.client).SetDeadline(300 * time.Millisecond)
	started := make(chan struct{}, 1)
	if err := guardRaw(m).RegisterHandler("veloql_test_desktop_stall", func() { started <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	stalled := make(chan error, 1)
	go func() {
		stalled <- guardRaw(m).ExecLua(`vim.rpcnotify(vim.g.veloql_channel,'veloql_test_desktop_stall');vim.uv.sleep(900)`, nil)
	}()
	<-started
	var nonmodal bool
	if err := m.neovimEditor.client.Call(ed.FnNonmodal, &nonmodal); !errors.Is(err, errEditorNotAnswering) {
		t.Fatalf("the call returned %v, want it handed back at the deadline", err)
	}
	if !editorRequestsPending(m.neovimEditor.client) {
		t.Fatal("no request is pending")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m.Update(guardKey("x"))
	if err := <-stalled; err != nil {
		t.Fatal(err)
	}
	guardWaitLines(t, m, "ab", "cxd")
}
