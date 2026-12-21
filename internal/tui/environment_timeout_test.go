package tui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// U10: "$timeoutSeconds" in an environment sets its request timeout, a whole
// number from 1 to 600; without it the timeout is 30 s.
func TestEnvironmentTimeoutSeconds(t *testing.T) {
	t.Parallel()
	environments, err := parseEnvironments([]byte(`{"slow": {"$timeoutSeconds": 60, "host": "a"}, "plain": {"host": "b"}, "edge": {"$timeoutSeconds": 600}, "one": {"$timeoutSeconds": 1}}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]time.Duration{"slow": time.Minute, "plain": 30 * time.Second, "edge": 600 * time.Second, "one": time.Second} {
		if got := requestTimeout(environments[name]); got != want {
			t.Errorf("%s: timeout %v, want %v", name, got, want)
		}
	}
	if got := requestTimeout(nil); got != 30*time.Second {
		t.Errorf("no environment: timeout %v, want 30s", got)
	}
	for _, bad := range []string{`0`, `601`, `-1`, `1.5`, `60.0`, `1e2`, `"60"`, `true`, `null`, `[60]`, `{}`} {
		_, err := parseEnvironments([]byte(`{"x": {"$timeoutSeconds": ` + bad + `}}`))
		if err == nil || !strings.Contains(err.Error(), `"x"`) || !strings.Contains(err.Error(), "$timeoutSeconds") {
			t.Errorf("$timeoutSeconds %s: error %v, want one naming the environment and the key", bad, err)
		}
	}
}

// U10: "$" keys are settings, not substitution variables.
func TestEnvironmentDollarKeysAreNotVariables(t *testing.T) {
	t.Parallel()
	values := map[string]any{"$timeoutSeconds": json.Number("60"), "host": "a"}
	if _, err := resolveEnvironmentText("{{$timeoutSeconds}}", values); err == nil {
		t.Fatal("{{$timeoutSeconds}} was substituted")
	}
	if got, err := resolveEnvironmentText("{{host}}", values); err != nil || got != "a" {
		t.Fatalf("{{host}}: %q, %v", got, err)
	}
	types := map[string]string{}
	flattenEnvironmentTypes(types, "", values)
	if _, ok := types["$timeoutSeconds"]; ok || types["host"] != "string" {
		t.Fatalf("completion types %v offer a setting", types)
	}
}

// U10: the worker applies the environment's timeout to the request: the
// request's context carries a deadline that far ahead, 30 s without a setting.
func TestRequestUsesTheEnvironmentTimeout(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]time.Duration{"slow": 7 * time.Second, "plain": 30 * time.Second, "": 30 * time.Second} {
		var left time.Duration
		var hasDeadline bool
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var deadline time.Time
			deadline, hasDeadline = r.Context().Deadline()
			left = time.Until(deadline)
			return nil, errors.New("recorded")
		})}
		job := requestJob{
			request:     resolvedRequest{method: "POST", endpoint: "http://veloql.invalid/graphql", query: "{ a }"},
			documents:   map[string]string{"query": "{ a }", "variables": "{}", "headers": "{}"},
			environment: name,
			previousEnvironment: environmentCache{ready: true, values: map[string]map[string]any{
				"slow":  {"$timeoutSeconds": json.Number("7")},
				"plain": {"host": "a"},
			}},
			freshness: func() tea.Msg { return environmentFreshnessResult{} },
			path:      filepath.Join(t.TempDir(), "query.graphql"),
			client:    client,
		}
		ctx, cancel := context.WithCancel(context.Background())
		job.run(ctx, &editorRequestWork{done: make(chan struct{}), cancel: cancel})
		if got := left.Round(time.Second); !hasDeadline || got != want {
			t.Errorf("environment %q: deadline %t, %v ahead, want %v", name, hasDeadline, got, want)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
