package tui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/veloql/veloql/internal/composer"

	tea "charm.land/bubbletea/v2"
)

func activationNavigationFixture(axis region) *Model {
	s := DefaultState()
	s.Workspaces = nil
	for i := 0; i < 64; i++ {
		s.Workspaces = append(s.Workspaces, Workspace{Name: fmt.Sprint(i), Tabs: []Tab{{Name: "Only"}}})
	}
	m := New(s)
	if axis == tabs {
		m.current().Tabs = nil
		for i := 0; i < 64; i++ {
			m.current().Tabs = append(m.current().Tabs, Tab{Name: fmt.Sprint(i)})
		}
	}
	m.focus = axis
	m.width, m.height = 100, 30
	m.neovimEditor = &neovimEditor{activation: editorActivationQueue{pending: true}}
	return m
}

func TestNavigationContinuesDuringNativeActivation(t *testing.T) {
	for _, axis := range []region{workspaces, tabs} {
		t.Run(fmt.Sprint(axis), func(t *testing.T) {
			m := activationNavigationFixture(axis)
			forward, reverse := tea.KeyDown, tea.KeyUp
			if axis == tabs {
				forward, reverse = tea.KeyRight, tea.KeyLeft
			}
			selected := func() int {
				if axis == tabs {
					return m.current().Active
				}
				return m.State.Active
			}
			for i := 1; i <= 40; i++ {
				m.Update(tea.KeyPressMsg{Code: forward})
				if selected() != i {
					t.Fatalf("input %d: selected %d", i, selected())
				}
			}
			for i := 39; i >= 20; i-- {
				m.Update(tea.KeyPressMsg{Code: reverse})
				if selected() != i {
					t.Fatalf("reversal: selected %d, want %d", selected(), i)
				}
			}
			if len(m.neovimEditor.activation.deferred) != 0 || m.focus != axis || m.contentFocus != actNone {
				t.Fatal("navigation was queued or stole focus")
			}
		})
	}
}

func TestActivationDefersActionsWithoutOvertaking(t *testing.T) {
	m := activationNavigationFixture(workspaces)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	actions := []tea.Msg{tea.KeyPressMsg{Code: '5', Text: "5"}, tea.PasteMsg{Content: "query Exact { __typename }"}, tea.KeyPressMsg{Code: tea.KeyDown}}
	for _, msg := range actions {
		m.Update(msg)
	}
	if m.State.Active != 1 {
		t.Fatal("navigation overtook the pending editing action")
	}
	q := &m.neovimEditor.activation
	if len(q.deferred) != len(actions) || !q.barrier {
		t.Fatal("deferred input was lost")
	}
	q.pending = false
	for _, want := range actions {
		got, ok := m.nextEditorReplay()
		if !ok {
			t.Fatal("missing continuation")
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("reordered input: %v, want %v", got, want)
		}
	}
	if _, more := m.nextEditorReplay(); more || q.barrier || q.viewportBarrier {
		t.Fatal("queue did not finish")
	}
}

type selectionObserver struct {
	*Model
	keys  chan int
	ready chan int
}

func (m *selectionObserver) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := m.Model.Update(msg)
	if key, ok := msg.(tea.KeyPressMsg); ok && (key.Code == tea.KeyDown || key.Code == tea.KeyUp) {
		m.keys <- m.State.Active
	}
	if p := m.neovimEditor; p.active != "" && p.active == m.request().queryPath && !p.activation.pending {
		select {
		case m.ready <- m.State.Active:
		default:
		}
	}
	return m, cmd
}

