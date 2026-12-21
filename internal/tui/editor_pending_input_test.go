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

// These tests extend editor_guard_product_test.go: a half-typed Vim command is
// pending in Neovim while the host is asked to edit, save or leave a mode.

// heldTwoTabs leaves the first tab's document held: the start keys put Neovim
// in a pending command there, then the second tab is selected and its
// installation is handed back. It returns both documents' paths and the
// second document's lines as they are on disk (it has not been edited).
func heldTwoTabs(t *testing.T, m *Model, start ...tea.KeyPressMsg) (one, two string, twoBefore []string) {
	t.Helper()
	one = m.request().queryPath
	m.neovimEditor.activation.running = true
	for _, k := range start {
		m.Update(k)
	}
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	guardSwitchTab(t, m, one)
	two = m.request().queryPath
	data, err := os.ReadFile(two)
	if err != nil {
		t.Fatal(err)
	}
	return one, two, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// heldEditRefused checks what an edit made while a document was held did:
// the held document holds only the result of the user's keys, the selected
// tab's document is unchanged, and the user was told the edit did not run.
func heldEditRefused(t *testing.T, m *Model, status, action, one, two string, twoBefore []string, oneWant ...string) {
	t.Helper()
	guardWaitDocument(t, m, one, oneWant...)
	guardWaitSettled(t, m)
	m.Update(editorSettled{})
	guardSync(t, m)
	if got := guardDocumentLines(t, m, two); strings.Join(got, "\n") != strings.Join(twoBefore, "\n") {
		t.Errorf("the %s made while the first tab was shown edited the second tab: %q, want %q", action, got, twoBefore)
	}
	if want := action + " " + editorEditRefusedSuffix; status != want {
		t.Errorf("status after the %s is %q, want %q", action, status, want)
	}
}

// Vim: 3, a switch to another tab (the first stays shown, held), a paste, x.
// The paste is refused with a status: queued behind the deferred activation
// it ran after it, in the second tab's document ("qPASTEDuery").
func TestEditorPasteWhileHeldIsRefused(t *testing.T) {
	t.Run("count", func(t *testing.T) {
		m := guardVimQuery(t, "hello world", "second line")
		one, two, twoBefore := heldTwoTabs(t, m, guardKey("3"))
		m.Update(tea.PasteMsg{Content: "PASTED"})
		status := m.status
		m.Update(guardKey("x"))
		heldEditRefused(t, m, status, "Paste", one, two, twoBefore, "lo world", "second line")
	})
	// Vim Insert: Ctrl-V, a switch, a paste, Tab. The Tab is the key Ctrl-V
	// waits for; the paste is refused.
	t.Run("insert ctrl-v", func(t *testing.T) {
		m := guardVimQuery(t, "ab")
		m.Update(guardKey("A"))
		guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Mode == "i" })
		one, two, twoBefore := heldTwoTabs(t, m, tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
		m.Update(tea.PasteMsg{Content: "PASTED"})
		status := m.status
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		heldEditRefused(t, m, status, "Paste", one, two, twoBefore, "ab\t")
	})
}

// Vim: 3, a switch to another tab, Ctrl-/ (Toggle line comment), x. The
// comment binding is refused too: deferred, it commented the second tab's
// first line.
func TestEditorCommentWhileHeldIsRefused(t *testing.T) {
	m := guardVimQuery(t, "hello world", "second line")
	one, two, twoBefore := heldTwoTabs(t, m, guardKey("3"))
	m.Update(tea.KeyPressMsg{Code: '/', Mod: tea.ModCtrl})
	status := m.status
	m.Update(guardKey("x"))
	heldEditRefused(t, m, status, "Toggle line comment", one, two, twoBefore, "lo world", "second line")
}

