// Command legal writes THIRD_PARTY_NOTICES, the licenses of everything a
// release binary contains, and with -source the archive of the embedded
// Neovim's complete corresponding source that each release publishes beside
// its binaries.
//
// A release binary contains the Go runtime and standard library, the Go
// modules it links, and Neovim's official release binary for the platform
// (with part of its runtime). That Neovim binary statically links the
// libraries Neovim's cmake.deps builds and the code Neovim vendors; two of
// them are LGPL (unibilium, LGPL-3.0-or-later; LibXDiff, LGPL-2.1-or-later),
// which is why the source archive exists. Every input is pinned by SHA-256.
//
//	go run ./scripts/legal              # rewrite THIRD_PARTY_NOTICES
//	go run ./scripts/legal -source dist # also write the source archive
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The Neovim release scripts/nvim-bundle embeds; TestThirdPartyNotices keeps
// the two in step.
const (
	neovimVersion   = "v0.12.6"
	neovimSourceURL = "https://github.com/neovim/neovim/archive/refs/tags/" + neovimVersion + ".tar.gz"
	neovimSourceSHA = "8629fdc5eb951daf89a76f68cad12f2f1e03fab0d539150ba3fe6d177d254b7f"
)

// Neovim's src/nvim/tui/termkey is adapted from libtermkey, whose license
// the Neovim tree does not carry.
const (
	termkeyLicenseURL = "https://raw.githubusercontent.com/neovim/libtermkey/393e0f0704ccb3b818aff99d2d83f24e232f2515/LICENSE"
	termkeyLicenseSHA = "d2d251b07bfd2cf6b32cf392752975a693be89dd1f0baa712ee6b5e20b9c0835"
)

// The Go license and patent grant, which cover the runtime and standard
// library in every Go binary.
const (
	goLicenseURL = "https://raw.githubusercontent.com/golang/go/go1.27.1/LICENSE"
	goLicenseSHA = "911f8f5782931320f5b8d1160a76365b83aea6447ee6c04fa6d5591467db9dad"
	goPatentsURL = "https://raw.githubusercontent.com/golang/go/go1.27.1/PATENTS"
	goPatentsSHA = "96f408bfae65bf137fc2525d3ecb030271c50c1e90799f87abf8846d8dd505cc"
)

// The FSF's texts, verbatim (gnu.org/licenses/gpl-3.0.txt and lgpl-3.0.txt).
// LGPL-3.0 is a set of permissions added to GPL-3.0, so both accompany it.
var (
	//go:embed gpl-3.0.txt
	gpl3 string
	//go:embed lgpl-3.0.txt
	lgpl3 string
)

const (
	gpl3SHA  = "3972dc9744f6499f0f9b2dbf76696f2ae7ad8af9b23dde66d6af86c9dfb36986"
	lgpl3SHA = "e3a994d82e644b03a792a930f574002658412f62407f5fee083f2555c5f23118"
)

// The cmake.deps libraries linked into Neovim's release binaries, by their
// deps.txt key, with the files in each archive that hold its license. The
// rest of deps.txt is not linked: Lua (LuaJIT is used), gettext and libiconv
// (bundled only for Windows), the tree-sitter parsers (separate files VeloQL
// does not ship), wasmtime (off in releases), uncrustify and win32yank.
var linkedDeps = []struct {
	key, name string
	files     []string
}{
	{"LUAJIT", "LuaJIT", []string{"COPYRIGHT"}},
	{"LIBUV", "libuv", []string{"LICENSE", "LICENSE-extra"}},
	{"LUV", "luv", []string{"LICENSE.txt"}},
	{"LUA_COMPAT53", "lua-compat-5.3", []string{"LICENSE"}},
	{"LPEG", "LPeg", []string{"lpeg.html"}},
	{"UTF8PROC", "utf8proc", []string{"LICENSE.md"}},
	{"TREESITTER", "tree-sitter", []string{"LICENSE"}},
	{"UNIBILIUM", "unibilium", []string{"LICENSE"}},
}

