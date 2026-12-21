package tui

import (
	"errors"
	ed "github.com/veloql/veloql/internal/editor"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
)

// These tests hold a half-typed Vim command in Neovim while the host makes a
// synchronous call, then finish the command. The host must not end, alter or
// add to what the user typed. They read Neovim through the raw connection, so
// no host guard takes part in the reading.

func guardRaw(m *Model) *nvimConn { return underlyingClient(m.neovimEditor.client).Conn }

// guardVimQuery is the usability fixture in Vim Normal mode in Query, holding
// lines, with the cursor at the start of the first.
func guardVimQuery(t *testing.T, lines ...string) *Model {
	t.Helper()
	m := editorUsabilityFixture(t)
	m.focusEditorPane("query")
	editorLua(t, m, `_G.veloql_set_vim_mode(true)`, nil)
	m.State.VimMode = true
	m.syncEditorPanes()
	editorLua(t, m, `local w,lines=...;_G.veloql_focus_pane(w);vim.cmd('stopinsert');vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(w),0,-1,false,lines);vim.api.nvim_win_set_cursor(w,{1,0})`, nil, m.neovimEditor.windows["query"], lines)
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "n" && !mode.Blocking })
	return m
}

func guardWaitMode(t *testing.T, m *Model, want func(nvim.Mode) bool) nvim.Mode {
	t.Helper()
	drainEditorWriter(t, m)
	var mode *nvim.Mode
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var err error
		if mode, err = guardRaw(m).Mode(); err == nil && want(*mode) {
			return *mode
		}
	}
	t.Fatalf("Neovim mode never reached the expected state; last %+v", mode)
	return nvim.Mode{}
}

func guardQueryLines(t *testing.T, m *Model) []string {
	t.Helper()
	var lines []string
	if err := guardRaw(m).ExecLua(`return vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false)`, &lines, m.neovimEditor.windows["query"]); err != nil {
		t.Fatal(err)
	}
	return lines
}

// guardWaitLines waits for the Query document to read want, then reports what
// it holds if it never does.
func guardWaitLines(t *testing.T, m *Model, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		guardWaitMode(t, m, func(mode nvim.Mode) bool { return !mode.Blocking })
		if got = guardQueryLines(t, m); strings.Join(got, "\n") == strings.Join(want, "\n") {
			return
		}
	}
	t.Fatalf("Query holds %q, want %q", got, want)
}

// boundedUpdate runs one Update and fails if the host is held longer than the
// guard's first probe allows.
func boundedUpdate(t *testing.T, m *Model, msg tea.Msg) {
	t.Helper()
	started := time.Now()
	m.Update(msg)
	if elapsed := time.Since(started); elapsed > editorCallDeadline {
		t.Fatalf("Update(%T) held the host for %s", msg, elapsed)
	}
}

func guardKey(text string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: []rune(text)[0], Text: text}
}

