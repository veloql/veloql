package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// luaSource matches what only Lua source contains: Neovim's Lua API, the
// profile's globals, and Lua's keywords in Lua's own spelling.
var luaSource = regexp.MustCompile(`\bvim\.(api|fn|g|b|bo|o|cmd|diagnostic|lsp)\b|\b_G\.|\blocal [a-z_]+\s*[=,]|\bfunction\s*\(|\bthen\b.*\bend\b|~=`)

// Q5: the host calls named editor functions (editorFn) through one chunk read
// from neovim/call.lua. No production Go file holds Lua source.
func TestNoLuaSourceInGoFiles(t *testing.T) {
	t.Parallel()
	var files []string
	for _, dir := range []string{".", "../editor", "../composer", "../../cmd/veloql", "../../schema"} {
		matches, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, matches...)
	}
	fset := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err == nil && luaSource.MatchString(value) {
				t.Errorf("%s holds Lua source: %.80q; make it a veloql_ function in neovim/host.lua", fset.Position(lit.Pos()), value)
			}
			return true
		})
	}
}

// Every desktop key the host sends belongs to a desktop-mode command.
func TestDesktopKeysNameDesktopCommands(t *testing.T) {
	t.Parallel()
	ids := map[string]bool{}
	for _, c := range editorCommands(false) {
		ids[c.ID] = true
	}
	for id := range desktopKeys {
		if !ids[id] {
			t.Errorf("desktopKeys names %q, which is not a desktop-mode command", id)
		}
	}
	for id := range desktopReadOnlyKeys {
		if _, ok := desktopKeys[id]; !ok {
			t.Errorf("desktopReadOnlyKeys names %q, which sends no keys", id)
		}
	}
}
