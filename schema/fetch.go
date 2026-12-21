package schema

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const capabilityQuery = `query VeloqlCapabilities {
 type: __type(name: "__Type") { fields { name args { name } } }
 input: __type(name: "__InputValue") { fields { name args { name } } }
 field: __type(name: "__Field") { fields { name args { name } } }
 directive: __type(name: "__Directive") { fields { name args { name } } }
 schema: __type(name: "__Schema") { fields { name args { name } } }
}`

type capabilities map[string]*struct {
	Fields []struct {
		Name string
		Args []struct{ Name string }
	}
}

func (c capabilities) field(owner, name string) bool {
	if c[owner] == nil {
		return false
	}
	for _, f := range c[owner].Fields {
		if f.Name == name {
			return true
		}
	}
	return false
}
func (c capabilities) deprecated(owner, name string) string {
	if c[owner] != nil {
		for _, f := range c[owner].Fields {
			if f.Name == name {
				for _, a := range f.Args {
					if a.Name == "includeDeprecated" {
						return "(includeDeprecated: true)"
					}
				}
			}
		}
	}
	return ""
}
func (c capabilities) optional(owner string, names ...string) string {
	var result []string
	for _, name := range names {
		if c.field(owner, name) {
			result = append(result, name)
		}
	}
	return strings.Join(result, " ")
}

// HTTPClient is satisfied by *http.Client and custom HTTP adapters.
type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

// Options configures endpoint introspection. Its zero value is ready to use.
// Headers and Client are borrowed for the duration of Fetch and are not modified.
type Options struct {
	Client  HTTPClient
	Headers http.Header
}

const maxResponseBytes = 8 << 20

// Fetch probes endpoint capabilities, then loads and validates its schema.
// Nil options use a standard HTTP client. The entire operation has a 30-second
// timeout unless ctx has an earlier deadline. Each response is limited to 8 MiB.
// No requests, credentials, or schemas are cached.
func Fetch(ctx context.Context, endpoint string, options *Options) (*Schema, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var opts Options
	if options != nil {
		opts = *options
	}
	if opts.Client == nil {
		opts.Client = http.DefaultClient
	}
	body, err := execute(ctx, endpoint, opts, "VeloqlCapabilities", capabilityQuery)
	if err != nil {
		return nil, fmt.Errorf("introspection capability probe: %w", err)
	}
	var probe struct {
		Data   capabilities
		Errors []struct{ Message string }
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return nil, fmt.Errorf("introspection capability probe: %w", err)
	}
	if len(probe.Errors) > 0 {
		return nil, fmt.Errorf("introspection capability probe: %s", probe.Errors[0].Message)
	}
	for _, name := range []string{"type", "input", "field", "directive", "schema"} {
		if probe.Data[name] == nil {
			return nil, fmt.Errorf("introspection capability probe missing %s metadata", name)
		}
	}
	for depth := 3; ; depth = min(depth*2, 64) {
		body, err := execute(ctx, endpoint, opts, "IntrospectionQuery", introspectionQuery(probe.Data, depth))
		if err != nil {
			return nil, fmt.Errorf("introspection: %w", err)
		}
		s, parseErr := Parse(body)
		if errors.Is(parseErr, errIncompleteRef) && depth < 64 {
			continue
		}
		return s, parseErr
	}
}

func execute(ctx context.Context, endpoint string, opts Options, operation, query string) ([]byte, error) {
	body, err := json.Marshal(struct {
		Query         string `json:"query"`
		OperationName string `json:"operationName"`
	}{query, operation})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Host == "" {
		return nil, fmt.Errorf("endpoint must be an absolute HTTP or HTTPS URL")
	}
	req.Header = opts.Headers.Clone()
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	if _, exists := req.Header["Content-Type"]; !exists {
		req.Header.Set("Content-Type", "application/json")
	}
	if _, exists := req.Header["Accept"]; !exists {
		req.Header.Set("Accept", "application/graphql-response+json, application/json")
	}
	if host := req.Header.Get("Host"); host != "" {
		req.Host = host
		req.Header.Del("Host")
	}
	response, err := opts.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err = io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return body, nil
}

func introspectionQuery(c capabilities, depth int) string {
	ref := "kind name"
	for range depth {
		ref = "kind name ofType { " + ref + " }"
	}
	return fmt.Sprintf(`query IntrospectionQuery { __schema {
 %s queryType { name } mutationType { name } subscriptionType { name }
 types { kind name description %s
 fields(includeDeprecated: true) { name description isDeprecated deprecationReason args%s { ...InputValue } type { ...Ref } }
 inputFields%s { ...InputValue }
 interfaces { kind name } possibleTypes { kind name }
 enumValues(includeDeprecated: true) { name description isDeprecated deprecationReason }
 }
 directives%s { name description locations %s args%s { ...InputValue } }
} }
fragment InputValue on __InputValue { name description defaultValue %s type { ...Ref } }
fragment Ref on __Type { %s }`, c.optional("schema", "description"), c.optional("type", "specifiedByURL", "isOneOf"), c.deprecated("field", "args"), c.deprecated("type", "inputFields"), c.deprecated("schema", "directives"), c.optional("directive", "isRepeatable", "isDeprecated", "deprecationReason"), c.deprecated("directive", "args"), c.optional("input", "isDeprecated", "deprecationReason"), ref)
}
