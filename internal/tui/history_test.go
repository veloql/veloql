package tui

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func historyJob(t *testing.T, dir, query string, client *http.Client) requestJob {
	t.Helper()
	return requestJob{
		request:             resolvedRequest{method: "POST", endpoint: "http://veloql.invalid/graphql", query: query, operation: "Op"},
		documents:           map[string]string{"query": query, "variables": `{"token": "{{secret}}"}`, "headers": `{"Authorization": "Bearer header-secret"}`},
		environment:         "dev",
		previousEnvironment: environmentCache{ready: true, values: map[string]map[string]any{"dev": {"secret": "resolved-secret"}}},
		freshness:           func() tea.Msg { return environmentFreshnessResult{} },
		path:                filepath.Join(dir, "query.graphql"),
		client:              client,
	}
}

func readHistory(t *testing.T, dir string) []map[string]any {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, historyFile))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var entries []map[string]any
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var e map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			t.Fatalf("history line %q: %v", scanner.Text(), err)
		}
		entries = append(entries, e)
	}
	return entries
}

func hashOf(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }

// U13: every send appends one entry to the tab's history.jsonl — time,
// operation, query hash, variables hash, status and elapsed ms, and nothing
// else — and only the newest 50 are kept.
func TestRequestHistoryKeepsTheNewestFifty(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Proto: "HTTP/1.1", Header: http.Header{"Set-Cookie": {"c=cookie-secret"}}, Body: io.NopCloser(strings.NewReader(`{"data":{"body":"body-secret"}}`)), Request: r}, nil
	})}
	for i := 0; i < 53; i++ {
		job := historyJob(t, dir, fmt.Sprintf("query Op { n%d }", i), client)
		if result := job.run(context.Background(), &editorRequestWork{cancel: func() {}}); result.err != nil {
			t.Fatal(result.err)
		}
	}
	entries := readHistory(t, dir)
	if len(entries) != 50 {
		t.Fatalf("history holds %d entries, want the newest 50", len(entries))
	}
	for i, e := range entries {
		keys := make([]string, 0, len(e))
		for k := range e {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if want := []string{"elapsed_ms", "operation", "query_hash", "status", "time", "variables_hash"}; !reflect.DeepEqual(keys, want) {
			t.Fatalf("entry %d has fields %v, want %v", i, keys, want)
		}
		if e["query_hash"] != hashOf(fmt.Sprintf("query Op { n%d }", i+3)) || e["variables_hash"] != hashOf(`{"token": "{{secret}}"}`) || e["status"] != "200 OK" || e["operation"] != "Op" {
			t.Fatalf("entry %d = %v, want send %d oldest-first", i, e, i+3)
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, historyFile))
	for _, secret := range []string{"query Op", "header-secret", "cookie-secret", "body-secret", "{{secret}}", "resolved-secret"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("history.jsonl holds %q", secret)
		}
	}
}

// A failed or timed-out send is recorded with that outcome as its status.
func TestRequestHistoryRecordsFailures(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, err := range []error{errors.New("refused"), context.DeadlineExceeded} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, err })}
		job := historyJob(t, dir, "query Op { a }", client)
		job.run(context.Background(), &editorRequestWork{cancel: func() {}})
	}
	entries := readHistory(t, dir)
	if len(entries) != 2 || entries[0]["status"] != "Failed" || entries[1]["status"] != "Timed out" {
		t.Fatalf("history %v, want Failed then Timed out", entries)
	}
}

// The history view is a table, newest first: when, operation, status, time,
// and whether each send's query and variables are the documents as they are
// now (from the stored hashes; no text is stored). It says when there are
// none.
func TestRequestHistoryIsATable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 11, 22, 18, 0, 0, 0, time.Local)
	if s := requestHistorySheet(dir, "", "", now); s.lines[0] != "No requests sent from this tab yet." {
		t.Fatalf("empty history reads %q", s.lines[0])
	}
	first, second := now.Add(-26*time.Hour), now.Add(-time.Hour)
	lines := fmt.Sprintf(`{"time":%q,"operation":"First","query_hash":"aaaa","variables_hash":"bbbb","status":"200 OK","elapsed_ms":12}
{"time":%q,"operation":"","query_hash":"cccc","variables_hash":"bbbb","status":"Failed","elapsed_ms":1500}
`, first.Format(time.RFC3339), second.Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(dir, historyFile), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	s := requestHistorySheet(dir, "cccc", "bbbb", now)
	want := []string{
		"When                 Operation     Status   Time    Query          Variables",
		"Today " + second.Format("15:04:05") + "       (anonymous)   Failed   1.5 s   current        current",
		"Yesterday " + first.Format("15:04:05") + "   First         200 OK   12 ms   earlier edit   current",
	}
	if strings.Join(s.lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("history reads\n%s\nwant\n%s", strings.Join(s.lines, "\n"), strings.Join(want, "\n"))
	}
	status := strings.Index(want[1], "Failed")
	if s.groupAt(0, 0) != sheetLabel || s.groupAt(1, status) != sheetBad || s.groupAt(2, status) != sheetGood || s.groupAt(2, strings.Index(want[2], "earlier")) != sheetLabel {
		t.Fatal("header, status or earlier-edit lost its group")
	}
}

// U13 and U15: the palette lists the history and cURL actions.
func TestPaletteListsHistoryAndCurlActions(t *testing.T) {
	t.Parallel()
	m := fixture()
	have := map[string]bool{}
	for _, item := range m.paletteCommands() {
		have[item.(paletteItem).command] = true
	}
	for _, id := range []string{"request_history", "copy_curl", "import_curl"} {
		if !have[id] {
			t.Errorf("the palette has no %s", id)
		}
	}
}
