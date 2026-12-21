package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestComposerCanEditPopulatedEnvironmentEndpoint(t *testing.T) {
	for _, tc := range []struct{ name, endpoint string }{{"literal", "https://example.test/graphql"}, {"reference", "{{endpoint}}"}, {"embedded", " https://{{host}}/graphql "}} {
		t.Run(tc.name, func(t *testing.T) {
			m := editorUsabilityFixture(t)
			loadComposerSchema(t, m)
			formatterDocuments(t, m, `query A { user(id:"1") { id } }`)
			m.syncEditorPanes()
			if err := os.WriteFile(m.environmentsPath(), []byte(`{"Local":{"endpoint":"https://example.test/graphql","host":"example.test"}}`), 0600); err != nil {
				t.Fatal(err)
			}
			m.current().Environment = "Local"
			refreshEnvironmentCache(t, m)
			m.request().url.SetValue(tc.endpoint)
			m.refreshComposerDocument(true)
			c := m.composer()
			if c.tree == nil || c.schema == nil {
				t.Fatal("fixture explorer not populated")
			}
			user := findComposerRow(c.document, c.document.Root, []string{"user"})
			c.expanded[user.Key] = true
			c.selected = findComposerRow(c.document, c.document.Root, []string{"user", "name"}).Key
			m.rebuildComposerTree(true)
			m.setContentFocus(actRequestComposer)
			handled, _ := m.composerLocalKey(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			if !handled {
				t.Fatal("Composer did not handle inclusion")
			}
			waitComposerFormatting(t, m)
			docs, err := m.readComposerDocuments()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(docs.Query, "name") {
				t.Fatalf("populated explorer refused inclusion: %s; query=%s", m.status, docs.Query)
			}

		})
	}
}

// composerSchemaServer serves real introspection responses for the rich fixture.
func composerSchemaServer(t *testing.T) *httptest.Server {
	t.Helper()
	raw, err := os.ReadFile("../../schema/testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ OperationName string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if request.OperationName == "VeloqlCapabilities" {
			_, _ = w.Write([]byte(`{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`))
			return
		}
		_, _ = w.Write(raw)
	}))
	t.Cleanup(server.Close)
	return server
}

func composerEndpointFixture(t *testing.T, endpoint string) *Model {
	t.Helper()
	m := editorUsabilityFixture(t)
	m.composerEnabled = true
	m.composer().collapsed = false
	formatterDocuments(t, m, `query A { user(id:"1") { id } }`)
	writeComposerEnvironment(t, m, endpoint)
	m.current().Environment = "Local"
	return m
}

