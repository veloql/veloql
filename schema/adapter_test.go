package schema_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/veloql/veloql/schema"
)

const minimalSchema = `{"queryType":{"name":"Query"},"types":[{"kind":"OBJECT","name":"Query"}]}`
const minimalProbe = `{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`

func TestParseFormatsAndRoundTrip(t *testing.T) {
	fixture, err := os.ReadFile("testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Data struct {
			Schema json.RawMessage `json:"__schema"`
		}
	}
	if err := json.Unmarshal(fixture, &envelope); err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string][]byte{
		"response": fixture,
		"envelope": append(append([]byte(`{"__schema":`), envelope.Data.Schema...), '}'),
		"bare":     envelope.Data.Schema,
	} {
		t.Run(name, func(t *testing.T) {
			model, err := schema.Parse(input)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(model.Raw, input) || model.Type("Missing") != nil {
				t.Fatal("raw JSON or type lookup changed")
			}
			encoded, err := json.Marshal(model)
			if err != nil {
				t.Fatal(err)
			}
			reparsed, err := schema.Parse(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(model.Types, reparsed.Types) || !reflect.DeepEqual(model.Directives, reparsed.Directives) {
				t.Fatal("metadata lost during JSON round trip")
			}
			if got := model.Type("User").Fields[0].Type.Named(); got != "ID" {
				t.Fatalf("named type = %q", got)
			}
			original := model.Raw[0]
			input[0] ^= 1
			if model.Raw[0] != original {
				t.Fatal("raw JSON aliases caller input")
			}
			input[0] ^= 1
		})
	}
}

