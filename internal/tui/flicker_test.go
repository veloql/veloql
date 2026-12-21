package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestWheelDoesNotRestyleLabelsUnderStationaryPointer(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.ModeReportMsg{Mode: ansi.ModeMouseAnyEvent, Value: ansi.ModeReset})
	h := target(t, m, actTab, 1)
	m.Update(tea.MouseMotionMsg{X: h.x + 1, Y: tabTop, Button: tea.MouseNone})
	// A scroll gesture changes position, not keyboard focus or font weight.
	m.Update(tea.MouseWheelMsg{X: h.x + 1, Y: tabTop, Button: tea.MouseWheelRight})
	if m.focus != workspaces {
		t.Fatal("wheel changed label font weight by stealing keyboard focus")
	}
	if n := strings.Count(ansi.Strip(m.View().Content), "⋯"); n != 0 {
		t.Fatalf("hover controls repainted under scrolling labels: %d menu icons", n)
	}
	m.Update(tea.MouseMotionMsg{X: h.x + 1, Y: tabTop, Button: tea.MouseNone})
	if n := strings.Count(ansi.Strip(m.View().Content), "⋯"); n != 1 {
		t.Fatal("pointer movement did not restore hover")
	}
}

func TestInitOnlyQueriesOptionalHoverSupport(t *testing.T) {
	t.Parallel()
	m := fixture()
	msg, ok := m.Init()().(tea.RawMsg)
	if !ok {
		t.Fatal("initialization should use Charm's terminal query")
	}
	output, ok := msg.Msg.(string)
	if !ok || !strings.Contains(output, ansi.RequestModeMouseAnyEvent) || strings.Contains(output, ansi.RequestModeSynchronizedOutput) {
		t.Fatal("initialization should only query optional hover support")
	}
}
