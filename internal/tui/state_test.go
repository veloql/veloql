package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSessionRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested", "session.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Workspaces[0].Name = "Team"
	s.VimMode = true
	s.Workspaces[0].Tabs = append(s.Workspaces[0].Tabs, Tab{Name: "Lookup"})
	s.Workspaces[0].Active = 1
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// A missing file is a fresh session (the launcher offers the tour); a
	// saved one is not, and Fresh is never written.
	if !s.Fresh || got.Fresh {
		t.Fatalf("fresh: loaded missing %v, loaded saved %v", s.Fresh, got.Fresh)
	}
	s.Fresh = false
	if !reflect.DeepEqual(s, got) {
		t.Fatalf("session changed: %+v", got)
	}
}

func TestCorruptSessionIsNotSilentlyReset(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "session.json")
	for _, data := range []string{"{broken", `{"workspaces":[],"active":0}`, `{"workspaces":[{"name":"Test","tabs":[],"active":0}],"active":0}`} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatal("accepted corrupt state")
		}
		if err := Save(path, State{}); err == nil {
			t.Fatal("saved invalid state")
		}
		got, _ := os.ReadFile(path)
		if string(got) != data {
			t.Fatal("corrupt session overwritten")
		}
	}
}

func TestAtomicWriteDirectoryRecoveryAndFailedReplacement(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, "nested")
	path := filepath.Join(dir, "session.json")
	for _, value := range []string{"first", "replacement", "recreated"} {
		if value == "recreated" {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		}
		if err := atomicWriteFile(path, []byte(value)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != value {
			t.Fatalf("replacement: %q %v", data, err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("private file permissions: %v %v", info, err)
		}
	}
	if err := atomicWriteFile(dir, []byte("cannot replace a directory")); err == nil {
		t.Fatal("replaced directory with a file")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "session.json" {
		t.Fatalf("failed replacement changed existing contents: %v %v", entries, err)
	}
	entries, err = os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "nested" {
		t.Fatalf("failed replacement left temporary files: %v %v", entries, err)
	}
}
