package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestEditorOperationSelectorLiveDocument(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	editorLua(t, m, `local win=...;local b=vim.api.nvim_win_get_buf(win);vim.api.nvim_buf_set_lines(b,0,-1,false,{'query One { countries { name } }','query Two { country(code:"IN") { name } }'});vim.bo[b].modified=false;_G.veloql_publish()`, nil, m.neovimEditor.windows["query"])
	deadline := time.After(2 * time.Second)
	for !reflect.DeepEqual(r.operations, []string{"One", "Two"}) {
		select {
		case state := <-m.neovimEditor.states:
			m.Update(state)
		case <-deadline:
			t.Fatalf("multiple-query selector has operations %v; want One, Two", r.operations)
		}
	}
	click(m, target(t, m, actRequestOperation, 0))
	popup := target(t, m, actRequestOption, 1)
	before := strings.Split(m.View().Content, "\n")[popup.y]
	m.Update(m.neovimEditor.snapshotFrame())
	after := strings.Split(m.View().Content, "\n")[popup.y]
	if ansi.Strip(ansi.Cut(after, popup.x, popup.x+popup.width)) != ansi.Strip(ansi.Cut(before, popup.x, popup.x+popup.width)) {
		t.Fatal("native redraw overwrote operation dropdown")
	}
	click(m, target(t, m, actRequestOption, 1))
	if r.operation != 1 || r.dropdown {
		t.Fatalf("selection not applied: index=%d open=%v", r.operation, r.dropdown)
	}
	m.requestAction(actRequestOperation, 0)
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyEnter, 0)
	if r.operation != 0 {
		t.Fatal("keyboard operation selection failed")
	}
	m.requestAction(actRequestOperation, 0)
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyEnter, 0)
	editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'{}'})`, nil, m.neovimEditor.windows["variables"])
	type payload struct{ Query, OperationName string }
	sentRequests := make(chan payload, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var sent payload
		if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
			t.Error(err)
		}
		sentRequests <- sent
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()
	r.url.SetValue(server.URL)
	cmd := m.sendEditorRequest()
	if cmd == nil {
		t.Fatal("Send unavailable", m.status)
	}
	result := cmd().(editorHTTPResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	sent := <-sentRequests
	if sent.OperationName != "Two" || !strings.Contains(sent.Query, "query One") {
		t.Fatalf("wrong request: %+v", sent)
	}
}

func TestOperationDiscoveryAndSelection(t *testing.T) {
	t.Parallel()
	r := &requestLayout{}
	text := `# query Fake { x }
 query First($text: String = "query Decoy { x }") { field(arg: $text) }
 fragment Details on Thing { field }
 mutation Second { change }
 subscription Third { changed }`
	r.updateOperations(text)
	if !reflect.DeepEqual(r.operations, []string{"First", "Second", "Third"}) {
		t.Fatal(r.operations)
	}
	r.operation = 1
	r.updateOperations("query New { x }\n" + text)
	if r.operations[r.operation] != "Second" {
		t.Fatal("selection lost when reordered", r.operations, r.operation)
	}
	r.updateOperations("query Remaining { x }")
	if r.operation != 0 || len(r.operations) != 1 {
		t.Fatal("removed operation retained")
	}
	r.updateOperations("query Incomplete {")
	if len(r.operations) != 0 {
		t.Fatal("invalid document has stale operations")
	}
	r.updateOperations("{ field }")
	if len(r.operations) != 0 {
		t.Fatal("anonymous operation has fabricated name")
	}
}

func TestEditorBracketMappings(t *testing.T) {
	m := editorUsabilityFixture(t)
	for _, modal := range []bool{false, true} {
		editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, modal)
		for _, name := range []string{"query", "variables"} {
			for _, pair := range []string{"{}", "[]", "()"} {
				editorLua(t, m, `local w=...;_G.veloql_focus_pane(w);vim.cmd('stopinsert');vim.api.nvim_buf_set_lines(0,0,-1,false,{''});vim.api.nvim_win_set_cursor(w,{1,0});vim.cmd('startinsert')`, nil, m.neovimEditor.windows[name])
				if _, err := m.neovimEditor.client.Input("<C-\\><C-n>i" + pair[:1]); err != nil {
					t.Fatal(err)
				}
				editorWait(t, m, func() bool {
					var line string
					editorLua(t, m, `return vim.api.nvim_get_current_line()`, &line)
					return line == pair
				})
				var col int
				editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)[2]`, &col)
				if col != 1 {
					t.Fatalf("%s modal=%v pair=%s cursor=%d", name, modal, pair, col)
				}
				if _, err := m.neovimEditor.client.Input(pair[1:]); err != nil {
					t.Fatal(err)
				}
				editorWait(t, m, func() bool { editorLua(t, m, `return vim.api.nvim_win_get_cursor(0)[2]`, &col); return col == 2 })
				var line string
				editorLua(t, m, `return vim.api.nvim_get_current_line()`, &line)
				if line != pair {
					t.Fatal("duplicate closing bracket", line)
				}
				if _, err := m.neovimEditor.client.Input("<Left><BS>"); err != nil {
					t.Fatal(err)
				}
				editorWait(t, m, func() bool { editorLua(t, m, `return vim.api.nvim_get_current_line()`, &line); return line == "" })
			}
		}
	}
}

