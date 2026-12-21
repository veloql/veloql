package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/veloql/veloql/internal/core"
)

// The session types are core's; the store reads and writes them.
type (
	State     = core.State
	Workspace = core.Workspace
	Tab       = core.Tab
	SavedUI   = core.SavedUI
)

// DefaultState is a new session.
func DefaultState() State { return core.DefaultState() }

// Load starts a fresh session only when the file does not exist. Corrupt files
// are reported so they cannot be silently replaced by the default state.
func Load(path string) (State, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		s := DefaultState()
		s.Fresh = true
		return s, nil
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, err
	}
	if err := s.Validate(); err != nil {
		return State{}, err
	}
	return s, nil
}

// Save uses an atomic replacement to avoid partially written session files.
func Save(path string, s State) error {
	if err := s.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(path, data)
}

func AtomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".veloql-*")
	if os.IsNotExist(err) {
		// Existing directories need no extra stat on each metadata revision.
		// Retry creation if startup or an external removal left the parent absent.
		if err = os.MkdirAll(dir, 0700); err == nil {
			f, err = os.CreateTemp(dir, ".veloql-*")
		}
	}
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Checkpoints synchronize both file contents and the parent containing an
// atomic replacement. Every opened descriptor closes even when Sync fails.
func SyncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return fmt.Errorf("sync %s: %w", path, syncErr)
	}
	return closeErr
}
