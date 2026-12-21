package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// U11: z reopens the most recently closed tab where it was, with its
// identity (so its documents on disk are its own again) and request state.
func TestReopenRestoresTheLastClosedTab(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.focusPane(paneRequest)
	m.current().Tabs[3].ID = "tab-three"
	m.current().Active = 3
	m.request().url.SetValue("https://three.example/graphql")
	m.request().method = 1 // GET, not the default
	before := len(m.current().Tabs)
	press := func(key string) { m.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key}) }
	press("x")
	if len(m.current().Tabs) != before-1 || m.current().Tabs[3].Name == "Query 3" {
		t.Fatalf("x did not close Query 3: %d tabs", len(m.current().Tabs))
	}
	press("z")
	tab := m.current().Tabs[3]
	if len(m.current().Tabs) != before || tab.Name != "Query 3" || tab.ID != "tab-three" || m.current().Active != 3 {
		t.Fatalf("z did not reopen Query 3 in place: %d tabs, tab 3 %q %q, active %d", len(m.current().Tabs), tab.Name, tab.ID, m.current().Active)
	}
	if r := m.request(); r.url.Value() != "https://three.example/graphql" || r.method != 1 || r.disposed {
		t.Fatalf("reopened request lost its state: url %q method %d disposed %t", r.url.Value(), r.method, r.disposed)
	}
	// One level, once: a second z has nothing to reopen.
	press("z")
	if len(m.current().Tabs) != before || m.status != "Nothing to reopen" {
		t.Fatalf("a second z: %d tabs, status %q", len(m.current().Tabs), m.status)
	}
}

// Only the last close is kept, and a workspace reopens with its tabs.
func TestReopenKeepsOnlyTheLastCloseAndRestoresWorkspaces(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.State.Active = 4
	m.current().ID = "ws-four"
	m.focusPane(paneRequest)
	m.current().Active = 0
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}) // a tab
	m.focusPane(paneWorkspaces)
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}) // then its workspace
	if len(m.State.Workspaces) != 19 {
		t.Fatalf("%d workspaces after closing one", len(m.State.Workspaces))
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Text: "z"})
	w := m.State.Workspaces[4]
	if len(m.State.Workspaces) != 20 || w.Name != "Workspace 4" || w.ID != "ws-four" || len(w.Tabs) != 14 || m.State.Active != 4 {
		t.Fatalf("z did not reopen Workspace 4 with its 14 tabs: %d workspaces, %q %q, %d tabs, active %d", len(m.State.Workspaces), w.Name, w.ID, len(w.Tabs), m.State.Active)
	}
	if w.Tabs[0].Name != "Query 1" {
		t.Fatalf("the earlier tab close came back too: first tab %q", w.Tabs[0].Name)
	}
}

// At start there is nothing to reopen, and z changes nothing.
func TestReopenWithNothingClosed(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.focusPane(paneRequest)
	before := len(m.current().Tabs)
	m.Update(tea.KeyPressMsg{Code: 'z', Text: "z"})
	if len(m.current().Tabs) != before || m.status != "Nothing to reopen" {
		t.Fatalf("z with nothing closed: %d tabs, status %q", len(m.current().Tabs), m.status)
	}
}