func TestHeldWorkspaceSelectionWhileNativeActivationBlocked(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focus = workspaces
	m.contentFocus = actNone
	m.State.Workspaces = m.State.Workspaces[:1]
	for i := 1; i < 64; i++ {
		m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: fmt.Sprint(i), Tabs: []Tab{{Name: "Only"}}})
	}
	started, release := filepath.Join(t.TempDir(), "started"), filepath.Join(t.TempDir(), "release")
	editorLua(t, m, `local started,release=...;local configure=_G.veloql_configure_panes;_G.veloql_configure_panes=function(...) vim.fn.writefile({'1'},started);assert(vim.wait(10000,function()return vim.uv.fs_stat(release)~=nil end,10),'test native gate timed out');return configure(...) end`, nil, started, release)
	observed := &selectionObserver{Model: m, keys: make(chan int, 128), ready: make(chan int, 128)}
	program := NewProgram(observed, tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithWindowSize(100, 30), tea.WithoutSignals())
	done := make(chan error, 1)
	go func() { _, err := program.Run(); done <- err }()
	defer func() { os.WriteFile(release, []byte("1"), 0600); program.Kill(); <-done }()
	program.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native activation did not reach the gate")
		}
		time.Sleep(time.Millisecond)
	}
	sent := make(chan struct{})
	go func() {
		for i := 1; i < 40; i++ {
			program.Send(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		for i := 0; i < 20; i++ {
			program.Send(tea.KeyPressMsg{Code: tea.KeyUp})
		}
		close(sent)
	}()
	for i := 0; i < 60; i++ {
		want := i + 1
		if i >= 40 {
			want = 79 - i
		}
		select {
		case actual := <-observed.keys:
			if actual != want {
				t.Fatalf("input %d selected %d want %d", i, actual, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("navigation waited for blocked native activation")
		}
	}
	<-sent
	if err := os.WriteFile(release, []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case active := <-observed.ready:
			if active == 20 {
				return
			}
		case <-timeout:
			t.Fatal("final selected owner was not installed")
		}
	}
}

func TestActivationNavigationUsesCommandBindings(t *testing.T) {
	m := activationNavigationFixture(workspaces)
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.State.Active != 1 {
		t.Fatal("Vim navigation alias was queued")
	}
	// A key that is not navigation waits for the activation (barrier).
	m.neovimEditor.bindings.Nonmodal = map[string]string{"quit": "ctrl+up"}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModCtrl})
	if m.State.Active != 1 || !m.neovimEditor.activation.barrier {
		t.Fatal("a held global command ran as navigation")
	}
	tabsModel := activationNavigationFixture(tabs)
	tabsModel.Update(tea.KeyPressMsg{Code: ']', Text: "]"})
	if tabsModel.current().Active != 1 {
		t.Fatal("next-tab navigation was queued")
	}
	// A saved override of a navigation command applies at once too.
	tabsModel.neovimEditor.bindings.Nonmodal = map[string]string{"next_tab": "ctrl+down"}
	tabsModel.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModCtrl})
	if tabsModel.current().Active != 2%len(tabsModel.current().Tabs) {
		t.Fatal("overridden next-tab navigation was queued")
	}
}

func TestDocumentPreparationDoesNotMutateLiveSelection(t *testing.T) {
	m := activationNavigationFixture(workspaces)
	p := m.neovimEditor
	p.root = t.TempDir()
	p.activation.pending = false
	owner := m.request()
	cmd := m.prepareEditorDocuments()
	m.State.Active = 2
	result := cmd().(editorDocumentsReady)
	if result.err != nil {
		t.Fatal(result.err)
	}
	if owner.queryPath != "" || m.State.Workspaces[0].ID != "" {
		t.Fatal("worker mutated live document identity")
	}
	m.receiveEditorDocuments(result)
	if m.State.Active != 2 || owner.queryPath == "" || m.State.Workspaces[0].ID == "" {
		t.Fatal("document result changed selection or lost its original owner")
	}
	source, err := os.ReadFile(owner.queryPath)
	if err != nil || string(source) != "\n" {
		t.Fatalf("source initialization: %q %v", source, err)
	}
}

func TestPreparedResponsesRemainBoundedBeforePaneInstall(t *testing.T) {
	m := editorUsabilityFixture(t)
	p := m.neovimEditor
	visible := p.windows["query"]
	m.State.Workspaces = m.State.Workspaces[:1]
	for i := 1; i <= 8; i++ {
		id := fmt.Sprintf("prepared-%d", i)
		m.State.Workspaces = append(m.State.Workspaces, Workspace{ID: id, Name: id, Tabs: []Tab{{ID: "only", Name: "Only"}}})
		m.State.Active = i
		directory := filepath.Join(p.root, "workspaces", id, "only")
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		storeResponse(t, directory, `{"saved":true}`)
		result := m.prepareEditorDocuments()().(editorDocumentsReady)
		if result.err != nil || !result.responseReady {
			t.Fatalf("prepare: %v ready=%v", result.err, result.responseReady)
		}
		m.receiveEditorDocuments(result)
		if len(p.lifecycle.owners) > 4 {
			t.Fatalf("prepared native owners accumulated without pane installation: %d", len(p.lifecycle.owners))
		}
		var valid bool
		editorLua(t, m, `return vim.api.nvim_win_is_valid(...)`, &valid, visible)
		if !valid {
			t.Fatal("speculative preparation evicted the installed owner")
		}
	}
}