func TestEditorBracketLiteralAndPaste(t *testing.T) {
	m := editorUsabilityFixture(t)
	for _, tc := range []struct {
		name, line, keys, want string
		col                    int
	}{
		{"query", "# comment ", "A{", "# comment {", 0},
		{"variables", `{"key":"value"}`, "$hi{", `{"key":"value{"}`, 13},
		{"variables", `{"key":"value"}`, `0llllli{`, `{"key{":"value"}`, 5},
		// An empty string is a string: a bracket typed between its quotes
		// stays literal, so typing {{ there starts an environment reference.
		{"variables", `{"key":""}`, "0f:la{{", `{"key":"{{"}`, 0},
	} {
		editorLua(t, m, `local w,line,col=...;_G.veloql_focus_pane(w);vim.api.nvim_buf_set_lines(0,0,-1,false,{line});vim.api.nvim_win_set_cursor(w,{1,col})`, nil, m.neovimEditor.windows[tc.name], tc.line, tc.col)
		if _, err := m.neovimEditor.client.Input("<C-\\><C-n>" + tc.keys); err != nil {
			t.Fatal(err)
		}
		editorWait(t, m, func() bool {
			var line string
			editorLua(t, m, `return vim.api.nvim_get_current_line()`, &line)
			return line == tc.want
		})
	}
	editorLua(t, m, `vim.api.nvim_buf_set_lines(0,0,-1,false,{''});vim.api.nvim_win_set_cursor(0,{1,0})`, nil)
	if _, err := underlyingClient(m.neovimEditor.client).Conn.Paste("{[]}", false, -1); err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool {
		var line string
		editorLua(t, m, `return vim.api.nvim_get_current_line()`, &line)
		return line == "{[]}"
	})
}

// A closing bracket typed right after a string steps over its pair. The
// character before the cursor is the string's closing quote, which belongs to
// the string; only a cursor inside the string or a comment keeps keys literal.
// Whether syntax had caught up decided this before, so the outcome followed
// host timing (journey 08).
func TestEditorClosingBracketStepsOverAfterAString(t *testing.T) {
	m := editorUsabilityFixture(t)
	for _, tc := range []struct {
		name, line, key string
		col             int
	}{
		{"query", `query Q { country(code: "IN") }`, ")", 28},
		{"variables", `{"codes": ["IN"]}`, "]", 15},
	} {
		editorLua(t, m, `local w,line,col=...;_G.veloql_focus_pane(w);vim.api.nvim_buf_set_lines(0,0,-1,false,{line});vim.api.nvim_win_set_cursor(w,{1,col})`, nil, m.neovimEditor.windows[tc.name], tc.line, tc.col)
		if _, err := m.neovimEditor.client.Input(tc.key); err != nil {
			t.Fatal(err)
		}
		var line string
		var col int
		deadline := time.Now().Add(5 * time.Second)
		for {
			editorLua(t, m, `return {vim.api.nvim_get_current_line(),vim.api.nvim_win_get_cursor(0)[2]}`, &[]interface{}{&line, &col})
			if col == tc.col+1 || time.Now().After(deadline) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if line != tc.line || col != tc.col+1 {
			t.Fatalf("%s: typing %s after a string gave %q with the cursor at %d, want %q at %d (stepped over)", tc.name, tc.key, line, col, tc.line, tc.col+1)
		}
	}
}

func TestOperationUpdatesStayWithTheirTab(t *testing.T) {
	t.Parallel()
	m := fixture()
	first := m.request()
	first.queryPath = "/query-first.graphql"
	m.selectIndex(1)
	second := m.request()
	second.queryPath = "/query-second.graphql"
	m.registerEditorRequest(first)
	m.registerEditorRequest(second)
	m.receiveEditorOperations(first.queryPath, "query One { x } query Two { y }")
	if len(first.operations) != 2 || len(second.operations) != 0 {
		t.Fatal("operation update leaked into active tab")
	}
	first.operation = 1
	m.receiveEditorOperations(second.queryPath, "query Other { x } query Last { y }")
	m.selectIndex(0)
	if m.request() != first || first.operations[first.operation] != "Two" {
		t.Fatal("tab switch lost selection")
	}
}
