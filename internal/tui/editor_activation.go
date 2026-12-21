package tui

import (
	"fmt"
	ed "github.com/veloql/veloql/internal/editor"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Pane installation may read documents and durably evict native buffers. Run
// that work as a Bubble Tea command, with at most one installation in flight.
// Selection itself stays on the event loop and processes every arrow event.
type editorActivation struct {
	// flushAt is Neovim's redraw count when the installation returned: a
	// frame after it shows the installed documents.
	flushAt             uint64
	headers             *string
	environmentContext  environmentSignature
	owner               *requestLayout
	windows             map[string]int
	width, height       int
	identity, signature paneSignature
	active              string
	owners              []*requestLayout
	trim                editorTrimResult
	err                 error
}
type editorReplay struct{ msg tea.Msg }
type editorQuitRequested struct{}

type editorActivationQueue struct {
	responseOwner                        *requestLayout
	responseKey                          string
	responseReady                        bool
	work                                 *editorWork
	documentFailure                      *requestLayout
	failedSignature                      paneSignature
	running, pending, replaying, barrier bool
	viewportBarrier                      bool
	draining                             bool // replayEditorActions is applying held messages
	deferred                             []tea.Msg
}

func (m *Model) receiveEditorActivation(result editorActivation) {
	p := m.neovimEditor
	p.activation.pending = false
	p.activation.work = nil
	if editorHandedBack(result.err) {
		// Not a failure: the installation is queued behind a command Neovim
		// is finishing in the installed document (or behind a request it has
		// not answered), and may still run. The installed document stays
		// displayed and takes the key that ends the command; the resync
		// installs this request. failedSignature is only for real failures,
		// which would repeat on every Update.
		m.status = result.err.Error()
		m.holdEditorDocument(result.active)
		m.switchFailed()
		return
	}
	if result.err != nil {
		p.activation.failedSignature = result.signature
		p.active, p.paneConfig, p.paneIdentity = "", paneSignature{}, paneSignature{}
		p.windows, p.holding = nil, false
		m.status = result.err.Error()
		m.switchFailed()
		return
	}
	p.activation.failedSignature = paneSignature{}
	p.holding = false
	if result.environmentContext != (environmentSignature{}) {
		m.environmentContext = result.environmentContext
	}
	if result.headers != nil {
		if result.owner.composer == nil {
			result.owner.composer = newComposerState()
		}
		result.owner.composer.activationHeaders = result.headers
	}
	p.windows = result.windows
	p.width, p.height = result.width, result.height
	p.paneIdentity, p.paneConfig, p.active = result.identity, result.signature, result.active
	m.switchInstalled(result.active, result.flushAt)
	if result.owners != nil {
		m.receiveEditorTrim(result.owner, result.owners, result.trim)
	}
}

// While native work is in flight, navigation can advance without touching the
// native engine. Other actions retain their arrival order, so typing, clicks,
// Save and Close cannot accidentally target the previously installed document.
func (m *Model) queueDuringEditorActivation(msg tea.Msg) bool {
	p := m.neovimEditor
	if p == nil {
		return false
	}
	q := &p.activation
	if !q.pending && !q.replaying && len(q.deferred) == 0 {
		return false
	}
	if !m.dialogOpen() && !m.request().dropdown && !m.request().methodDropdown {
		// A queued native wheel must retain its request/order, but it cannot
		// change host geometry or focus. Independent viewport wheels can still
		// apply now. Replaying them one at a time composed a scene per event,
		// leaving seconds of sidebar travel after a cross-pane gesture ended.
		if wheel, ok := msg.(tea.MouseWheelMsg); ok && !q.viewportBarrier {
			point := wheel.Mouse()
			if m.environmentEditorOpen() == nil && ((point.X >= 0 && point.X < m.sidebarWidth() && point.Y >= 2 && point.Y < m.height-3) || (point.X >= m.sidebarWidth() && point.X < m.width && point.Y >= 0 && point.Y < tabBarHeight)) {
				m.wheel(point)
				return true
			}
			if m.environmentEditorOpen() == nil {
				if handled, _ := m.updateComposer(wheel); handled {
					return true
				}
			}
			owner := m.request().queryPath
			if m.environmentEditorOpen() != nil {
				owner = m.environmentDocumentPath()
			}
			if !q.pending && !q.barrier && p.active != "" && p.active == owner {
				if m.scrollEditorViewport(point) || m.environmentEditorOpen() != nil {
					p.pendingBinding = ""
					return true
				}
			}
		}
		if motion, ok := msg.(tea.MouseMotionMsg); ok && m.contentFocus == actNone && !q.barrier && motion.Button == tea.MouseNone {
			m.pointer, m.pointerKnown = motion.Mouse(), true
			m.hoverSuppressed = false
			return true
		}
		if key, ok := msg.(tea.KeyPressMsg); ok && m.contentFocus == actNone && !q.barrier && m.applyActivationNavigation(key) {
			m.queryStateCurrent = false
			return true
		}
	}
	switch msg.(type) {
	case tea.WindowSizeMsg:
		// Resize changes wheel hit geometry, not request selection. Keep held
		// navigation available even when the initial size arrives during a
		// blocked native activation.
		q.viewportBarrier = true
	case tea.MouseWheelMsg:
		q.barrier = true
	case tea.KeyPressMsg, tea.PasteMsg, tea.MouseClickMsg, tea.MouseReleaseMsg, editorQuitRequested:
		q.barrier, q.viewportBarrier = true, true
	case tea.MouseMotionMsg:
		// Optional hover has no document action to order before selection. Keep
		// its pointer update, but do not let it fence subsequent navigation.
		if msg.(tea.MouseMotionMsg).Button != tea.MouseNone {
			q.barrier, q.viewportBarrier = true, true
		}
	}
	q.deferred = append(q.deferred, msg)
	return true
}

// replayEditorActions applies, in arrival order, the messages held back while
// native work ran, as far as that work no longer holds them: all in the
// update that released them, so they paint once with it (docs/spec.md,
// render pipeline). A replayed message that starts new native work holds the
// rest again.
func (m *Model) replayEditorActions() tea.Cmd {
	p := m.neovimEditor
	if p == nil || p.activation.draining {
		return nil
	}
	p.activation.draining = true
	defer func() { p.activation.draining = false }()
	var cmds []tea.Cmd
	for !m.quitting {
		msg, ok := m.nextEditorReplay()
		if !ok {
			break
		}
		p.activation.replaying = true
		_, cmd := m.update(editorReplay{msg})
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// nextEditorReplay takes the next held message that may run now.
func (m *Model) nextEditorReplay() (tea.Msg, bool) {
	q := &m.neovimEditor.activation
	if len(q.deferred) == 0 {
		if !q.pending {
			q.barrier, q.viewportBarrier = false, false
		}
		return nil, false
	}
	index := 0
	if q.pending {
		// A native completion queued during frame composition releases this gate.
		// It is work completion, not an input action, and must not wait behind it.
		index = -1
		for i, msg := range q.deferred {
			switch msg.(type) {
			case editorActivation, editorDocumentsReady:
				index = i
			}
			if index >= 0 {
				break
			}
		}
		if index < 0 {
			return nil, false
		}
	}
	msg := q.deferred[index]
	q.deferred = append(q.deferred[:index], q.deferred[index+1:]...)
	return msg, true
}

// Disk initialization owns a private model containing only this request. It
// cannot mutate selection or any live owner. Its result is applied on Update
// before native pane installation is planned for the latest selected request.
type editorDocumentsReady struct {
	owner              *requestLayout
	workspace, tab     int
	workspaceID, tabID string
	layout             requestLayout
	responseReady      bool
	owners             []*requestLayout
	trim               editorTrimResult
	ownsNative         bool
	status             string
	err                error
}

func (m *Model) prepareEditorDocuments() tea.Cmd {
	p := m.neovimEditor
	owner := m.request()
	if p.activation.documentFailure == owner {
		return nil
	}
	wi, ti := m.State.Active, m.current().Active
	w, t := m.current(), m.current().Tabs[ti]
	layout := *owner
	layout.pathKeys = nil
	isolated := New(State{Workspaces: []Workspace{{ID: w.ID, Name: w.Name, Tabs: []Tab{{ID: t.ID, Name: t.Name, Host: &layout}}}}})
	isolated.neovimEditor = &neovimEditor{root: p.root, client: p.client, active: p.active}
	owners, plan := m.editorTrimPlan()
	for i, owner := range owners {
		if owner.queryPath == p.active {
			plan[i]["pinned"] = true
		}
	}
	p.activation.pending = true
	return m.startEditorWork(func() tea.Msg {
		markLatency("documents begin")
		err := isolated.ensureEditorFile()
		markLatency("documents files")
		ready := true
		ownsNative := err == nil && !layout.responseCollapsed && (layout.responseAvailable || layout.responseSnapshot != nil || layout.responseLoadErr != "" || strings.HasPrefix(layout.responseErr, responseLoadErrorPrefix))
		var trim editorTrimResult
		if err == nil && !layout.responseCollapsed {
			ready = isolated.prepareDisplayedResponse()
		}
		markLatency("documents response")
		if ownsNative {
			if trimErr := p.client.Call(ed.FnTrimRequests, &trim, plan, inactiveEditorRequests, inactiveEditorBytes); trimErr != nil {
				trim.Failure = trimErr.Error()
				trim.NeedsTrim = true
			}
		}
		markLatency("documents trim")
		return editorDocumentsReady{owners: owners, trim: trim, ownsNative: ownsNative, responseReady: ready, status: isolated.status, owner: owner, workspace: wi, tab: ti, workspaceID: isolated.current().ID, tabID: isolated.current().Tabs[0].ID, layout: layout, err: err}
	})
}

func (m *Model) receiveEditorDocuments(result editorDocumentsReady) {
	p := m.neovimEditor
	p.activation.pending = false
	p.activation.work = nil
	if result.err != nil {
		p.activation.documentFailure = result.owner
		m.status = result.err.Error()
		return
	}
	p.activation.documentFailure = nil
	w := &m.State.Workspaces[result.workspace]
	if w.ID != result.workspaceID {
		m.MarkSessionDirty()
	}
	w.ID = result.workspaceID
	w.Tabs[result.tab].ID = result.tabID
	r, next := result.owner, result.layout
	r.queryPath = next.queryPath
	r.responseSnapshot, r.responseAvailable = next.responseSnapshot, next.responseAvailable
	r.responseStatus, r.responseGeneration = next.responseStatus, next.responseGeneration
	r.responsePhase, r.responseErr = next.responsePhase, next.responseErr
	r.responsePreparedID, r.responseLoadErr, r.responseFailureView = next.responsePreparedID, next.responseLoadErr, next.responseFailureView
	p.activation.responseOwner = r
	p.activation.responseKey = editorResponseKey(r)
	p.activation.responseReady = result.responseReady
	if r == m.request() && result.status != "Ready" {
		m.status = result.status
	}
	m.registerEditorRequest(r)
	if result.ownsNative {
		m.receiveEditorTrim(r, result.owners, result.trim)
	}
	m.MarkRequestDirty(result.workspace, result.tab)
}

// Work starts when it is authorized, independently of whether Bubble Tea is
// still accepting completion messages. Shutdown can always join it before the
// final save or closing the native client.
type editorWork struct {
	done   chan struct{}
	result tea.Msg
}

func (m *Model) startEditorWork(run func() tea.Msg) tea.Cmd {
	work := &editorWork{done: make(chan struct{})}
	m.neovimEditor.activation.work = work
	go func() { defer close(work.done); work.result = run() }()
	return func() tea.Msg { <-work.done; return work.result }
}
func (m *Model) finishEditorWork() {
	p := m.neovimEditor
	if work := p.activation.work; work != nil {
		<-work.done
		switch result := work.result.(type) {
		case editorActivation:
			m.receiveEditorActivation(result)
		case editorDocumentsReady:
			m.receiveEditorDocuments(result)
		}
	}
}

func editorResponseKey(r *requestLayout) string {
	return fmt.Sprint(r.queryPath, r.responseView, displayedResponseID(r.responseSnapshot), r.responseGeneration)
}
func (m *Model) needsEditorResponsePreparation() bool {
	r := m.request()
	q := &m.neovimEditor.activation
	if r.responseCollapsed || (r.responseSnapshot == nil && !r.responseAvailable && r.responseLoadErr == "" && !strings.HasPrefix(r.responseErr, responseLoadErrorPrefix)) {
		return false
	}
	if r.responsePreparedID == displayedResponseID(r.responseSnapshot) {
		return false
	}
	return q.responseOwner != r || q.responseKey != editorResponseKey(r)
}

// applyActivationNavigation applies a held navigation key at once while a tab
// activation is pending: selection in panes 1 and 2, tab switching and the
// sidebar. Every other key waits for the activation.
func (m *Model) applyActivationNavigation(msg tea.KeyPressMsg) bool {
	p := m.neovimEditor
	if p.pendingBinding != "" || m.textLevel() {
		return false
	}
	key := normalizeEditorKey(msg.String())
	switch key {
	case "up", "down", "left", "right", "h", "j", "k", "l", "home", "end", "pgup", "pgdown":
		m.status = "Ready"
		handled, _ := m.paneLocalKey(msg)
		return handled
	}
	command := m.paneCommand("pane", key)
	if command == nil {
		return false
	}
	switch command.ID {
	case "next_tab", "next_tab_alt", "prev_tab", "prev_tab_alt", "sidebar", "pane_next", "pane_prev", "pane_1", "pane_2":
		m.runPaneCommand(*command)
		return true
	}
	return false
}

func activationNavigationInput(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseWheelMsg:
		return true
	}
	return false
}

func (m *Model) editorInputPending() bool {
	if m.quitting || m.neovimEditor == nil {
		return false
	}
	q := &m.neovimEditor.activation
	return q.pending || q.replaying || len(q.deferred) > 0
}
