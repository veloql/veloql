package tui

import (
	"strings"
	"testing"

	"github.com/veloql/veloql/internal/composer"
	"github.com/veloql/veloql/schema"
)

func TestComposerInfoPrioritizesAuthoredDocumentation(t *testing.T) {
	t.Parallel()
	m := fixture()
	loadComposerSchema(t, m)
	s := m.composer().schema
	s.Type("String").Description = "Generic built-in String explanation"
	fallback := `"en"`
	row := &composer.Row{Parent: &composer.Row{TypeName: "User"}, Type: s.Type("String"), Field: &schema.Field{Name: "displayName", Type: schema.TypeRef{Name: "String", Kind: "SCALAR"}, Description: "Customer-facing name; respects the account's privacy settings.", IsDeprecated: true, DeprecationReason: "Use publicProfile.name instead.", Args: []schema.InputValue{
		{Name: "locale", Type: schema.TypeRef{Name: "String", Kind: "SCALAR"}, Description: "BCP 47 locale used for transliteration.", DefaultValue: &fallback, IsDeprecated: true, DeprecationReason: "Uses account locale after migration."},
		{Name: "undocumented", Type: schema.TypeRef{Name: "String", Kind: "SCALAR"}},
	}}}
	text := composerInfo(row, s)
	for _, want := range []string{"displayName: String", "Customer-facing name", "privacy settings", "Use publicProfile.name instead.", `locale: String = "en"`, "BCP 47 locale", "Uses account locale after migration."} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing schema guidance %q in %s", want, text)
		}
	}
	for _, unwanted := range []string{"Generic built-in", "undocumented", "Space add/remove", "Enter edits", "Required values", "Current:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("Info contains filler %q", unwanted)
		}
	}
	if strings.Index(text, "Customer-facing") > strings.Index(text, "Arguments") {
		t.Fatal("field documentation must lead")
	}
}

func TestComposerInfoDocumentsRelatedSchemaTypes(t *testing.T) {
	t.Parallel()
	m := fixture()
	loadComposerSchema(t, m)
	s := m.composer().schema
	s.Type("Role").Description = "Access roles granted within this organization."
	s.Type("Role").EnumValues[0].Description = "Can manage billing and membership."
	s.Type("Role").EnumValues[0].IsDeprecated = true
	s.Type("Role").EnumValues[0].DeprecationReason = "Use OWNER for new grants."
	filter := s.Type("Filter")
	filter.Description = "Only matches visible accounts."
	filter.InputFields[0].Description = "Exact, case-sensitive account name."
	filter.InputFields[0].IsDeprecated = true
	filter.InputFields[0].DeprecationReason = "Use id for stable filtering."
	oneOf := true
	filter.IsOneOf = &oneOf
	for _, test := range []struct {
		name string
		want []string
	}{
		{"Date", []string{"An ISO date.", "Specification:"}},
		{"Role", []string{"Access roles granted", "Can manage billing", "Use OWNER"}},
		{"Filter", []string{"Only matches visible", "Exact, case-sensitive", "Use id for stable", "@oneOf"}},
		{"Options", []string{"roles: [Role] = [ADMIN]"}},
		{"SearchResult", []string{"Possible types", "User", "A person in the workspace."}},
	} {
		t.Run(test.name, func(t *testing.T) {
			typ := s.Type(test.name)
			text := composerInfo(&composer.Row{Type: typ}, s)
			for _, want := range test.want {
				if !strings.Contains(text, want) {
					t.Fatalf("missing %q in %s", want, text)
				}
			}
		})
	}
}

func TestComposerInfoEmptyDocumentationAndRootSchema(t *testing.T) {
	t.Parallel()
	m := fixture()
	loadComposerSchema(t, m)
	s := m.composer().schema
	row := &composer.Row{Type: s.Type("String"), Field: &schema.Field{Name: "nickname", Type: schema.TypeRef{Kind: "SCALAR", Name: "String"}}, Parent: &composer.Row{TypeName: "User"}}
	text := composerInfo(row, s)
	if text != "nickname: String\n\nNo schema documentation provided." {
		t.Fatal("undocumented field filled with generic text", text)
	}
	root := composerInfo(&composer.Row{Type: s.Type("Query")}, s)
	if !strings.Contains(root, s.Description) || strings.Contains(root, "OBJECT") {
		t.Fatal("root omits schema authors' documentation", root)
	}
}

func TestComposerInfoUsesConciseFieldSignatures(t *testing.T) {
	t.Parallel()
	m := fixture()
	loadComposerSchema(t, m)
	s := m.composer().schema
	for _, tc := range []struct{ text, root string }{
		{`query Hello { person: user(id:"1") { friends { name } } }`, "Hello"},
		{`{ person: user(id:"1") { friends { name } } }`, "Query"},
	} {
		doc, err := composer.Parse(tc.text, s, 0, "")
		if err != nil {
			t.Fatal(err)
		}
		cases := []struct {
			path   []string
			prefix string
		}{
			{[]string{"person"}, "user: User"},
			{[]string{"person", "@id"}, "user(id: ID!"},
			{[]string{"person", "friends", "name"}, "name: String"},
		}
		for _, test := range cases {
			row := findComposerRow(doc, doc.Root, test.path)
			if row == nil {
				t.Fatal("missing row", test.path)
			}
			got := composerInfo(row, s)
			if !strings.HasPrefix(got, test.prefix) {
				t.Fatalf("Info does not use concise field signature %q: %s", test.prefix, got)
			}
		}
	}
}

func TestComposerRootInfoGuidesBrowsing(t *testing.T) {
	t.Parallel()
	m := fixture()
	loadComposerSchema(t, m)
	s := m.composer().schema
	s.Description = " "
	s.Type("Query").Description = " "
	s.Type("User").Description = " "
	for _, text := range []string{"", `query Hello { user(id:"1") { name } }`, `fragment Details on User { name }`} {
		doc, err := composer.Parse(text, s, max(0, len(text)-2), "")
		if err != nil {
			t.Fatal(err)
		}
		got := composerInfo(doc.Root, s)
		for _, want := range []string{"Explore the fields below.", "Space or Enter", "Right/Left"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing root guidance %q: %s", want, got)
			}
		}
		if strings.Contains(got, "No schema documentation") {
			t.Fatal("root still shows schema metadata instead of guidance")
		}
	}
}

func TestComposerRootInfoPrioritizesDocumentation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, text, schemaDoc, typeDoc string }{
		{"schema", `query Hello { user(id:"1") { name } }`, "API documentation.", ""},
		{"type", `query Hello { user(id:"1") { name } }`, "", "Root fields documentation."},
		{"both", `query Hello { user(id:"1") { name } }`, "API documentation.", "Root fields documentation."},
		{"fragment", `fragment Details on User { name }`, "", "Person documentation."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := fixture()
			loadComposerSchema(t, m)
			s := m.composer().schema
			s.Description = tc.schemaDoc
			s.Type("Query").Description = tc.typeDoc
			s.Type("User").Description = tc.typeDoc
			doc, err := composer.Parse(tc.text, s, len(tc.text)-2, "")
			if err != nil {
				t.Fatal(err)
			}
			got := composerInfo(doc.Root, s)
			for _, want := range []string{tc.schemaDoc, tc.typeDoc} {
				if want != "" && !strings.Contains(got, want) {
					t.Fatalf("missing documentation %q: %s", want, got)
				}
			}
			if strings.Contains(got, "Explore the fields") || strings.Contains(got, "No schema documentation") {
				t.Fatal("root documentation replaced by fallback", got)
			}
		})
	}
}
