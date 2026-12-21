package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// saveCallLog makes the embedded editor append a line to a file on every
// session save, so the count survives the editor being closed.
func saveCallLog(t *testing.T, m *Model) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "saves")
	editorLua(t, m, `local save,log=_G.veloql_save_session,...;_G.veloql_save_session=function(...) local f=io.open(log,'a');f:write('save\n');f:close();return save(...) end`, nil, log)
	return log
}

func countSaves(t *testing.T, log string) int {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "save\n")
}

// cmd/veloql used to flush after the program ended and again from a deferred
// close. Shutdown is the one path; closing afterwards must not save again.
func TestShutdownSavesSessionOnce(t *testing.T) {
	m := editorUsabilityFixture(t)
	log := saveCallLog(t, m)
	if err := m.Shutdown(); err != nil {
		t.Fatal(err)
	}
	m.CloseNeovimEditor() // the deferred cleanup in main
	m.CloseNeovimEditor()
	if n := countSaves(t, log); n != 1 {
		t.Fatalf("session saved %d times during shutdown; want 1", n)
	}
}
