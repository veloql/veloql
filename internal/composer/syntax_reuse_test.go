package composer

import (
	"reflect"
	"strings"
	"testing"
)

func TestSyntaxCursorContextsShareASTAndTokens(t *testing.T) {
	text := `query A { first: user(id:"1") { name } } query B { user(id:"2") { id } } fragment Details on User { name }`
	syntax := ParseSyntax(text)
	s := fixtureSchema(t)
	if names := syntax.OperationNames(); !reflect.DeepEqual(names, []string{"A", "B"}) {
		t.Fatal(names)
	}
	var previous *Document
	for _, part := range []string{"first", `user(id:"2")`, "fragment Details"} {
		doc, err := syntax.Select(s, strings.Index(text, part)+len(part), "")
		if err != nil {
			t.Fatal(err)
		}
		if doc.AST != syntax.AST || &doc.tokens[0] != &syntax.tokens[0] {
			t.Fatal("context did not reuse syntax")
		}
		if previous != nil && previous.AST != doc.AST {
			t.Fatal("AST changed")
		}
		previous = doc
	}
	if previous.Fragment == nil || previous.Fragment.Name != "Details" {
		t.Fatal("fragment context missing")
	}
	// Schema changes select new row metadata without reinterpreting source.
	other := fixtureSchema(t)
	doc, err := syntax.Select(other, strings.Index(text, "first"), "")
	if err != nil || doc.Schema != other || doc.Root.Type != other.Type(other.QueryType.Name) || doc.AST != syntax.AST {
		t.Fatal("schema context stale", err)
	}
}

func TestSyntaxIncompleteRetainsLiteralSource(t *testing.T) {
	text := "query Incomplete { user("
	syntax := ParseSyntax(text)
	if syntax.Text != text || len(syntax.OperationNames()) != 0 {
		t.Fatal("incomplete syntax was rewritten/interpreted")
	}
	for cursor := 0; cursor < len(text); cursor++ {
		if _, err := syntax.Select(fixtureSchema(t), cursor, ""); err == nil {
			t.Fatal("incomplete syntax allowed mutation")
		}
	}
}

func BenchmarkSyntaxOperationDiscovery(b *testing.B) {
	text := "query Audit { __typename }\n" + strings.Repeat("#"+strings.Repeat("x", 998)+"\n", 1049)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		if names := ParseSyntax(text).OperationNames(); len(names) != 1 || names[0] != "Audit" {
			b.Fatal(names)
		}
	}
}

func TestSyntaxDefinitionBoundsPreserveTrailingComments(t *testing.T) {
	operation := `query A($filter: Filter = {nested: {text: "}"}}) { user(id: "1") { id } }`
	fragment := `fragment Detail on User @note(value: {text: "}"}) { name }`
	trailing := "\n" + strings.Repeat("# 日本語 query Decoy { }\n", 100)
	for _, body := range []string{operation + "\n" + fragment, fragment + "\n" + operation} {
		text := body + trailing
		syntax := ParseSyntax(text)
		s := fixtureSchema(t)
		fragmentDoc, err := syntax.Select(s, strings.Index(text, "name"), "")
		if err != nil || fragmentDoc.Fragment == nil || fragmentDoc.Fragment.Name != "Detail" {
			t.Fatal("fragment bounds lost", err)
		}
		doc, err := syntax.Select(s, strings.Index(text, "user("), "")
		if err != nil || doc.Operation == nil || doc.Operation.Name != "A" {
			t.Fatal("operation bounds lost", err)
		}
		user := field(t, doc, doc.Root, "user")
		next, _, err := doc.Toggle(field(t, doc, user, "name"), "{}")
		if err != nil || !strings.HasSuffix(next, trailing) || !strings.Contains(next, fragment) || !strings.Contains(next, `$filter: Filter = {nested: {text: "}"}}`) {
			t.Fatal("source edit changed unrelated syntax or trailing comments", err, next)
		}
	}
	if names := ParseSyntax(operation + "\ninvalid trailing syntax").OperationNames(); len(names) != 0 {
		t.Fatal("trailing syntax escaped full-document validation", names)
	}
}

func BenchmarkSyntaxSourceIndex(b *testing.B) {
	text := "query Audit { __typename }\n" + strings.Repeat("#"+strings.Repeat("x", 998)+"\n", 1049)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		syntax := ParseSyntax(text)
		syntax.index.Do(syntax.indexSource)
		if syntax.indexErr != nil || len(syntax.braces) != 1 {
			b.Fatal("missing source boundaries", syntax.indexErr)
		}
	}
}
