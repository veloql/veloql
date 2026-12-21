package editor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func testBundle(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		mode := int64(0o644)
		if name == "bin/nvim" {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

// The embedded Neovim unpacks once into the cache, under its archive's hash,
// executable and with its license; later starts, also concurrent ones, use
// that copy.
func TestBundledNeovimUnpacksOnceByHash(t *testing.T) {
	archive := testBundle(t, map[string]string{"bin/nvim": "#!/bin/sh\n", "LICENSE.txt": "Copyright Neovim contributors.\n",
		"share/nvim/runtime/" + TrimmedMarker: "v0\n", "share/nvim/runtime/ftoff.vim": "\" off\n"})
	cache := t.TempDir()
	sum := "0123456789abcdef0123"
	var wg sync.WaitGroup
	paths := make([]string, 8)
	errs := make([]error, 8)
	for i := range paths {
		wg.Add(1)
		go func(i int) { defer wg.Done(); paths[i], errs[i] = unpackNeovim(archive, sum, cache) }(i)
	}
	wg.Wait()
	want := filepath.Join(cache, "nvim-0123456789abcdef", "bin", "nvim")
	for i := range paths {
		if errs[i] != nil || paths[i] != want {
			t.Fatalf("start %d: %q %v, want %q", i, paths[i], errs[i], want)
		}
	}
	info, err := os.Stat(want)
	if err != nil || info.Mode()&0o100 == 0 {
		t.Fatalf("binary %v %v is not executable", info, err)
	}
	if data, _ := os.ReadFile(filepath.Join(cache, "nvim-0123456789abcdef", "LICENSE.txt")); !strings.HasPrefix(string(data), "Copyright Neovim") {
		t.Fatalf("license %q", data)
	}
	entries, _ := os.ReadDir(cache)
	if len(entries) != 1 {
		t.Fatalf("cache holds %d entries, want the one unpacked copy", len(entries))
	}
	// The unpacked runtime is already trimmed: it is used as it is.
	runtime := SourceRuntime(want)
	resolved, _ := filepath.EvalSymlinks(filepath.Join(cache, "nvim-0123456789abcdef", "share", "nvim", "runtime"))
	if runtime != resolved {
		t.Fatalf("runtime %q", runtime)
	}
	if dir, err := TrimmedRuntime(runtime, t.TempDir()); err != nil || dir != runtime {
		t.Fatalf("trimmed runtime %q %v, want the bundle's own", dir, err)
	}
}

// An archive entry that would land outside the unpacked directory, or an
// archive without the binary, is refused and leaves nothing behind.
func TestBundledNeovimRefusesUnexpectedArchives(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"escape":    {"bin/nvim": "x", "../outside": "x"},
		"no binary": {"LICENSE.txt": "x"},
	} {
		cache := t.TempDir()
		if _, err := unpackNeovim(testBundle(t, files), "0123456789abcdef", cache); err == nil {
			t.Errorf("%s: unpacked", name)
		}
		if entries, _ := os.ReadDir(cache); len(entries) != 0 {
			t.Errorf("%s: left %d entries", name, len(entries))
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(cache), "outside")); err == nil {
			t.Errorf("%s: wrote outside the cache", name)
		}
	}
}