// Every Lua entry point that edits or moves within the current document
// names its target and does nothing when another document is current, so a
// request that runs late cannot edit the wrong one.
func TestEditorHostEditsActOnlyOnTheirTargetDocument(t *testing.T) {
	m := guardVimQuery(t, "hello world", "second line")
	query := m.request().queryPath
	other := m.request().inputDocumentPath(m.request().inputPane())
	otherBefore := guardDocumentLines(t, m, other)
	type call struct {
		name, code string
		args       []interface{}
	}
	for _, c := range []call{
		{"paste", `return _G.veloql_paste(...)`, []interface{}{"PASTED", other}},
		{"comment", `return _G.veloql_execute(...)`, []interface{}{"comment", other}},
		{"line copy", `return _G.veloql_execute(...)`, []interface{}{"line_copy_down", other}},
		{"replace", `return _G.veloql_text_action(...)`, []interface{}{"replace", "hello", "bye", other}},
		{"goto", `return _G.veloql_text_action(...)`, []interface{}{"goto", "2", "", other}},
		{"composer jump", `_G.veloql_composer_jump(...)`, []interface{}{2, 3, false, other}},
		{"no target", `return _G.veloql_paste(...)`, []interface{}{"PASTED"}},
	} {
		var result interface{}
		if err := guardRaw(m).ExecLua(c.code, &result, c.args...); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var state struct {
			Lines  []string
			Cursor []int
		}
		if err := guardRaw(m).ExecLua(`local w=...;return {Lines=vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(w),0,-1,false),Cursor=vim.api.nvim_win_get_cursor(w)}`, &state, m.neovimEditor.windows["query"]); err != nil {
			t.Fatal(err)
		}
		if strings.Join(state.Lines, "\n") != "hello world\nsecond line" || len(state.Cursor) != 2 || state.Cursor[0] != 1 || state.Cursor[1] != 0 {
			t.Errorf("%s naming another document changed the current one: %q, cursor %v", c.name, state.Lines, state.Cursor)
		}
		if got := guardDocumentLines(t, m, other); strings.Join(got, "\n") != strings.Join(otherBefore, "\n") {
			t.Errorf("%s changed the document it named although it is not current: %q", c.name, got)
		}
	}
	// Named correctly, the same paste edits the current document.
	var refused string
	if err := guardRaw(m).ExecLua(`return _G.veloql_paste(...)`, &refused, "X", query); err != nil || refused != "" {
		t.Fatalf("a paste naming the current document: %v %q", err, refused)
	}
	if got := guardDocumentLines(t, m, query); !strings.Contains(strings.Join(got, "\n"), "X") {
		t.Fatalf("a paste naming the current document did not edit it: %q", got)
	}
}

// finalSaveProbe records each veloql_save_session call in a marker file and
// removes the Query document's undo checkpoint, so only a durable save after
// this point can create it again. It returns both paths.
func finalSaveProbe(t *testing.T, m *Model, path string) (marker, undo string) {
	t.Helper()
	marker = filepath.Join(t.TempDir(), "saved")
	editorLua(t, m, `local marker=...;local f=_G.veloql_save_session;_G.veloql_save_session=function(...) local h=io.open(marker,'a');h:write('save\n');h:close();return f(...) end`, nil, marker)
	if err := guardRaw(m).ExecLua(`return vim.fn.undofile(...)`, &undo, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(undo); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return marker, undo
}

// A single quit after a request was handed back runs the final save: the
// shutdown waits for the deferred requests that settle's Escape releases, so
// the final save is not deferred behind them and lost when Neovim closes
// (a regression this test now covers).
func TestEditorSingleQuitRunsTheFinalSaveAfterADeferredRequest(t *testing.T) {
	for _, held := range []bool{false, true} {
		name := "deferred wheel"
		if held {
			name = "held tab"
		}
		t.Run(name, func(t *testing.T) {
			m := guardVimQuery(t, "hello world", "second line")
			one := m.request().queryPath
			for _, k := range []tea.KeyPressMsg{guardKey("A"), guardKey("X"), guardKey("Y"), guardKey("Z"), {Code: tea.KeyEscape}} {
				m.Update(k)
			}
			guardWaitDocument(t, m, one, "hello worldXYZ", "second line")
			marker, undo := finalSaveProbe(t, m, one)
			if held {
				heldTwoTabs(t, m, guardKey("3"))
			} else {
				m.Update(guardKey("g"))
				guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
				pane, _ := m.editorPane("query")
				m.Update(tea.MouseWheelMsg{X: pane.x + 2, Y: pane.y + 1, Button: tea.MouseWheelDown})
				waitHandedBack(t, m, "the wheel")
			}
			quitFromPaneLevel(m)
			if !m.quitting {
				t.Fatalf("a single quit with a Normal command pending did not quit; status %q", m.status)
			}
			if err := m.Shutdown(); err != nil {
				t.Errorf("shutdown: %v", err)
			}
			if data, _ := os.ReadFile(marker); len(data) == 0 {
				t.Error("the final save (veloql_save_session) never ran")
			}
			if _, err := os.Stat(undo); err != nil {
				t.Errorf("the final checkpoint wrote no undo file: %v", err)
			}
			if data, _ := os.ReadFile(one); string(data) != "hello worldXYZ\nsecond line\n" {
				t.Errorf("the saved document is %q", data)
			}
		})
	}
}

func ctrlKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }

