package tui

import (
	"fmt"
	"testing"
)

// A switch to another request holds the screen until Neovim's frame after the
// installation; the cap ends a hold that waits too long, measured from the
// first switch of a run.
func TestSwitchHoldsTheScreenUntilTheInstalledFrame(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	m.State.Workspaces = append(m.State.Workspaces,
		Workspace{Name: "Second", Tabs: []Tab{{Name: "Only"}}},
		Workspace{Name: "Third", Tabs: []Tab{{Name: "Only"}}})
	p := m.neovimEditor
	for i := 1; i <= 2; i++ {
		m.State.Active = i
		m.request().queryPath = fmt.Sprintf("/requests/%d/query.graphql", i)
	}
	m.State.Active = 0
	m.updateSwitchHold(nil)
	if m.presentHeld() {
		t.Fatal("held with the selected request installed")
	}

	m.State.Active = 1
	if cmd := m.updateSwitchHold(nil); cmd == nil || !m.presentHeld() {
		t.Fatal("a switch did not hold the screen and set the cap")
	}
	// The handlers directly: Update would also deliver the fake editor's own
	// redraws, and this test orders them itself.
	m.receiveEditorActivation(editorActivation{owner: m.request(), active: m.request().queryPath, windows: p.windows, width: p.width, height: p.height,
		identity: p.paneIdentity, signature: p.paneConfig, flushAt: p.flushes.Load()})
	m.updateSwitchHold(nil)
	if !m.presentHeld() {
		t.Fatal("the hold ended at the installation, before Neovim's frame of it")
	}
	m.switchFrame(p.snapshotFrame()) // a redraw from before the installation
	m.updateSwitchHold(nil)
	if !m.presentHeld() {
		t.Fatal("a frame of a redraw before the installation ended the hold")
	}
	p.flushes.Add(1) // Neovim redraws the installed documents
	m.switchFrame(p.snapshotFrame())
	m.updateSwitchHold(nil)
	if m.presentHeld() {
		t.Fatal("the hold outlived Neovim's frame after the installation")
	}

	m.State.Active = 2
	m.updateSwitchHold(nil)
	since := m.switchHold.since
	m.State.Active = 0
	if cmd := m.updateSwitchHold(nil); cmd != nil || m.switchHold.since != since {
		t.Fatal("a second switch in a run set a new cap")
	}
	if !m.presentHeld() && m.neovimEditor.active != m.request().queryPath {
		t.Fatal("the run's second switch is not held")
	}
	m.State.Active = 1
	m.updateSwitchHold(nil)
	m.Update(switchHoldExpired{since})
	if m.presentHeld() {
		t.Fatal("the cap did not end the hold")
	}
}
