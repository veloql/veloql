package tui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// shellArgs runs command through /bin/sh with curl replaced by printf, so a
// real shell decides how the export's quoting splits.
func shellArgs(t *testing.T, command string) []string {
	t.Helper()
	if !strings.HasPrefix(command, "curl ") {
		t.Fatalf("export %q does not start with curl", command)
	}
	out, err := exec.Command("/bin/sh", "-c", `printf '%s\0' `+strings.TrimPrefix(command, "curl ")).Output()
	if err != nil {
		t.Fatalf("sh rejected the export: %v\n%s", err, command)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// U15: Copy as cURL keeps {{templates}} unresolved, sends what a send sends
// (the default headers, then the tab's), and quotes for a POSIX shell.
func TestCurlExportKeepsTemplates(t *testing.T) {
	t.Parallel()
	query := "query Op($id: ID!) {\n  user(id: $id) { name } # it's\n}"
	command, err := curlCommand("POST", "https://{{host}}/graphql", query, `{"id": "{{userID}}"}`, "Op", `{"Authorization": "Bearer {{token}}", "X-Note": "a 'b' \\ $HOME"}`)
	if err != nil {
		t.Fatal(err)
	}
	args := shellArgs(t, command)
	want := []string{"-X", "POST", "https://{{host}}/graphql",
		"-H", "Accept: application/graphql-response+json, application/json;q=0.9",
		"-H", "Authorization: Bearer {{token}}",
		"-H", "Content-Type: application/json",
		"-H", `X-Note: a 'b' \ $HOME`,
		"--data-raw"}
	if len(args) != len(want)+1 || !reflect.DeepEqual(args[:len(want)], want) {
		t.Fatalf("export arguments\n%q\nwant\n%q then a body", args, want)
	}
	var body struct {
		Query     string            `json:"query"`
		Variables map[string]string `json:"variables"`
		Operation string            `json:"operationName"`
	}
	if err := json.Unmarshal([]byte(args[len(want)]), &body); err != nil || body.Query != query || body.Variables["id"] != "{{userID}}" || body.Operation != "Op" {
		t.Fatalf("export body %q: %+v %v", args[len(want)], body, err)
	}
}

// A GET export puts the request in the URL as a GET send does.
func TestCurlExportGet(t *testing.T) {
	t.Parallel()
	command, err := curlCommand("GET", "https://api.test/graphql", "{ a }", "{}", "", "{}")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-G", "https://api.test/graphql",
		"-H", "Accept: application/graphql-response+json, application/json;q=0.9",
		"--data-urlencode", "query={ a }", "--data-urlencode", "variables={}"}
	if args := shellArgs(t, command); !reflect.DeepEqual(args, want) {
		t.Fatalf("GET export %q, want %q", args, want)
	}
}

// U15: import accepts -X, -H, -d, --data and --data-raw with a JSON body
// holding a string query, in the spellings a shell and a paste produce.
func TestCurlImportAccepts(t *testing.T) {
	t.Parallel()
	want := curlRequest{method: "POST", url: "https://api.test/graphql", query: "query Op { a }", variables: `{"n":1}`, operation: "Op",
		headers: map[string]string{"Authorization": "Bearer {{token}}", "Content-Type": "application/json"}}
	body := `{"query":"query Op { a }","variables":{"n":1},"operationName":"Op"}`
	for _, text := range []string{
		`curl -X POST 'https://api.test/graphql' -H 'Authorization: Bearer {{token}}' -H 'Content-Type: application/json' --data-raw '` + body + `'`,
		"curl 'https://api.test/graphql' \\\n  -H 'Authorization: Bearer {{token}}' \\\n  -H \"Content-Type: application/json\" \\\n  -d '" + body + "'",
		// A paste into a one-line field turns each line break into a space.
		`curl 'https://api.test/graphql' \  -H 'Authorization: Bearer {{token}}' \  -H 'Content-Type: application/json' \  --data '` + body + `'`,
		`curl --data "{\"query\":\"query Op { a }\",\"variables\":{\"n\":1},\"operationName\":\"Op\"}" -H 'Authorization: Bearer {{token}}' -H 'Content-Type: application/json' https://api.test/graphql`,
	} {
		got, err := parseCurl(text)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("parseCurl(%q) = %+v, %v; want %+v", text, got, err, want)
		}
	}
	// Variables are optional, and an export imports as itself.
	got, err := parseCurl(`curl https://a.test -d '{"query":"{ a }"}'`)
	if err != nil || got.variables != "{}" || got.method != "POST" || len(got.headers) != 0 {
		t.Errorf("a body without variables: %+v, %v", got, err)
	}
	command, _ := curlCommand("POST", "https://{{host}}/graphql", "query Op { a }", `{"n": 1}`, "Op", `{"Authorization": "Bearer {{token}}"}`)
	if got, err := parseCurl(command); err != nil || got.url != "https://{{host}}/graphql" || got.query != "query Op { a }" || got.headers["Authorization"] != "Bearer {{token}}" {
		t.Errorf("an export does not import as itself: %+v, %v", got, err)
	}
}