// Code Neovim vendors into the binary under its own notice: the file whose
// comment holds the notice, or a whole license file.
var vendored = []struct{ name, file string }{
	{"LibXDiff (src/xdiff), LGPL-2.1-or-later", "src/xdiff/xdiff.h"},
	{"libmpack (src/mpack)", "src/mpack/LICENSE-MIT"},
	{"lua-cjson (src/cjson)", "src/cjson/lua_cjson.c"},
	{"lua-cjson fpconv (src/cjson)", "src/cjson/fpconv.c"},
	{"klib (src/klib)", "src/klib/kvec.h"},
	{"libvterm (src/nvim/vterm)", "src/nvim/vterm/LICENSE"},
	{"fzy (src/nvim/fuzzy.c)", "src/nvim/fuzzy.c"},
	{"kbtree (src/nvim/marktree.c)", "src/nvim/marktree.c"},
	{"NetBSD terminfo (src/nvim/tui/terminfo.c)", "src/nvim/tui/terminfo.c"},
	{"libuv queue (src/nvim/lib/queue_defs.h)", "src/nvim/lib/queue_defs.h"},
	{"Henry Spencer's regexp (src/nvim/regexp.c)", "src/nvim/regexp.c"},
	{"inspect.lua (runtime/lua/vim/inspect.lua)", "runtime/lua/vim/inspect.lua"},
}

// The platforms make release builds.
var releaseTargets = []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64"}

var repo, cache string

func main() {
	source := flag.String("source", "", "also write the Neovim source archive into this directory")
	flag.Parse()
	var err error
	if repo, err = os.Getwd(); err != nil {
		fail(err)
	}
	cache = filepath.Join(repo, ".cache", "legal")
	for _, t := range []struct{ text, sum, name string }{{gpl3, gpl3SHA, "gpl-3.0.txt"}, {lgpl3, lgpl3SHA, "lgpl-3.0.txt"}} {
		if s := sha256.Sum256([]byte(t.text)); hex.EncodeToString(s[:]) != t.sum {
			fail(fmt.Errorf("scripts/legal/%s is not the FSF text", t.name))
		}
	}
	nvimArchive := must(fetch(neovimSourceURL, "neovim-"+neovimVersion+".tar.gz", neovimSourceSHA))
	nvim := must(untar(nvimArchive))
	deps := parseDeps(nvim["cmake.deps/deps.txt"])
	var out strings.Builder
	header(&out)
	neovimNotices(&out, nvim, deps)
	goNotices(&out)
	if err := os.WriteFile(filepath.Join(repo, "THIRD_PARTY_NOTICES"), []byte(out.String()), 0o644); err != nil {
		fail(err)
	}
	fmt.Println("wrote THIRD_PARTY_NOTICES")
	if *source != "" {
		writeSource(*source, nvimArchive, deps)
	}
}

func sourceArchiveName() string { return "neovim-" + neovimVersion + "-source.tar.gz" }

func header(w *strings.Builder) {
	fmt.Fprintf(w, `Third-party notices for VeloQL

VeloQL is licensed under the Apache License, Version 2.0 (LICENSE). Its
release binaries also contain the software below, each under its own license,
reproduced here as its authors distribute it. Generated by scripts/legal.

LGPL components. The embedded Neovim binary uses two libraries covered by the
GNU Lesser General Public License: unibilium (LGPL-3.0-or-later) and LibXDiff
(LGPL-2.1-or-later). Their complete corresponding source, with the source of
Neovim and of every library linked into the Neovim binary, is published as
%s beside the binaries of every VeloQL release at
https://github.com/veloql/veloql/releases. You may modify those libraries,
rebuild or relink Neovim with your modified versions, and use the result in
place of the embedded one (VELOQL_NVIM names a Neovim to run). Nothing in
VeloQL's license restricts that, or reverse engineering to debug such
modifications. Neovim runs as a separate process; VeloQL's own code does not
link these libraries.

Contents
`, sourceArchiveName())
	w.WriteString("  1. Neovim " + neovimVersion + " (Apache-2.0 and Vim license)\n")
	w.WriteString("  2. Code Neovim vendors into its binary\n")
	w.WriteString("  3. Libraries linked into the Neovim binary\n")
	w.WriteString("  4. GNU license texts (GPL-3.0, LGPL-3.0, LGPL-2.1)\n")
	w.WriteString("  5. Go runtime and standard library\n")
	w.WriteString("  6. Go modules linked into VeloQL\n")
}

