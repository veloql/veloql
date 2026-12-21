package editor

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"testing"
)

// Every editor function the host names exists in the profile.
func TestEditorFunctionsAreDefinedInTheProfile(t *testing.T) {
	t.Parallel()
	var profile []byte
	for _, data := range ProfileFiles() {
		profile = append(profile, data...)
	}
	// A lazily loaded function is a stub named in init.lua's lazy() lists and
	// a module's M.<name>.
	stubbed := func(name string) bool {
		return regexp.MustCompile(`'`+regexp.QuoteMeta(name)+`'`).Match(Profile) &&
			regexp.MustCompile(`function M\.`+regexp.QuoteMeta(name)+`\(`).Match(profile)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "api.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Values) != 1 {
			return true
		}
		lit, ok := spec.Values[0].(*ast.BasicLit)
		if !ok {
			return true
		}
		name, _ := strconv.Unquote(lit.Value)
		if !regexp.MustCompile(`function _G\.`+regexp.QuoteMeta(name)+`\(`).Match(profile) && !stubbed(name) {
			t.Errorf("%s names %s, which the profile does not define", spec.Names[0].Name, name)
		}
		return true
	})
}
