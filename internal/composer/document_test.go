package composer

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/veloql/veloql/schema"
)

func fixtureSchema(t *testing.T) *schema.Schema {
	t.Helper()
	data, err := os.ReadFile("../../schema/testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := schema.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func parseDoc(t *testing.T, text string, cursor int) *Document {
	t.Helper()
	d, err := Parse(text, fixtureSchema(t), cursor, "")
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func field(t *testing.T, d *Document, parent *Row, name string) *Row {
	t.Helper()
	for _, r := range d.Rows(parent) {
		if r.Field != nil && r.Field.Name == name {
			return r
		}
	}
	t.Fatalf("missing field %s", name)
	return nil
}
func TestComposerEditsOnlyOperationUnderCursor(t *testing.T) {
	text := "# Keep my note\nquery First { user(id: \"1\") { id } }\nquery Second { user(id: \"2\") { name } }\n"
	d := parseDoc(t, text, strings.Index(text, "name"))
	parent := field(t, d, d.Root, "user")
	target := field(t, d, parent, "id")
	next, vars, err := d.Toggle(target, `{"untouched":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next, "query First { user(id: \"1\") { id } }") || !strings.Contains(next, "# Keep my note") || vars != `{"untouched":1}` {
		t.Fatal("unrelated text or variables replaced", next, vars)
	}
	parsed, err := parser.ParseQuery(&ast.Source{Input: next})
	if err != nil || len(parsed.Operations[1].SelectionSet[0].(*ast.Field).SelectionSet) != 2 {
		t.Fatal(next, err)
	}
}
func TestComposerAliasInstanceAndRemoval(t *testing.T) {
	text := `query Test { first: user(id:"1") { name } second: user(id:"2") { name } }`
	d := parseDoc(t, text, strings.Index(text, "second:"))
	var second *Row
	for _, row := range d.Rows(d.Root) {
		if row.Selection != nil && row.Selection.Alias == "second" {
			second = row
		}
	}
	next, _, err := d.Toggle(field(t, d, second, "name"), "{}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next, `first: user(id:"1") { name }`) || !strings.Contains(next, `second: user(id:"2") { __typename }`) {
		t.Fatal(next)
	}
}
func TestComposerBlankDocumentAndRequiredArguments(t *testing.T) {
	d := parseDoc(t, "", 0)
	query, variables, err := d.Toggle(field(t, d, d.Root, "user"), "{}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "id: $user_id") || !strings.Contains(query, "$user_id: ID!") || !strings.Contains(query, "__typename") {
		t.Fatal(query)
	}
	var values map[string]any
	if err := json.Unmarshal([]byte(variables), &values); err != nil {
		t.Fatal(err)
	}
	if _, ok := values["user_id"]; !ok {
		t.Fatal(variables)
	}
	if _, err := parser.ParseQuery(&ast.Source{Input: query}); err != nil {
		t.Fatal(err)
	}
}
func TestComposerPreservesCommentsAndUnicode(t *testing.T) {
	text := "# 日本語\nquery Test {\n  user(id: \"é\") {\n    id # leave this comment\n    name\n  }\n}\n"
	d := parseDoc(t, text, CursorOffset(text, 5, 5))
	user := field(t, d, d.Root, "user")
	query, _, err := d.Toggle(field(t, d, user, "name"), "{}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "# leave this comment") || !strings.Contains(query, "# 日本語") || !strings.Contains(query, `id: "é"`) {
		t.Fatal(query)
	}
}
func TestComposerIncompleteQueryIsNeverReplaced(t *testing.T) {
	if _, err := Parse("query Broken { user(", fixtureSchema(t), 20, ""); err == nil {
		t.Fatal("accepted incomplete syntax")
	}
}
func TestComposerArgumentEditPreservesAliasAndOtherFields(t *testing.T) {
	text := `query Test { result: user(id: "1") { name } }`
	d := parseDoc(t, text, 25)
	user := field(t, d, d.Root, "user")
	var arg *Row
	for _, r := range d.Rows(user) {
		if r.Argument != nil {
			arg = r
			break
		}
	}
	query, err := d.SetArgument(arg, `"IN"`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, `result: user(id: "IN") { name }`) {
		t.Fatal(query)
	}
}
func TestComposerCursorPath(t *testing.T) {
	text := `query A { one: user(id:"1") { name friends { id } } } query B { user(id:"2") { id } }`
	d := parseDoc(t, text, strings.Index(text, "friends")+12)
	path := d.CursorPath(strings.Index(text, "friends") + 12)
	if strings.Join(path, "/") != "one/friends/id" {
		t.Fatal(path)
	}
}
func TestComposerFragmentContext(t *testing.T) {
	text := `query A { user(id:"1") { ...Details } } fragment Details on User { id }`
	d := parseDoc(t, text, strings.LastIndex(text, "id"))
	if d.Fragment == nil || d.Root.TypeName != "User" {
		t.Fatal("cursor fragment context lost")
	}
	next, _, err := d.Toggle(field(t, d, d.Root, "name"), "{}")
	if err != nil || !strings.Contains(next, "query A { user(id:\"1\") { ...Details } }") {
		t.Fatal(next, err)
	}
}

func TestComposerAddsRequiredAncestorArguments(t *testing.T) {
	d := parseDoc(t, "", 0)
	user := field(t, d, d.Root, "user")
	name := field(t, d, user, "name")
	query, variables, err := d.Toggle(name, "{}")
	if err != nil || !strings.Contains(query, "user(id: $user_id)") || !strings.Contains(variables, "user_id") {
		t.Fatal(query, variables, err)
	}
}
func TestComposerOperationDirectiveNotVariableList(t *testing.T) {
	d := parseDoc(t, `query Test @skip(if: true) { __typename }`, 25)
	query, _, err := d.Toggle(field(t, d, d.Root, "user"), "{}")
	if err != nil || !strings.Contains(query, `@skip(if: true)`) {
		t.Fatal(query, err)
	}
}
func TestComposerSharedFragmentRequiresExplicitDefinitionContext(t *testing.T) {
	d := parseDoc(t, `query Test { user(id:"1") { ...Details } } fragment Details on User { id }`, 20)
	user := field(t, d, d.Root, "user")
	for _, row := range d.Rows(user) {
		if row.Fragment != "" {
			if _, _, err := d.Toggle(field(t, d, row, "name"), "{}"); err == nil {
				t.Fatal("silently changed shared fragment while composing one operation")
			}
			return
		}
	}
	t.Fatal("fragment missing")
}

func TestComposerFragmentBoundaries(t *testing.T) {
	text := `query A { user(id:"1") { name ...Details } } fragment Details on User { id }`
	d := parseDoc(t, text, strings.Index(text, "name"))
	user := field(t, d, d.Root, "user")
	next, _, err := d.Toggle(field(t, d, user, "name"), "{}")
	if err != nil || !strings.Contains(next, "...Details") {
		t.Fatal(next, err)
	}
	d = parseDoc(t, next, strings.Index(next, "...Details"))
	path := d.CursorPath(strings.Index(next, "...Details"))
	if strings.Join(path, "/") != "user/...Details" {
		t.Fatal(path)
	}
	user = field(t, d, d.Root, "user")
	for _, row := range d.Rows(user) {
		if row.Fragment == "Details" {
			next, _, err = d.Toggle(row, "{}")
			if err != nil || strings.Contains(strings.Split(next, "fragment")[0], "...Details") || !strings.Contains(next, "fragment Details on User { id }") {
				t.Fatal(next, err)
			}
			return
		}
	}
	t.Fatal("fragment row missing")
}

func TestComposerInlineFragmentsKeepIdentityAfterEdits(t *testing.T) {
	text := `query A { search { ... on User { id } } }`
	d := parseDoc(t, text, strings.Index(text, "id"))
	before := strings.Join(d.CursorPath(strings.Index(text, "id")), "/")
	if before != "search/...User:0/id" {
		t.Fatal(before)
	}
	search := field(t, d, d.Root, "search")
	var branch *Row
	for _, row := range d.Rows(search) {
		if row.Field == nil && row.TypeName == "User" {
			branch = row
			break
		}
	}
	if branch == nil {
		t.Fatal("inline branch missing")
	}
	next, _, err := d.Toggle(field(t, d, branch, "name"), "{}")
	if err != nil {
		t.Fatal(err)
	}
	updated := parseDoc(t, next, strings.Index(next, "id"))
	if after := strings.Join(updated.CursorPath(strings.Index(next, "id")), "/"); after != before {
		t.Fatal("selection identity shifted", after)
	}
	// An absent branch can be inserted without creating an empty union selection.
	d = parseDoc(t, `query A { search { __typename } }`, 15)
	search = field(t, d, d.Root, "search")
	for _, row := range d.Rows(search) {
		if row.Field == nil && row.TypeName == "User" {
			next, _, err = d.Toggle(field(t, d, row, "name"), "{}")
			if err != nil || !strings.Contains(next, "... on User { name }") {
				t.Fatal(next, err)
			}
			return
		}
	}
	t.Fatal("missing possible type branch")
}

func TestComposerUsesSquareInclusionMarkers(t *testing.T) {
	for state, want := range []string{"□ field: String", "◧ field: String", "■ field: String"} {
		row := &Row{Label: "field", State: State(state), Field: &schema.Field{Type: schema.TypeRef{Kind: "SCALAR", Name: "String"}}}
		if row.String() != want {
			t.Fatalf("state %d: %s", state, row.String())
		}
	}
}

func TestOperationRootUsesNameOrKindFallback(t *testing.T) {
	for _, tc := range []struct{ text, label string }{
		{"", "Query"},
		{`{ __typename }`, "Query"},
		{`query { __typename }`, "Query"},
		{`query Hello { __typename }`, "Hello"},
		{`mutation { __typename }`, "Mutation"},
		{`mutation Save { __typename }`, "Save"},
		{`subscription { __typename }`, "Subscription"},
		{`subscription Watch { __typename }`, "Watch"},
	} {
		d := parseDoc(t, tc.text, 0)
		if d.Root.Label != tc.label {
			t.Fatalf("%s: root label=%q want %q", tc.text, d.Root.Label, tc.label)
		}
	}
}
