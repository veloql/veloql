package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Decision 2026-11-23: a clean quit deletes the files of items closed in
// the session, after the session saved, unless the item was reopened. A
// failed save deletes nothing.
func TestQuitDeletesClosedItemsFiles(t *testing.T) {
	t.Parallel()
	type setup struct {
		reopen, failSave, workspace bool
	}
	for name, c := range map[string]setup{
		"closed tab":       {},
		"reopened tab":     {reopen: true},
		"failed save":      {failSave: true},
		"closed workspace": {workspace: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			root := m.neovimEditor.root
			m.State.Workspaces = append(m.State.Workspaces, Workspace{ID: "ws-other", Name: "Other", Tabs: []Tab{{ID: "tab-x", Name: "X"}}})
			w := m.current()
			if w.ID == "" {
				w.ID = "ws-main"
			}
			for i := range w.Tabs {
				if w.Tabs[i].ID == "" {
					w.Tabs[i].ID = "tab-" + w.Tabs[i].Name
				}
			}
			// Each tab's documents, and Vim's undo file for each (full path,
			// separators as %).
			undoOf := func(path string) string {
				return filepath.Join(root, "undo", strings.ReplaceAll(path, string(filepath.Separator), "%"))
			}
			make := func(ws, tab string) []string {
				dir := filepath.Join(root, "workspaces", ws, tab)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				os.MkdirAll(filepath.Join(root, "undo"), 0o755)
				var files []string
				for _, name := range []string{"query.graphql", "variables.json", "headers.json", "response.bin"} {
					path := filepath.Join(dir, name)
					os.WriteFile(path, []byte("x"), 0o644)
					os.WriteFile(undoOf(path), []byte("u"), 0o644)
					files = append(files, path, undoOf(path))
				}
				return files
			}
			kept := make(w.ID, w.Tabs[0].ID)
			closedTab := make(w.ID, w.Tabs[1].ID)
			other := make("ws-other", "tab-x")
			if c.workspace {
				m.removeTarget(contextMenu{kind: workspaces, index: 1})
			} else {
				m.removeTarget(contextMenu{kind: tabs, workspace: m.State.Active, index: 1})
			}
			if c.reopen {
				m.reopenClosed()
			}
			if c.failSave {
				f.mu.Lock()
				if f.handlers == nil {
					f.handlers = map[string]func([]interface{}) (interface{}, error){}
				}
				f.handlers["veloql_save_session"] = func([]interface{}) (interface{}, error) { return "disk full", nil }
				f.mu.Unlock()
			}
			m.Shutdown()
			exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
			want := func(files []string, present bool, what string) {
				t.Helper()
				for _, path := range files {
					if exists(path) != present {
						t.Fatalf("%s: %s exists=%v, want %v", what, path, exists(path), present)
					}
				}
			}
			want(kept, true, "an open tab")
			switch {
			case c.workspace:
				want(closedTab, true, "a tab of the open workspace")
				want(other, false, "the closed workspace")
				if exists(filepath.Join(root, "workspaces", "ws-other")) {
					t.Fatal("the closed workspace's directory stayed")
				}
			case c.reopen || c.failSave:
				want(closedTab, true, "a tab that must not be deleted")
				want(other, true, "an open workspace")
			default:
				want(closedTab, false, "the closed tab")
				want(other, true, "an open workspace")
			}
		})
	}
}

// The quit cleanup finds Neovim's undo file for a document by the name
// undoNames computes; Neovim says what the name is.
func TestEditorUndoFileNamesMatchTheQuitCleanup(t *testing.T) {
	m := editorUsabilityFixture(t)
	path := m.request().queryPath
	var undo string
	editorLua(t, m, `return vim.fn.undofile(...)`, &undo, path)
	if undo == "" {
		t.Fatal("Neovim gave no undo file name")
	}
	if filepath.Dir(undo) != filepath.Join(m.neovimEditor.root, "undo") && filepath.Base(filepath.Dir(undo)) != "undo" {
		t.Fatalf("undo file %q is not in the profile's undo directory", undo)
	}
	for _, name := range undoNames(path) {
		if name == filepath.Base(undo) {
			return
		}
	}
	t.Fatalf("Neovim's undo file %q is none of %q", filepath.Base(undo), undoNames(path))
}