func section(w *strings.Builder, title, url, body string) {
	w.WriteString("\n" + strings.Repeat("=", 78) + "\n" + title + "\n")
	if url != "" {
		w.WriteString(url + "\n")
	}
	w.WriteString(strings.Repeat("-", 78) + "\n" + strings.TrimSpace(body) + "\n")
}

func part(w *strings.Builder, n int, title string) {
	w.WriteString("\n\n" + strings.Repeat("#", 78) + "\n" + fmt.Sprintf("%d. %s", n, title) + "\n" + strings.Repeat("#", 78) + "\n")
}

func neovimNotices(w *strings.Builder, nvim map[string][]byte, deps map[string]dep) {
	part(w, 1, "Neovim "+neovimVersion)
	section(w, "Neovim "+neovimVersion+" (bin/nvim and part of its runtime, unmodified)", "https://github.com/neovim/neovim", string(nvim["LICENSE.txt"]))

	part(w, 2, "Code Neovim vendors into its binary")
	for _, v := range vendored {
		data, ok := nvim[v.file]
		if !ok {
			fail(fmt.Errorf("Neovim source has no %s", v.file))
		}
		body := string(data)
		if !strings.Contains(path.Base(v.file), "LICENSE") {
			body = notice(v.file, body)
		}
		section(w, v.name, "", body)
	}
	section(w, "libtermkey (src/nvim/tui/termkey, adapted)", "https://github.com/neovim/libtermkey", string(must(fetch(termkeyLicenseURL, "libtermkey-LICENSE", termkeyLicenseSHA))))

	part(w, 3, "Libraries linked into the Neovim binary")
	for _, l := range linkedDeps {
		d := deps[l.key]
		files := must(untar(must(fetch(d.url, d.file, d.sha))))
		var body []string
		for _, f := range l.files {
			data, ok := files[f]
			if !ok {
				fail(fmt.Errorf("%s has no %s", d.file, f))
			}
			text := string(data)
			if f == "lpeg.html" {
				text = lpegLicense(text)
			}
			if len(l.files) > 1 {
				text = "[" + f + "]\n" + text
			}
			body = append(body, strings.TrimSpace(text))
		}
		title := l.name + " " + d.version
		if l.key == "UNIBILIUM" {
			title += ", LGPL-3.0-or-later (texts in part 4)"
		}
		section(w, title, d.url, strings.Join(body, "\n\n"))
	}

	part(w, 4, "GNU license texts")
	section(w, "GNU General Public License, version 3 (the base LGPL-3.0 adds permissions to)", "https://www.gnu.org/licenses/gpl-3.0.txt", gpl3)
	section(w, "GNU Lesser General Public License, version 3 (unibilium)", "https://www.gnu.org/licenses/lgpl-3.0.txt", lgpl3)
	section(w, "GNU Lesser General Public License, version 2.1 (LibXDiff; Neovim's src/xdiff/COPYING)", "https://www.gnu.org/licenses/old-licenses/lgpl-2.1.txt", string(nvim["src/xdiff/COPYING"]))
}

