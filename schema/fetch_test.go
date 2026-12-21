package schema_test

import (
	"context"
	"encoding/json"
	"github.com/veloql/veloql/schema"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestFetchAdaptsToServerIntrospectionCapabilities(t *testing.T) {
	fixture, err := os.ReadFile("testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, modern := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "modern"}[modern], func(t *testing.T) {
			client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Query, OperationName string
					Variables            map[string]any
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" || len(req.Variables) != 0 {
					t.Error("introspection lost credentials or inherited variables")
				}
				if req.OperationName == "VeloqlCapabilities" {
					if modern {
						_, _ = w.Write([]byte(`{"data":{"type":{"fields":[{"name":"isOneOf"},{"name":"specifiedByURL"},{"name":"inputFields","args":[{"name":"includeDeprecated"}]}]},"input":{"fields":[{"name":"isDeprecated"},{"name":"deprecationReason"}]},"field":{"fields":[{"name":"args","args":[{"name":"includeDeprecated"}]}]},"directive":{"fields":[{"name":"isRepeatable"},{"name":"args","args":[{"name":"includeDeprecated"}]}]},"schema":{"fields":[{"name":"description"}]}}}`))
					} else {
						_, _ = w.Write([]byte(`{"data":{"type":{"fields":[{"name":"name"}]},"input":{"fields":[{"name":"name"}]},"field":{"fields":[{"name":"name"}]},"directive":{"fields":[{"name":"name"}]},"schema":{"fields":[{"name":"types"}]}}}`))
					}
					return
				}
				if strings.Count(req.Query, "ofType") > 7 {
					w.WriteHeader(413)
					_, _ = w.Write([]byte(`{"errors":[{"message":"Query depth limit exceeded"}]}`))
					return
				}
				if req.OperationName != "IntrospectionQuery" {
					t.Errorf("unexpected operation %q", req.OperationName)
				}
				for _, optional := range []string{"isOneOf", "specifiedByURL", "inputFields(includeDeprecated: true)", "isRepeatable"} {
					if strings.Contains(req.Query, optional) != modern {
						t.Errorf("wrong capability %q in query", optional)
					}
				}
				if !strings.Contains(req.Query, "fields(includeDeprecated: true)") || !strings.Contains(req.Query, "enumValues(includeDeprecated: true)") {
					t.Error("deprecated members omitted")
				}
				_, _ = w.Write(fixture)
			}))
			s, err := schema.Fetch(context.Background(), "https://example.test/graphql", &schema.Options{Client: client, Headers: http.Header{"Authorization": {"Bearer fixture"}}})
			if err != nil {
				t.Fatal(err)
			}
			if s.Type("User") == nil {
				t.Fatal("schema not loaded")
			}
		})
	}
}

func TestFetchExpandsTruncatedTypeReferences(t *testing.T) {
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Query, OperationName string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.OperationName == "VeloqlCapabilities" {
			_, _ = w.Write([]byte(`{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`))
			return
		}
		ref := map[string]any{"kind": "SCALAR", "name": "String"}
		if strings.Count(req.Query, "ofType") < 10 {
			ref = map[string]any{"kind": "LIST"}
		}
		for range 10 {
			ref = map[string]any{"kind": "LIST", "ofType": ref}
		}
		response := map[string]any{"__schema": map[string]any{"queryType": map[string]string{"name": "Query"}, "types": []any{
			map[string]any{"kind": "OBJECT", "name": "Query", "fields": []any{map[string]any{"name": "matrix", "type": ref}}}, map[string]any{"kind": "SCALAR", "name": "String"},
		}}}
		_ = json.NewEncoder(w).Encode(response)
	}))
	s, err := schema.Fetch(context.Background(), "https://example.test/graphql", &schema.Options{Client: client})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Type("Query").Fields[0].Type.String(); got != "[[[[[[[[[[String]]]]]]]]]]" {
		t.Fatalf("truncated type: %s", got)
	}
}

// Exercise the HTTP adapter through a handler without binding a local port.
func handlerClient(handler http.Handler) schema.HTTPClient {
	return clientFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder.Result(), nil
	})
}