func TestAsynchronousResponsePreparationFailureAndRetry(t *testing.T) {
	m := editorUsabilityFixture(t)
	p := m.neovimEditor
	p.activation.running = true
	m.State.Workspaces = append(m.State.Workspaces, Workspace{ID: "load-failure", Name: "Load failure", Tabs: []Tab{{ID: "only", Name: "Only"}}})
	m.State.Active = len(m.State.Workspaces) - 1
	r := m.request()
	r.responsePending = true
	r.responseGeneration = 2
	r.responsePhase = attemptRunning
	r.responseErr = "new attempt running"
	directory := filepath.Join(p.root, "workspaces", "load-failure", "only")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	stored := storeResponse(t, directory, `{"saved":true}`)
	editorLua(t, m, `local name=...;_G.test_original_bufload=vim.fn.bufload;vim.fn.bufload=function(b)if vim.api.nvim_buf_get_name(b)==name then error('injected response load failure') end;return _G.test_original_bufload(b) end`, nil, stored.bufferName(directory))
	prepared := m.prepareEditorDocuments()().(editorDocumentsReady)
	if prepared.err != nil || prepared.responseReady || r.responseLoadErr != "" {
		t.Fatalf("response worker err=%v ready=%v live load error=%q worker load error=%q", prepared.err, prepared.responseReady, r.responseLoadErr, prepared.layout.responseLoadErr)
	}
	m.receiveEditorDocuments(prepared)
	if !strings.Contains(r.responseLoadErr, "injected response load failure") || r.responsePhase != attemptRunning || r.responseErr != "new attempt running" || !r.responsePending {
		t.Fatal("display failure overwrote the newer attempt", r.responseLoadErr, r.responsePhase, r.responseErr)
	}
	cmd := m.syncEditorPanes()
	if cmd == nil {
		t.Fatal("source pane installation missing")
	}
	m.receiveEditorActivation(cmd().(editorActivation))
	if p.windows["query"] == 0 || p.windows["response"] != 0 || m.needsEditorResponsePreparation() {
		t.Fatal("failed response remained interactive or retried without a transition")
	}
	editorLua(t, m, `vim.fn.bufload=_G.test_original_bufload`, nil)
	r.responseView = 1
	if !m.needsEditorResponsePreparation() {
		t.Fatal("explicit view transition did not authorize retry")
	}
	retried := m.prepareEditorDocuments()().(editorDocumentsReady)
	m.receiveEditorDocuments(retried)
	if !retried.responseReady || r.responseLoadErr != "" || r.responsePhase != attemptRunning || r.responseErr != "new attempt running" {
		t.Fatal("retry lost display or attempt provenance")
	}
	m.syncEditorPanes()
	if p.windows["response"] == 0 {
		t.Fatal("recovered response has no pane")
	}
}

func TestActivationHeadersExpireBeforeLaterEdits(t *testing.T) {
	for _, focus := range []string{"", "request-url", "editor-headers"} {
		t.Run(focus, func(t *testing.T) {
			m := editorUsabilityFixture(t)
			m.composerEnabled = true
			r, c := m.request(), m.composer()
			r.url.SetValue("")
			old := `{"Authorization":"old"}`
			c.activationHeaders = &old
			m.contentFocus = uiActionNamed(focus)
			m.syncComposerSchema(false)
			editorLua(t, m, `local b=vim.fn.bufadd(...);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{"Authorization":"new"}'})`, nil, requestDocumentPath(r.queryPath, "headers.json"))
			m.contentFocus = actNone
			endpoint := "https://example.invalid/graphql"
			r.url.SetValue(endpoint)
			m.syncComposerSchema(false)
			if c.schemaCancel != nil {
				defer c.schemaCancel()
			}
			headers := defaultRequestHeaders("POST")
			headers.Set("Authorization", "new")
			want, err := composer.CacheKey(endpoint, headers)
			if err != nil {
				t.Fatal(err)
			}
			if c.key != want {
				t.Fatal("schema context used activation headers after live Headers changed")
			}
		})
	}
}

func TestOptionalHoverCannotBlockHeldNavigation(t *testing.T) {
	m := activationNavigationFixture(workspaces)
	m.supportsHover = true
	m.Update(tea.MouseMotionMsg{X: 3, Y: 3, Button: tea.MouseNone})
	for i := 1; i <= 40; i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		if m.State.Active != i {
			t.Fatalf("optional hover held navigation at %d, want %d", m.State.Active, i)
		}
	}
	if m.neovimEditor.activation.barrier {
		t.Fatal("hover became an input-action barrier")
	}
}

