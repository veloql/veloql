package tui

import tea "charm.land/bubbletea/v2"

// Fixed value records keep active session observation comparable and constant-size.
// Zero values are omitted from old/unmodified requests; no document data lives here.
type taskLayoutState struct {
	Used   bool          `json:"used"`
	Active int           `json:"active"`
	Saved  [4]paneLayout `json:"saved"`
}
type paneLayout struct {
	Valid                                              bool
	QueryWidth, EditorHeight, ComposerWidth, InfoSplit int
	QueryCollapsed, ResponseCollapsed, InputsCollapsed bool
	ComposerCollapsed, InfoCollapsed                   bool
	InputView, ResponseView                            int
}

var taskLayoutNames = [...]string{"Manual", "Compose", "Inspect", "Explore"}

func capturePaneLayout(r *requestLayout) paneLayout {
	v := paneLayout{Valid: true, QueryWidth: r.queryWidth, EditorHeight: r.editorHeight,
		QueryCollapsed: r.queryCollapsed, ResponseCollapsed: r.responseCollapsed,
		InputsCollapsed: r.variablesCollapsed, InputView: r.inputView, ResponseView: r.responseView}
	if c := r.composer; c != nil {
		v.ComposerWidth = c.width
		v.InfoSplit, v.ComposerCollapsed, v.InfoCollapsed = c.infoSplit, c.collapsed, c.infoCollapsed
	}
	return v
}
func (s taskLayoutState) snapshot(r *requestLayout) taskLayoutState {
	if s.Used && s.Active >= 0 && s.Active < len(s.Saved) {
		s.Saved[s.Active] = capturePaneLayout(r)
	}
	return s
}

// applyTaskLayout applies task layout index. With focus it goes to the
// layout's pane, as Help › Layouts does; without (the cycle keys, which work
// only outside text panes) focus stays where it was, or moves to Tabs when its
// pane is hidden, so the next press never lands in a text pane.
func (m *Model) applyTaskLayout(index int, focus bool) tea.Cmd {
	if index < 0 || index >= len(taskLayoutNames) {
		return nil
	}
	if index == 3 && !m.composerEnabled {
		m.status = "Composer is unavailable"
		return nil
	}
	r := m.request()
	s := r.taskLayouts.snapshot(r)
	if !s.Used {
		s.Used = true
		s.Active = 0
		s.Saved[0] = capturePaneLayout(r)
	}
	v := s.Saved[index]
	if !v.Valid {
		v = paneLayout{Valid: true, ComposerCollapsed: true}
		switch index {
		case 1:
			v.ResponseCollapsed = true
		case 2:
			v.QueryCollapsed = true
		case 3:
			v.ResponseCollapsed = true
			v.ComposerCollapsed = false
			v.InputsCollapsed = true
		}
	}
	s.Active = index
	s.Saved[index] = v
	r.taskLayouts = s
	r.queryWidth, r.editorHeight = max(0, v.QueryWidth), max(0, v.EditorHeight)
	r.queryCollapsed, r.responseCollapsed, r.variablesCollapsed = v.QueryCollapsed, v.ResponseCollapsed, v.InputsCollapsed
	if r.queryCollapsed {
		r.responseCollapsed = false
	}
	r.inputView, r.responseView = min(max(v.InputView, 0), 1), min(max(v.ResponseView, 0), 1)
	c := m.composer()
	c.width, c.infoSplit = max(0, v.ComposerWidth), max(0, v.InfoSplit)
	c.collapsed, c.infoCollapsed = v.ComposerCollapsed, v.InfoCollapsed
	m.drag = nil
	m.resizingRequest = actNone
	m.resizingSidebar = false
	m.variablesHeaderPress = nil
	m.note(taskLayoutNames[index] + " layout · changes remembered for this request")
	if !focus {
		if index == 3 {
			m.refreshComposerDocument(false)
		}
		if !m.paneShown(m.currentPane()) {
			return m.focusPane(paneRequest)
		}
		return nil
	}
	switch index {
	case 1:
		return m.focusTaskEditor("query")
	case 2:
		return m.focusTaskEditor("response")
	case 3:
		return m.composerAction(actRequestComposer, 0)
	default:
		return m.setContentFocus(actRequestUrl)
	}
}

// Opening a document is explicit. Native focus/mode, view and undo handling stay
// in the existing pane adapter rather than being duplicated by presets or help.
func (m *Model) focusTaskEditor(name string) tea.Cmd {
	r := m.request()
	if name == "response" {
		r.responseCollapsed = false
	} else {
		r.queryCollapsed = false
		if name != "query" {
			r.variablesCollapsed = false
			r.inputView = 0
			if name == "headers" {
				r.inputView = 1
			}
		}
	}
	if m.neovimEditor != nil {
		return m.focusEditorPane(name)
	}
	if name == "response" {
		return m.setContentFocus(actRequestResponse)
	}
	return m.setContentFocus(actRequestQuery)
}
