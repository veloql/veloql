package gql

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

// auditCases are completion cases: "|" is the position; required labels
// must be offered and forbidden labels must not.
var auditCases = []struct {
	name, marked        string
	required, forbidden []string
}{
	{"root", "query { coun| }", []string{"countries"}, []string{"filter"}},
	{"nested", "query { countries { na| } }", []string{"name"}, []string{"filter"}},
	{"nested_blank", "query { countries { code name | } }", []string{"name"}, []string{"filter"}},
	{"after_object", "query { countries { code continent { name } | } }", []string{"awsRegion"}, []string{"filter"}},
	{"dot", "query { countries { code continent { name } .| } }", nil, []string{"filter"}},
	{"argument", "query { countries(fi|) { name } }", []string{"filter"}, []string{"awsRegion"}},
	{"argument_blank", "query { countries(|) { name } }", []string{"filter"}, []string{"awsRegion"}},
	{"input_object", "query { countries(filter: { na| }) { name } }", []string{"name"}, []string{"awsRegion"}},
	{"input_nested", "query { countries(filter: { name: { e| } }) { name } }", []string{"eq"}, []string{"filter"}},
	{"string", `query { country(code: "I|") { name } }`, nil, []string{"filter", "countries", "name"}},
	{"comment", "query { countries { # na|\n name } }", nil, []string{"name", "filter"}},
	{"unclosed", "query { countries { na|", []string{"name"}, []string{"filter"}},
	{"alias", "query { countries { display: na| } }", []string{"name"}, []string{"filter"}},
	{"directive", "query { countries { name @sk| } }", []string{"skip"}, []string{"filter"}},
	{"variable_type", "query Test($r: Reg|) { test(region:$r) { name } }", []string{"Region"}, []string{"filter"}},
	{"variable_value", "query Test($code: ID!) { country(code: $co|) { name } }", []string{"$code"}, []string{"name", "filter"}},
	{"enum", "query { test(region: A|) { name } }", []string{"ASIA"}, []string{"filter"}},
	{"boolean", "query { test(enabled: tr|) { name } }", []string{"true"}, []string{"filter"}},
	{"fragment", "fragment Info on Country { name } query { countries { ...In| } }", []string{"Info"}, []string{"filter"}},
	{"inline_fragment", "query { countries { ... on Cou| { name } } }", []string{"Country"}, []string{"filter", "CountryFilterInput"}},
	{"middle_word", "query { countries { na|me } }", []string{"name"}, []string{"filter"}},
	{"mutation", "mutation { coun| }", nil, []string{"countries"}},
	{"subscription", "subscription { coun| }", nil, []string{"countries"}},
	{"input_type", `query Test($c: Cou|) { country(code: "IN") { name } }`, []string{"CountryFilterInput"}, []string{"Country"}},
	{"used_input_field", "query { countries(filter: { name: {} na| }) { code } }", nil, []string{"name"}},
	{"used_input_field_unclosed", "query { countries(filter: { name: {} na|", nil, []string{"name"}},
	{"used_argument", "query { countries(filter: {} fi|) { name } }", nil, []string{"filter"}},
	{"used_argument_unclosed", "query { countries(filter: {} fi|", nil, []string{"filter"}},
	{"used_directive_argument", "query { countries { name @skip(if: true if|) } }", nil, []string{"if"}},
	{"union_direct", "query { place { na| } }", nil, []string{"name", "filter"}},
	{"union_fragment", "query { place { ... on Cou| { name } } }", []string{"Country"}, []string{"CountryFilterInput"}},
	{"interface", "query { node { na| } }", []string{"name"}, []string{"population"}},
	{"interface_fragment", "query { node { ... on City { pop| } } }", []string{"population"}, []string{"filter"}},
	{"unicode", `query { country(code:"🌏") { na| } }`, []string{"name"}, []string{"filter"}},
}

// lspPosition is the UTF-16 position of the end of prefix.
func lspPosition(prefix string) Position {
	line := strings.Count(prefix, "\n")
	last := prefix[strings.LastIndex(prefix, "\n")+1:]
	return Position{Line: line, Character: len(utf16.Encode([]rune(last)))}
}

type testClient struct {
	t      *testing.T
	server *Server
	key    int
	mu     sync.Mutex
	diags  map[string][]Diagnostic
	seen   chan struct{}
}

