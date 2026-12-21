package editor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// A release build embeds one trimmed, pinned Neovim for its OS and
// architecture (scripts/nvim-bundle, bundle_<os>_<arch>.go under
// the veloql_release build tag). Other builds embed none and find Neovim as
// development does.
var bundledNeovim struct {
	archive []byte
	sha256  string
}

// HasBundledNeovim reports whether this build embeds Neovim.
func HasBundledNeovim() bool { return len(bundledNeovim.archive) > 0 }

// BundledNeovim returns the embedded Neovim's binary, unpacked under cache
// the first time as nvim-<hash of the archive>: a new release with another
// Neovim gets its own directory, and a directory is complete before it is
// renamed into place. "" without an error means this build embeds none.
func BundledNeovim(cache string) (string, error) {
	if !HasBundledNeovim() {
		return "", nil
	}
	return unpackNeovim(bundledNeovim.archive, bundledNeovim.sha256, cache)
}

func unpackNeovim(archive []byte, sum, cache string) (string, error) {
	if len(sum) < 16 {
		return "", fmt.Errorf("embedded Neovim has no hash")
	}
	dst := filepath.Join(cache, "nvim-"+sum[:16])
	binary := filepath.Join(dst, "bin", "nvim")
	if _, err := os.Stat(binary); err == nil {
		return binary, nil
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(cache, ".nvim-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return "", err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		name := filepath.FromSlash(h.Name)
		if h.Typeflag != tar.TypeReg || !filepath.IsLocal(name) {
			return "", fmt.Errorf("embedded Neovim: unexpected entry %q", h.Name)
		}
		path := filepath.Join(tmp, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, os.FileMode(h.Mode&0o755)|0o400)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return "", err
		}
		if err := out.Close(); err != nil {
			return "", err
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, "bin", "nvim")); err != nil {
		return "", fmt.Errorf("embedded Neovim has no bin/nvim")
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		// Another VeloQL finished the same unpacking first.
		if _, statErr := os.Stat(binary); statErr == nil {
			return binary, nil
		}
		return "", err
	}
	return binary, nil
}
