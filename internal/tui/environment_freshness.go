package tui

import tea "charm.land/bubbletea/v2"

// An action waits for external freshness without blocking input. The owner and
// selected environment are checked before resuming; navigation cancels the
// continuation, but still permits publication of a global environment snapshot.
type environmentActionResult struct {
	freshness   environmentFreshnessResult
	action      string
	ownerPath   string
	environment string
	workspaceID string
}

func (m *Model) environmentActionCmd(action string) tea.Cmd {
	check := m.environmentFreshnessCmd()
	ownerPath, environment := m.request().queryPath, m.current().Environment
	return func() tea.Msg {
		return environmentActionResult{freshness: check().(environmentFreshnessResult), action: action, ownerPath: ownerPath, environment: environment}
	}
}

func (m *Model) environmentPickerCmd(workspace int) tea.Cmd {
	if workspace < 0 || workspace >= len(m.State.Workspaces) {
		return nil
	}
	w := &m.State.Workspaces[workspace]
	if w.ID == "" {
		id, err := duplicateID()
		if err != nil {
			m.status = err.Error()
			return nil
		}
		w.ID = id
		m.MarkSessionDirty()
	}
	id, check := w.ID, m.environmentFreshnessCmd()
	return func() tea.Msg {
		return environmentActionResult{freshness: check().(environmentFreshnessResult), action: "picker", workspaceID: id}
	}
}

func (m *Model) updateEnvironmentFreshness(msg tea.Msg) (bool, tea.Cmd) {
	switch result := msg.(type) {
	case tea.FocusMsg:
		return false, m.environmentActionCmd("refresh")
	case environmentFreshnessResult:
		if !m.receiveEnvironmentFreshness(result) {
			return true, m.environmentFreshnessCmd()
		}
		m.syncEnvironmentContext()
		return true, m.syncComposerSchema(false)
	case environmentActionResult:
		accepted := m.receiveEnvironmentFreshness(result.freshness)
		if result.action == "picker" {
			for i, w := range m.State.Workspaces {
				if w.ID == result.workspaceID {
					if !accepted {
						return true, m.environmentPickerCmd(i)
					}
					m.openEnvironmentPicker(i)
					return true, nil
				}
			}
			return true, nil
		}
		if m.request().queryPath != result.ownerPath || m.current().Environment != result.environment {
			return true, nil
		}
		if !accepted {
			return true, m.environmentActionCmd(result.action)
		}
		switch result.action {
		case "refresh":
			m.syncEnvironmentContext()
		case "preview":
			m.openRequestPreview()
		case "schema":
			return true, m.syncComposerSchema(true)
		case "editor":
			m.openEnvironmentEditor()
		}
		return true, nil
	}
	return false, nil
}