// literalReplaceCases put Neovim in a replace that takes its next key
// literally (r, Visual r and Insert Ctrl-O r, followed by Ctrl-V, a partial
// Ctrl-V code or Ctrl-K). Neovim reports mode n or v and blocking, as for a
// count, but an Escape is not a cancel there: it becomes the replacement.
var literalReplaceCases = []struct {
	name        string
	keys, after []tea.KeyPressMsg
	want        string
}{
	{"r ctrl-v", []tea.KeyPressMsg{guardKey("r"), ctrlKey('v')}, []tea.KeyPressMsg{guardKey("z")}, "zbc"},
	{"visual r ctrl-v", []tea.KeyPressMsg{guardKey("v"), guardKey("l"), guardKey("r"), ctrlKey('v')}, []tea.KeyPressMsg{guardKey("z")}, "zzc"},
	// No "r Ctrl-K" digraph case: Ctrl+K is an Anywhere key (the palette) and
	// replaces Vim's native Ctrl-K (Input spec, Key routing order).
	{"r ctrl-v u12", []tea.KeyPressMsg{guardKey("r"), ctrlKey('v'), guardKey("u"), guardKey("1"), guardKey("2")}, []tea.KeyPressMsg{guardKey("3"), guardKey("4")}, "ሴbc"},
	{"insert ctrl-o r ctrl-v", []tea.KeyPressMsg{guardKey("I"), ctrlKey('o'), guardKey("r"), ctrlKey('v')}, []tea.KeyPressMsg{guardKey("z")}, "zbc"},
}

// F7 with a literal replace pending waits for the user's key, as with Insert
// Ctrl-V: settle sends no Escape. Sending one made the document read
// "\x1bbc" (Visual: "\x1b\x1bc"; Ctrl-K: "\vbc").
func TestEditorVimToggleWaitsForALiteralReplaceKey(t *testing.T) {
	for _, c := range literalReplaceCases {
		t.Run(c.name, func(t *testing.T) {
			m := guardVimQuery(t, "abc")
			for _, k := range c.keys {
				m.Update(k)
			}
			guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
			m.Update(tea.KeyPressMsg{Code: tea.KeyF7})
			if mode, err := guardRaw(m).Mode(); err != nil || !mode.Blocking {
				t.Errorf("F7 ended the pending replace (mode %+v, %v); it must wait for the user's key", mode, err)
			}
			for _, k := range c.after {
				m.Update(k)
			}
			guardWaitLines(t, m, c.want)
			guardWaitSettled(t, m)
			m.Update(editorSettled{})
			if m.State.VimMode {
				t.Errorf("the deferred F7 did not leave Vim mode after the key; status %q", m.status)
			}
		})
	}
}