// Vim: 3, the terminal loses and regains focus, x. Vim deletes three characters.
func TestEditorCountSurvivesBlurAndRefocus(t *testing.T) {
	m := guardVimQuery(t, "hello world", "second line")
	m.Update(guardKey("3"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	boundedUpdate(t, m, tea.BlurMsg{})
	boundedUpdate(t, m, tea.FocusMsg{})
	m.Update(guardKey("x"))
	guardWaitLines(t, m, "lo world", "second line")
}

// Vim: g, a response is committed, J. gJ joins without inserting a space.
func TestEditorGPrefixSurvivesACommittedResponse(t *testing.T) {
	m := guardVimQuery(t, "hello", "world")
	r := m.request()
	r.responseGeneration = 1
	r.responsePending = true
	commit := m.receiveEditorResponse(stagedEditorResponse(t, r, "200 OK", "{\"data\":\"new\"}"))
	if commit == nil {
		t.Fatal("response not authorized:", m.status)
	}
	committed := commit().(editorHTTPCommitted)
	if committed.err != nil {
		t.Fatal(committed.err)
	}
	m.Update(guardKey("g"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	boundedUpdate(t, m, committed)
	m.Update(guardKey("J"))
	guardWaitLines(t, m, "helloworld")
}

// Vim Insert: Ctrl-V, then the terminal loses focus. The document gains no
// Escape byte, and the next typed character is inserted literally.
func TestEditorLiteralInsertSurvivesBlur(t *testing.T) {
	m := guardVimQuery(t, "ab")
	m.Update(guardKey("A"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "i" })
	m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	// Neovim answers no request while Ctrl-V waits, so the document is read
	// after the next key: an Escape the host sent would sit before the Tab.
	boundedUpdate(t, m, tea.BlurMsg{})
	boundedUpdate(t, m, tea.FocusMsg{})
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	guardWaitLines(t, m, "ab\t")
	// The blur's format-and-save ran after the Tab: the saved file has no
	// Escape byte either.
	guardWaitSettled(t, m)
	data, err := os.ReadFile(m.request().queryPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(string(data), 0x1b) || !strings.HasPrefix(string(data), "ab\t") {
		t.Fatalf("the saved document is %q, want the literal Tab and no Escape", data)
	}
}

// waitHandedBack waits for the writer to find a posted call (a wheel, a
// paste, a focus change) blocked behind a pending command: it decides that a
// grace after sending it, not on the caller's goroutine.
func waitHandedBack(t *testing.T, m *Model, what string) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); !editorRequestsPending(m.neovimEditor.client); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s was not handed back behind the pending command; status %q", what, m.status)
		}
	}
}

// guardWaitSettled waits until no request handed back unfinished is pending.
func guardWaitSettled(t *testing.T, m *Model) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if pending, ok := m.neovimEditor.client.(interface{ RequestsPending() bool }); !ok || !pending.RequestsPending() {
			drainEditorWriter(t, m)
			return
		}
	}
	t.Fatal("deferred editor requests never ran")
}

// Vim: g, the terminal is resized, J. The resize's pane batch must not hold
// Update behind the pending g, and gJ still joins without a space.
func TestEditorResizeWithAPendingGPrefix(t *testing.T) {
	m := guardVimQuery(t, "hello", "world")
	m.Update(guardKey("g"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	done := make(chan struct{})
	started := time.Now()
	go func() { m.Update(tea.WindowSizeMsg{Width: 150, Height: 44}); close(done) }()
	select {
	case <-done:
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("the resize held Update for %s behind a pending g", elapsed)
		}
	case <-time.After(5 * time.Second):
		guardRaw(m).Input("J") // let the stuck batch run so the test can finish
		<-done
		t.Fatalf("the resize held Update for %s behind a pending g", time.Since(started))
	}
	m.Update(guardKey("J"))
	guardWaitLines(t, m, "helloworld")
	// The resize is not lost: once the command has run, the panes follow it.
	guardWaitSettled(t, m)
	m.syncEditorPanes()
	if p := m.neovimEditor; p.width != 150 || p.height != 44 {
		t.Fatalf("the editor UI is %dx%d after the resize, want 150x44", p.width, p.height)
	}
}

// A batch is a request like any other: behind a pending command it is handed
// back unfinished, and its results reach the caller only if it finished.
func TestEditorBatchIsDeferredBehindAPendingCommand(t *testing.T) {
	n := guardNeovim(t)
	c := newNvimClient(n)
	if err := n.ExecLua(`vim.api.nvim_buf_set_lines(0,0,-1,false,{'hello','world'})`, nil); err != nil {
		t.Fatal(err)
	}
	n.Input("g")
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if mode, err := n.Mode(); err == nil && mode.Blocking {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Neovim never waited for the rest of g")
		}
	}
	answer := 7
	b := c.NewBatch()
	b.(*ed.Batch).ExecLua("return 1", &answer)
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- b.Execute() }()
	select {
	case err := <-done:
		if err == nil || time.Since(started) > time.Second {
			t.Fatalf("err=%v after %s, want the batch handed back at once", err, time.Since(started))
		}
	case <-time.After(5 * time.Second):
		n.Input("J")
		<-done
		t.Fatalf("the batch held its caller for %s behind a pending g", time.Since(started))
	}
	n.Input("J")
	for deadline := time.Now().Add(3 * time.Second); c.RequestsPending(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the deferred batch never ran")
		}
	}
	if answer != 7 {
		t.Fatalf("an abandoned batch wrote %d into the caller's variable", answer)
	}
	var lines []string
	err := n.ExecLua(`return vim.api.nvim_buf_get_lines(0,0,-1,false)`, &lines)
	if err != nil || len(lines) != 1 || lines[0] != "helloworld" {
		t.Fatalf("buffer %q (%v), want gJ's helloworld", lines, err)
	}
}