func goNotices(w *strings.Builder) {
	part(w, 5, "Go runtime and standard library")
	section(w, "Go", "https://go.dev", string(must(fetch(goLicenseURL, "go-LICENSE", goLicenseSHA)))+"\n\n[PATENTS]\n"+string(must(fetch(goPatentsURL, "go-PATENTS", goPatentsSHA))))

	part(w, 6, "Go modules linked into VeloQL")
	type module struct{ path, version, dir string }
	seen := map[string]module{}
	for _, t := range releaseTargets {
		goos, goarch, _ := strings.Cut(t, "/")
		// -e: a checkout without the Neovim bundles (build outputs) still lists its modules.
		cmd := exec.Command("go", "list", "-e", "-tags", "veloql_release", "-deps", "-f", "{{with .Module}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}", "./cmd/veloql")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch)
		data, err := cmd.Output()
		if err != nil {
			fail(fmt.Errorf("go list %s: %w", t, err))
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			f := strings.Split(line, "\t")
			if len(f) == 3 && f[0] != "github.com/veloql/veloql" {
				seen[f[0]] = module{f[0], f[1], f[2]}
			}
		}
	}
	var paths []string
	for p := range seen {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		m := seen[p]
		entries, err := os.ReadDir(m.dir)
		if err != nil {
			fail(err)
		}
		var body []string
		for _, e := range entries {
			n := strings.ToUpper(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			if !e.IsDir() && (n == "LICENSE" || n == "LICENCE" || n == "COPYING" || n == "NOTICE" || n == "PATENTS") {
				data, err := os.ReadFile(filepath.Join(m.dir, e.Name()))
				if err != nil {
					fail(err)
				}
				body = append(body, strings.TrimSpace(string(data)))
			}
		}
		if len(body) == 0 {
			fail(fmt.Errorf("%s has no license file", p))
		}
		title := p + " " + m.version
		if strings.HasPrefix(m.dir, filepath.Join(repo, "third_party")+string(filepath.Separator)) {
			title += " (modified copy in third_party/)"
		}
		section(w, title, "", strings.Join(body, "\n\n"))
	}
}

// notice is the comment block in src that holds its copyright notice: the
// contiguous comment lines around its first copyright line.
func notice(name, src string) string {
	if i := strings.Index(src, "_LICENSE = [["); i >= 0 {
		rest := src[i+len("_LICENSE = [["):]
		return rest[:strings.Index(rest, "]]")]
	}
	lines := strings.Split(src, "\n")
	comment := func(l string) bool {
		t := strings.TrimSpace(l)
		return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "--")
	}
	// A copyright line names a year or (c), unlike a sentence that only
	// mentions copyright ("the copyright notice is reproduced below").
	key := regexp.MustCompile(`(?i)copyright\s+(\(c\)|©|[0-9])`)
	for i, l := range lines {
		if !comment(l) || !key.MatchString(l) {
			continue
		}
		a, b := i, i
		for a > 0 && comment(lines[a-1]) {
			a--
		}
		for b+1 < len(lines) && comment(lines[b+1]) {
			b++
		}
		return strings.Join(lines[a:b+1], "\n")
	}
	fail(fmt.Errorf("%s: no notice found", name))
	return ""
}

func lpegLicense(page string) string {
	i := strings.Index(page, `<a name="license">`)
	if i < 0 {
		fail(fmt.Errorf("lpeg.html: no license section"))
	}
	body := page[i:]
	body = body[strings.Index(body, "</h2>")+len("</h2>"):]
	body = body[:strings.Index(body, "</div>")]
	body = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(body, "")
	var out []string
	for _, para := range regexp.MustCompile(`\n\s*\n`).Split(strings.TrimSpace(html.UnescapeString(body)), -1) {
		out = append(out, strings.Join(strings.Fields(para), " "))
	}
	return "LPeg - Parsing Expression Grammars For Lua\n\n" + strings.Join(out, "\n\n")
}

type dep struct{ url, sha, file, version string }

