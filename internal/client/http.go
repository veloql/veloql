// Package client executes GraphQL requests over HTTP and validates their
// variables and headers. It knows nothing of the UI.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

func DefaultHeaders(method string) http.Header {
	headers := http.Header{"Accept": {"application/graphql-response+json, application/json;q=0.9"}}
	if method == "POST" {
		headers.Set("Content-Type", "application/json")
	}
	return headers
}

func ParseVariables(text string) (json.RawMessage, error) {
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("Variables must be a JSON object; use {} for no variables")
	}
	if !json.Valid([]byte(text)) {
		return nil, fmt.Errorf("Variables contain invalid JSON")
	}
	if !strings.HasPrefix(strings.TrimSpace(text), "{") {
		return nil, fmt.Errorf("Variables must be a JSON object")
	}
	return json.RawMessage(text), nil
}

// Headers are explicit overrides; automatic Accept/Content-Type defaults are
// applied first. Reject invalid input before starting any network request.
// HeaderError retains a one-based byte location for native diagnostics.
// The message is shared with send-time validation; columns match Neovim bytes.
type HeaderError struct {
	Line, Column int
	Message      string
}

func (e *HeaderError) Error() string {
	return fmt.Sprintf("Headers line %d, column %d: %s", e.Line, e.Column, e.Message)
}

func headerError(text string, offset int64, message string) error {
	end := min(len(text), max(0, int(offset)-1))
	return &HeaderError{
		Line:    strings.Count(text[:end], "\n") + 1,
		Column:  end - strings.LastIndexByte(text[:end], '\n'),
		Message: message,
	}
}

func ParseHeaders(text string) (http.Header, error) {
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	value, err := DecodeUniqueJSON(d)
	if err == nil {
		if _, extra := d.Token(); extra != io.EOF {
			err = fmt.Errorf("Expected end of file")
		}
	}
	if err != nil {
		offset := d.InputOffset() + 1
		if syntax, ok := err.(*json.SyntaxError); ok {
			offset = syntax.Offset
		}
		return nil, headerError(text, offset, err.Error())
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, headerError(text, 1, "Headers must be a JSON object of names and string values")
	}
	// Walk validated tokens in source order to locate semantic errors and detect
	// HTTP's case-insensitive names without changing environment key policy.
	d = json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	_, _ = d.Token() // opening object
	headers := make(http.Header)
	for d.More() {
		offset := d.InputOffset()
		// InputOffset precedes the comma and whitespace between object members.
		for offset < int64(len(text)) && strings.ContainsRune(" ,\r\n\t", rune(text[offset])) {
			offset++
		}
		token, _ := d.Token()
		name := token.(string)
		if !ValidHeaderName(name) {
			return nil, headerError(text, offset+1, fmt.Sprintf("Invalid header name %q", name))
		}
		canonical := http.CanonicalHeaderKey(name)
		if _, exists := headers[canonical]; exists {
			return nil, headerError(text, offset+1, fmt.Sprintf("Duplicate header name %q", name))
		}
		valueOffset := d.InputOffset()
		for valueOffset < int64(len(text)) && strings.ContainsRune(": \r\n\t", rune(text[valueOffset])) {
			valueOffset++
		}
		raw, _ := DecodeUniqueJSON(d)
		value, ok := raw.(string)
		if !ok || !ValidHeaderValue(value) {
			return nil, headerError(text, valueOffset+1, fmt.Sprintf("Header %q must have a string value without invalid control characters", name))
		}
		headers.Set(name, value)
	}
	return headers, nil
}

func ValidHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
			return false
		}
	}
	return true
}

func ValidHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] == 127 || value[i] < 32 && value[i] != '\t' {
			return false
		}
	}
	return true
}

// MaxBody is the largest response body VeloQL keeps.
const MaxBody = 16 << 20

// ErrTooLarge is the error for a body over MaxBody.
var ErrTooLarge = fmt.Errorf("Response exceeds 16 MiB")

// Perform sends the request. head is the status line and the header lines,
// each ending in a newline. body streams the response body as received, at
// most MaxBody bytes and then ErrTooLarge; the caller closes it.
func Perform(ctx context.Context, client *http.Client, method, endpoint, query, variables, operation string, headers http.Header) (status, head string, body io.ReadCloser, err error) {
	vars, err := ParseVariables(variables)
	if err != nil {
		return "", "", nil, err
	}
	payload := struct {
		Query     string          `json:"query"`
		Variables json.RawMessage `json:"variables"`
		Operation string          `json:"operationName,omitempty"`
	}{query, vars, operation}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", "", nil, err
	}
	var reader io.Reader = bytes.NewReader(encoded)
	if method == "GET" {
		u, e := url.Parse(endpoint)
		if e != nil {
			return "", "", nil, e
		}
		values := u.Query()
		values.Set("query", query)
		values.Set("variables", string(vars))
		if operation != "" {
			values.Set("operationName", operation)
		}
		u.RawQuery = values.Encode()
		endpoint = u.String()
		reader = nil
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return "", "", nil, err
	}
	req.Header = DefaultHeaders(method)
	for name, values := range headers {
		if strings.EqualFold(name, "Host") {
			req.Host = headers.Get(name)
		} else {
			req.Header[name] = append([]string(nil), values...)
		}
	}
	response, err := client.Do(req)
	if err != nil {
		return "", "", nil, err
	}
	status = response.Status
	var raw strings.Builder
	fmt.Fprintf(&raw, "%s %s\n", response.Proto, response.Status)
	names := make([]string, 0, len(response.Header))
	for name := range response.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, value := range response.Header[name] {
			fmt.Fprintf(&raw, "%s: %s\n", name, value)
		}
	}
	return status, raw.String(), &limitedBody{response.Body, MaxBody}, nil
}

// limitedBody reads a response body and fails once it passes MaxBody.
type limitedBody struct {
	body io.ReadCloser
	left int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left < 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.body.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return 0, ErrTooLarge
	}
	return n, err
}

func (b *limitedBody) Close() error { return b.body.Close() }

// Read with tokens rather than Unmarshal's last-key-wins behavior. Duplicate
// names/keys are configuration mistakes, including inside nested objects.
func DecodeUniqueJSON(d *json.Decoder) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, compound := token.(json.Delim)
	if !compound {
		return token, nil
	}
	switch delim {
	case '{':
		values := map[string]any{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name := key.(string)
			if _, exists := values[name]; exists {
				return nil, fmt.Errorf("Duplicate key %q", name)
			}
			value, err := DecodeUniqueJSON(d)
			if err != nil {
				return nil, err
			}
			values[name] = value
		}
		_, err := d.Token()
		return values, err
	case '[':
		values := []any{}
		for d.More() {
			value, err := DecodeUniqueJSON(d)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		_, err := d.Token()
		return values, err
	}
	return nil, fmt.Errorf("Unexpected JSON delimiter")
}
