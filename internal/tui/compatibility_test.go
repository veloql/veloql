package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestBasicTerminalDoesNotRequireHoverSupport(t *testing.T) {
	t.Parallel()
	m := fixture()
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("basic mouse reporting must be the default before any capability reply")
	}
	m.Update(tea.ModeReportMsg{Mode: ansi.ModeMouseAnyEvent, Value: ansi.ModeNotRecognized})
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("unsupported hover changed basic mouse reporting")
	}
	m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelDown})
	if m.tabOffset != 1 {
		t.Fatalf("basic vertical wheel moved tabs %d tabs, want 1", m.tabOffset)
	}
	m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelUp})
	if m.tabOffset != 0 {
		t.Fatal("basic vertical wheel could not reverse")
	}
	m.Update(tea.ModeReportMsg{Mode: ansi.ModeMouseAnyEvent, Value: ansi.ModeReset})
	if m.View().MouseMode != tea.MouseModeAllMotion {
		t.Fatal("confirmed hover support was not enabled")
	}
}