// parseDeps reads cmake.deps/deps.txt: KEY_URL and KEY_SHA256 lines.
func parseDeps(data []byte) map[string]dep {
	deps := map[string]dep{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		if key, ok := strings.CutSuffix(f[0], "_URL"); ok {
			d := deps[key]
			d.url, d.file = f[1], strings.ToLower(key)+"-"+path.Base(f[1])
			d.version = strings.TrimPrefix(strings.TrimSuffix(strings.TrimSuffix(path.Base(f[1]), ".tar.gz"), ".zip"), "lpeg-")
			deps[key] = d
		} else if key, ok := strings.CutSuffix(f[0], "_SHA256"); ok {
			d := deps[key]
			d.sha = f[1]
			deps[key] = d
		}
	}
	for _, l := range linkedDeps {
		if d := deps[l.key]; d.url == "" || d.sha == "" {
			fail(fmt.Errorf("deps.txt has no %s", l.key))
		}
	}
	return deps
}

// writeSource writes the Neovim source archive: Neovim's tagged source and
// the pinned archive of every library linked into its binary, as Neovim's
// build downloads them, with a README saying how they fit.
func writeSource(dir string, nvimArchive []byte, deps map[string]dep) {
	files := map[string][]byte{"neovim-" + neovimVersion + ".tar.gz": nvimArchive}
	var list []string
	for _, l := range linkedDeps {
		d := deps[l.key]
		files["deps/"+d.file] = must(fetch(d.url, d.file, d.sha))
		list = append(list, fmt.Sprintf("  deps/%s\n    %s\n    SHA-256 %s", d.file, d.url, d.sha))
	}
	files["README.txt"] = []byte(`Complete corresponding source for the Neovim embedded in VeloQL

VeloQL release binaries embed Neovim ` + neovimVersion + `'s official release binary for
each platform (https://github.com/neovim/neovim/releases/tag/` + neovimVersion + `), unmodified,
with part of its runtime directory. This archive holds the source it was
built from:

  neovim-` + neovimVersion + `.tar.gz
    ` + neovimSourceURL + `
    SHA-256 ` + neovimSourceSHA + `

and the source of each library linked into that binary, exactly as Neovim's
cmake.deps/deps.txt pins it:

` + strings.Join(list, "\n") + `

Neovim's BUILD.md describes the build; .github/workflows/release.yml in the
Neovim source is the workflow that built the release binaries. unibilium
(LGPL-3.0-or-later) and LibXDiff (src/xdiff in the Neovim source,
LGPL-2.1-or-later) are the LGPL components; THIRD_PARTY_NOTICES in each
VeloQL release lists every license.
`)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(zw)
	root := strings.TrimSuffix(sourceArchiveName(), ".tar.gz") + "/"
	for _, n := range names {
		if err := tw.WriteHeader(&tar.Header{Name: root + n, Mode: 0o644, Size: int64(len(files[n])), Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			fail(err)
		}
		if _, err := tw.Write(files[n]); err != nil {
			fail(err)
		}
	}
	if err := tw.Close(); err != nil {
		fail(err)
	}
	if err := zw.Close(); err != nil {
		fail(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
	}
	out := filepath.Join(dir, sourceArchiveName())
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s (%.1f MB)\n", out, float64(buf.Len())/1e6)
}

// untar returns the regular files of a gzipped tar, by path below its top
// directory.
func untar(archive []byte) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		_, rel, ok := strings.Cut(h.Name, "/")
		if !ok {
			continue
		}
		if files[rel], err = io.ReadAll(tr); err != nil {
			return nil, err
		}
	}
}

// fetch returns the file at url, downloading it into the cache the first
// time, and refuses content whose SHA-256 is not want.
func fetch(url, name, want string) ([]byte, error) {
	p := filepath.Join(cache, name)
	data, err := os.ReadFile(p)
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
		if err := os.MkdirAll(cache, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("%s: SHA-256 %s, want %s", url, got, want)
	}
	return data, nil
}

func must[T any](v T, err error) T {
	if err != nil {
		fail(err)
	}
	return v
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "legal:", err)
	os.Exit(1)
}