func TestViewportWheelContinuesAfterDeferredNativeWheel(t *testing.T) {
	for _, focus := range []string{"", "editor-response", "editor-query"} {
		for _, axis := range []region{workspaces, tabs} {
			t.Run(fmt.Sprintf("focus=%s/axis=%d", focus, axis), func(t *testing.T) {
				m := activationNavigationFixture(axis)
				m.contentFocus = uiActionNamed(focus)
				q := &m.neovimEditor.activation
				q.pending = true
				native := tea.MouseWheelMsg{X: 90, Y: 8, Button: tea.MouseWheelDown}
				m.Update(native)
				if len(q.deferred) != 1 || !q.barrier {
					t.Fatal("native wheel did not retain its ordered target")
				}
				x, y := 4, 5
				if axis == tabs {
					x, y = 40, 0
				}
				for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
					want := 0
					for i := 0; i < 20; i++ {
						if direction == tea.MouseWheelDown {
							want++
						} else {
							want = 19 - i
						}
						m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: direction})
						got := m.workspaceOffset
						if axis == tabs {
							got = m.tabOffset
						}
						if got != want {
							t.Fatalf("viewport wheel waited behind native scroll: offset=%d want=%d", got, want)
						}
					}
				}
				if len(q.deferred) != 1 || q.deferred[0] != native || m.State.Active != 0 || m.current().Active != 0 || m.focus != axis {
					t.Fatal("viewport wheel lost the native target, changed selection/focus or entered replay")
				}
				// Selection changes still wait behind native input targeting the
				// current request, even though viewport scrolling is independent.
				m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
				if m.State.Active != 0 || len(q.deferred) != 2 {
					t.Fatal("selection overtook the native wheel")
				}
			})
		}
	}
}

func TestWorkspaceWheelPaintsWithoutTakingEditorFocus(t *testing.T) {
	m := activationNavigationFixture(workspaces)
	m.neovimEditor.activation.pending = false
	m.neovimEditor.activation.running = true
	m.contentFocus = actEditorResponse
	before := m.View().Content
	m.wheel(tea.Mouse{X: 4, Y: 5, Button: tea.MouseWheelDown})
	m.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: tea.MouseWheelDown})
	if m.workspaceOffset != 2 || m.contentFocus != actEditorResponse {
		t.Fatalf("workspace wheel: offset %d, focus %v; want offset 2 with the editor still focused", m.workspaceOffset, m.contentFocus)
	}
	if m.View().Content == before {
		t.Fatal("the frame did not show the scrolled workspaces")
	}
}

func TestViewportWheelDoesNotOvertakeQueuedLayoutInput(t *testing.T) {
	for _, action := range []tea.Msg{
		tea.WindowSizeMsg{Width: 72, Height: 14},
		tea.MouseClickMsg{X: 23, Y: 5, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: 8, Y: 5, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: 8, Y: 5, Button: tea.MouseLeft},
		tea.KeyPressMsg{Code: '5', Text: "5"},
		tea.PasteMsg{Content: "query Deferred { __typename }"},
	} {
		t.Run(fmt.Sprintf("%T", action), func(t *testing.T) {
			m := activationNavigationFixture(workspaces)
			m.Update(tea.MouseWheelMsg{X: 90, Y: 8, Button: tea.MouseWheelDown})
			m.Update(action)
			m.Update(tea.MouseWheelMsg{X: 4, Y: 5, Button: tea.MouseWheelDown})
			if m.workspaceOffset != 0 || len(m.neovimEditor.activation.deferred) != 3 {
				t.Fatal("viewport wheel overtook a queued action that can change its target")
			}
		})
	}
}

func TestQueuedResizePreservesHeldSelection(t *testing.T) {
	m := activationNavigationFixture(workspaces)
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 14})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	q := &m.neovimEditor.activation
	if m.State.Active != 1 || q.barrier || !q.viewportBarrier || len(q.deferred) != 1 {
		t.Fatal("queued size report fenced selection instead of only wheel hit geometry")
	}
}

func TestPendingNativeWorkHonorsRequestChoiceCapture(t *testing.T) {
	for _, method := range []bool{false, true} {
		for _, axis := range []region{workspaces, tabs} {
			t.Run(fmt.Sprintf("method=%t/axis=%d", method, axis), func(t *testing.T) {
				m := activationNavigationFixture(axis)
				m.request().dropdown = !method
				m.request().methodDropdown = method
				m.contentFocus = actRequestOperation
				if method {
					m.contentFocus = actRequestMethod
				}
				x, y := 4, 5
				if axis == tabs {
					x, y = 40, 0
				}
				m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
				if m.workspaceOffset != 0 || m.tabOffset != 0 {
					t.Fatal("request dropdown leaked wheel input to the background while native work was pending")
				}
			})
		}
	}
}