// F7 while Neovim answers nothing: the toggle is handed back unfinished, but
// it runs once Neovim recovers. The host must then agree with Neovim.
func TestEditorVimToggleAgreesAfterAnUnansweredRequest(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("query")
	m.syncEditorPanes()
	if m.State.VimMode {
		t.Fatal("the fixture starts in Vim mode")
	}
	underlyingClient(m.neovimEditor.client).SetDeadline(300 * time.Millisecond)
	release := holdEditor(t, guardRaw(m))
	boundedUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyF7})
	release()
	guardWaitSettled(t, m)
	m.Update(editorSettled{})
	var nonmodal bool
	if err := guardRaw(m).ExecLua(`return vim.g.veloql_nonmodal==true`, &nonmodal); err != nil {
		t.Fatal(err)
	}
	if nonmodal {
		t.Fatal("the abandoned toggle never ran in Neovim")
	}
	if !m.State.VimMode {
		t.Fatalf("the host says Vim mode %t but Neovim says nonmodal %t", m.State.VimMode, nonmodal)
	}
}

// A response committed while a command is pending cannot be loaded at once;
// once the command has run, the resync shows it.
func TestEditorResponseCommittedDuringACommandShowsAfterResync(t *testing.T) {
	m := guardVimQuery(t, "hello", "world")
	r := m.request()
	r.responseGeneration = 1
	r.responsePending = true
	commit := m.receiveEditorResponse(stagedEditorResponse(t, r, "200 OK", "{\"data\":\"new\"}"))
	if commit == nil {
		t.Fatal("response not authorized:", m.status)
	}
	committed := commit().(editorHTTPCommitted)
	if committed.err != nil {
		t.Fatal(committed.err)
	}
	m.Update(guardKey("g"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	boundedUpdate(t, m, committed)
	m.Update(guardKey("J"))
	guardWaitLines(t, m, "helloworld")
	guardWaitSettled(t, m)
	m.Update(editorSettled{})
	if r.responsePhase != attemptSucceeded || r.responseSnapshot == nil || r.responseSnapshot.ID != committed.snapshot.ID || r.responseLoadErr != "" {
		t.Fatalf("after the resync the response is phase %v, load error %q, status %q", r.responsePhase, r.responseLoadErr, m.status)
	}
	var text string
	if err := guardRaw(m).ExecLua(`return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false),'\n')`, &text, m.neovimEditor.windows["response"]); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, `"new"`) {
		t.Fatalf("the response pane shows %q, want the committed response", text)
	}
}

// Vim Insert: text with no autosave yet, then Ctrl-V, then quit. Neovim answers
// no request while Ctrl-V waits and the host must not send a key to end it, so
// the final save would be deferred and never run before Neovim closes. The quit
// does not happen; the next quit, after a key ends the command, saves the text.
func TestEditorQuitWaitsForAPendingInsertKey(t *testing.T) {
	m := guardVimQuery(t, "ab")
	m.Update(guardKey("A"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "i" })
	for _, r := range "xyz" {
		m.Update(guardKey(string(r)))
	}
	guardWaitLines(t, m, "abxyz")
	m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })

	_, cmd := quitFromPaneLevel(m)
	if m.quitting {
		t.Fatal("the host quit while Insert Ctrl-V was pending: the final save would never run")
	}
	if cmd != nil {
		if _, quit := cmd().(tea.QuitMsg); quit {
			t.Fatal("the quit command was returned while Insert Ctrl-V was pending")
		}
	}
	if !strings.HasPrefix(m.status, "Ctrl-V is waiting for a key; press a key") {
		t.Fatalf("status is %q, want it to ask for the pending key to be finished", m.status)
	}
	if m.neovimEditor.closed {
		t.Fatal("the editor was closed")
	}

	// Ctrl-V then Tab inserts a literal Tab; Neovim is then between commands.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	guardWaitLines(t, m, "abxyz\t")
	quitFromPaneLevel(m)
	if !m.quitting {
		t.Fatalf("the quit after the editor settled did not proceed; status %q", m.status)
	}
	if err := m.Shutdown(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(m.request().queryPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "abxyz") {
		t.Fatalf("the saved document is %q, want it to hold the typed text", data)
	}
}

