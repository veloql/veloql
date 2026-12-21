package gql

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// largeSchema has 6,000 fields: Query has 1,000 and each of 50 object types
// has 100.
func largeSchema() string {
	var b strings.Builder
	b.WriteString("type Query {\n")
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, "  field%d(filter: String, limit: Int): T%d\n", i, i%50)
	}
	b.WriteString("}\n")
	for t := 0; t < 50; t++ {
		fmt.Fprintf(&b, "type T%d {\n", t)
		for i := 0; i < 100; i++ {
			fmt.Fprintf(&b, "  value%d: String\n", i)
		}
		b.WriteString("}\n")
	}
	return b.String()
}

func largeServer(tb testing.TB) (*Server, string) {
	root := tb.TempDir()
	if err := os.WriteFile(filepath.Join(root, "schema.graphql"), []byte(largeSchema()), 0o644); err != nil {
		tb.Fatal(err)
	}
	s := NewServer(nil)
	s.Handle(1, "initialize", fmt.Sprintf(`{"rootUri":"file://%s"}`, root))
	uri := "file:///large.graphql"
	s.Handle(1, "textDocument/didOpen", fmt.Sprintf(`{"textDocument":{"uri":%q,"text":"query { f }"}}`, uri))
	return s, uri
}

// Budget: completion answers in under 5 ms on a 6,000-field
// schema. The root offers all 1,000 Query fields, the largest list.
func TestCompletionLatencyOnLargeSchema(t *testing.T) {
	s, uri := largeServer(t)
	params := fmt.Sprintf(`{"textDocument":{"uri":%q},"position":{"line":0,"character":9}}`, uri)
	answer, _ := s.Handle(1, "textDocument/completion", params)
	if n := strings.Count(answer, `"label"`); n != 1001 {
		t.Fatalf("%d items, want 1,000 fields and __typename", n)
	}
	const runs = 50
	start := time.Now()
	for i := 0; i < runs; i++ {
		s.Handle(1, "textDocument/completion", params)
	}
	per := time.Since(start) / runs
	t.Logf("completion of 1,001 items on a 6,000-field schema: %s", per)
	if per > 5*time.Millisecond && !testing.Short() && !raceEnabled {
		t.Errorf("completion takes %s, budget 5ms", per)
	}
}

func BenchmarkCompletionLargeSchema(b *testing.B) {
	s, uri := largeServer(b)
	params := fmt.Sprintf(`{"textDocument":{"uri":%q},"position":{"line":0,"character":9}}`, uri)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Handle(1, "textDocument/completion", params)
	}
}
