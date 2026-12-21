package editor

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// The part of Neovim's runtime VeloQL runs with. Everything else
// in $VIMRUNTIME (documentation, other languages' syntax, filetype and indent
// scripts, tree-sitter queries, spell files, plugins) is never loaded: the
// profile pins the runtime path to $VIMRUNTIME and turns filetype
// scripts off, and its Lua tokenizer replaces regex syntax. A
// directory pattern ends in "/" and covers the files below
// it, except the excluded ones.
var runtimeFiles = []string{
	"lua/vim/",
	// What --cmd "filetype off", "filetype plugin indent off" and "syntax
	// off" source. Without "syntax off" Neovim would run :syntax on after the
	// profile.
	"ftoff.vim", "ftplugof.vim", "indoff.vim", "syntax/nosyntax.vim",
	// Desktop keys (behave mswin), paste and the clipboard provider.
	"scripts/mswin.vim", "autoload/paste.vim", "autoload/provider.vim",
	"autoload/provider/clipboard.vim",
}

var runtimeExcluded = []string{
	"lua/vim/_meta/", "lua/vim/_meta.lua", "lua/vim/health/", "lua/vim/health.lua",
	"lua/vim/pack/", "lua/vim/pack.lua",
}

func runtimeWanted(rel string) bool {
	for _, x := range runtimeExcluded {
		if rel == x || strings.HasSuffix(x, "/") && strings.HasPrefix(rel, x) {
			return false
		}
	}
	for _, p := range runtimeFiles {
		if rel == p || strings.HasSuffix(p, "/") && strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// TrimmedMarker is a file at the root of a runtime that is already trimmed
// (the bundle a release build embeds): TrimmedRuntime uses it as it is.
const TrimmedMarker = ".veloql-trimmed"

// WantedRuntimeFiles keeps, sorted, the runtime-relative paths VeloQL runs
// with from files.
func WantedRuntimeFiles(files []string) []string {
	var kept []string
	for _, f := range files {
		if runtimeWanted(f) {
			kept = append(kept, f)
		}
	}
	sort.Strings(kept)
	return kept
}

// RuntimeFiles lists, sorted, the files of the runtime at src VeloQL keeps.
// It reads only the kept paths: every launch of a development build lists
// them, and the whole runtime is thousands of files.
func RuntimeFiles(src string) ([]string, error) {
	var files []string
	for _, kept := range runtimeFiles {
		if !strings.HasSuffix(kept, "/") {
			if info, err := os.Stat(filepath.Join(src, filepath.FromSlash(kept))); err == nil && info.Mode().IsRegular() {
				files = append(files, kept)
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			continue
		}
		root := filepath.Join(src, filepath.FromSlash(kept))
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == root && errors.Is(err, fs.ErrNotExist) {
					return fs.SkipDir
				}
				return err
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if p != root && !runtimeWanted(rel+"/") {
					return fs.SkipDir
				}
				return nil
			}
			if runtimeWanted(rel) {
				files = append(files, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	return files, nil
}

// SourceRuntime is the runtime that ships beside a Neovim binary
// (<prefix>/bin/nvim and <prefix>/share/nvim/runtime), or "" when there is none.
func SourceRuntime(binary string) string {
	if resolved, err := filepath.EvalSymlinks(binary); err == nil {
		binary = resolved
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(binary)), "share", "nvim", "runtime")
	if _, err := os.Stat(filepath.Join(dir, "ftoff.vim")); err != nil {
		return ""
	}
	return dir
}

// TrimmedRuntime returns a directory under cache holding the kept part of
// src, copying it the first time. The directory's name hashes the source
// path, the kept files' names, sizes and times, so an upgraded Neovim gets a
// new copy; a copy is complete before it is renamed into place.
func TrimmedRuntime(src, cache string) (string, error) {
	if _, err := os.Stat(filepath.Join(src, TrimmedMarker)); err == nil {
		return src, nil
	}
	files, err := RuntimeFiles(src)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintln(h, src)
	for _, f := range files {
		info, err := os.Stat(filepath.Join(src, f))
		if err != nil {
			return "", err
		}
		fmt.Fprintln(h, f, info.Size(), info.ModTime().UnixNano())
	}
	dst := filepath.Join(cache, "nvim-runtime-"+hex.EncodeToString(h.Sum(nil))[:16])
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(cache, ".nvim-runtime-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for _, f := range files {
		if err := copyRuntimeFile(filepath.Join(src, f), filepath.Join(tmp, filepath.FromSlash(f))); err != nil {
			return "", err
		}
	}
	if err := os.Chmod(tmp, 0755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		// Another VeloQL finished the same copy first.
		if _, statErr := os.Stat(dst); statErr == nil {
			return dst, nil
		}
		return "", err
	}
	return dst, nil
}

func copyRuntimeFile(from, to string) error {
	if err := os.MkdirAll(path.Dir(filepath.ToSlash(to)), 0755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