// guardSync runs a pane sync and delivers the native work it starts (document
// preparation, then activation) as a Program would, until none is in flight.
func guardSync(t *testing.T, m *Model) {
	t.Helper()
	m.syncEditorPanes()
	for i := 0; i < 5; i++ {
		q := &m.neovimEditor.activation
		if !q.pending || q.work == nil {
			return
		}
		select {
		case <-q.work.done:
		case <-time.After(editorCallDeadline + time.Second):
			t.Fatal("the editor activation never returned")
		}
		m.Update(q.work.result)
		m.syncEditorPanes()
	}
}

// guardDocumentLines reads a document by path on the raw connection, once
// Neovim is between commands.
func guardDocumentLines(t *testing.T, m *Model, path string) []string {
	t.Helper()
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return !mode.Blocking })
	var lines []string
	if err := guardRaw(m).ExecLua(`local b=vim.fn.bufadd(...);vim.fn.bufload(b);return vim.api.nvim_buf_get_lines(b,0,-1,false)`, &lines, path); err != nil {
		t.Fatal(err)
	}
	return lines
}

func guardWaitDocument(t *testing.T, m *Model, path string, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got = guardDocumentLines(t, m, path); strings.Join(got, "\n") == strings.Join(want, "\n") {
			return
		}
	}
	t.Fatalf("%s holds %q, want %q", filepath.Base(filepath.Dir(path)), got, want)
}

// guardSwitchTab selects the second tab while Neovim finishes a command in
// the first, and checks that the first stays installed, displayed and taking
// keys (holding), with a status that says so.
func guardSwitchTab(t *testing.T, m *Model, one string) {
	t.Helper()
	m.current().Active = 1
	guardSync(t, m)
	p := m.neovimEditor
	if p.active != one || !p.holding || p.windows["query"] == 0 {
		t.Fatalf("after the tab switch the installed document is %q (holding %t, windows %v), want the first tab's, held", p.active, p.holding, p.windows)
	}
	if !strings.HasSuffix(m.status, editorHoldingSuffix) {
		t.Fatalf("status is %q, want it to say the document shown is finishing a command", m.status)
	}
	if !m.editorShowsDocument() {
		t.Fatal("the panes do not show the document that takes the next key")
	}
}

