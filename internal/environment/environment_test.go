package environment

import (
	"strings"
	"testing"
	"time"
)

func TestParseAndResolveRequestInputs(t *testing.T) {
	envs, err := Parse([]byte(`{
  // comment
  "dev": {"endpoint": "https://api.test/graphql", "token": "t", "n": 5, "nested": {"k": "v"}, "$timeoutSeconds": 9,},
}`))
	if err != nil {
		t.Fatal(err)
	}
	values := envs["dev"]
	if RequestTimeout(values) != 9*time.Second || RequestTimeout(nil) != DefaultTimeout {
		t.Fatal("timeout")
	}
	endpoint, variables, headers, err := ResolveRequestInputs("{{endpoint}}?k={{nested.k}}", `{"first": "{{n}}", "s": "n={{n}}"}`, `{"Authorization": "Bearer {{token}}"}`, values)
	if err != nil {
		t.Fatal(err)
	}
	if endpoint != "https://api.test/graphql?k=v" || variables != `{"first":5,"s":"n=5"}` || headers != `{"Authorization":"Bearer t"}` {
		t.Fatalf("got %s %s %s", endpoint, variables, headers)
	}
	if _, _, _, err := ResolveRequestInputs("{{missing}}", "{}", "{}", values); err == nil || !strings.Contains(err.Error(), "Endpoint") {
		t.Fatalf("missing key: %v", err)
	}
	if _, _, _, err := ResolveRequestInputs("x", `{"a": "{{$timeoutSeconds}}"}`, "{}", values); err == nil {
		t.Fatal("a setting resolved as a variable")
	}
}