// Quitting with a literal replace pending names the key and stays open; the
// user's key, then a quit, saves it. A second quit in the window quits without
// the final save, and the saved file has no Escape (quitting at once once
// wrote "\x1bbc\n").
func TestEditorQuitWaitsForALiteralReplaceKey(t *testing.T) {
	const asks = "Ctrl-V is waiting for a key; press a key, or q again to quit without saving the last edit"
	t.Run("key then quit", func(t *testing.T) {
		m := guardVimQuery(t, "abc")
		m.Update(guardKey("r"))
		m.Update(ctrlKey('v'))
		guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
		quitFromPaneLevel(m)
		if m.quitting || m.status != asks {
			t.Fatalf("first quit: quitting %t, status %q, want %q", m.quitting, m.status, asks)
		}
		m.Update(guardKey("z"))
		guardWaitLines(t, m, "zbc")
		guardWaitSettled(t, m)
		m.quitArmed = m.quitArmed.Add(-quitAgainWindow - time.Second)
		quitFromPaneLevel(m)
		if !m.quitting {
			t.Fatalf("the quit after the key did not quit; status %q", m.status)
		}
		if err := m.Shutdown(); err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(m.request().queryPath); string(data) != "zbc\n" {
			t.Fatalf("the saved document is %q, want \"zbc\\n\"", data)
		}
	})
	t.Run("quit twice", func(t *testing.T) {
		m := guardVimQuery(t, "abc")
		path := m.request().queryPath
		m.Update(guardKey("r"))
		m.Update(ctrlKey('v'))
		guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
		t.Cleanup(func() { guardRaw(m).Input("x") })
		quitFromPaneLevel(m)
		if m.quitting || m.status != asks {
			t.Fatalf("first quit: quitting %t, status %q, want %q", m.quitting, m.status, asks)
		}
		quitFromPaneLevel(m)
		if !m.quitting {
			t.Fatalf("the second quit did not quit; status %q", m.status)
		}
		done := make(chan struct{})
		go func() { m.Shutdown(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the shutdown waited for the pending key")
		}
		if data, _ := os.ReadFile(path); strings.ContainsRune(string(data), 0x1b) {
			t.Fatalf("the saved document is %q: the host wrote an Escape", data)
		}
	})
}

// While a document is held, the status line keeps saying so after an action
// that resets the status to Ready: a mouse tab click and F11 (Composer) did,
// and the "this tab opens after it" status was lost. The
// status line is read from the rendered cells.
func TestEditorHoldingStatusSurvivesReadyActions(t *testing.T) {
	m := guardVimQuery(t, "hello world", "second line")
	heldTwoTabs(t, m, guardKey("3"))
	t.Cleanup(func() { guardRaw(m).Input("x") })
	want := editorHoldingStatus("3")
	statusRow := func() string {
		cells, _ := frameCells(m)
		return cellsText(cells, 0, m.height-1, m.width)
	}
	x, y := tabCellX(t, m, 1)
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"a mouse click on the selected tab", func() {
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
		}},
		{"F6", func() { m.Update(tea.KeyPressMsg{Code: tea.KeyF6}) }},
	} {
		step.do()
		if !m.neovimEditor.holding {
			t.Fatalf("after %s the document is no longer held", step.name)
		}
		if row := statusRow(); !strings.Contains(row, want) {
			t.Errorf("after %s the status line reads %q, want it to say %q", step.name, strings.TrimSpace(row), want)
		}
	}
}

// releaseRaceClient puts Neovim in a pending count after the close's flush and
// before its release, as a user key arriving between the two would: the
// release is then handed back unfinished and runs after the user's next key.
type releaseRaceClient struct {
	nvimClient
	t     *testing.T
	fired bool
}

func (c *releaseRaceClient) Call(fn ed.Fn, result interface{}, args ...interface{}) error {
	if fn == ed.FnReleaseRequests && !c.fired {
		c.fired = true
		c.Conn.Input("3")
		guardWaitModeOn(c.t, c.Conn, func(mode nvim.Mode) bool { return mode.Blocking })
	}
	return c.nvimClient.Call(fn, result, args...)
}

func guardWaitModeOn(t *testing.T, n *nvimConn, want func(nvim.Mode) bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if mode, err := n.Mode(); err == nil && want(*mode) {
			return
		}
	}
	t.Fatal("Neovim never reached the expected mode")
}

