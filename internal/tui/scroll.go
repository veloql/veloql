package tui

import tea "charm.land/bubbletea/v2"

// Apply input synchronously. There is no timer, velocity, or pending travel.
func (m *Model) scrollRegion(kind region, delta int) {
	if kind == workspaces {
		limit := max(0, len(m.State.Workspaces)*m.workspaceRowHeight()-m.listHeight())
		m.workspaceOffset = min(max(0, m.workspaceOffset+delta), limit)
	} else {
		m.tabOffset = min(max(0, m.tabOffset+delta), m.maxTabOffset())
	}
	m.drag = nil
}

func (m *Model) wheel(point tea.Mouse) tea.Cmd {
	if m.dialogOpen() {
		return nil
	}
	kind, step := tabs, 1
	if point.X >= 0 && point.X < m.sidebarWidth() && point.Y >= 2 && point.Y < m.height-3 {
		if point.Button == tea.MouseWheelLeft || point.Button == tea.MouseWheelRight {
			return nil
		}
		kind = workspaces
	} else if point.X < m.sidebarWidth() || point.X >= m.width || point.Y < 0 || point.Y >= tabBarHeight {
		return nil
	}
	if point.Button == tea.MouseWheelUp || point.Button == tea.MouseWheelLeft {
		step = -step
	}
	m.hoverSuppressed = true
	m.scrollRegion(kind, step)
	return nil
}

func (m *Model) pageScroll(delta int) tea.Cmd {
	distance := max(1, m.visibleTabEnd()-m.tabOffset-1)
	if m.focus == workspaces {
		distance = m.listHeight() * 3 / 4
	}
	m.scrollRegion(m.focus, delta*max(1, distance))
	return nil
}