// newTestClient starts a session rooted at a directory holding the audit
// schema, as Neovim's client does.
func newTestClient(t *testing.T) *testClient {
	t.Helper()
	root := t.TempDir()
	sdl, err := os.ReadFile(filepath.Join("testdata", "audit", "schema.graphql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "schema.graphql"), sdl, 0o644); err != nil {
		t.Fatal(err)
	}
	c := &testClient{t: t, key: 1, diags: map[string][]Diagnostic{}, seen: make(chan struct{}, 64)}
	c.server = NewServer(func(key int, method string, params []byte) {
		var p struct {
			URI         string       `json:"uri"`
			Diagnostics []Diagnostic `json:"diagnostics"`
		}
		if key != c.key || method != "textDocument/publishDiagnostics" || json.Unmarshal(params, &p) != nil {
			t.Errorf("unexpected notification %d %s %s", key, method, params)
			return
		}
		c.mu.Lock()
		c.diags[p.URI] = p.Diagnostics
		c.mu.Unlock()
		c.seen <- struct{}{}
	})
	var init struct {
		Result struct {
			Capabilities struct {
				PositionEncoding string `json:"positionEncoding"`
				TextDocumentSync struct {
					Change int `json:"change"`
				} `json:"textDocumentSync"`
			} `json:"capabilities"`
		} `json:"result"`
	}
	c.call("initialize", map[string]interface{}{"processId": 1, "rootUri": "file://" + root, "capabilities": map[string]interface{}{}}, &init)
	if init.Result.Capabilities.PositionEncoding != "utf-16" || init.Result.Capabilities.TextDocumentSync.Change != 2 {
		t.Fatalf("capabilities %+v, want utf-16 positions and incremental sync", init.Result.Capabilities)
	}
	return c
}

func (c *testClient) call(method string, params interface{}, out interface{}) {
	c.t.Helper()
	data, err := json.Marshal(params)
	if err != nil {
		c.t.Fatal(err)
	}
	answer, err := c.server.Handle(c.key, method, string(data))
	if err != nil {
		c.t.Fatal(err)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(answer), out); err != nil {
			c.t.Fatalf("%s answer %s: %v", method, answer, err)
		}
	}
}

// open opens an empty document and types text into it with one incremental
// change, as the editor's client sends it.
func (c *testClient) open(uri, text string) {
	c.call("textDocument/didOpen", map[string]interface{}{"textDocument": map[string]interface{}{"uri": uri, "languageId": "graphql", "version": 1, "text": ""}}, nil)
	c.change(uri, Range{}, text)
}

func (c *testClient) change(uri string, r Range, text string) {
	c.call("textDocument/didChange", map[string]interface{}{
		"textDocument":   map[string]interface{}{"uri": uri, "version": 2},
		"contentChanges": []interface{}{map[string]interface{}{"range": r, "text": text}},
	}, nil)
}

func (c *testClient) complete(uri string, p Position) []CompletionItem {
	c.t.Helper()
	var answer struct {
		Result struct {
			Items []CompletionItem `json:"items"`
		} `json:"result"`
	}
	c.call("textDocument/completion", map[string]interface{}{"textDocument": map[string]string{"uri": uri}, "position": p}, &answer)
	return answer.Result.Items
}

func labels(items []CompletionItem) map[string]CompletionItem {
	out := map[string]CompletionItem{}
	for _, item := range items {
		out[item.Label] = item
	}
	return out
}

func TestCompletionAuditCases(t *testing.T) {
	c := newTestClient(t)
	for _, tc := range auditCases {
		t.Run(tc.name, func(t *testing.T) {
			prefix := tc.marked[:strings.Index(tc.marked, "|")]
			text := strings.Replace(tc.marked, "|", "", 1)
			uri := "file:///queries/" + tc.name + ".graphql"
			c.open(uri, text)
			items := c.complete(uri, lspPosition(prefix))
			got := labels(items)
			for _, want := range tc.required {
				if _, ok := got[want]; !ok {
					t.Errorf("%q is not offered; got %v", want, keys(got))
				}
			}
			for _, bad := range tc.forbidden {
				if _, ok := got[bad]; ok {
					t.Errorf("%q is offered; got %v", bad, keys(got))
				}
			}
		})
	}
}

func keys(m map[string]CompletionItem) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The edit replaces the typed word from its start, in UTF-16 units, so
// Neovim's client inserts at the right column after a non-BMP character.
func TestCompletionRangeIsUTF16(t *testing.T) {
	c := newTestClient(t)
	marked := "query { country(code:\"🌏\") { na| } }"
	prefix := marked[:strings.Index(marked, "|")]
	uri := "file:///queries/unicode.graphql"
	c.open(uri, strings.Replace(marked, "|", "", 1))
	end := lspPosition(prefix)
	item := labels(c.complete(uri, end))["name"]
	want := Range{Start: Position{Line: 0, Character: end.Character - 2}, End: end}
	if item.TextEdit.Range != want || item.TextEdit.NewText != "name" {
		t.Fatalf("name edit %+v, want %q over %+v", item.TextEdit, "name", want)
	}
	// "🌏" is two UTF-16 units: the cursor sits at 31, not at its rune column 30.
	if end.Character != 31 {
		t.Fatalf("test position %d, want 31", end.Character)
	}
}

