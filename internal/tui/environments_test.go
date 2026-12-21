package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvironmentsJSONC(t *testing.T) {
	t.Parallel()
	source := `{
 // comments and trailing commas are editable
 "test": {"url":"https://example.com/a/*b*/", "quote":"a\"//b", "items":[1,true,null,], /* block */ "id":"00123",},
}`
	env, err := parseEnvironments([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if env["test"]["url"] != "https://example.com/a/*b*/" || env["test"]["id"] != "00123" {
		t.Fatal(env)
	}
	for _, bad := range []string{`{"a":{},"a":{}}`, `{"a":{"x":1,"x":2}}`, `{"a":{"nested":{"x":1,"x":2}}}`, `{"a":[]}`, `[]`, `null`, `{"a":{,}}`, `{"a":{"x":[,]}}`, `{"a":{"x":1,,}}`, `{} {}`, "{/* unclosed", `{"a":{"":1}}`} {
		if _, err := parseEnvironments([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	_, err = parseEnvironments([]byte("{\n  \"test\": {\n    \"x\": nope\n  }\n}"))
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("missing source location: %v", err)
	}
}
func TestEnvironmentTypedInterpolation(t *testing.T) {
	t.Parallel()
	env, err := parseEnvironments([]byte(`{"test":{"id":"00123","limit":25,"active":false,"nothing":null,"tags":["a","b"],"filter":{"active":true},"text":"a\"b\nc","big":9007199254740993,"falseText":"false"}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolveEnvironmentJSON(`{"id":"{{id}}","limit":"{{limit}}","active":"{{active}}","nothing":"{{nothing}}","tags":"{{tags}}","filter":"{{filter}}","nested":[{"text":"prefix {{text}}"}],"big":"{{big}}","falseText":"{{falseText}}","child":"{{filter.active}}"}`, env["test"], true)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"active":false,"big":9007199254740993,"child":true,"falseText":"false","filter":{"active":true},"id":"00123","limit":25,"nested":[{"text":"prefix a\"b\nc"}],"nothing":null,"tags":["a","b"]}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	headers, err := resolveEnvironmentJSON(`{"Authorization":"Bearer {{text}}","X-Limit":"{{limit}}"}`, env["test"], false)
	if err != nil || !strings.Contains(headers, `"X-Limit":"25"`) {
		t.Fatalf("%s %v", headers, err)
	}
	for _, source := range []string{`{"x":"{{missing}}"}`, `{"x":"prefix {{filter}}"}`, `{"x":"prefix {{nothing}}"}`} {
		if _, err := resolveEnvironmentJSON(source, env["test"], true); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	if _, err := resolveEnvironmentJSON(`{"X":"{{tags}}"}`, env["test"], false); err == nil {
		t.Fatal("object header accepted")
	}
}
func TestEnvironmentSelectionPersistenceAndMissingFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	m := New(DefaultState())
	m.sessionPath = filepath.Join(root, "session.json")
	m.current().Environment = "test"
	if err := Save(m.sessionPath, m.State); err != nil {
		t.Fatal(err)
	}
	state, err := Load(m.sessionPath)
	if err != nil || state.Workspaces[0].Environment != "test" {
		t.Fatalf("%+v %v", state, err)
	}
	if _, err := m.environmentValues(); err == nil {
		t.Fatal("missing environment accepted")
	}
	if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{"limit":25}}`), 0600); err != nil {
		t.Fatal(err)
	}
	refreshEnvironmentCache(t, m)
	_, vars, _, err := m.resolvedRequestInputs("https://example.com", `{"n":"{{limit}}"}`, `{}`)
	if err != nil || vars != `{"n":25}` {
		t.Fatalf("%s %v", vars, err)
	}
	m.current().Environment = ""
	if _, _, _, err := m.resolvedRequestInputs("https://example.com", `{"n":"{{limit}}"}`, `{}`); err == nil {
		t.Fatal("None reused environment")
	}
	if _, _, _, err := m.resolvedRequestInputs("https://example.com", `{"n":null}`, `{}`); err != nil {
		t.Fatal(err)
	}
}
