// Command nvim-bundle builds the Neovim that release builds embed: for each
// OS and architecture, the pinned Neovim release's binary, the part of its
// runtime VeloQL runs with (internal/editor.RuntimeFiles) and Neovim's
// license, as internal/editor/bundled/nvim-<goos>-<goarch>.tar.gz
// beside its SHA-256. The archives are build outputs (.gitignore); `make
// release` runs this before it builds.
//
//	go run ./scripts/nvim-bundle [-only goos/goarch]
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ed "github.com/veloql/veloql/internal/editor"
)

// A bump also updates scripts/legal and regenerates THIRD_PARTY_NOTICES.
const version = "v0.12.6"

// The release archives and their SHA-256, as GitHub lists them for the tag.
var targets = []struct{ goos, goarch, archive, sha256 string }{
	{"darwin", "amd64", "nvim-macos-x86_64", "481424f1dbc85f637d57e47d27d042aa9c883e5a4fe9ee64fc4ee9573b221998"},
	{"darwin", "arm64", "nvim-macos-arm64", "1dbd148222b051ba6c307c4d17a318ed083df018a4f6a5a0ce46955ffc9ab87b"},
	{"linux", "amd64", "nvim-linux-x86_64", "474430d53e6264f6d6dd18db42d6dc9df3a1b56ca9e88a325bbf860e1a811d87"},
	{"linux", "arm64", "nvim-linux-arm64", "8f1f64a0bdb97247034038c3823c6cbad5bdf9ecd5751b85494b71c3ee04c815"},
}

// Neovim's license notices (Apache 2.0, and the Vim license for the parts
// contributed under it), from the same tag.
const (
	licenseURL    = "https://raw.githubusercontent.com/neovim/neovim/" + version + "/LICENSE.txt"
	licenseSHA256 = "de23202ef9a51f5e654034190539739a4abece5505f2ce75e780791106707011"
)

func main() {
	only := flag.String("only", "", "build one target, as goos/goarch")
	flag.Parse()
	repo, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	downloads := filepath.Join(repo, ".cache", "neovim", "release-"+version)
	out := filepath.Join(repo, "internal", "editor", "bundled")
	license, err := fetch(licenseURL, filepath.Join(downloads, "LICENSE.txt"), licenseSHA256)
	if err != nil {
		fail(err)
	}
	built := 0
	for _, t := range targets {
		if *only != "" && *only != t.goos+"/"+t.goarch {
			continue
		}
		url := "https://github.com/neovim/neovim/releases/download/" + version + "/" + t.archive + ".tar.gz"
		archive, err := fetch(url, filepath.Join(downloads, t.archive+".tar.gz"), t.sha256)
		if err != nil {
			fail(err)
		}
		bundle, err := trim(archive, t.archive, license)
		if err != nil {
			fail(fmt.Errorf("%s: %w", t.archive, err))
		}
		name := "nvim-" + t.goos + "-" + t.goarch
		sum := sha256.Sum256(bundle)
		if err := os.MkdirAll(out, 0o755); err != nil {
			fail(err)
		}
		if err := os.WriteFile(filepath.Join(out, name+".tar.gz"), bundle, 0o644); err != nil {
			fail(err)
		}
		if err := os.WriteFile(filepath.Join(out, name+".sha256"), []byte(hex.EncodeToString(sum[:])), 0o644); err != nil {
			fail(err)
		}
		fmt.Printf("%s: %.2f MB (from %.2f MB)\n", name, float64(len(bundle))/1e6, float64(len(archive))/1e6)
		built++
	}
	if built == 0 {
		fail(fmt.Errorf("no target %q", *only))
	}
}

// fetch returns the file at url, downloading it to path the first time, and
// refuses content whose SHA-256 is not want.
func fetch(url, path, want string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		resp, err := http.Get(url)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", url, resp.Status)
		}
		if data, err = io.ReadAll(resp.Body); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("%s: SHA-256 %s, want %s", path, got, want)
	}
	return data, nil
}

// trim keeps bin/nvim and the runtime VeloQL loads from a release archive,
// adds the license, and writes a gzipped tar with sorted entries and no
// times, so the same inputs give the same bytes.
func trim(archive []byte, top string, license []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	modes := map[string]int64{}
	var runtime []string
	const runtimePrefix = "share/nvim/runtime/"
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		rel, ok := strings.CutPrefix(h.Name, top+"/")
		if !ok {
			continue
		}
		if rel != "bin/nvim" && !strings.HasPrefix(rel, runtimePrefix) {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[rel], modes[rel] = data, h.Mode
		if r, ok := strings.CutPrefix(rel, runtimePrefix); ok {
			runtime = append(runtime, r)
		}
	}
	if files["bin/nvim"] == nil {
		return nil, fmt.Errorf("no bin/nvim")
	}
	keep := map[string]bool{"bin/nvim": true}
	for _, r := range ed.WantedRuntimeFiles(runtime) {
		keep[runtimePrefix+r] = true
	}
	files["LICENSE.txt"], modes["LICENSE.txt"], keep["LICENSE.txt"] = license, 0o644, true
	files[runtimePrefix+ed.TrimmedMarker], modes[runtimePrefix+ed.TrimmedMarker], keep[runtimePrefix+ed.TrimmedMarker] = []byte(version+"\n"), 0o644, true
	var names []string
	for name := range keep {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(zw)
	for _, name := range names {
		mode := modes[name] & 0o755
		if mode == 0 {
			mode = 0o644
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(files[name])), Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(files[name]); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "nvim-bundle:", err)
	os.Exit(1)
}