func TestDesktopSelectAllThenPasteIsOrdered(t *testing.T) {
	m := editorUsabilityFixture(t)
	original, err := os.ReadFile(requestDocumentPath(m.request().queryPath, "headers.json"))
	if err != nil {
		t.Fatal(err)
	}
	m.request().inputView = 1
	m.focusEditorPane("headers")
	m.syncEditorPanes()
	pane, ok := m.editorPane("headers")
	if !ok {
		t.Fatal("headers pane missing")
	}
	m.Update(tea.MouseClickMsg{X: pane.x + 5, Y: pane.y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: pane.x + 5, Y: pane.y + 1, Button: tea.MouseLeft})
	replacement := `{"X-Chain":"new"}`
	// A preceding desktop replacement can leave the native engine in niI:
	// temporary Normal mode while restarting Insert. It is a real input state.
	if _, err := m.neovimEditor.client.Input("\x1c\x0ei\x0f"); err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return mode == "niI"
	})
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	selected := false
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		selected = strings.ContainsAny(mode[:1], "vVsS\x13\x16")
		docs := editorDocuments(t, m)
		return selected || strings.Contains(docs["headers"], "gggH")
	})
	if !selected {
		t.Fatal("Select All inserted mapping text from temporary Normal mode")
	}
	m.Update(tea.PasteMsg{Content: replacement})
	editorLua(t, m, `vim.api.nvim_feedkeys('', 'mx!', false)`, nil)
	after := editorDocuments(t, m)
	if after["headers"] != replacement {
		t.Fatalf("click/Select All/Paste was reordered: %q", after["headers"])
	}
	if _, err := m.executeEditorBinding(editorCommand{ID: "undo"}); err != nil {
		t.Fatal(err)
	}
	editorLua(t, m, `vim.api.nvim_feedkeys('', 'mx!', false)`, nil)
	restored := editorDocuments(t, m)
	if restored["headers"] != strings.TrimSuffix(string(original), "\n") {
		t.Fatalf("replacement undo did not restore source: %q", restored["headers"])
	}
}

func TestSelectionDuringNativeWorkStartsTheLatestActivation(t *testing.T) {
	m := hostFixture(t)
	m.focus = workspaces
	m.contentFocus = actNone
	m.State.Workspaces = append(m.State.Workspaces, Workspace{ID: "latest", Name: "Latest", Tabs: []Tab{{ID: "only", Name: "Only"}}})
	p := m.neovimEditor
	p.activation.running = true
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.State.Active != 1 {
		t.Fatal("selection did not advance")
	}
	if !p.activation.pending || p.activation.work == nil {
		t.Fatal("the newly selected request was left without an activation")
	}
}

