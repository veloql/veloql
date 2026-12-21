//go:build race

package gql

// raceEnabled: the race detector slows completion far past its budget.
const raceEnabled = true