// Incremental edits address UTF-16 columns: an edit after a non-BMP
// character lands where the editor meant it.
func TestIncrementalChangesUseUTF16(t *testing.T) {
	c := newTestClient(t)
	uri := "file:///queries/edit.graphql"
	c.open(uri, "query { country(code:\"🌏\") { } }")
	// Insert "na" before the closing brace of the inner selection: column 29 in UTF-16.
	at := Position{Line: 0, Character: 29}
	c.change(uri, Range{Start: at, End: at}, "na")
	_, text, _ := c.server.document(c.key, uri)
	if text != "query { country(code:\"🌏\") { na} }" {
		t.Fatalf("text after edit %q", text)
	}
	if got := labels(c.complete(uri, Position{Line: 0, Character: 31})); got["name"].Label != "name" {
		t.Fatalf("name not offered after the edit: %v", keys(got))
	}
}

// Arguments and input fields insert "name: " and ask to complete again, so
// the value list follows without a prompt; fields insert their name only.
func TestCompletionInsertText(t *testing.T) {
	c := newTestClient(t)
	cases := []struct {
		marked, label, newText string
		command                bool
	}{
		{"query { countries(fi|) { name } }", "filter", "filter: ", true},
		{"query { countries(filter: { na| }) { name } }", "name", "name: ", true},
		{"query { coun| }", "countries", "countries", false},
		{"query Test($code: ID!) { country(code: $co|) { name } }", "$code", "$code", false},
	}
	for i, tc := range cases {
		uri := fmt.Sprintf("file:///queries/insert%d.graphql", i)
		prefix := tc.marked[:strings.Index(tc.marked, "|")]
		c.open(uri, strings.Replace(tc.marked, "|", "", 1))
		item, ok := labels(c.complete(uri, lspPosition(prefix)))[tc.label]
		if !ok {
			t.Errorf("%s: %q not offered", tc.marked, tc.label)
			continue
		}
		if item.TextEdit.NewText != tc.newText || (item.Command != nil) != tc.command {
			t.Errorf("%s: %q inserts %q with command %v", tc.marked, tc.label, item.TextEdit.NewText, item.Command)
		}
		if tc.label == "$code" && item.TextEdit.Range.Start.Character != lspPosition(prefix).Character-3 {
			t.Errorf("$code edit starts at %d, want the $", item.TextEdit.Range.Start.Character)
		}
	}
}

// Items keep the schema's field order through sortText.
func TestCompletionKeepsSchemaOrder(t *testing.T) {
	c := newTestClient(t)
	uri := "file:///queries/order.graphql"
	c.open(uri, "query { countries {  } }")
	items := c.complete(uri, Position{Line: 0, Character: 20})
	var got []string
	for i, item := range items {
		if i > 0 && items[i-1].SortText >= item.SortText {
			t.Fatalf("sortText %q after %q", item.SortText, items[i-1].SortText)
		}
		got = append(got, item.Label)
	}
	want := []string{"code", "name", "native", "awsRegion", "continent", "languages", "__typename"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("labels %v, want %v", got, want)
	}
}

func (c *testClient) waitDiagnostics(uri string, ok func([]Diagnostic) bool) []Diagnostic {
	c.t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		c.mu.Lock()
		d, found := c.diags[uri]
		c.mu.Unlock()
		if found && ok(d) {
			return d
		}
		select {
		case <-c.seen:
		case <-deadline:
			c.t.Fatalf("diagnostics for %s: %+v", uri, d)
		}
	}
}

// Validation errors are pushed after a change and cleared by the fix.
func TestDiagnosticsAppearAndClear(t *testing.T) {
	c := newTestClient(t)
	uri := "file:///queries/diag.graphql"
	c.open(uri, "query { countries { nonexistentField } }")
	d := c.waitDiagnostics(uri, func(d []Diagnostic) bool { return len(d) == 1 })
	want := Range{Start: Position{Line: 0, Character: 20}, End: Position{Line: 0, Character: 36}}
	if d[0].Range != want || d[0].Severity != severityError {
		t.Fatalf("diagnostic %+v, want an error over %+v", d[0], want)
	}
	c.change(uri, Range{Start: Position{Line: 0, Character: 20}, End: Position{Line: 0, Character: 36}}, "name")
	c.waitDiagnostics(uri, func(d []Diagnostic) bool { return len(d) == 0 })
}