func writeComposerEnvironment(t *testing.T, m *Model, endpoint string) {
	t.Helper()
	if err := os.WriteFile(m.environmentsPath(), []byte(`{"Local":{"endpoint":"`+endpoint+`"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	refreshEnvironmentCache(t, m)
}

func loadComposerEndpoint(t *testing.T, m *Model, force bool) {
	t.Helper()
	cmd := m.syncComposerSchema(force)
	if cmd == nil {
		t.Fatal("schema load not scheduled")
	}
	result := cmd().(composerSchemaResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	m.receiveComposerSchema(result)
}

// selectComposerName presses Space on user.name, leaving formatting pending.
func selectComposerName(t *testing.T, m *Model) {
	t.Helper()
	c := m.composer()
	user := findComposerRow(c.document, c.document.Root, []string{"user"})
	c.expanded[user.Key] = true
	c.selected = findComposerRow(c.document, c.document.Root, []string{"user", "name"}).Key
	m.rebuildComposerTree(true)
	m.setContentFocus(actRequestComposer)
	m.composerLocalKey(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
}

func TestComposerCanEditAfterRefreshingEnvironmentEndpoint(t *testing.T) {
	server := composerSchemaServer(t)
	for _, vim := range []bool{false, true} {
		name := "nonmodal"
		if vim {
			name = "vim"
		}
		t.Run(name, func(t *testing.T) {
			m := composerEndpointFixture(t, server.URL)
			m.State.VimMode = vim
			editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
			m.request().url.SetValue("{{endpoint}}")
			// The automatic initial load, then an explicit refresh, through the real
			// introspection worker before exercising the explorer's Space action.
			for _, force := range []bool{false, true} {
				loadComposerEndpoint(t, m, force)
				c := m.composer()
				if c.schema == nil || c.tree == nil || c.endpoint != server.URL {
					t.Fatal("load did not populate current schema", m.status)
				}
			}
			selectComposerName(t, m)
			waitComposerFormatting(t, m)
			docs, err := m.readComposerDocuments()
			if err != nil || !strings.Contains(docs.Query, "name") {
				t.Fatal("refreshed explorer still blocked editing", m.status, err)
			}
			if m.request().url.Value() != "{{endpoint}}" {
				t.Fatal("composing overwrote URL template")
			}
		})
	}
}

func TestComposerCanEditEquivalentEndpointSpelling(t *testing.T) {
	server := composerSchemaServer(t)
	m := composerEndpointFixture(t, server.URL)
	m.request().url.SetValue("{{endpoint}}")
	loadComposerEndpoint(t, m, false)
	schema := m.composer().schema
	// CacheKey ignores fragments, so this keeps the key while changing the text.
	writeComposerEnvironment(t, m, server.URL+"#v2")
	if m.syncComposerSchema(false) != nil {
		t.Fatal("equivalent endpoint scheduled a reload")
	}
	c := m.composer()
	if c.schema != schema || c.endpoint != server.URL+"#v2" {
		t.Fatal("equivalent endpoint did not retain schema with current spelling", c.endpoint)
	}
	selectComposerName(t, m)
	waitComposerFormatting(t, m)
	docs, err := m.readComposerDocuments()
	if err != nil || !strings.Contains(docs.Query, "name") {
		t.Fatal("populated explorer refused equivalent endpoint", m.status, err)
	}
}

func TestComposerKeepsSchemaWhenTemplateResolvesToLoadingEndpoint(t *testing.T) {
	server := composerSchemaServer(t)
	for _, tc := range []struct{ name, source string }{{"template", "{{endpoint}}"}, {"whitespace", server.URL + " "}} {
		t.Run(tc.name, func(t *testing.T) {
			m := composerEndpointFixture(t, server.URL)
			m.request().url.SetValue(server.URL)
			cmd := m.syncComposerSchema(false)
			if cmd == nil {
				t.Fatal("schema load not scheduled")
			}
			m.request().url.SetValue(tc.source)
			m.receiveComposerSchema(cmd().(composerSchemaResult))
			if m.composer().schema == nil {
				t.Fatal("same resolved endpoint discarded the loaded schema")
			}
		})
	}
}

func TestComposerReloadsAfterDroppingDifferentEndpoint(t *testing.T) {
	server := composerSchemaServer(t)
	m := composerEndpointFixture(t, server.URL)
	m.request().url.SetValue("{{endpoint}}")
	cmd := m.syncComposerSchema(false)
	if cmd == nil {
		t.Fatal("schema load not scheduled")
	}
	// Focus in the URL suppresses synchronization, so only the result sees this.
	m.request().url.SetValue("https://different.test/graphql")
	m.receiveComposerSchema(cmd().(composerSchemaResult))
	c := m.composer()
	if c.schema != nil || c.loading {
		t.Fatal("different endpoint accepted the loaded schema")
	}
	m.request().url.SetValue("{{endpoint}}")
	loadComposerEndpoint(t, m, false)
	if c.schema == nil {
		t.Fatal("returning to the endpoint did not reload its dropped schema")
	}
}

func TestComposerRejectsEndpointChangedDuringTransaction(t *testing.T) {
	server := composerSchemaServer(t)
	m := composerEndpointFixture(t, server.URL)
	m.request().url.SetValue("{{endpoint}}")
	loadComposerEndpoint(t, m, false)
	generation := m.composer().generation
	selectComposerName(t, m)
	if len(m.neovimEditor.composerCallbacks) != 1 {
		t.Fatal("transaction not pending", m.status)
	}
	// A freshness result changes the snapshot without synchronizing the schema.
	writeComposerEnvironment(t, m, "https://different.test/graphql")
	waitComposerFormatting(t, m)
	if m.composer().generation != generation {
		t.Fatal("fixture must leave generation unchanged")
	}
	docs, err := m.readComposerDocuments()
	if err != nil || strings.Contains(docs.Query, "name") {
		t.Fatal("stale schema edit committed", err, docs.Query)
	}
}

func TestComposerStillRejectsDifferentOrInvalidEnvironmentEndpoint(t *testing.T) {
	for _, tc := range []struct{ name, document, endpoint, want string }{
		{"different", `{"Local":{"endpoint":"https://different.test/graphql"}}`, "{{endpoint}}", "Load the schema"},
		{"missing", `{"Local":{}}`, "{{endpoint}}", "Endpoint:"},
		{"invalid", `{ broken`, "{{endpoint}}", "Environments"},
		{"missing-schema", `{"Local":{"endpoint":"https://example.test/graphql"}}`, "{{endpoint}}", "Load the schema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := editorUsabilityFixture(t)
			loadComposerSchema(t, m)
			original := `query A { user(id:"1") { id } }`
			formatterDocuments(t, m, original)
			m.refreshComposerDocument(true)
			c := m.composer()
			user := findComposerRow(c.document, c.document.Root, []string{"user"})
			c.expanded[user.Key] = true
			c.selected = findComposerRow(c.document, c.document.Root, []string{"user", "name"}).Key
			m.rebuildComposerTree(true)
			if tc.name == "missing-schema" {
				c.schema = nil
			}
			if err := os.WriteFile(m.environmentsPath(), []byte(tc.document), 0600); err != nil {
				t.Fatal(err)
			}
			m.current().Environment = "Local"
			refreshEnvironmentCache(t, m)
			m.request().url.SetValue(tc.endpoint)
			m.setContentFocus(actRequestComposer)
			m.composerLocalKey(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			docs, err := m.readComposerDocuments()
			if err != nil || docs.Query != original {
				t.Fatal("invalid endpoint changed source", err)
			}
			if len(m.neovimEditor.composerCallbacks) != 0 || !strings.Contains(m.status, tc.want) {
				t.Fatal("invalid schema context accepted", m.status)
			}
		})
	}
}
