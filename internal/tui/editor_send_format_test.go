package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	ed "github.com/veloql/veloql/internal/editor"

	tea "charm.land/bubbletea/v2"
)

// Owner decision (2026-11-23): Send never waits for formatting. A Send while
// a Format is still running sends the documents as they are, at once.
func TestEditorSendNeverWaitsForFormatting(t *testing.T) {
	const original = "query Formatted{__typename}"
	m := editorUsabilityFixture(t, delayedFormatter(t, 400*time.Millisecond, "query Formatted {\n  __typename\n}", true))
	m.focusEditorPane("query")
	r := m.request()
	formatterDocuments(t, m, original)
	sent := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct{ Query string }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		sent <- body.Query
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()
	r.url.SetValue(server.URL)

	m.neovimEditor.client.Post(ed.FnFormat, r.queryPath) // the Format command
	started := time.Now()
	cmd := m.sendEditorRequest()
	if waited := time.Since(started); waited > 200*time.Millisecond {
		t.Fatalf("Send took %s with a Format running, want no wait", waited)
	}
	if cmd == nil {
		t.Fatal("Send unavailable: ", m.status)
	}
	if result := cmd().(editorHTTPResult); result.err != nil {
		t.Fatal(result.err)
	}
	if query := <-sent; query != original {
		t.Fatalf("sent %q, want the document as it was, %q", query, original)
	}
}

// Owner decision (2026-11-23): leaving an editor saves it and never formats;
// only the Format command formats.
func TestEditorBlurSavesWithoutFormatting(t *testing.T) {
	const original = "query Original{__typename}"
	m := editorUsabilityFixture(t, delayedFormatter(t, 20*time.Millisecond, "query Formatted { __typename }", true))
	m.focusEditorPane("query")
	path, _ := formatterDocuments(t, m, original)
	m.Update(tea.BlurMsg{})
	start := time.Now()
	editorWait(t, m, func() bool { return time.Since(start) > 500*time.Millisecond })
	var text string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, path)
	data, err := os.ReadFile(path)
	if text != original || err != nil || strings.TrimSpace(string(data)) != original {
		t.Fatalf("after a blur: buffer %q, file %q (%v); want both %q", text, data, err, original)
	}
}
