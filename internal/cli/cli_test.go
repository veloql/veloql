package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/veloql/veloql/skills"
)

// fakeAPI is a GraphQL endpoint: introspection answers with the schema
// package's rich fixture (Query.user(id: ID!): User); a query naming "fail"
// answers with a GraphQL error; anything else with data.
type fakeAPI struct {
	*httptest.Server
	mu   sync.Mutex
	last struct {
		header http.Header
		body   map[string]any
	}
	introspections int
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	fixture, err := os.ReadFile("../../schema/testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{}
	api.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(data, &body)
		query, _ := body["query"].(string)
		api.mu.Lock()
		defer api.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(query, "VeloqlCapabilities") {
			// The capability probe: the oldest introspection, no optional fields.
			w.Write([]byte(`{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`))
			return
		}
		if strings.Contains(query, "__schema") {
			api.introspections++
			w.Write(fixture)
			return
		}
		api.last.header, api.last.body = r.Header.Clone(), body
		if strings.Contains(query, "fail") {
			w.Write([]byte(`{"errors":[{"message":"boom"}],"data":null}`))
			return
		}
		w.Write([]byte(`{"data":{"user":{"name":"Ada"}}}`))
	}))
	t.Cleanup(api.Close)
	return api
}

const secretToken = "s3cret-token"

// fixture writes a session with two workspaces as the TUI would: Shop has
// the tab User (two operations, the second saved as chosen) on the dev
// environment; Lab has a tab also named User and one named Only.
func fixture(t *testing.T, endpoint string) string {
	t.Helper()
	root := t.TempDir()
	session := `{
  "workspaces": [
    {"id": "w1", "name": "Shop", "environment": "dev", "active": 0, "tabs": [
      {"id": "t1", "name": "User", "request": {"url": "{{endpoint}}", "method": 0, "operation": "Second"}}
    ]},
    {"id": "w2", "name": "Lab/2", "active": 0, "tabs": [
      {"id": "t2", "name": "User", "request": {"url": "` + endpoint + `", "method": 0}},
      {"id": "t3", "name": "Only", "request": {"url": "` + endpoint + `", "method": 1}}
    ]}
  ],
  "active": 0
}`
	write := func(rel, text string) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("session.json", session)
	write("environments.jsonc", `{
  // dev
  "dev": {"endpoint": "`+endpoint+`", "token": "`+secretToken+`", "id": 7, "$timeoutSeconds": 5},
}`)
	write("workspaces/w1/t1/query.graphql", "query First { user(id: 1) { id } }\nquery Second($id: ID!) { user(id: $id) { name } }\n")
	write("workspaces/w1/t1/variables.json", `{"id": "{{id}}"}`)
	write("workspaces/w1/t1/headers.json", `{"Authorization": "Bearer {{token}}", "X-Trace": "on"}`)
	write("workspaces/w2/t2/query.graphql", "{ user(id: 2) { name } }\n")
	return filepath.Join(root, "session.json")
}

type result struct {
	code           int
	stdout, stderr string
}

func run(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Main(args, strings.NewReader(stdin), &out, &errOut)
	return result{code, out.String(), errOut.String()}
}

func (r result) json(t *testing.T) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	return v
}