// Vim: 3, then a switch to another tab. Neovim waits for the rest of the count
// in the first tab's document, and only the user's next key can end it. That
// document stays displayed and takes the key; the second tab is installed when
// the editor settles. Both the synchronous pane sync and the asynchronous
// activation are covered.
func TestEditorTabSwitchDuringAPendingCount(t *testing.T) {
	for _, async := range []bool{false, true} {
		name := "synchronous"
		if async {
			name = "activation"
		}
		t.Run(name, func(t *testing.T) {
			m := guardVimQuery(t, "hello world", "second line")
			one := m.request().queryPath
			m.neovimEditor.activation.running = async
			m.Update(guardKey("3"))
			guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
			guardSwitchTab(t, m, one)
			two := m.request().queryPath

			m.Update(guardKey("x"))
			if m.status == "Request editor unavailable" {
				t.Fatal("the key that ends the count was refused")
			}
			guardWaitDocument(t, m, one, "lo world", "second line")
			guardWaitSettled(t, m)
			m.Update(editorSettled{})
			guardSync(t, m)
			if p := m.neovimEditor; p.active != two || p.holding || p.windows["query"] == 0 {
				t.Fatalf("after the resync the installed document is %q (holding %t), want the second tab's", p.active, p.holding)
			}
			// The second tab now takes keys: a new last line.
			before := guardDocumentLines(t, m, two)
			for _, k := range []tea.KeyPressMsg{guardKey("G"), guardKey("o"), guardKey("z"), {Code: tea.KeyEscape}} {
				m.Update(k)
			}
			guardWaitDocument(t, m, two, append(before, "z")...)
		})
	}
}