// Close the selected tab; its release is handed back behind a count. The
// document stays shown and takes the key that ends the count (x: 3x), the
// status says the tab closes after the command, and once the editor settles
// the close finishes by itself. The edit is on disk: the late release
// checkpoints a document changed since its last checkpoint before it wipes
// it. An earlier fix kept the document taking keys, but the release then
// wiped the buffer with the edit unsaved, and the tab stayed open.
func TestEditorDeferredCloseReleaseKeepsTheEditAndClosesTheTab(t *testing.T) {
	m := guardVimQuery(t, "hello world", "second line")
	one := m.request().queryPath
	shared := m.neovimEditor.client
	m.neovimEditor.client = &releaseRaceClient{nvimClient: underlyingClient(shared), t: t}
	count := len(m.current().Tabs)
	m.removeTarget(contextMenu{kind: tabs, index: m.current().Active, workspace: m.State.Active})
	if len(m.current().Tabs) != count || m.request().queryPath != one || !m.editorShowsDocument() {
		t.Fatalf("after the deferred release: %d tabs (want %d), the selected document shown %t", len(m.current().Tabs), count, m.editorShowsDocument())
	}
	if m.status != editorCloseAfterCommandStatus {
		t.Errorf("status %q, want %q", m.status, editorCloseAfterCommandStatus)
	}
	m.Update(guardKey("x"))
	guardWaitSettled(t, m)
	m.neovimEditor.client = shared
	m.Update(editorSettled{})
	guardSync(t, m)
	if len(m.current().Tabs) != count-1 {
		t.Errorf("after the editor settled there are %d tabs, want the close finished (%d)", len(m.current().Tabs), count-1)
	}
	for _, tab := range m.current().Tabs {
		if layoutOf(tab.Host) != nil && layoutOf(tab.Host).queryPath == one {
			t.Errorf("the closed tab is still open")
		}
	}
	if data, _ := os.ReadFile(one); string(data) != "lo world\nsecond line\n" {
		t.Errorf("the closed document on disk is %q, want the edit made before the release ran", data)
	}
}

// r, Ctrl-V, then a click in the pane: the click ends the replace. A count
// typed after it is an ordinary count, and F7 settles it at once. The host
// forgot nothing it forwarded but the click, so it took the count for the rest
// of a Ctrl-V code ("Ctrl-V is waiting") until mouse input and paste cleared
// the key history.
func TestEditorClickEndsALiteralReplace(t *testing.T) {
	m := guardVimQuery(t, "abcdef", "second")
	m.Update(guardKey("r"))
	m.Update(ctrlKey('v'))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	pane, _ := m.editorPane("query")
	m.Update(tea.MouseClickMsg{X: pane.x + 3, Y: pane.y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: pane.x + 3, Y: pane.y + 1, Button: tea.MouseLeft})
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return !mode.Blocking })
	m.Update(guardKey("3"))
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	if literal := m.neovimEditor.pendingLiteral(); literal != "" {
		t.Errorf("after the click the host takes the count for a pending %s", literal)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF7})
	if m.State.VimMode {
		t.Errorf("F7 after a count did not leave Vim mode at once; status %q", m.status)
	}
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return !mode.Blocking })
}

// Quit while Neovim answers nothing (stopped in Lua) after a request was
// handed back at the deadline. The quit's mode probe gets no answer within its
// 1 s bound, so nothing would run while the shutdown waited: it must not wait
// the 5 s request deadline for the handed-back request before closing.
func TestEditorShutdownDoesNotWaitForAnEditorThatAnswersNothing(t *testing.T) {
	m := guardVimQuery(t, "hello world")
	// Shutdown ends the host's queue only: a Neovim stopped in Lua cannot
	// exit, and the hold is released (then Neovim closed) after the check.
	if c, ok := m.neovimEditor.client.(nvimClient); ok {
		m.neovimEditor.client = sharedClient{c}
		t.Cleanup(func() { c.Conn.Close() })
	}
	release := holdEditor(t, guardRaw(m))
	t.Cleanup(release)
	if err := m.neovimEditor.client.Call(ed.FnNonmodal, nil); !errors.Is(err, errEditorNotAnswering) {
		t.Fatalf("a request to the stopped editor returned %v, want errEditorNotAnswering", err)
	}
	if !editorRequestsPending(m.neovimEditor.client) {
		t.Fatal("the unanswered request is not pending")
	}
	started := time.Now()
	m.Shutdown()
	if elapsed := time.Since(started); elapsed >= editorCallDeadline {
		t.Fatalf("shutdown took %s with an editor that answers nothing; it waited the %s request deadline", elapsed, editorCallDeadline)
	}
}