func TestListPrintsTargetsAndEnvironmentNamesButNoValues(t *testing.T) {
	t.Parallel()
	state := fixture(t, "http://127.0.0.1:1/graphql")
	r := run(t, "", "list", "--json", "--state", state)
	if r.code != exitOK {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	if strings.Contains(r.stdout, secretToken) {
		t.Fatal("list printed an environment value")
	}
	v := r.json(t)
	if got := v["environments"].([]any); len(got) != 1 || got[0] != "dev" {
		t.Fatalf("environments = %v", got)
	}
	tabs := v["workspaces"].([]any)[0].(map[string]any)["tabs"].([]any)
	first := tabs[0].(map[string]any)
	if first["target"] != "Shop/User" || first["operation"] != "Second" || first["url"] != "{{endpoint}}" || first["active"] != true {
		t.Fatalf("first tab = %v", first)
	}
	if text := run(t, "", "list", "--state", state); !strings.Contains(text.stdout, "* Shop/User  POST {{endpoint}}  Second") || !strings.Contains(text.stdout, "Lab/2/Only  GET") {
		t.Fatalf("text list:\n%s", text.stdout)
	}
}

func TestSendResolvesTheSavedRequestLikeTheTUI(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	state := fixture(t, api.URL)
	r := run(t, "", "send", "Shop/User", "--state", state)
	if r.code != exitOK {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	if r.stdout != `{"data":{"user":{"name":"Ada"}}}`+"\n" {
		t.Fatalf("stdout = %q", r.stdout)
	}
	if !strings.Contains(r.stderr, "200 OK") {
		t.Fatalf("stderr = %q", r.stderr)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if got := api.last.header.Get("Authorization"); got != "Bearer "+secretToken {
		t.Fatalf("Authorization = %q", got)
	}
	if api.last.body["operationName"] != "Second" {
		t.Fatalf("operation = %v", api.last.body["operationName"])
	}
	// A whole-string reference keeps the value's JSON type.
	if id := api.last.body["variables"].(map[string]any)["id"]; id != float64(7) {
		t.Fatalf("variables.id = %#v", id)
	}
}

func TestSendFlagsOverrideOneRunOnly(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	state := fixture(t, api.URL)
	r := run(t, `{"id": "9"}`, "send", "Shop/User", "--state", state, "--operation", "First", "-H", "authorization: Basic x", "--variables-file", "-", "--json")
	if r.code != exitOK {
		t.Fatalf("exit %d: %s %s", r.code, r.stderr, r.stdout)
	}
	v := r.json(t)
	if v["ok"] != true || v["status_code"] != float64(200) || v["body"].(map[string]any)["data"] == nil {
		t.Fatalf("envelope = %v", v)
	}
	api.mu.Lock()
	if got := api.last.header.Values("Authorization"); len(got) != 1 || got[0] != "Basic x" {
		t.Fatalf("Authorization = %q", got)
	}
	if api.last.body["operationName"] != "First" || api.last.body["variables"].(map[string]any)["id"] != "9" {
		t.Fatalf("body = %v", api.last.body)
	}
	api.mu.Unlock()
	if r := run(t, "", "send", "Shop/User", "--state", state, "--operation", "Missing"); r.code != exitUsage || !strings.Contains(r.stderr, "First, Second") {
		t.Fatalf("unknown operation: exit %d %q", r.code, r.stderr)
	}
}

func TestSendReportsGraphQLErrorsAsFailure(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	state := fixture(t, api.URL)
	r := run(t, "", "send", "--state", state, "--url", api.URL, "--query", "{ fail }", "--json")
	if r.code != exitFailed {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	if v := r.json(t); v["ok"] != false || v["graphql_errors"] != float64(1) {
		t.Fatalf("envelope = %v", v)
	}
	if r := run(t, "", "send", "--state", state, "--url", "http://127.0.0.1:1/graphql", "--query", "{ a }", "--json"); r.code != exitFailed || r.json(t)["error"] == nil {
		t.Fatalf("transport error: exit %d %s", r.code, r.stdout)
	}
}

func TestUsageErrorsExitTwo(t *testing.T) {
	t.Parallel()
	state := fixture(t, "http://127.0.0.1:1/graphql")
	for name, args := range map[string][]string{
		"no target or url":    {"send", "--state", state},
		"unknown target":      {"send", "Nope/Tab", "--state", state},
		"ambiguous tab":       {"show", "User", "--state", state},
		"unknown environment": {"send", "Shop/User", "--state", state, "--env", "prod"},
		"missing reference":   {"send", "Lab/2/Only", "--state", state, "--query", "{ a }", "--variables", `{"x": "{{nothing}}"}`},
		"bad header":          {"send", "Lab/2/Only", "--state", state, "--query", "{ a }", "-H", "no colon"},
		"bad flag":            {"list", "--nope"},
		"unknown command":     {"nope"},
	} {
		if r := run(t, "", args...); r.code != exitUsage {
			t.Errorf("%s: exit %d, stderr %q", name, r.code, r.stderr)
		}
	}
	if r := run(t, "", "show", "User", "--state", state); !strings.Contains(r.stderr, "w1/t1") || !strings.Contains(r.stderr, "w2/t2") {
		t.Errorf("ambiguous target names no ids: %q", r.stderr)
	}
}

func TestTargetsResolveByNameIDAndUniqueTab(t *testing.T) {
	t.Parallel()
	s, err := openSession(fixture(t, "http://x/graphql"))
	if err != nil {
		t.Fatal(err)
	}
	for spec, want := range map[string]string{"Shop/User": "t1", "w2/t2": "t2", "Lab/2/User": "t2", "Only": "t3", " Lab/2 / Only ": "t3"} {
		got, err := s.find(spec)
		if err != nil || got.tab.ID != want {
			t.Errorf("find(%q) = %v, %v; want %s", spec, got.tab, err, want)
		}
	}
}

func TestCheckValidatesQueryAndVariablesAgainstTheSchema(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	state := fixture(t, api.URL)
	if r := run(t, "", "check", "Shop/User", "--state", state); r.code != exitOK {
		t.Fatalf("good request: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r := run(t, "", "check", "Shop/User", "--state", state, "--query", "query Second($id: ID!) {\n  user(id: $id) { nam }\n}")
	if r.code != exitFailed || !strings.HasPrefix(r.stdout, "query:2:19: ") || !strings.Contains(r.stdout, `"nam"`) {
		t.Fatalf("unknown field: exit %d\n%s", r.code, r.stdout)
	}
	r = run(t, "", "check", "Shop/User", "--state", state, "--variables", `{"other": 1}`, "--json")
	v := r.json(t)
	problems := v["problems"].([]any)
	if r.code != exitFailed || v["schema_checked"] != true || len(problems) != 2 {
		t.Fatalf("variables: exit %d %v", r.code, v)
	}
	// The schema came from one introspection and is cached for --offline.
	if r := run(t, "", "check", "Shop/User", "--state", state, "--offline"); r.code != exitOK {
		t.Fatalf("offline: exit %d %s", r.code, r.stderr)
	}
	api.mu.Lock()
	if api.introspections != 1 {
		t.Errorf("introspected %d times; want 1, then the cache", api.introspections)
	}
	api.mu.Unlock()
	// No cached schema for another endpoint: syntax only, and it says so.
	r = run(t, "", "check", "--state", state, "--url", "http://127.0.0.1:1/graphql", "--query", "{ anything }", "--offline", "--json")
	if v := r.json(t); r.code != exitOK || v["schema_checked"] != false || v["schema_error"] == nil {
		t.Fatalf("offline without cache: exit %d %v", r.code, v)
	}
	if r := run(t, "", "check", "--state", state, "--url", "http://127.0.0.1:1/graphql", "--query", "{ broken", "--offline"); r.code != exitFailed || !strings.HasPrefix(r.stdout, "query:1:") {
		t.Fatalf("syntax error: exit %d %s", r.code, r.stdout)
	}
}

func TestSchemaPrintsOneTypeOrAll(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	state := fixture(t, api.URL)
	r := run(t, "", "schema", "Shop/User", "--state", state, "--type", "query")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "type Query {") || !strings.Contains(r.stdout, "user(\"Stable ID\" id: ID!): User") || strings.Contains(r.stdout, "type User") {
		t.Fatalf("--type query: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := run(t, "", "schema", "Shop/User", "--state", state); !strings.Contains(r.stdout, "schema {") || !strings.Contains(r.stdout, "type User implements Node") {
		t.Fatalf("whole schema:\n%s", r.stdout)
	}
	if r := run(t, "", "schema", "Shop/User", "--state", state, "--type", "Nope"); r.code != exitUsage {
		t.Fatalf("unknown type: exit %d", r.code)
	}
}

// The CLI may run beside the TUI: it writes nothing but the schema cache.
func TestCommandsWriteNothingButTheSchemaCache(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	state := fixture(t, api.URL)
	root := filepath.Dir(state)
	snapshot := func() map[string][32]byte {
		files := map[string][32]byte{}
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.Contains(path, "schema-cache") {
				return err
			}
			data, _ := os.ReadFile(path)
			files[path] = sha256.Sum256(data)
			return nil
		})
		return files
	}
	before := snapshot()
	for _, args := range [][]string{
		{"list"}, {"show", "Shop/User", "--resolved"}, {"send", "Shop/User"}, {"send", "Shop/User", "--query", "{ fail }"},
		{"check", "Shop/User"}, {"schema", "Shop/User", "--refresh"},
	} {
		run(t, "", append(args, "--state", state)...)
	}
	after := snapshot()
	if len(before) != len(after) {
		t.Fatalf("files changed: %d before, %d after", len(before), len(after))
	}
	for path, sum := range before {
		if after[path] != sum {
			t.Errorf("%s changed", path)
		}
	}
}

func TestFormatReadsStdinAndKeepsInvalidInput(t *testing.T) {
	t.Parallel()
	if r := run(t, "query Q{a{b}}", "fmt"); r.code != exitOK || r.stdout != "query Q {\n  a {\n    b\n  }\n}\n" {
		t.Fatalf("graphql: exit %d %q %s", r.code, r.stdout, r.stderr)
	}
	if r := run(t, `{"a":[1,2]}`, "fmt", "--lang", "json"); r.code != exitOK || r.stdout != "{\n  \"a\": [\n    1,\n    2\n  ]\n}\n" {
		t.Fatalf("json: exit %d %q %s", r.code, r.stdout, r.stderr)
	}
	if r := run(t, "{ broken", "fmt"); r.code != exitFailed {
		t.Fatalf("invalid: exit %d", r.code)
	}
	path := filepath.Join(t.TempDir(), "q.graphql")
	os.WriteFile(path, []byte("{a}"), 0o640)
	if r := run(t, "", "fmt", "-w", path); r.code != exitOK {
		t.Fatalf("-w: exit %d %s", r.code, r.stderr)
	}
	data, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(data) != "{\n  a\n}" || info.Mode().Perm() != 0o640 {
		t.Fatalf("-w wrote %q with mode %v", data, info.Mode().Perm())
	}
}

func TestSkillPrintsTheEmbeddedSkillAndPointsToTheInstaller(t *testing.T) {
	t.Parallel()
	if r := run(t, "", "skill"); r.code != exitOK || r.stdout != skills.VeloQL || !strings.HasPrefix(r.stdout, "---\nname: veloql\ndescription: ") {
		t.Fatalf("skill: exit %d\n%.200s", r.code, r.stdout)
	}
	if r := run(t, "", "skill", "install"); r.code != exitUsage || !strings.Contains(r.stderr, "npx skills add veloql/veloql") {
		t.Fatalf("skill install: exit %d %q", r.code, r.stderr)
	}
}

// Every command the skill names exists, so the skill and the CLI stay in step.
func TestSkillNamesOnlyRealCommands(t *testing.T) {
	t.Parallel()
	for _, line := range strings.Split(skills.VeloQL, "\n") {
		if !strings.HasPrefix(line, "| `veloql ") {
			continue
		}
		name := strings.Fields(strings.TrimPrefix(line, "| `veloql "))[0]
		if !IsCommand(strings.Trim(name, "`")) {
			t.Errorf("the skill names veloql %s, which is not a command", name)
		}
	}
	for _, c := range commands {
		if c.name != "skill" && !strings.Contains(skills.VeloQL, "veloql "+c.name) {
			t.Errorf("the skill does not mention veloql %s", c.name)
		}
	}
}

func TestVersionPrintsTheStampedVersion(t *testing.T) {
	saved := Version
	t.Cleanup(func() { Version = saved })
	Version = "v1.2.3"
	if r := run(t, "", "version"); r.code != exitOK || r.stdout != "veloql 1.2.3\n" {
		t.Fatalf("version: exit %d %q %q", r.code, r.stdout, r.stderr)
	}
	Version = ""
	if got := CurrentVersion(); got == "" {
		t.Fatal("an unstamped build reports an empty version")
	}
	if r := run(t, "", "version", "extra"); r.code != exitUsage {
		t.Fatalf("version extra: exit %d", r.code)
	}
}
