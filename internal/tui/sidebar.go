package tui

import "unicode"

const (
	collapsedSidebarWidth    = 8
	sidebarCollapseThreshold = 10
	defaultSidebarWidth      = 24
	// Below this many columns the sidebar starts collapsed, so the editors
	// keep their room; widening the window brings it back.
	sidebarAutoCollapseWidth = 100
)

// sidebarAutoCollapsed is a narrow window's collapse: it changes no saved
// width, and b or a drag expands the sidebar for the session.
func (m *Model) sidebarAutoCollapsed() bool {
	return m.width > 0 && m.width < sidebarAutoCollapseWidth && !m.sidebarExpandedNarrow && m.sidebarSize > sidebarCollapseThreshold
}

func (m *Model) sidebarWidth() int {
	if m.sidebarAutoCollapsed() {
		return collapsedSidebarWidth
	}
	width := m.sidebarSize
	if width == 0 {
		width = defaultSidebarWidth
	}
	return min(max(collapsedSidebarWidth, width), max(collapsedSidebarWidth, m.width-40))
}

func (m *Model) sidebarCollapsed() bool {
	return m.sidebarWidth() <= sidebarCollapseThreshold
}

func (m *Model) setSidebarWidth(width int) {
	width = min(max(collapsedSidebarWidth, width), max(collapsedSidebarWidth, m.width-40))
	if width <= sidebarCollapseThreshold {
		width = collapsedSidebarWidth
	}
	m.sidebarSize = width
	// An expanded width is the owner's choice even in a narrow window.
	m.sidebarExpandedNarrow = width > sidebarCollapseThreshold
	m.tabOffset = min(m.tabOffset, m.maxTabOffset())
}

// toggleSidebar collapses the sidebar or expands it to the width it had
// before it collapsed.
func (m *Model) toggleSidebar() {
	if m.sidebarCollapsed() {
		width := m.sidebarRestore
		if m.sidebarSize > sidebarCollapseThreshold {
			width = m.sidebarSize // collapsed by a narrow window, not by b
		}
		if width <= sidebarCollapseThreshold {
			width = defaultSidebarWidth
		}
		m.setSidebarWidth(width)
	} else {
		m.sidebarRestore = m.sidebarWidth()
		m.setSidebarWidth(collapsedSidebarWidth)
	}
	m.drag = nil
	m.resizingSidebar = false
}

// workspaceInitial is a collapsed workspace's initial: the first letter of
// its name, so "01 Playground" and "02 Stress" stay apart, or the first
// character of a name with no letter, uppercase either way.
func workspaceInitial(name string) string {
	name = cleanName(name)
	for _, r := range name {
		if unicode.IsLetter(r) {
			return string(unicode.ToUpper(r))
		}
	}
	for _, r := range name {
		return string(unicode.ToUpper(r))
	}
	return "?"
}
