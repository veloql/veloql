// Package environment reads the global environments file and resolves
// {{name}} references in a request's endpoint, Variables and Headers. The TUI
// and the CLI share it, so a request resolves the same way in both
// (docs/spec.md, Environments). It knows nothing of the terminal or Neovim.
package environment

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/veloql/veloql/internal/client"
	"github.com/veloql/veloql/internal/core"
)

const Initial = `{
  // One named environment per object. Values keep their JSON types.
  // Reference them as {{endpoint}}, {{token}}, etc. in requests.
  "local": {
    "endpoint": "http://localhost:4000/graphql",
    "token": "",
    "limit": 25,
  },
}
`

// Strip JSONC extensions without moving offsets, so JSON errors retain their
// original line/column. Strings (including URLs and escaped quotes) are opaque.
func CleanJSONC(data []byte) ([]byte, error) {
	out := append([]byte(nil), data...)
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			continue
		}
		if c != '/' || i+1 >= len(data) {
			continue
		}
		if data[i+1] == '/' {
			for ; i < len(data) && data[i] != '\n'; i++ {
				out[i] = ' '
			}
			i--
		} else if data[i+1] == '*' {
			start := i
			out[i], out[i+1] = ' ', ' '
			i += 2
			for ; i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/'); i++ {
				if data[i] != '\n' && data[i] != '\r' {
					out[i] = ' '
				}
			}
			if i+1 >= len(data) {
				return nil, sourceError(data, int64(start+1), "Unclosed comment")
			}
			out[i], out[i+1] = ' ', ' '
			i++
		}
	}
	inString, escaped = false, false
	for i, c := range out {
		if inString {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(out) && strings.ContainsRune(" \t\r\n", rune(out[j])) {
				j++
			}
			previous := i - 1
			for previous >= 0 && strings.ContainsRune(" \t\r\n", rune(out[previous])) {
				previous--
			}
			if j < len(out) && previous >= 0 && !strings.ContainsRune("{[:,", rune(out[previous])) && (out[j] == '}' || out[j] == ']') {
				out[i] = ' '
			}
		}
	}
	return out, nil
}

func sourceError(data []byte, offset int64, message string) error {
	end := min(len(data), max(0, int(offset)-1))
	line := bytes.Count(data[:end], []byte{'\n'}) + 1
	column := end - bytes.LastIndexByte(data[:end], '\n')
	return fmt.Errorf("Environments line %d, column %d: %s", line, column, message)
}

// TimeoutKey is the environment setting for its request timeout. Keys
// starting with "$" are settings, not substitution variables.
const TimeoutKey = "$timeoutSeconds"

// DefaultTimeout is the request timeout without a setting.
const DefaultTimeout = 30 * time.Second

// RequestTimeout is the timeout for requests made with environment values:
// its "$timeoutSeconds", already validated by Parse, or 30 s.
func RequestTimeout(values map[string]any) time.Duration {
	if n, ok := values[TimeoutKey].(json.Number); ok {
		if seconds, err := strconv.Atoi(n.String()); err == nil && seconds >= 1 && seconds <= 600 {
			return time.Duration(seconds) * time.Second
		}
	}
	return DefaultTimeout
}

func Parse(data []byte) (map[string]map[string]any, error) {
	clean, err := CleanJSONC(data)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(clean))
	d.UseNumber()
	value, err := client.DecodeUniqueJSON(d)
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
		return nil, sourceError(data, offset, err.Error())
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("Environments must be an object of named objects")
	}
	result := map[string]map[string]any{}
	for name, value := range object {
		if strings.TrimSpace(name) == "" || core.CleanName(name) != name {
			return nil, fmt.Errorf("Environment names must be nonempty printable text")
		}
		values, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Environment %q must be an object", name)
		}
		if timeout, ok := values[TimeoutKey]; ok {
			n, isNumber := timeout.(json.Number)
			seconds, err := strconv.Atoi(n.String())
			if !isNumber || err != nil || seconds < 1 || seconds > 600 {
				return nil, fmt.Errorf("Environment %q: %s must be a whole number of seconds from 1 to 600", name, TimeoutKey)
			}
		}
		result[name] = values
	}
	return result, nil
}

var Reference = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

func Lookup(values map[string]any, name string) (any, error) {
	if strings.HasPrefix(name, "$") {
		return nil, fmt.Errorf("%q is a setting, not a variable", name)
	}
	// Exact keys take precedence over nested paths.
	if value, ok := values[name]; ok {
		return value, nil
	}
	var value any = values
	for _, part := range strings.Split(name, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Missing environment key %q", name)
		}
		value, ok = object[part]
		if !ok {
			return nil, fmt.Errorf("Missing environment key %q", name)
		}
	}
	return value, nil
}
func ResolveText(text string, values map[string]any) (string, error) {
	var failure error
	result := Reference.ReplaceAllStringFunc(text, func(ref string) string {
		name := strings.TrimSpace(Reference.FindStringSubmatch(ref)[1])
		value, err := Lookup(values, name)
		if err != nil {
			failure = err
			return ref
		}
		switch v := value.(type) {
		case string:
			return v
		case json.Number:
			return string(v)
		case bool:
			if v {
				return "true"
			}
			return "false"
		default:
			failure = fmt.Errorf("Environment key %q must be a string, number or boolean in text", name)
			return ref
		}
	})
	return result, failure
}
func ResolveValue(value any, values map[string]any) (any, error) {
	switch v := value.(type) {
	case string:
		match := Reference.FindStringSubmatchIndex(v)
		if match != nil && match[0] == 0 && match[1] == len(v) {
			return Lookup(values, strings.TrimSpace(v[match[2]:match[3]]))
		}
		return ResolveText(v, values)
	case map[string]any:
		for key, child := range v {
			resolved, err := ResolveValue(child, values)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			v[key] = resolved
		}
	case []any:
		for i, child := range v {
			resolved, err := ResolveValue(child, values)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			v[i] = resolved
		}
	}
	return value, nil
}
func ResolveJSON(text string, values map[string]any, typed bool) (string, error) {
	if !json.Valid([]byte(text)) {
		return "", fmt.Errorf("Invalid JSON")
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return "", err
	}
	var err error
	if typed {
		value, err = ResolveValue(value, values)
	} else {
		object, ok := value.(map[string]any)
		if !ok {
			return "", fmt.Errorf("Headers must be an object")
		}
		for key, child := range object {
			text, ok := child.(string)
			if !ok {
				return "", fmt.Errorf("Header %q must be a string", key)
			}
			object[key], err = ResolveText(text, values)
			if err != nil {
				break
			}
		}
	}
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(value)
	return string(data), err
}
func Names(environments map[string]map[string]any) []string {
	names := make([]string, 0, len(environments))
	for name := range environments {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func ResolveRequestInputs(endpoint, variables, headers string, values map[string]any) (string, string, string, error) {
	var err error
	endpoint, err = ResolveText(endpoint, values)
	if err != nil {
		return "", "", "", fmt.Errorf("Endpoint: %w", err)
	}
	if _, err = client.ParseVariables(variables); err != nil {
		return "", "", "", err
	}
	variables, err = ResolveJSON(variables, values, true)
	if err != nil {
		return "", "", "", fmt.Errorf("Variables: %w", err)
	}
	if _, err = client.ParseHeaders(headers); err != nil {
		return "", "", "", err
	}
	headers, err = ResolveJSON(headers, values, false)
	if err != nil {
		return "", "", "", fmt.Errorf("Headers: %w", err)
	}
	return endpoint, variables, headers, nil
}
