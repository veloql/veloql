package tui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEditorRuntimeReusesExistingInstallation(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	current := filepath.Join(repo, ".cache", "neovim")
	legacy := filepath.Join(repo, ".cache", "prototype-neovim")
	if got := editorRuntimeCache(repo); got != current {
		t.Fatal(got)
	}
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if got := editorRuntimeCache(repo); got != legacy {
		t.Fatalf("existing installation lost: %s", got)
	}
	if err := os.MkdirAll(current, 0700); err != nil {
		t.Fatal(err)
	}
	if got := editorRuntimeCache(repo); got != current {
		t.Fatalf("new installation not preferred: %s", got)
	}
}

func TestSavedEditorFocusSurvivesRenaming(t *testing.T) {
	t.Parallel()
	for old, current := range map[string]string{
		"prototype-editor": "editor-query", "prototype-variables": "editor-variables",
		"prototype-headers": "editor-headers", "prototype-response": "editor-response",
		"editor-query": "editor-query", "request-composer": "request-composer",
	} {
		state := DefaultState()
		state.UI = &savedUI{ContentFocus: old}
		m := New(state)
		if m.contentFocus.String() != current {
			t.Fatalf("saved focus %q restored as %q, want %q", old, m.contentFocus, current)
		}
	}
}
