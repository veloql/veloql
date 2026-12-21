package schema_test

import (
	"github.com/veloql/veloql/schema"
	"os"
	"testing"
)

func TestIntrospectionPreservesTypesAndDocumentation(t *testing.T) {
	data, err := os.ReadFile("testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := schema.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	user := s.Type("User")
	if user == nil || user.Description != "A person in the workspace." || user.Fields[0].Type.String() != "ID!" {
		t.Fatalf("lost object metadata: %+v", user)
	}
	if s.Type("SearchResult").PossibleTypes[0].Name != "User" || s.Type("Node").Kind != "INTERFACE" {
		t.Fatal("abstract types lost")
	}
	filter := s.Type("Filter")
	if filter.IsOneOf == nil || !*filter.IsOneOf || s.Type("Options").InputFields[0].DefaultValue == nil || *s.Type("Options").InputFields[0].DefaultValue != "[ADMIN]" {
		t.Fatal("input metadata lost")
	}
	role := s.Type("Role").EnumValues[1]
	if !role.IsDeprecated || role.DeprecationReason != "Use ADMIN" {
		t.Fatal("enum deprecation lost")
	}
	if s.Type("Date").SpecifiedByURL != "https://example.test/date" || !s.Directives[0].IsRepeatable || s.Directives[0].Locations[0] != "FIELD" {
		t.Fatal("scalar/directive metadata lost")
	}
	if s.QueryType.Name != "Query" || s.MutationType.Name != "Mutation" || s.SubscriptionType.Name != "Subscription" {
		t.Fatal("operation roots lost")
	}
}

func TestIncompleteReferencesAreRejected(t *testing.T) {
	for _, data := range []string{
		`{"__schema":{"queryType":{"name":"Query"},"types":[{"name":"Query","kind":"OBJECT","fields":[{"name":"broken","type":{"kind":"LIST"}}]}]}}`,
		`{"__schema":{"queryType":{"name":"Missing"},"types":[{"name":"Query","kind":"OBJECT"}]}}`,
		`{"__schema":{"queryType":{"name":"Query"},"types":[{"name":"Query","kind":"OBJECT","fields":[{"name":"broken","type":{"kind":"OBJECT","name":"Missing"}}]}]}}`,
	} {
		if _, err := schema.Parse([]byte(data)); err == nil {
			t.Fatalf("accepted incomplete schema: %s", data)
		}
	}
}