// Owner decision (2026-11-23): a browser's "Copy as cURL" imports. It adds
// --compressed and quotes bodies with special characters as $'...'.
func TestCurlImportAcceptsBrowserExports(t *testing.T) {
	t.Parallel()
	text := "curl 'https://api.test/graphql' \\\n  -H 'accept: */*' \\\n  -H 'content-type: application/json' \\\n" +
		// As Chrome writes it: \\ for a backslash, \' for a quote, \uHHHH and
		// \xHH for other characters.
		`  --data-raw $'{"query":"query { a(s: \\"it\'s\\") }\\n","variables":{"name":"caf\u00e9\x21"}}' \` + "\n  --compressed"
	got, err := parseCurl(text)
	if err != nil {
		t.Fatalf("parseCurl(%q): %v", text, err)
	}
	if got.query != "query { a(s: \"it's\") }\n" || got.variables != `{"name":"café!"}` || got.headers["accept"] != "*/*" {
		t.Fatalf("browser export imported as %+v", got)
	}
}

// A GET export (-G with --data-urlencode) imports as itself.
func TestCurlImportRoundTripsGet(t *testing.T) {
	t.Parallel()
	command, err := curlCommand("GET", "https://api.test/graphql", "query Op($n: Int) { a(n: $n) }", `{"n": 1}`, "Op", "{}")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseCurl(command)
	if err != nil {
		t.Fatalf("parseCurl(%q): %v", command, err)
	}
	if got.method != "GET" || got.url != "https://api.test/graphql" || got.query != "query Op($n: Int) { a(n: $n) }" || got.variables != `{"n":1}` || got.operation != "Op" {
		t.Fatalf("GET export imported as %+v", got)
	}
}

// Anything else is an error that names the problem.
func TestCurlImportRejects(t *testing.T) {
	t.Parallel()
	body := ` -d '{"query":"{ a }"}'`
	for text, want := range map[string]string{
		`wget https://a.test` + body:                                        "start with curl",
		`curl https://a.test -k` + body:                                     "-k",
		`curl -G https://a.test` + body:                                     "-G",
		`curl https://a.test --data-urlencode 'query={ a }'`:                "-G",
		`curl -G https://a.test --data-urlencode 'variables={}'`:            "query",
		`curl -G https://a.test --data-urlencode 'debug=1'`:                 "debug",
		`curl https://a.test -d $'{"query":"{ a }"`:                         "quote",
		`curl -XPOST https://a.test` + body:                                 "-XPOST",
		`curl -X PUT https://a.test` + body:                                 "PUT",
		`curl -X`:                                                           "-X needs a value",
		`curl` + body:                                                       "no URL",
		`curl https://a.test https://b.test` + body:                         "one URL",
		`curl ftp://a.test` + body:                                          "http",
		`curl https://a.test`:                                               "no body",
		`curl https://a.test -d 'query=1'`:                                  "JSON",
		`curl https://a.test -d '{"variables":{}}'`:                         "query",
		`curl https://a.test -d '{"query":1}'`:                              "query",
		`curl https://a.test -d '{"query":"{ a }","variables":[1]}'`:        "variables",
		`curl https://a.test -H 'NoColon'` + body:                           "Name: value",
		`curl 'https://a.test` + body:                                       "quote",
		`curl https://a.test -d '{"query":"{ a }"}' -d '{"query":"{ b }"}'`: "one body",
	} {
		if _, err := parseCurl(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("parseCurl(%q) error %v, want one mentioning %q", text, err, want)
		}
	}
}

// Import from the palette makes one new tab holding the request; an invalid
// command shows the error in the dialog and makes no tab.
func TestCurlImportCreatesATab(t *testing.T) {
	t.Parallel()
	m := fixture()
	root := t.TempDir()
	m.neovimEditor = &neovimEditor{root: root}
	before := len(m.current().Tabs)
	run := func(text string) {
		m.runPaneCommand(editorCommand{ID: "import_curl"})
		if m.namePrompt() == nil {
			t.Fatal("import_curl opened no prompt")
		}
		m.Update(tea.PasteMsg{Content: text})
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	run(`curl https://a.test -k -d '{"query":"{ a }"}'`)
	if p := m.namePrompt(); p == nil || !strings.Contains(p.err, "-k") || len(m.current().Tabs) != before {
		t.Fatalf("an invalid import: prompt %v, %d tabs", p != nil, len(m.current().Tabs))
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	run("curl -X GET 'https://api.test/graphql' \\\n -H 'X-Key: {{key}}' --data-raw '{\"query\":\"query Find { a }\",\"variables\":{\"n\":1},\"operationName\":\"Find\"}'")
	if m.namePrompt() != nil || len(m.current().Tabs) != before+1 {
		t.Fatalf("a valid import: prompt open %v, %d tabs", m.namePrompt() != nil, len(m.current().Tabs))
	}
	w := m.current()
	tab := w.Tabs[w.Active]
	if w.Active != before || tab.Name != "Find" || tab.ID == "" || w.ID == "" {
		t.Fatalf("imported tab %+v at %d in workspace %q", tab, w.Active, w.ID)
	}
	if r := m.request(); r.url.Value() != "https://api.test/graphql" || requestMethods[r.method] != "GET" {
		t.Fatalf("imported request %q %s", r.url.Value(), requestMethods[r.method])
	}
	dir := filepath.Join(root, "workspaces", w.ID, tab.ID)
	read := func(name string) string { data, _ := os.ReadFile(filepath.Join(dir, name)); return string(data) }
	var variables, headers map[string]any
	if read("query.graphql") != "query Find { a }\n" || json.Unmarshal([]byte(read("variables.json")), &variables) != nil || variables["n"] != 1.0 ||
		json.Unmarshal([]byte(read("headers.json")), &headers) != nil || !reflect.DeepEqual(headers, map[string]any{"X-Key": "{{key}}"}) {
		t.Fatalf("imported documents: query %q variables %q headers %q", read("query.graphql"), read("variables.json"), read("headers.json"))
	}
}
