package tui

import (
	"os/exec"
	"strings"
	"testing"
)

// The package boundaries of review D4: each package's dependencies point one
// way. Terminal and Neovim packages are checked over all dependencies
// (go list -deps); disk access, which the standard library itself reaches
// through fmt, is checked on a package's own imports.
var (
	// Bubble Tea (charm.land/bubbletea) is a terminal package here too.
	terminalPackages = []string{"charm.land/", "github.com/charmbracelet/", "github.com/veloql/veloql/internal/tui"}
	neovimPackages   = []string{"github.com/neovim/", "github.com/veloql/veloql/internal/editor"}
	diskPackages     = []string{"os", "io/fs", "io/ioutil", "path/filepath", "github.com/veloql/veloql/internal/store"}
)

var boundaries = []struct {
	pkg           string
	deps, imports []string // forbidden prefixes
}{
	{pkg: "github.com/veloql/veloql/internal/core", deps: append(append(append([]string{}, terminalPackages...), neovimPackages...), "github.com/veloql/veloql/internal/store", "github.com/veloql/veloql/internal/client", "github.com/veloql/veloql/internal/editor"), imports: diskPackages},
	{pkg: "github.com/veloql/veloql/internal/store", deps: append(append([]string{"github.com/veloql/veloql/internal/client"}, terminalPackages...), neovimPackages...)},
	{pkg: "github.com/veloql/veloql/internal/client", deps: terminalPackages},
	{pkg: "github.com/veloql/veloql/internal/editor", deps: []string{"github.com/veloql/veloql/internal/tui", "github.com/veloql/veloql/internal/store", "github.com/veloql/veloql/internal/client"}},
	// Environments resolve the same way for the TUI and the CLI: pure, no disk.
	{pkg: "github.com/veloql/veloql/internal/environment", deps: append(append([]string{"github.com/veloql/veloql/internal/store"}, terminalPackages...), neovimPackages...), imports: diskPackages},
	// The CLI runs where no terminal or Neovim is (docs/spec.md, Command line).
	{pkg: "github.com/veloql/veloql/internal/cli", deps: append(append([]string{}, terminalPackages...), neovimPackages...)},
}

// packageDeps is, for each D4 package that exists, its dependencies and its
// own imports, from one go list run.
func packageDeps(t *testing.T) map[string][2][]string {
	t.Helper()
	var pkgs []string
	for _, b := range boundaries {
		pkgs = append(pkgs, b.pkg)
	}
	args := append([]string{"list", "-e", "-f", `{{.ImportPath}}|{{if not .Error}}ok{{end}}|{{join .Deps " "}}|{{join .Imports " "}}`}, pkgs...)
	out, err := exec.Command("go", args...).Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	found := map[string][2][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.SplitN(line, "|", 4)
		if len(f) == 4 && f[1] == "ok" {
			found[f[0]] = [2][]string{strings.Fields(f[2]), strings.Fields(f[3])}
		}
	}
	return found
}

func forbidden(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if path == strings.TrimSuffix(p, "/") || strings.HasPrefix(path, p) || (!strings.HasSuffix(p, "/") && strings.HasPrefix(path, p+"/")) {
			return true
		}
	}
	return false
}

func TestPackageBoundaries(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go command")
	}
	found := packageDeps(t)
	for _, b := range boundaries {
		deps, ok := found[b.pkg]
		if !ok {
			t.Logf("%s does not exist yet; its rule applies once it does", b.pkg)
			continue
		}
		for _, d := range deps[0] {
			if forbidden(d, b.deps) {
				t.Errorf("%s depends on %s", b.pkg, d)
			}
		}
		for _, i := range deps[1] {
			if forbidden(i, b.imports) {
				t.Errorf("%s imports %s", b.pkg, i)
			}
		}
	}
}
