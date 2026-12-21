package tui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEditorVariablesRequireStrictJSONObject(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", "[]", "null", "1", `{"x":1,}`, `{"x":/* no */1}`} {
		if _, err := parseEditorVariables(text); err == nil {
			t.Fatalf("accepted invalid variables %q", text)
		}
	}
	for _, text := range []string{`{}`, `{"country":"IN","n":1,"list":[null,true]}`} {
		if _, err := parseEditorVariables(text); err != nil {
			t.Fatal(err)
		}
	}
}
func TestEditorHTTPUsesLiveVariablesAndRetainsErrorResponse(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"POST", "GET"} {
		t.Run(method, func(t *testing.T) {
			client := editorTestClient(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != method {
					t.Errorf("method %s", r.Method)
				}
				var payload struct {
					Query         string
					Variables     map[string]string
					OperationName string
				}
				if method == "POST" {
					if r.Header.Get("Content-Type") != "application/json" {
						t.Error("wrong content type")
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Error(err)
					}
				} else {
					payload.Query = r.URL.Query().Get("query")
					payload.OperationName = r.URL.Query().Get("operationName")
					json.Unmarshal([]byte(r.URL.Query().Get("variables")), &payload.Variables)
				}
				if payload.Query != "query Test($code: ID!){country(code:$code){name}}" || payload.Variables["code"] != "IN" || payload.OperationName != "Test" {
					t.Errorf("wrong request %#v", payload)
				}
				if !strings.Contains(r.Header.Get("Accept"), "application/graphql-response+json") {
					t.Error("missing response media type")
				}
				w.Header().Set("Content-Type", "application/graphql-response+json")
				w.Header().Add("X-Test", "first")
				w.Header().Add("X-Test", "second")
				w.WriteHeader(400)
				io.WriteString(w, `{"errors":[{"message":"bad variable"}],"data":null}`)
			})
			status, head, stream, err := performEditorRequest(context.Background(), client, method, "https://example.test/graphql", "query Test($code: ID!){country(code:$code){name}}", `{"code":"IN"}`, "Test", nil)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(stream)
			stream.Close()
			if err != nil {
				t.Fatal(err)
			}
			if status != "400 Bad Request" || !strings.HasPrefix(head, "HTTP/1.1 400 Bad Request\n") || !strings.Contains(head, "\nX-Test: first\nX-Test: second\n") || string(body) != `{"errors":[{"message":"bad variable"}],"data":null}` {
				t.Fatalf("lost actual response: %s %s %s", status, head, body)
			}
		})
	}
}
func TestEditorHTTPNonJSONBodyIsPreserved(t *testing.T) {
	t.Parallel()
	client := editorTestClient(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		io.WriteString(w, "<html>upstream down</html>")
	})
	_, head, body, err := performEditorRequest(context.Background(), client, "POST", "https://example.test/graphql", "query{x}", "{}", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	root := t.TempDir()
	snapshot, err := stageResponse(root, 1, "502 Bad Gateway", head, body, time.Now())
	if err != nil || !snapshot.Raw || snapshot.Head[0] != "HTTP/1.1 502 Bad Gateway" {
		t.Fatalf("a non-JSON body is not marked raw: %+v %v", snapshot, err)
	}
	data, err := os.ReadFile(snapshot.source(root))
	if err != nil {
		t.Fatal(err)
	}
	if _, stored, _ := strings.Cut(string(data), "\n"); stored != "<html>upstream down</html>" {
		t.Fatalf("the body is not stored as received: %q", stored)
	}
}

type editorTransport func(*http.Request) (*http.Response, error)

func (f editorTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func editorTestClient(handler http.HandlerFunc) *http.Client {
	return &http.Client{Transport: editorTransport(func(r *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
		return recorder.Result(), nil
	})}
}