// F3: Send while the first tab's document is held behind
// a count, with the second tab selected. The documents read for Send would be
// handed back, and the selected tab's request was marked failed with "the
// editor is finishing a command" although nothing was sent. Send is refused
// with a status instead, like an edit, and the request keeps its state.
func TestEditorSendWhileHeldIsRefused(t *testing.T) {
	m := guardVimQuery(t, "hello world")
	one, _, _ := heldTwoTabs(t, m, guardKey("3"))
	r := m.request()
	phase, failure := r.responsePhase, r.responseErr
	m.Update(ctrlKey('j'))
	if r.responsePhase != phase || r.responseErr != failure || r.responsePending {
		t.Errorf("Send while held changed the selected request: phase %v, error %q, pending %t; want phase %v, error %q", r.responsePhase, r.responseErr, r.responsePending, phase, failure)
	}
	if want := "Send " + editorEditRefusedSuffix; m.status != want {
		t.Errorf("status %q, want %q", m.status, want)
	}
	m.Update(guardKey("x"))
	guardWaitDocument(t, m, one, "lo world")
	guardWaitSettled(t, m)
}

// F2: the Composer commit is made while a count is
// pending in Neovim, so it is handed back and runs after the user's next key.
// The host only updated the Composer (selection, status) on the commit's
// answer, which a handed-back call never delivered: the edit landed in the
// query, but the Composer and status said nothing of it.
func TestEditorDeferredComposerCommitUpdatesTheComposer(t *testing.T) {
	m := editorUsabilityFixture(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	text := `query A { user(id:"1") { id } }`
	editorLua(t, m, `local wins,text=...;_G.veloql_composer_enabled=true;for _,name in ipairs({'query','variables'}) do local b=vim.api.nvim_win_get_buf(wins[name]);vim.api.nvim_buf_set_lines(b,0,-1,false,{name=='query' and text or '{}'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b) end;vim.api.nvim_win_set_cursor(wins.query,{1,25});_G.veloql_publish()`, nil, m.neovimEditor.windows, text)
	m.refreshComposerDocument(true)
	c := m.composer()
	user := findComposerRow(c.document, c.document.Root, []string{"user"})
	if user == nil {
		t.Fatal("missing user")
	}
	c.expanded[user.Key] = true
	for _, row := range c.document.Rows(user) {
		if row.Field != nil && row.Field.Name == "name" {
			c.selected = row.Key
		}
	}
	m.rebuildComposerTree(true)
	m.setContentFocus(actRequestComposer)
	m.composerLocalKey(tea.KeyPressMsg{Code: ' ', Text: " "})
	var ready editorComposerReady
	select {
	case ready = <-m.neovimEditor.composerReady:
	case <-time.After(5 * time.Second):
		t.Fatalf("the apply never completed; status %q", m.status)
	}
	// A count the user typed: the commit waits for the key that ends it.
	guardRaw(m).Input(`<C-\><C-n>3`)
	guardWaitMode(t, m, func(mode nvim.Mode) bool { return mode.Blocking })
	m.Update(ready)
	guardRaw(m).Input("<Esc>")
	guardWaitSettled(t, m)
	m.Update(editorSettled{})
	select {
	case reply := <-m.neovimEditor.replies:
		m.Update(reply)
	case <-time.After(5 * time.Second):
		t.Fatalf("the deferred commit's answer never reached the host; status %q", m.status)
	}
	docs, err := m.readComposerDocuments()
	if err != nil || !strings.Contains(docs.Query, "name") {
		t.Fatalf("the commit did not edit Query: %q (%v)", docs.Query, err)
	}
	if m.status != "Selection updated" {
		t.Errorf("status %q after the deferred commit ran, want %q", m.status, "Selection updated")
	}
	if !strings.Contains(c.document.Text, "name") {
		t.Errorf("the Composer still shows %q, not the committed selection", c.document.Text)
	}
}
