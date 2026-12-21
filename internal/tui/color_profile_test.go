package tui

import (
	"testing"

	"github.com/charmbracelet/colorprofile"
)

// Terminal.app before macOS 26 reads a 24-bit color as separate SGR codes
// (a component of 42 paints a green background), and a shell profile's
// COLORTERM=truecolor reaches it all the same. It gets the 256-color ramp;
// other terminals keep what they report.
func TestTerminalAppGetsThe256ColorRamp(t *testing.T) {
	t.Parallel()
	apple := []string{"TERM=xterm-256color", "TERM_PROGRAM=Apple_Terminal", "TERM_PROGRAM_VERSION=455.1", "COLORTERM=truecolor"}
	for _, c := range []struct {
		name string
		env  []string
		want colorprofile.Profile
	}{
		{"Terminal.app with COLORTERM", apple, colorprofile.ANSI256},
		{"Terminal.app without", apple[:3], colorprofile.ANSI256},
		{"Terminal.app with TERM=xterm", []string{"TERM=xterm", "TERM_PROGRAM=Apple_Terminal"}, colorprofile.ANSI},
		{"Ghostty", []string{"TERM=xterm-ghostty", "TERM_PROGRAM=ghostty", "COLORTERM=truecolor"}, colorprofile.TrueColor},
		{"iTerm2", []string{"TERM=xterm-256color", "TERM_PROGRAM=iTerm.app", "COLORTERM=truecolor"}, colorprofile.TrueColor},
	} {
		if got := terminalColorProfile(colorprofile.Env(c.env), c.env); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
