package schema

import (
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
	"os"
	"strings"
	"testing"
)

func TestSDLIncludesIntrospectedMetadata(t *testing.T) {
	raw, err := os.ReadFile("testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	text := snapshot.SDL()
	for _, part := range []string{"schema {", "type User", "input Options", "enum Role", "@deprecated", "scalar Date"} {
		if !strings.Contains(text, part) {
			t.Fatal("SDL omitted", part)
		}
	}
	if _, err := parser.ParseSchema(&ast.Source{Input: text}); err != nil {
		t.Fatal(err)
	}
}
