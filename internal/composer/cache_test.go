package composer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSchemaCacheScopesCredentialsAndRefreshes(t *testing.T) {
	raw, err := os.ReadFile("../../schema/testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") == "" {
			t.Error("missing authentication")
		}
		var body struct{ OperationName string }
		json.NewDecoder(r.Body).Decode(&body)
		data := string(raw)
		if body.OperationName == "VeloqlCapabilities" {
			data = `{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	dir := t.TempDir()
	headers := http.Header{"Authorization": {"Bearer first-secret"}}
	snapshot, cached, err := LoadSchema(context.Background(), dir, "https://example.test/graphql", headers, false, client)
	if err != nil || cached || snapshot.Type("User") == nil || calls != 2 {
		t.Fatal(cached, calls, err)
	}
	if _, cached, err = LoadSchema(context.Background(), dir, "https://example.test/graphql", headers, false, client); err != nil || !cached || calls != 2 {
		t.Fatal(cached, calls, err)
	}
	if _, cached, err = LoadSchema(context.Background(), dir, "https://example.test/graphql", headers, true, client); err != nil || cached || calls != 4 {
		t.Fatal(cached, calls, err)
	}
	headers.Set("Authorization", "Bearer second-secret")
	if _, _, err = LoadSchema(context.Background(), dir, "https://example.test/graphql", headers, false, client); err != nil || calls != 6 {
		t.Fatal(calls, err)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 2 {
		t.Fatal("credentials shared one cached schema")
	}
	for _, f := range files {
		if strings.Contains(f.Name(), "secret") || strings.Contains(f.Name(), "example") {
			t.Fatal("credentials/endpoint exposed in filename")
		}
	}
	key, _ := CacheKey("https://example.test/graphql", headers)
	os.WriteFile(filepath.Join(dir, key+".json"), []byte("corrupt"), 0600)
	if _, _, err = LoadSchema(context.Background(), dir, "https://example.test/graphql", headers, false, client); err != nil || calls != 8 {
		t.Fatal("corrupt cache not refreshed", err)
	}
}
func TestCacheKeyCanonicalizesHeaderNames(t *testing.T) {
	first, _ := CacheKey("https://EXAMPLE.test/graphql", http.Header{"authorization": {"test"}})
	second, _ := CacheKey("https://example.test/graphql", http.Header{"Authorization": {"test"}})
	if first != second {
		t.Fatal("equivalent endpoint/header casing generated different cache identity")
	}
}
func TestSameEndpointMatchesCacheIdentity(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"https://EXAMPLE.test/graphql", "https://example.test/graphql#v2", true},
		{" https://example.test/graphql ", "HTTPS://example.test/graphql", true},
		{"https://example.test/graphql", "https://example.test/GraphQL", false},
		{"https://example.test/graphql", "https://other.test/graphql", false},
		{"", "https://example.test/graphql", false},
		{"not a url", "https://example.test/graphql", false},
	} {
		if SameEndpoint(tc.a, tc.b) != tc.same {
			t.Fatalf("SameEndpoint(%q, %q) != %t", tc.a, tc.b, tc.same)
		}
		first, firstErr := CacheKey(tc.a, nil)
		second, secondErr := CacheKey(tc.b, nil)
		if firstErr == nil && secondErr == nil && (first == second) != tc.same {
			t.Fatalf("SameEndpoint(%q, %q) disagrees with CacheKey", tc.a, tc.b)
		}
	}
}