// Vim Insert: Ctrl-V, then a switch to another tab. The next key is the one
// Ctrl-V waits for, and it reaches the first tab's document, which is shown.
func TestEditorInsertCtrlVAcrossATabSwitchTakesTheNextKey(t *testing.T) {
	m := guardVimQuery(t, "ab")
	one := m.request().queryPath
	m.neovimEditor.activation.running = true
	m.Update(guardKey("A"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "i" })
	m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	guardSwitchTab(t, m, one)
	if !strings.HasPrefix(m.status, "Ctrl-V is waiting for a key") {
		t.Fatalf("status is %q, want it to name Ctrl-V", m.status)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.status == "Request editor unavailable" {
		t.Fatal("the key Ctrl-V waits for was refused")
	}
	guardWaitDocument(t, m, one, "ab\t")
	guardWaitSettled(t, m)
	m.Update(editorSettled{})
	guardSync(t, m)
	if p := m.neovimEditor; p.active != m.request().queryPath || p.holding {
		t.Fatalf("after the resync the installed document is %q (holding %t), want the second tab's", p.active, p.holding)
	}
}

// Vim Insert: Ctrl-V, a switch to another tab, then quit. The first quit names
// the pending key and stays open; a second within the window quits without the
// final save, and the shutdown does not wait for the key. A second quit after
// the window only asks again.
func TestEditorQuitTwiceLeavesAPendingInsertKey(t *testing.T) {
	m := guardVimQuery(t, "ab")
	one := m.request().queryPath
	m.neovimEditor.activation.running = true
	m.Update(guardKey("A"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "i" })
	m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	guardSwitchTab(t, m, one)
	// The user ends the command on the raw connection when the test is done,
	// so the shared Neovim is between commands again.
	t.Cleanup(func() { guardRaw(m).Input("x") })

	const asks = "Ctrl-V is waiting for a key; press a key, or q again to quit without saving the last edit"
	quitFromPaneLevel(m)
	if m.quitting || m.status != asks {
		t.Fatalf("first quit: quitting %t, status %q, want %q", m.quitting, m.status, asks)
	}
	m.quitArmed = m.quitArmed.Add(-quitAgainWindow - time.Second) // the second press comes too late
	quitFromPaneLevel(m)
	if m.quitting || m.status != asks {
		t.Fatalf("a quit after the window: quitting %t, status %q, want it to ask again", m.quitting, m.status)
	}
	quitFromPaneLevel(m)
	if !m.quitting {
		t.Fatalf("the second quit within the window did not quit; status %q", m.status)
	}
	done := make(chan struct{})
	go func() { m.Shutdown(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the shutdown waited for the pending key")
	}
	if !m.neovimEditor.closed {
		t.Fatal("the editor was not closed")
	}
}

// A tab switch while Neovim answers nothing: the activation is handed back
// unanswered. It is not a failure, and the resync installs the selected tab
// once Neovim recovers.
func TestEditorResyncInstallsATabWhoseActivationWasUnanswered(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("query")
	m.syncEditorPanes()
	m.neovimEditor.activation.running = true
	underlyingClient(m.neovimEditor.client).SetDeadline(300 * time.Millisecond)
	release := holdEditor(t, guardRaw(m))
	m.current().Active = 1
	guardSync(t, m)
	two := m.request().queryPath
	if m.neovimEditor.active == two {
		t.Fatal("the activation finished while Neovim was held")
	}
	release()
	guardWaitSettled(t, m)
	m.Update(editorSettled{})
	guardSync(t, m)
	if p := m.neovimEditor; p.active != two || p.windows["query"] == 0 {
		t.Fatalf("after the resync the installed document is %q (windows %v, status %q), want the selected tab's", p.active, p.windows, m.status)
	}
}

// A Composer apply handed back unfinished still runs and opens a transaction
// whose id the host never learned. The resync, or the transaction's completion
// with an id the host does not own, rolls it back; otherwise every later apply
// for the request is refused until restart ("Query changed; try again").
func TestEditorDeferredComposerApplyLeavesNoTransaction(t *testing.T) {
	for _, via := range []string{"resync", "completion"} {
		t.Run(via, func(t *testing.T) {
			m := guardVimQuery(t, "query { a }")
			qp := m.request().queryPath
			vp := filepath.Join(filepath.Dir(qp), "variables.json")
			var docs map[string]string
			if err := guardRaw(m).ExecLua(`local q,v=...;local function t(p) local b=vim.fn.bufadd(p);vim.fn.bufload(b);return table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n') end;return {q=t(q),v=t(v)}`, &docs, qp, vp); err != nil {
				t.Fatal(err)
			}
			m.Update(guardKey("3"))
			guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
			var tx int
			err := m.neovimEditor.client.Call(ed.FnComposerApply, &tx, qp, vp, docs["q"], docs["v"], "query { a b }", docs["v"])
			if !errors.Is(err, errEditorDeferred) {
				t.Fatalf("the apply returned %v (transaction %d), want it handed back behind the count", err, tx)
			}
			m.Update(guardKey("l"))
			guardWaitSettled(t, m)
			if via == "resync" {
				m.Update(editorSettled{})
			} else {
				select {
				case ready := <-m.neovimEditor.composerReady:
					m.Update(ready)
				case <-time.After(5 * time.Second):
					t.Fatal("the deferred apply never completed")
				}
			}
			var pending bool
			if err := guardRaw(m).ExecLua(`return _G.veloql_composer_pending(...)`, &pending, qp); err != nil {
				t.Fatal(err)
			}
			if pending {
				t.Fatal("the deferred apply left a transaction the host does not own")
			}
			var next int
			if err := guardRaw(m).ExecLua(`return _G.veloql_composer_apply(...)`, &next, qp, vp, docs["q"], docs["v"], "query { a c }", docs["v"]); err != nil {
				t.Fatal(err)
			}
			if next == 0 {
				t.Fatal("the next apply was refused")
			}
			guardRaw(m).ExecLua(`return _G.veloql_composer_commit(...)`, nil, next, false)
		})
	}
}

// Vim: 3 in Query, then a host request that is deferred behind the count,
// then keys typed in one burst after it. x ends the count in Query, the
// document that holds it; the keys after x were typed after the request and
// must act after it. Neovim takes typed-ahead keys before a queued request, so
// they run first.
//
// focus: the host moves focus to Variables (veloql_focus_pane deferred), then
// x O z Escape. O z Escape were typed for Variables and land in Query.
// Measured 3 of 3 on 2026-11-05: Query ["z" "lo world"], Variables unchanged.
//
// paste: a paste (veloql_paste deferred; it is the first request handed back,
// so the held-document refusal does not apply), then x i z Escape. The paste must land
// before the z, as when nothing was pending (the same keys and paste with no
// pending count are the control).
//
// P1 (the FIFO writer, editor_guard.go): input never overtakes a request
// sent before it, except one key at a time while Neovim reports blocking; a
// probe after each key's answer tells when the command has ended, and the
// keys after that one wait for the request to run.
func TestEditorKeysAfterADeferredFocusReachTheFocusedPane(t *testing.T) {
	t.Run("focus", func(t *testing.T) {
		m := guardVimQuery(t, "hello world")
		query, variables := m.request().queryPath, m.request().inputDocumentPath(m.request().inputPane())
		before := guardDocumentLines(t, m, variables)
		m.Update(guardKey("3"))
		guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
		m.focusEditorPane(m.request().inputPane())
		for _, k := range []tea.KeyPressMsg{guardKey("x"), guardKey("O"), guardKey("z"), {Code: tea.KeyEscape}} {
			m.Update(k)
		}
		guardWaitSettled(t, m)
		guardWaitDocument(t, m, query, "lo world")
		guardWaitDocument(t, m, variables, append([]string{"z"}, before...)...)
	})
	t.Run("paste", func(t *testing.T) {
		m := guardVimQuery(t, "hello world")
		query := m.request().queryPath
		after := []tea.KeyPressMsg{guardKey("i"), guardKey("z"), {Code: tea.KeyEscape}}
		// Control: the same count, paste and keys with nothing pending.
		m.Update(guardKey("3"))
		m.Update(guardKey("x"))
		guardWaitLines(t, m, "lo world")
		m.Update(tea.PasteMsg{Content: "P"})
		for _, k := range after {
			m.Update(k)
		}
		guardWaitSettled(t, m)
		control := guardDocumentLines(t, m, query)
		editorLua(t, m, `local w=...;vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(w),0,-1,false,{'hello world'});vim.api.nvim_win_set_cursor(w,{1,0})`, nil, m.neovimEditor.windows["query"])
		m.Update(guardKey("3"))
		guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
		m.Update(tea.PasteMsg{Content: "P"})
		waitHandedBack(t, m, "the paste")
		for _, k := range append([]tea.KeyPressMsg{guardKey("x")}, after...) {
			m.Update(k)
		}
		guardWaitSettled(t, m)
		guardWaitDocument(t, m, query, control...)
	})
}

// Test reads and setup (editorLua, and the journeys' h.raw on the same code)
// use the raw connection: a read made while Neovim briefly waits for the rest
// of a command is answered once the command ends. Through the host's guard it
// was handed back, and the helper failed the test with "the editor is
// finishing a command" (a flake this test now covers).
func TestEditorTestReadsWaitOutABriefPendingCommand(t *testing.T) {
	m := guardVimQuery(t, "hello", "world")
	m.Update(guardKey("g"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	go func() { time.Sleep(100 * time.Millisecond); guardRaw(m).Input("J") }()
	var lines []string
	editorLua(t, m, `return vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false)`, &lines, m.neovimEditor.windows["query"])
	if strings.Join(lines, "\n") != "helloworld" {
		t.Fatalf("the read returned %q, want gJ's helloworld", lines)
	}
}

// quitFromPaneLevel quits the way a user does while typing (Input spec,
// decision 2026-11-22): F6 until pane level, then q. When the quit
// waits, 5 goes back to Query so the next key reaches the document.
func quitFromPaneLevel(m *Model) (tea.Model, tea.Cmd) {
	for i := 0; i < 4 && m.textLevel(); i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
	}
	model, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !m.quitting {
		status := m.status
		m.Update(tea.KeyPressMsg{Code: '5', Text: "5"})
		if !m.textLevel() {
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		m.status = status
	}
	return model, cmd
}
