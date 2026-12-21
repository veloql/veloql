//go:build race

package tui

// raceEnabled: the race detector slows timing gates far past their budgets.
const raceEnabled = true
