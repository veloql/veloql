package tui

import (
	"image/color"
	"sync/atomic"

	"charm.land/lipgloss/v2"
)

// useANSI256Ramp is process-wide because the terminal's color depth is. It is
// atomic because background frames compose scenes off the event loop.
var useANSI256Ramp atomic.Bool

// paletteColor resolves a palette hex to a drawing color for the active profile.
func paletteColor(hex string) color.Color {
	if useANSI256Ramp.Load() {
		if index, ok := ansi256Ramp[hex]; ok {
			return lipgloss.Color(index)
		}
	}
	return lipgloss.Color(hex)
}
