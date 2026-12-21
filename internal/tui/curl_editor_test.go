package tui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// U13 and U15 on real Neovim: Copy as cURL reads the live documents and puts
// the command in the unnamed register with its {{templates}} unresolved, and
// Request history shows the tab's history read-only, newest first.
func TestEditorCopyAsCurlAndRequestHistory(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	r.url.SetValue("https://{{host}}/graphql")
	p := m.neovimEditor
	editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'query Live { a }'})`, nil, p.windows["query"])
	editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'{"id":"{{userID}}"}'})`, nil, p.windows["variables"])
	editorLua(t, m, `vim.fn.setreg('"','')`, nil)
	m.runPaneCommand(editorCommand{ID: "copy_curl"})
	var copied string
	editorLua(t, m, `return vim.fn.getreg('"')`, &copied)
	got, err := parseCurl(copied)
	if err != nil || got.url != "https://{{host}}/graphql" || got.query != "query Live { a }" || got.variables != `{"id":"{{userID}}"}` || got.operation != "Live" {
		t.Fatalf("copied %q: %+v, %v (status %q)", copied, got, err, m.status)
	}

	dir := filepath.Dir(r.queryPath)
	for i, status := range []string{"200 OK", "Failed"} {
		if err := appendHistory(dir, historyEntry{Time: time.Date(2026, 11, 22, 10, i, 0, 0, time.UTC), Operation: "Live", QueryHash: hashText("q"), VariablesHash: hashText("v"), Status: status, ElapsedMS: 5}); err != nil {
			t.Fatal(err)
		}
	}
	m.runPaneCommand(editorCommand{ID: "request_history"})
	dialog := m.environmentEditorOpen()
	if dialog == nil || !dialog.preview || !strings.HasPrefix(dialog.title, "Request history · ") {
		t.Fatalf("Request history opened %+v", dialog)
	}
	var shown string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &shown, dialog.documentPath)
	// The documents are not "q" and "v", so both sends read "earlier edit".
	if want := requestHistorySheet(dir, "", "", time.Now()).text(); shown != want {
		t.Fatalf("the history shows\n%q\nwant\n%q", shown, want)
	}
	var modifiable bool
	editorLua(t, m, `return vim.bo[vim.fn.bufnr(...)].modifiable`, &modifiable, dialog.documentPath)
	if modifiable {
		t.Fatal("the history view is editable")
	}
}
