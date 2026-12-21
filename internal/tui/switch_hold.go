package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// switchHoldCap bounds how long a request switch holds the screen: a slow or
// failed installation shows what it has after this, never nothing.
const switchHoldCap = 150 * time.Millisecond

// switchHold keeps the terminal showing the last frame while another request
// installs, so a tab or workspace switch appears as one complete frame
// instead of the new layout over blank panes and then the documents. The tab
// strip's patch (regionPatches) still shows the selection at once.
//
// A hold starts when an update leaves another request selected than the one
// installed, and ends when Neovim's first frame after the installation
// arrives, when the installation fails or is handed back, or switchHoldCap
// after the first switch of a run of switches.
type switchHold struct {
	target   string    // the request whose documents the hold waits for
	since    time.Time // when the run of switches began
	held     bool
	expired  bool
	awaiting bool   // installed; waiting for Neovim's frame of it
	after    uint64 // Neovim's redraw count when the installation returned
}

type switchHoldExpired struct{ since time.Time }

// updateSwitchHold starts or ends the hold after an update, and returns the
// cap's one-shot timer when a run of switches begins.
func (m *Model) updateSwitchHold(msg tea.Msg) tea.Cmd {
	h := &m.switchHold
	if e, ok := msg.(switchHoldExpired); ok {
		if h.held && e.since.Equal(h.since) {
			h.held, h.expired = false, true
		}
		return nil
	}
	p := m.neovimEditor
	if p == nil || p.editorStarting() || m.environmentEditorOpen() != nil || m.quitting {
		h.held = false
		return nil
	}
	target := m.request().queryPath
	if p.active == target && !h.awaiting {
		h.held = false
		h.target = target
		return nil
	}
	if target == h.target {
		return nil
	}
	// Another request is selected than the one held for, or installed.
	h.target, h.awaiting, h.expired = target, false, false
	if h.held {
		return nil // the run's timer is already set
	}
	h.held, h.since = true, time.Now()
	since := h.since
	return tea.Tick(switchHoldCap, func(time.Time) tea.Msg { return switchHoldExpired{since} })
}

// switchInstalled notes that target's documents are installed: the first
// frame of a redraw after flushAt ends the hold.
func (m *Model) switchInstalled(target string, flushAt uint64) {
	if h := &m.switchHold; h.held && h.target == target {
		h.awaiting, h.after = true, flushAt
	}
}

// switchFrame ends the hold when the frame follows the installation. A frame
// of a redraw from before it, delivered after, still shows the old document.
func (m *Model) switchFrame(f editorFrame) {
	if h := &m.switchHold; h.awaiting && f.flush > h.after {
		h.held, h.awaiting = false, false
	}
}

// switchFailed ends the hold: the installation failed or was handed back,
// and the frame shows what the status says.
func (m *Model) switchFailed() {
	h := &m.switchHold
	h.held, h.awaiting = false, false
	h.target = m.request().queryPath
}

// presentHeld reports that the terminal keeps its last frame for now.
func (m *Model) presentHeld() bool { return m.switchHold.held }
