package tui

import (
	"strings"
	"testing"
	"time"
)

// spanAt is the mark covering row and byte column, or "".
func (s *sheet) groupAt(row, col int) string {
	for _, m := range s.marks {
		if m.Row == row && col >= m.Col && col < m.End {
			return m.Group
		}
	}
	return ""
}

// Response details open with the outcome in people's units, then when it
// completed, the body, and the stored response headers; no Go values such
// as 3.715121ms, RFC 3339 times or "GraphQL errors: false".
func TestResponseDetailsReadAsASummary(t *testing.T) {
	r := &requestLayout{responseAvailable: true, responseStatus: "200 OK"}
	completed := time.Now().Add(-time.Minute)
	r.responseSnapshot = &responseSnapshot{Status: "200 OK", Completed: completed, Duration: 3715121, BodyBytes: 7110,
		Head: []string{"HTTP/1.1 200 OK", "Content-Type: application/json", "X-Request-Mode: POST", "Authorization: [redacted]"}}
	s := r.responseDetailsSheet()
	want := []string{
		"200 OK · 3 ms · 7.1 kB · No GraphQL errors",
		"",
		"Completed   Today " + completed.Local().Format("15:04:05"),
		"Body        7,110 bytes, JSON",
		"",
		"Response headers",
		"Content-Type     application/json",
		"X-Request-Mode   POST",
		"Authorization    [redacted]",
	}
	if strings.Join(s.lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("details read\n%s\nwant\n%s", strings.Join(s.lines, "\n"), strings.Join(want, "\n"))
	}
	for _, c := range []struct {
		row, col int
		group    string
	}{{0, 0, "VeloqlSheetGood"}, {0, 5, "VeloqlSheetGood"}, {0, 6, ""}, {0, len("200 OK · 3 ms · 7.1 kB · "), "VeloqlSheetLabel"}, {2, 0, "VeloqlSheetLabel"}, {2, 12, ""}, {5, 0, "VeloqlSheetHeading"}, {6, 0, "VeloqlSheetLabel"}, {6, 17, ""}} {
		if got := s.groupAt(c.row, c.col); got != c.group {
			t.Errorf("row %d byte %d is %q, want %q", c.row, c.col, got, c.group)
		}
	}
	// A server error and GraphQL errors take the error and warning groups.
	r.responseSnapshot.Status, r.responseSnapshot.GraphQLErrors, r.responseSnapshot.GraphQLErrorCount = "503 Service Unavailable", true, 2
	s = r.responseDetailsSheet()
	if !strings.HasPrefix(s.lines[0], "503 Service Unavailable · 3 ms · 7.1 kB · 2 GraphQL errors") || s.groupAt(0, 0) != "VeloqlSheetBad" || s.groupAt(0, len(s.lines[0])-1) != "VeloqlSheetWarn" {
		t.Fatalf("503 with errors reads %q, groups %q and %q", s.lines[0], s.groupAt(0, 0), s.groupAt(0, len(s.lines[0])-1))
	}
	// Nothing sent: one line and what to do.
	if s := (&requestLayout{}).responseDetailsSheet(); s.lines[0] != "Not sent" {
		t.Fatalf("unsent details start %q", s.lines[0])
	}
}

// The resolved request reads in the request's own order: method and URL,
// headers, variables as indented JSON, then the query as GraphQL text, not
// one JSON-escaped line. Variables and the query are colored as code.
func TestResolvedRequestReadsInTheRequestsOrder(t *testing.T) {
	s := resolvedRequestSheet("POST", "http://127.0.0.1:61750/graphql", "Directory",
		"query Directory($id: ID!) {\n  user(id: $id) { id }\n}", `{"id":"001","limit":20}`,
		map[string]string{"Content-Type": "application/json", "Accept": "application/graphql-response+json"})
	want := []string{
		"POST   http://127.0.0.1:61750/graphql",
		"",
		"Headers",
		"Accept         application/graphql-response+json",
		"Content-Type   application/json",
		"",
		"Variables",
		"{",
		`  "id": "001",`,
		`  "limit": 20`,
		"}",
		"",
		"Query · Directory",
		"query Directory($id: ID!) {",
		"  user(id: $id) { id }",
		"}",
	}
	if strings.Join(s.lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("resolved request reads\n%s\nwant\n%s", strings.Join(s.lines, "\n"), strings.Join(want, "\n"))
	}
	if s.groupAt(0, 0) != sheetHeading || s.groupAt(2, 0) != sheetHeading || s.groupAt(3, 0) != sheetLabel || s.groupAt(12, 0) != sheetHeading || s.groupAt(12, len("Query · ")) != sheetLabel {
		t.Fatal("method, headings or labels lost their groups")
	}
	regions := map[string]sheetRegion{}
	for _, r := range s.regions {
		regions[r.Language] = r
	}
	if regions["json"] != (sheetRegion{7, 10, "json"}) || regions["graphql"] != (sheetRegion{13, 15, "graphql"}) {
		t.Fatalf("regions %+v, want the variables as JSON and the query as GraphQL", s.regions)
	}
}