func TestDiagnosticsReportSyntaxErrors(t *testing.T) {
	c := newTestClient(t)
	uri := "file:///queries/syntax.graphql"
	c.open(uri, "query { countries { name }")
	d := c.waitDiagnostics(uri, func(d []Diagnostic) bool { return len(d) == 1 })
	if d[0].Range.Start != (Position{Line: 0, Character: 26}) {
		t.Fatalf("syntax diagnostic at %+v, want the end of text", d[0].Range)
	}
	if got := Diagnose(nil, "query { nope }"); len(got) != 0 {
		t.Fatalf("without a schema a valid document has diagnostics %+v", got)
	}
}

// Journey 07 counts exactly one error for an unknown root field.
func TestDiagnoseOneErrorForUnknownField(t *testing.T) {
	c := newTestClient(t)
	uri := "file:///queries/nope.graphql"
	c.open(uri, "query { nope }")
	// The empty text didOpen sends may publish first; wait for the change's.
	d := c.waitDiagnostics(uri, func(d []Diagnostic) bool { return len(d) > 0 })
	if len(d) != 1 || d[0].Range.Start.Character != 8 || d[0].Range.End.Character != 12 {
		t.Fatalf("diagnostics %+v, want one over nope", d)
	}
}

func TestHoverDescribesFieldsAndArguments(t *testing.T) {
	c := newTestClient(t)
	uri := "file:///queries/hover.graphql"
	text := "query { countries(filter: {}) { name } }"
	c.open(uri, text)
	hover := func(word string) string {
		var answer struct {
			Result *struct {
				Contents MarkupContent `json:"contents"`
			} `json:"result"`
		}
		defer func() {
			if answer.Result != nil && answer.Result.Contents.Kind != "plaintext" {
				t.Errorf("%s hover is %s; Neovim needs a parser to show markdown", word, answer.Result.Contents.Kind)
			}
		}()
		c.call("textDocument/hover", map[string]interface{}{"textDocument": map[string]string{"uri": uri},
			"position": lspPosition(text[:strings.Index(text, word)+1])}, &answer)
		if answer.Result == nil {
			return ""
		}
		return answer.Result.Contents.Value
	}
	if got := hover("countries"); got != "countries(filter: CountryFilterInput): [Country!]!" {
		t.Errorf("countries hover %q", got)
	}
	if got := hover("filter"); got != "filter: CountryFilterInput" {
		t.Errorf("filter hover %q", got)
	}
	if got := hover("name"); got != "name(lang: String): String!" {
		t.Errorf("name hover %q", got)
	}
}

// Clients whose schema files have the same text share one parsed schema,
// released with the last of them.
func TestSessionsShareSchema(t *testing.T) {
	c := newTestClient(t)
	root := t.TempDir()
	sdl, _ := os.ReadFile(filepath.Join("testdata", "audit", "schema.graphql"))
	os.WriteFile(filepath.Join(root, "schema.graphql"), sdl, 0o644)
	c.server.Handle(2, "initialize", fmt.Sprintf(`{"rootUri":"file://%s"}`, root))
	c.server.mu.Lock()
	shared := len(c.server.schemas)
	a, b := c.server.sessions[1].schema, c.server.sessions[2].schema
	c.server.mu.Unlock()
	if shared != 1 || a != b || a.users != 2 {
		t.Fatalf("%d schemas for two clients of one schema", shared)
	}
	c.server.Handle(1, "exit", "[]")
	c.server.Handle(2, "exit", "[]")
	if len(c.server.schemas) != 0 {
		t.Fatalf("%d schemas kept after both clients exit", len(c.server.schemas))
	}
}

// A name given a value after the position is used too.
func TestCompletionExcludesNamesUsedAfterPosition(t *testing.T) {
	c := newTestClient(t)
	for i, marked := range []string{
		"query { countries(fi| filter: {}) { name } }",
		"query { countries(filter: { na| name: {} }) { name } }",
	} {
		uri := fmt.Sprintf("file:///queries/after%d.graphql", i)
		c.open(uri, strings.Replace(marked, "|", "", 1))
		got := labels(c.complete(uri, lspPosition(marked[:strings.Index(marked, "|")])))
		for _, bad := range []string{"filter", "name"} {
			if _, ok := got[bad]; ok {
				t.Errorf("%s: %q is offered though used later", marked, bad)
			}
		}
	}
}
