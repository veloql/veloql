package tui

import (
	"encoding/json"
	"fmt"
	"github.com/veloql/veloql/internal/core"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Request metadata is separate from the native editor documents.
type savedRequest struct {
	TaskLayouts                                           taskLayoutState `json:"task_layouts,omitzero"`
	ResponsePhase                                         string          `json:"response_phase,omitempty"`
	ResponseGeneration                                    uint64          `json:"response_generation,omitempty"`
	ResponseErr                                           string          `json:"response_err,omitempty"`
	ComposerWidth                                         int             `json:"composer_width,omitempty"`
	ComposerCollapsed                                     bool            `json:"composer_collapsed,omitempty"`
	ComposerInfoCollapsed                                 bool            `json:"composer_info_collapsed,omitempty"`
	ComposerInfoSplit                                     int             `json:"composer_info_split,omitempty"`
	URL                                                   string          `json:"url"`
	URLCursor                                             int             `json:"url_cursor"`
	Method                                                int             `json:"method"`
	Operation                                             string          `json:"operation,omitempty"`
	ResponseView                                          int             `json:"response_view"`
	InputView                                             int             `json:"input_view"`
	ResponseStatus                                        string          `json:"response_status,omitempty"`
	QueryWidth, EditorHeight                              int
	QueryCollapsed, ResponseCollapsed, VariablesCollapsed bool
}

func requestMetadataValue(r *requestLayout) savedRequest {
	if r == nil {
		return savedRequest{}
	}
	operation := r.savedOperation
	if r.operation >= 0 && r.operation < len(r.operations) {
		operation = r.operations[r.operation]
	}
	request := savedRequest{
		TaskLayouts: r.taskLayouts.snapshot(r),
		URL:         r.url.Value(), URLCursor: r.url.Position(),
		Method: r.method, Operation: operation,
		ResponseView: r.responseView, InputView: r.inputView,
		QueryWidth: r.queryWidth, EditorHeight: r.editorHeight,
		QueryCollapsed: r.queryCollapsed, ResponseCollapsed: r.responseCollapsed,
		VariablesCollapsed: r.variablesCollapsed,
		ResponseStatus:     r.responseStatus, ResponsePhase: string(r.responsePhase),
		ResponseGeneration: r.responseGeneration, ResponseErr: r.responseErr,
	}
	if c := r.composer; c != nil {
		request.ComposerCollapsed = c.collapsed
		request.ComposerInfoCollapsed = c.infoCollapsed
		request.ComposerInfoSplit = c.infoSplit
		request.ComposerWidth = c.width
	}
	return request
}
func requestMetadata(r *requestLayout) *savedRequest {
	if r == nil {
		return nil
	}
	value := requestMetadataValue(r)
	return &value
}

type sessionOwner struct{ workspace, tab int }

type sessionObservation struct {
	workspace, tab int
	name, id       string
	present        bool
	request        savedRequest
}

func (m *Model) observeSession() sessionObservation {
	w := m.current()
	t := w.Tabs[w.Active]
	return sessionObservation{m.State.Active, w.Active, t.Name, t.ID, layoutOf(t.Host) != nil, requestMetadataValue(layoutOf(t.Host))}
}

func init() {
	core.EncodeRequest = func(host any) (json.RawMessage, error) {
		request := requestMetadata(layoutOf(host))
		if request == nil {
			return nil, nil
		}
		return json.Marshal(request)
	}
}

// restoreRequestLayout builds a tab's request layout from the metadata the
// store loaded with it, once, when the host takes the session.
func restoreRequestLayout(t *Tab) {
	if t.Host != nil || len(t.Request) == 0 {
		return
	}
	var s savedRequest
	if err := json.Unmarshal(t.Request, &s); err != nil {
		return
	}
	{
		r := newRequestLayout()
		r.taskLayouts = s.TaskLayouts
		if r.taskLayouts.Active < 0 || r.taskLayouts.Active >= len(taskLayoutNames) {
			r.taskLayouts = taskLayoutState{}
		}
		r.composer = newComposerState()
		r.composer.collapsed = s.ComposerCollapsed
		r.composer.infoCollapsed = s.ComposerInfoCollapsed
		r.composer.infoSplit = s.ComposerInfoSplit
		r.composer.width = s.ComposerWidth
		r.url.SetValue(s.URL)
		r.url.SetCursor(s.URLCursor)
		r.method = min(max(0, s.Method), len(requestMethods)-1)
		r.responseView = min(max(0, s.ResponseView), 1)
		r.inputView = min(max(0, s.InputView), 1)
		r.responseStatus = s.ResponseStatus
		r.responseGeneration = s.ResponseGeneration
		r.responsePhase, r.responseErr = core.RestoredAttempt(s.ResponsePhase, s.ResponseErr)
		r.responsePending = false
		r.savedOperation = s.Operation
		r.queryWidth = s.QueryWidth
		r.editorHeight = s.EditorHeight
		r.queryCollapsed = s.QueryCollapsed
		r.responseCollapsed = s.ResponseCollapsed
		r.variablesCollapsed = s.VariablesCollapsed
		if r.queryCollapsed {
			r.responseCollapsed = false
		}
		t.Host = r
	}
}

// MarkSessionDirty invalidates structural metadata (create, close, rename,
// reorder, duplicate, or mutations to inactive workspace records). Call on the
// model goroutine after a successful mutation. Update publishes it immediately.
func (m *Model) MarkSessionDirty() { m.sessionStructureDirty = true }

// MarkRequestDirty captures one owner after a committed asynchronous mutation.
// Indices are resolved by the caller using stable workspace/request identities.
func (m *Model) MarkRequestDirty(workspace, tab int) {
	if m.sessionSnapshot == nil || m.sessionStructureDirty {
		m.MarkSessionDirty()
		return
	}
	if workspace < 0 || workspace >= len(m.State.Workspaces) {
		return
	}
	w := m.State.Workspaces[workspace]
	if tab < 0 || tab >= len(w.Tabs) {
		return
	}
	if workspace >= len(m.sessionSnapshot.Workspaces) || m.sessionSnapshot.Workspaces[workspace].Tabs.size != len(w.Tabs) {
		m.MarkSessionDirty()
		return
	}
	t := w.Tabs[tab]
	if layoutOf(t.Host) != nil {
		m.sessionOwners[layoutOf(t.Host)] = sessionOwner{workspace, tab}
	}
	old := m.sessionSnapshot.Workspaces[workspace].Tabs.at(tab)
	next := sessionTab{t.Name, t.ID, requestMetadata(layoutOf(t.Host))}
	if sameSessionTab(old, &next) {
		return
	}
	m.copySessionSnapshot()
	sw := *m.sessionSnapshot.Workspaces[workspace]
	sw.Tabs = sw.Tabs.replace(tab, &next)
	m.sessionSnapshot.Workspaces[workspace] = &sw
	m.sessionDirty++
}
func sameSessionTab(a, b *sessionTab) bool {
	if a.Name != b.Name || a.ID != b.ID {
		return false
	}
	if a.Request == nil || b.Request == nil {
		return a.Request == nil && b.Request == nil
	}
	return *a.Request == *b.Request
}
func (m *Model) copySessionSnapshot() {
	s := *m.sessionSnapshot
	s.Workspaces = append([]*sessionWorkspace(nil), s.Workspaces...)
	m.sessionSnapshot = &s
}

// EnableSessionPersistence starts metadata persistence without disk I/O on the
// input path. Initial storage errors arrive through the same acknowledgement path.
func (m *Model) EnableSessionPersistence(path string) error {
	if err := m.State.Validate(); err != nil {
		return err
	}
	m.sessionPath = path
	m.sessionWriter = newSessionWriter(func(s *sessionSnapshot) error {
		// This machine-owned file is replaced frequently. Indenting the entire
		// cached tab tree again adds CPU and I/O without changing its schema.
		data, err := json.Marshal(s)
		if err != nil {
			return err
		}
		return atomicWriteFile(path, data)
	})
	m.sessionWriter.sync = func() error {
		for _, name := range []string{path, filepath.Dir(path)} {
			if err := syncPath(name); err != nil {
				return fmt.Errorf("sync session metadata: %w", err)
			}
		}
		return nil
	}
	m.MarkSessionDirty()
	m.captureSession(false)
	m.submitSession()
	return nil
}

// captureSession compares constant-size host/active metadata. It never encodes
// JSON or visits other tabs unless a structural mutation explicitly invalidates
// them. Dragging defers geometry publication until release or final flush.
func (m *Model) captureSession(final bool) {
	if m.sessionWriter == nil {
		return
	}
	if !final && (m.resizingRequest != actNone || m.resizingSidebar) {
		return
	}
	ui := savedUI{SidebarSize: m.sidebarSize, WorkspaceOffset: m.workspaceOffset, TabOffset: m.tabOffset, TabsFocused: m.focus == tabs, ContentFocus: m.contentFocus.String()}
	if m.sessionSnapshot == nil || m.sessionStructureDirty || len(m.sessionSnapshot.Workspaces) != len(m.State.Workspaces) {
		s := &sessionSnapshot{EnvironmentPreview: m.State.EnvironmentPreview, VimMode: m.State.VimMode, Active: m.State.Active, UI: copySavedUI(ui)}
		m.sessionOwners = make(map[*requestLayout]sessionOwner)
		for wi, w := range m.State.Workspaces {
			for ti, t := range w.Tabs {
				if layoutOf(t.Host) != nil {
					m.sessionOwners[layoutOf(t.Host)] = sessionOwner{wi, ti}
				}
			}
			s.Workspaces = append(s.Workspaces, &sessionWorkspace{w.Environment, w.ID, w.Name, buildSessionTabs(w.Tabs), w.Active})
		}
		m.sessionSnapshot = s
		m.sessionStructureDirty = false
		m.sessionDirty++
	} else {
		s := m.sessionSnapshot
		if s.EnvironmentPreview != m.State.EnvironmentPreview || s.VimMode != m.State.VimMode || s.Active != m.State.Active || *s.UI != ui {
			m.copySessionSnapshot()
			s = m.sessionSnapshot
			s.EnvironmentPreview = m.State.EnvironmentPreview
			s.VimMode = m.State.VimMode
			s.Active = m.State.Active
			s.UI = copySavedUI(ui)
			m.sessionDirty++
		}
		wi := m.State.Active
		w := m.State.Workspaces[wi]
		sw := m.sessionSnapshot.Workspaces[wi]
		if sw.ID != w.ID || sw.Name != w.Name || sw.Environment != w.Environment || sw.Active != w.Active || sw.Tabs.size != len(w.Tabs) {
			m.copySessionSnapshot()
			copy := *sw
			copy.ID = w.ID
			copy.Name = w.Name
			copy.Environment = w.Environment
			copy.Active = w.Active
			if copy.Tabs.size != len(w.Tabs) {
				copy.Tabs = buildSessionTabs(w.Tabs)
			}
			m.sessionSnapshot.Workspaces[wi] = &copy
			m.sessionDirty++
		}
		// The active observation avoids even a tree lookup for unchanged events.
		observed := m.observeSession()
		if observed != m.sessionObserved {
			m.MarkRequestDirty(wi, w.Active)
		}
	}
	m.sessionObserved = m.observeSession()
	if m.State.UI == nil || *m.State.UI != ui {
		m.State.UI = copySavedUI(ui)
	}
}
func (m *Model) submitSession() {
	if m.sessionWriter == nil || m.sessionSubmitted == m.sessionDirty {
		return
	}
	// A previously submitted snapshot is never modified, including its revision.
	s := *m.sessionSnapshot
	s.revision = m.sessionDirty
	m.sessionSnapshot = &s
	m.sessionSubmitted = m.sessionDirty
	m.sessionWriter.submit(&s)
}
func (m *Model) updateSessionPersistence(msg tea.Msg) tea.Cmd {
	// Result handlers run before this defer. Refresh the owning record even when
	// another tab/workspace is selected. The index is rebuilt on structural changes.
	var owner *requestLayout
	switch result := msg.(type) {
	case editorHTTPResult:
		owner = m.findRequestByPath(result.queryPath)
	case editorHTTPCommitted:
		owner = m.findRequestByPath(result.queryPath)
	}
	if owner != nil && !owner.disposed {
		if index, ok := m.sessionOwners[owner]; ok {
			m.MarkRequestDirty(index.workspace, index.tab)
		}
	}

	if ack, ok := msg.(sessionAck); ok {
		m.sessionWaiting = false
		if ack.Err != nil {
			m.status = "Save session: " + ack.Err.Error()
		} else {
			m.sessionAcknowledged = max(m.sessionAcknowledged, ack.Revision)
			if ack.Revision >= m.sessionDirty && strings.HasPrefix(m.status, "Save session:") {
				m.status = "Session saved"
			}
		}
	}
	m.captureSession(false)
	m.submitSession()
	if m.sessionWriter != nil && !m.sessionWaiting {
		m.sessionWriter.mu.Lock()
		ready := m.sessionWriter.running || len(m.sessionWriter.acks) > 0
		m.sessionWriter.mu.Unlock()
		if ready {
			m.sessionWaiting = true
			return m.sessionWriter.waitAck()
		}
	}
	return nil
}

// SaveSession explicitly retries dirty metadata without waiting for disk I/O.
func (m *Model) SaveSession() tea.Cmd {
	m.captureSession(false)
	m.submitSession()
	if m.sessionWriter != nil && m.sessionAcknowledged < m.sessionDirty {
		m.sessionWriter.submit(m.sessionSnapshot)
	}
	return m.updateSessionPersistence(nil)
}

// flushSessionMetadata is the shutdown barrier. It captures final drag geometry
// and drains the writer through the latest revision, returning terminal failures.
func (m *Model) flushSessionMetadata() error {
	if m.sessionWriter == nil {
		return nil
	}
	m.captureSession(true)
	m.submitSession()
	revision, err := m.sessionWriter.flush(m.sessionSnapshot)
	m.sessionAcknowledged = max(m.sessionAcknowledged, revision)
	return err
}

func copySavedUI(ui savedUI) *savedUI { return &ui }

// Focus identifiers were renamed; existing sessions keep their selected editor.
func restoredEditorFocus(focus string) string {
	switch focus {
	case "prototype-editor":
		return "editor-query"
	case "prototype-variables":
		return "editor-variables"
	case "prototype-headers":
		return "editor-headers"
	case "prototype-response":
		return "editor-response"
	default:
		return focus
	}
}
