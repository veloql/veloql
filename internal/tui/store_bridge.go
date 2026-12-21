package tui

import (
	"github.com/veloql/veloql/internal/core"
	"github.com/veloql/veloql/internal/store"
)

// The session types are core's; their files belong to package store.
type (
	region    = core.Region
	State     = store.State
	Workspace = store.Workspace
	Tab       = store.Tab
	savedUI   = store.SavedUI
)

var (
	Save            = store.Save
	DefaultState    = store.DefaultState
	atomicWriteFile = store.AtomicWriteFile
	syncPath        = store.SyncPath
)

// layoutOf is the request layout the host keeps in a tab's Host slot.
func layoutOf(host any) *requestLayout {
	r, _ := host.(*requestLayout)
	return r
}

// Load reads a session (store.Load) and restores each tab's request layout
// from the metadata saved with it.
func Load(path string) (State, error) {
	s, err := store.Load(path)
	for wi := range s.Workspaces {
		for ti := range s.Workspaces[wi].Tabs {
			restoreRequestLayout(&s.Workspaces[wi].Tabs[ti])
		}
	}
	return s, err
}
