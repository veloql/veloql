package editor

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func repoRuntime(t *testing.T) string {
	t.Helper()
	matches, _ := filepath.Glob("../../.cache/neovim/nvim-*/bin/nvim")
	if len(matches) == 0 {
		t.Skip("provision Neovim with make setup-editor")
	}
	src := SourceRuntime(matches[len(matches)-1])
	if src == "" {
		t.Fatal("no runtime beside", matches)
	}
	return src
}

// The trimmed runtime compresses to under 1.5 MB and keeps what
// the profile loads.
func TestTrimmedRuntimeIsSmall(t *testing.T) {
	src := repoRuntime(t)
	cache := t.TempDir()
	dir, err := TrimmedRuntime(src, cache)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := TrimmedRuntime(src, cache); err != nil || again != dir {
		t.Fatalf("second call %q %v, want the same copy %q", again, err, dir)
	}
	for _, want := range []string{"lua/vim/lsp.lua", "lua/vim/diagnostic.lua", "scripts/mswin.vim", "ftoff.vim"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Error(err)
		}
	}
	for _, gone := range []string{"doc", "parser", "queries", "ftplugin", "indent", "lua/vim/_meta", "syntax/syntax.vim", "syntax/json.vim", "pack"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); err == nil {
			t.Errorf("%s was copied", gone)
		}
	}
	pr, pw := io.Pipe()
	go func() {
		gz := gzip.NewWriter(pw)
		tw := tar.NewWriter(gz)
		err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			h, _ := tar.FileInfoHeader(info, "")
			h.Name = rel
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(tw, f)
			return err
		})
		if err == nil {
			err = tw.Close()
		}
		if err == nil {
			err = gz.Close()
		}
		pw.CloseWithError(err)
	}()
	n, err := io.Copy(io.Discard, pr)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("trimmed runtime: %.2f MB compressed", float64(n)/1e6)
	if n >= 1_500_000 {
		t.Fatalf("trimmed runtime is %d bytes compressed, budget 1.5 MB", n)
	}
}

// init.lua stays within 400 lines; the rest of the profile is
// modules in lua/veloql.
func TestProfileInitStaysSmall(t *testing.T) {
	lines := 0
	for _, c := range Profile {
		if c == '\n' {
			lines++
		}
	}
	if lines > 400 {
		t.Fatalf("init.lua has %d lines, limit 400", lines)
	}
}

// RuntimeFiles reads only the kept paths, not the whole runtime: a launch
// lists them each time, and Neovim's runtime is thousands of files.
func TestRuntimeFilesReadsOnlyTheKeptPaths(t *testing.T) {
	src := t.TempDir()
	for _, f := range []string{"ftoff.vim", "lua/vim/a.lua", "lua/vim/lsp/b.lua", "lua/vim/_meta/c.lua", "scripts/mswin.vim", "scripts/other.vim", "syntax/json.vim", "doc/help.txt"} {
		p := filepath.Join(src, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A directory VeloQL does not keep is never opened.
	if err := os.Chmod(filepath.Join(src, "doc"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(src, "doc"), 0o755) })
	got, err := RuntimeFiles(src)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ftoff.vim", "lua/vim/a.lua", "lua/vim/lsp/b.lua", "scripts/mswin.vim"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

// On a real runtime the kept paths are exactly those a full walk keeps.
func TestRuntimeFilesMatchesAFullWalk(t *testing.T) {
	src := repoRuntime(t)
	var all []string
	if err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		all = append(all, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := WantedRuntimeFiles(all)
	got, err := RuntimeFiles(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("%d files, a full walk keeps %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("file %d is %q, a full walk keeps %q", i, got[i], want[i])
		}
	}
}