func TestParseRejectsInvalidSnapshots(t *testing.T) {
	for name, input := range map[string]string{
		"null":                  `null`,
		"no data":               `{"data":null}`,
		"malformed":             `{`,
		"errors":                `{"data":{"__schema":` + minimalSchema + `},"errors":[{"message":"denied"}]}`,
		"duplicate":             `{"queryType":{"name":"Query"},"types":[{"kind":"OBJECT","name":"Query"},{"kind":"OBJECT","name":"Query"}]}`,
		"non-object root":       `{"queryType":{"name":"String"},"types":[{"kind":"SCALAR","name":"String"}]}`,
		"wrapped mutation root": `{"queryType":{"name":"Query"},"mutationType":{"kind":"LIST","ofType":{"kind":"OBJECT","name":"Query"}},"types":[{"kind":"OBJECT","name":"Query"}]}`,
		"invalid named kind":    `{"queryType":{"name":"Query"},"types":[{"kind":"INVALID","name":"Query"}]}`,
		"mismatched reference":  `{"queryType":{"kind":"SCALAR","name":"Query"},"types":[{"kind":"OBJECT","name":"Query"}]}`,
		"named wrapper":         `{"queryType":{"name":"Query"},"types":[{"kind":"OBJECT","name":"Query","fields":[{"name":"bad","type":{"kind":"LIST","name":"Query","ofType":{"kind":"OBJECT","name":"Query"}}}]}]}`,
		"nested non-null":       `{"queryType":{"name":"Query"},"types":[{"kind":"OBJECT","name":"Query","fields":[{"name":"bad","type":{"kind":"NON_NULL","ofType":{"kind":"NON_NULL","ofType":{"kind":"OBJECT","name":"Query"}}}}]}]}`,
		"dangling directive":    `{"queryType":{"name":"Query"},"types":[{"kind":"OBJECT","name":"Query"}],"directives":[{"name":"bad","args":[{"name":"bad","type":{"name":"Missing"}}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := schema.Parse([]byte(input)); err == nil {
				t.Fatal("accepted invalid snapshot")
			}
		})
	}
}

func TestReferenceDepthLimit(t *testing.T) {
	for _, depth := range []int{64, 65} {
		ref := `{"kind":"OBJECT","name":"Query"}`
		for range depth {
			ref = `{"kind":"LIST","ofType":` + ref + `}`
		}
		input := `{"queryType":{"name":"Query"},"types":[{"kind":"OBJECT","name":"Query","fields":[{"name":"nested","type":` + ref + `}]}]}`
		_, err := schema.Parse([]byte(input))
		if (err != nil) != (depth > 64) {
			t.Fatalf("depth %d: %v", depth, err)
		}
	}
}

type clientFunc func(*http.Request) (*http.Response, error)

func (f clientFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestFetchInjectedClientAndHeaders(t *testing.T) {
	headers := http.Header{"Authorization": {"Bearer test"}, "X-Tenant": {"one", "two"}}
	original := headers.Clone()
	calls := 0
	client := clientFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://example.test/graphql" || req.Method != "POST" {
			t.Fatal("wrong endpoint or method")
		}
		if req.Header.Get("Content-Type") != "application/json" || req.Header.Get("Authorization") != "Bearer test" || len(req.Header.Values("X-Tenant")) != 2 {
			t.Fatal("headers missing")
		}
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 30*time.Second {
			t.Fatal("default operation deadline missing")
		}
		req.Header.Set("Authorization", "changed")
		if calls == 1 {
			return response(200, minimalProbe), nil
		}
		return response(200, `{"data":{"__schema":`+minimalSchema+`}}`), nil
	})
	model, err := schema.Fetch(context.Background(), "https://example.test/graphql", &schema.Options{Client: client, Headers: headers})
	if err != nil || model.Type("Query") == nil || calls != 2 {
		t.Fatalf("fetch failed after %d calls: %v", calls, err)
	}
	if !reflect.DeepEqual(headers, original) {
		t.Fatal("caller headers were modified")
	}
}

func TestFetchFailures(t *testing.T) {
	for _, stage := range []string{"probe", "schema"} {
		for name, failure := range map[string]func() (*http.Response, error){
			"HTTP":         func() (*http.Response, error) { return response(403, "forbidden"), nil },
			"GraphQL":      func() (*http.Response, error) { return response(200, `{"errors":[{"message":"denied"}]}`), nil },
			"JSON":         func() (*http.Response, error) { return response(200, "{"), nil },
			"missing data": func() (*http.Response, error) { return response(200, `{"data":{}}`), nil },
			"oversize":     func() (*http.Response, error) { return response(200, strings.Repeat(" ", (8<<20)+1)), nil },
			"transport":    func() (*http.Response, error) { return nil, fmt.Errorf("offline") },
		} {
			t.Run(stage+"/"+name, func(t *testing.T) {
				calls := 0
				client := clientFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					if stage == "schema" && calls == 1 {
						return response(200, minimalProbe), nil
					}
					return failure()
				})
				if _, err := schema.Fetch(context.Background(), "https://example.test", &schema.Options{Client: client}); err == nil {
					t.Fatal("failure accepted")
				}
			})
		}
	}
}

func TestFetchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	client := clientFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return response(200, minimalProbe), nil
		}
		cancel()
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	_, err := schema.Fetch(ctx, "https://example.test", &schema.Options{Client: client})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation not preserved: %v", err)
	}
}

func TestFetchRejectsInvalidEndpointBeforeHTTP(t *testing.T) {
	client := clientFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("HTTP attempted for invalid endpoint")
		return nil, nil
	})
	for _, endpoint := range []string{"", "/graphql", "file:///tmp/schema.json", "://bad", "https:///graphql"} {
		if _, err := schema.Fetch(context.Background(), endpoint, &schema.Options{Client: client}); err == nil {
			t.Fatalf("accepted endpoint %q", endpoint)
		}
	}
}

func TestFetchHonorsExplicitProtocolHeaders(t *testing.T) {
	headers := http.Header{"Accept": {"application/json"}, "Content-Type": {"application/json; charset=utf-8"}, "Host": {"tenant.example.test"}}
	calls := 0
	client := clientFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("Accept") != "application/json" || req.Header.Get("Content-Type") != "application/json; charset=utf-8" || req.Host != "tenant.example.test" {
			t.Fatal("introspection replaced explicit headers", req.Header, req.Host)
		}
		if calls == 1 {
			return response(200, minimalProbe), nil
		}
		return response(200, `{"data":{"__schema":`+minimalSchema+`}}`), nil
	})
	if _, err := schema.Fetch(context.Background(), "https://example.test/graphql", &schema.Options{Client: client, Headers: headers}); err != nil {
		t.Fatal(err)
	}
}