func TestDocumentInitializationRetriesAfterLeavingFailedOwner(t *testing.T) {
	m := hostFixture(t)
	p := m.neovimEditor
	p.activation.running = true
	m.State.Workspaces = append(m.State.Workspaces, Workspace{ID: "blocked", Name: "Blocked", Tabs: []Tab{{ID: "only", Name: "Only"}}})
	block := filepath.Join(p.root, "workspaces", "blocked")
	if err := os.WriteFile(block, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	m.State.Active = 1
	failed := m.prepareEditorDocuments()().(editorDocumentsReady)
	if failed.err == nil {
		t.Fatal("fixture did not fail source initialization")
	}
	m.receiveEditorDocuments(failed)
	if m.syncEditorPanes() != nil {
		t.Fatal("unchanged failed initialization retried automatically")
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	m.State.Active = 0
	m.syncEditorPanes()
	m.State.Active = 1
	retry := m.syncEditorPanes()
	if retry == nil {
		t.Fatal("reselecting the repaired owner did not retry initialization")
	}
	ready := retry().(editorDocumentsReady)
	if ready.err != nil {
		t.Fatal(ready.err)
	}
	m.receiveEditorDocuments(ready)
	if m.request().queryPath == "" {
		t.Fatal("successful retry did not install its source identity")
	}
}

func TestDuplicateInitialSizeStillStartsMissingNativePanes(t *testing.T) {
	m := hostFixture(t)
	p := m.neovimEditor
	p.activation.running = true
	p.paneConfig, p.paneIdentity, p.active = paneSignature{}, paneSignature{}, ""
	m.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	if !p.activation.pending || p.activation.work == nil {
		t.Fatal("known terminal dimensions prevented native bootstrap")
	}
}

func TestDialogReturnDeliversNativeActivation(t *testing.T) {
	for _, preview := range []bool{false, true} {
		t.Run(fmt.Sprint(preview), func(t *testing.T) {
			m := hostFixture(t)
			m.contentFocus = actNone
			if preview {
				m.openResponseDetails()
			} else {
				m.openEnvironmentEditor()
			}
			p := m.neovimEditor
			p.activation.running = true
			_, command := m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
			var completed bool
			var deliver func(tea.Cmd)
			deliver = func(command tea.Cmd) {
				if command == nil {
					return
				}
				switch result := command().(type) {
				case tea.BatchMsg:
					for _, child := range result {
						deliver(child)
					}
				case editorActivation:
					m.receiveEditorActivation(result)
					completed = true
					// Update's deferred step: replay what the activation held back,
					// among it the redraw the native work produced.
					deliver(m.replayEditorActions())
				case editorReplay:
					_, next := m.Update(result)
					deliver(next)
				}
			}
			deliver(command)
			if !completed || p.activation.pending || p.active != m.request().queryPath {
				t.Fatalf("dialog return lost native completion: delivered=%t pending=%t active=%q", completed, p.activation.pending, p.active)
			}
			if m.queueDuringEditorActivation(tea.MouseClickMsg{X: 95, Y: 2, Button: tea.MouseLeft}) {
				t.Fatal("dialog return left later actions queued")
			}
		})
	}
}

// Input held back while a request's documents were installed is applied, in
// order, in the update that finishes the installation, so the new request and
// everything typed meanwhile paint as one frame. Replaying one held message
// per command painted a frame for each, about 5 ms apart, after a tab switch.
func TestActivationAppliesHeldInputInOneUpdate(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: "Second", Tabs: []Tab{{Name: "Only"}}})
	m.focus, m.contentFocus = workspaces, actNone
	p := m.neovimEditor
	p.activation.pending = true
	width := m.sidebarWidth()
	toggle := target(t, m, actSidebarToggle, 0)
	m.Update(tea.MouseClickMsg{X: toggle.x, Y: toggle.y, Button: tea.MouseLeft}) // held: clicks keep their order
	m.Update(tea.MouseReleaseMsg{X: toggle.x, Y: toggle.y, Button: tea.MouseLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown}) // held behind them
	if !m.sidebarCollapsed() && m.sidebarWidth() == width && m.State.Active == 0 && len(p.activation.deferred) == 3 {
		// held, as expected
	} else {
		t.Fatalf("input applied during the installation: sidebar %d, workspace %d, held %d", m.sidebarWidth(), m.State.Active, len(p.activation.deferred))
	}
	m.Update(editorActivation{owner: m.request(), active: p.active, windows: p.windows, width: p.width, height: p.height,
		identity: p.paneIdentity, signature: p.paneConfig})
	if n := len(p.activation.deferred); n != 0 || !m.sidebarCollapsed() || m.State.Active != 1 {
		t.Fatalf("after the installation: %d held, sidebar collapsed %v, workspace %d; want none held, collapsed, workspace 1",
			n, m.sidebarCollapsed(), m.State.Active)
	}
}

// Replacing a selection by pasting runs as keys Neovim feeds itself, after the
// paste's call returns. A call the host makes next (Send reading the
// documents, Close saving them) runs those keys first, so it sees the paste.
// Send read the old Variables when Ctrl+J followed a paste in one read.
func TestCallAfterAPasteOverASelectionSeesThePaste(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focusEditorPane("variables")
	m.syncEditorPanes()
	drainEditorWriter(t, m)
	// Select All, the paste and Send as one read delivers them: no wait.
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	replacement := `{"c": "IN"}`
	m.Update(tea.PasteMsg{Content: replacement})
	documents, err := m.neovimEditor.readSendDocuments(m.request().queryPath)
	if err != nil {
		t.Fatal(err)
	}
	if documents["variables"] != replacement {
		got := documents["variables"]
		t.Fatalf("Send read Variables %q (%d bytes) right after the paste, want %q", got[:min(len(got), 24)], len(got), replacement)
	}
	var mode string
	editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
	if mode != "i" {
		t.Fatalf("mode %q after the paste, want Insert", mode)
	}
}
