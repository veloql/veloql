package tui

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeadersUniqueDecodedNamesAndLocations(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"{\n  \"X\":\"first\",\n  \"X\":\"second\"\n}",
		"{\n  \"X\":\"first\",\n  \"x\":\"second\"\n}",
		"{\n  \"X\":\"first\",\n  \"\\u0058\":\"second\"\n}",
		"{\n  \"X\":\"first\",\n  \"\\u0078\":\"second\"\n}",
	} {
		_, err := parseEditorHeaders(text)
		var diagnostic *headerValidationError
		if !errors.As(err, &diagnostic) || diagnostic.Line != 3 || diagnostic.Column < 3 || !strings.Contains(err.Error(), "Duplicate") {
			t.Fatalf("lost duplicate/location: %v", err)
		}
	}
	for _, text := range []string{`{"bad name":"x"}`, `{"X":null}`, `{"X":42}`, `{"X":{}}`, `{"X":[]}`, `{"X":"\u0000"}`, `{"X":"\r\n"}`, `{"X":"\u007f"}`, `{"X":"a"} {}`, `{"X":"a",}`} {
		_, err := parseEditorHeaders(text)
		var diagnostic *headerValidationError
		if !errors.As(err, &diagnostic) || diagnostic.Line < 1 || diagnostic.Column < 1 {
			t.Fatalf("accepted invalid input/lost location: %q %v", text, err)
		}
	}
	h, err := parseEditorHeaders(`{"X-Empty":"","X-Tab":"a\tb","Authorization":"Bearer {{token}}"}`)
	if err != nil || h.Get("X-Tab") != "a\tb" {
		t.Fatalf("valid headers rejected: %v", err)
	}
	// Environment names remain case-sensitive despite HTTP's case folding.
	if _, err := parseEnvironments([]byte(`{"prod":{"X":1,"x":2}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestHeaderDuplicateSendMakesNoHTTPCalls(t *testing.T) {
	m := editorUsabilityFixture(t)
	calls := 0
	previous := requestHTTPClient
	requestHTTPClient = &http.Client{Transport: editorTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected transport call")
	})}
	t.Cleanup(func() { requestHTTPClient = previous })
	m.request().url.SetValue("https://example.test/graphql")
	for _, text := range []string{`{"X":"a","X":"b"}`, `{"X":"a","x":"b"}`, `{"X":"a","\u0058":"b"}`} {
		m.requestAction(actRequestInputHeaders, 0)
		m.syncEditorPanes()
		editorLua(t, m, `local win,text=...;vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(win),0,-1,false,{text})`, nil, m.neovimEditor.windows["headers"], text)
		editorLua(t, m, `local b=vim.fn.bufadd(...);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{}'})`, nil, requestDocumentPath(m.request().queryPath, "variables.json"))
		if cmd := m.sendEditorRequest(); cmd != nil {
			cmd()
		}
		if calls != 0 || !strings.Contains(m.status, "Duplicate") {
			t.Fatalf("invalid headers reached HTTP or wrong error: calls=%d status=%s", calls, m.status)
		}
		want := m.status
		path := filepath.Join(filepath.Dir(m.request().queryPath), "headers.json")
		if err := m.validateEditorHeaderDiagnostics(path); err != nil {
			t.Fatal(err)
		}
		var diagnostics []struct {
			Message  string `msgpack:"message"`
			UserData struct {
				Revision int `msgpack:"revision"`
			} `msgpack:"user_data"`
		}
		editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);return vim.diagnostic.get(b,{namespace=vim.api.nvim_create_namespace('veloql-header-semantics')})`, &diagnostics, m.neovimEditor.windows["headers"])
		if len(diagnostics) != 1 || diagnostics[0].Message != want || diagnostics[0].UserData.Revision == 0 {

			t.Fatalf("diagnostic differs from send error: %+v want %s", diagnostics, want)
		}
	}
	editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'{}'})`, nil, m.neovimEditor.windows["headers"])
	if err := m.validateEditorHeaderDiagnostics(filepath.Join(filepath.Dir(m.request().queryPath), "headers.json")); err != nil {
		t.Fatal(err)
	}
	var count int
	editorLua(t, m, `return #vim.diagnostic.get(vim.api.nvim_win_get_buf(...),{namespace=vim.api.nvim_create_namespace('veloql-header-semantics')})`, &count, m.neovimEditor.windows["headers"])
	if count != 0 {
		t.Fatal("corrected headers retained stale diagnostic")
	}
}

func TestEditorHeaderDiagnosticsHaveSingleSemanticOwner(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.requestAction(actRequestInputHeaders, 0)
	m.syncEditorPanes()
	path := requestDocumentPath(m.request().queryPath, "headers.json")
	for _, text := range []string{`{"bad name":"value"}`, `{"X":42}`, `{"X":"\r\n"}`, `[]`, `{ invalid`, `{"X":"a","X":"b"}`, `{}`} {
		editorLua(t, m, `local win,text=...;local b=vim.api.nvim_win_get_buf(win);vim.api.nvim_buf_set_lines(b,0,-1,false,{text});vim.api.nvim_exec_autocmds('TextChanged',{buffer=b});_G.veloql_save_buffer(b)`, nil, m.neovimEditor.windows["headers"], text)
		if err := m.validateEditorHeaderDiagnostics(path); err != nil {
			t.Fatal(err)
		}
		var diagnostics []struct {
			Message  string `msgpack:"message"`
			UserData struct {
				Revision int `msgpack:"revision"`
			} `msgpack:"user_data"`
		}
		// Inspect every namespace: looking only at the Go namespace can hide
		// a second Lua validator with different messages or validation rules.
		editorLua(t, m, `return vim.diagnostic.get(vim.api.nvim_win_get_buf(...))`, &diagnostics, m.neovimEditor.windows["headers"])
		_, want := parseEditorHeaders(text)
		if want == nil {
			if len(diagnostics) != 0 {
				t.Fatalf("corrected headers retained diagnostics: %+v", diagnostics)
			}
		} else if len(diagnostics) != 1 || diagnostics[0].Message != want.Error() || diagnostics[0].UserData.Revision == 0 {
			t.Fatalf("headers %s have divergent semantic owners: %+v; want one revisioned Go diagnostic %q", text, diagnostics, want)
		}
	}
}
