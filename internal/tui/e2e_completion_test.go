package tui

import (
	"strings"
	"testing"
	"time"
)

// Real-Neovim completion checks, against testdata/schema/completion.graphql,
// through the terminal with the host's Go language service: the popup opens
// while typing, accepting inserts the right text at the right columns, and
// dismissing keeps what was typed.

// setQuery replaces the Query text; "|" marks the caret, which is left in
// Insert mode.
func (h *journeyHost) setQuery(marked string) {
	h.t.Helper()
	at := strings.Index(marked, "|")
	text := strings.Replace(marked, "|", "", 1)
	line := strings.Count(marked[:at], "\n")
	col := at - (strings.LastIndex(marked[:at], "\n") + 1)
	h.mustRaw(`local win,text,line,col=...
		local b=vim.api.nvim_win_get_buf(win)
		vim.api.nvim_buf_set_lines(b,0,-1,false,vim.split(text,'\n',{plain=true}))
		vim.api.nvim_win_set_cursor(win,{line+1,col})`, nil, h.window("query"), text, line, col)
	h.waitDocuments("the Query text", func(r map[string]string) bool { return r["query"] == text })
}

// waitPopup waits for the completion popup to offer label.
func (h *journeyHost) waitPopup(label string) {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		var offered bool
		h.raw(`local label=...
			if vim.fn.pumvisible()~=1 then return false end
			for _,item in ipairs(vim.fn.complete_info({'items'}).items) do
				if item.word==label or item.abbr==label then return true end
			end
			return false`, &offered, label)
		if offered {
			return
		}
		if time.Now().After(deadline) {
			var state interface{}
			h.raw(`local reqs={};for _,c in ipairs(vim.lsp.get_clients({bufnr=0})) do for id,r in pairs(c.requests) do reqs[#reqs+1]={id=id,method=r.method,type=r.type} end end
				return {mode=vim.api.nvim_get_mode().mode,line=vim.api.nvim_get_current_line(),cursor=vim.api.nvim_win_get_cursor(0),pum=vim.fn.pumvisible(),requests=reqs,info=vim.fn.complete_info({'mode','items','selected'})}`, &state)
			h.t.Fatalf("no completion popup offering %q; editor %v\n%s", label, state, h.dump())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h *journeyHost) waitQuery(what, want string) {
	h.t.Helper()
	h.waitDocuments(what+": "+want, func(r map[string]string) bool { return r["query"] == want })
}

func startCompletionJourney(t *testing.T) *journeyHost {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("")
	t.Logf("language service ready after %s", h.waitLanguageService())
	return h
}

func TestJourneyCompletionAcceptsAtTheRightColumns(t *testing.T) {
	h := startCompletionJourney(t)
	cases := []struct {
		name, marked, typed, explicit, label, accept string
		// want is the Query text after accepting, "|" at the caret.
		want string
	}{
		{name: "automatic field + Enter", marked: "query { countries { | } }", typed: "na", label: "name", accept: enter,
			want: "query { countries { name| } }"},
		{name: "unclosed query + Tab", marked: "query { countries { |", typed: "na", label: "name", accept: tab,
			want: "query { countries { name|"},
		// The argument inserts "filter: " and asks for the value list, without a prompt.
		{name: "argument insertion", marked: "query { countries(fi|) { name } }", explicit: ctrlE, label: "filter", accept: enter,
			want: "query { countries(filter: |) { name } }"},
		{name: "middle-word edit range", marked: "query { countries { na|me } }", explicit: ctrlE, label: "name", accept: enter,
			want: "query { countries { name| } }"},
		{name: "UTF-16 completion range", marked: "query { country(code: \"🌏\") { | } }", typed: "na", label: "name", accept: enter,
			want: "query { country(code: \"🌏\") { name| } }"},
		{name: "variable", marked: "query Q($code: ID!) { country(code: |) { name } }", typed: "$co", label: "$code", accept: enter,
			want: "query Q($code: ID!) { country(code: $code|) { name } }"},
	}
	for _, tc := range cases {
		h.setQuery(tc.marked)
		h.typeText(tc.typed)
		if tc.explicit != "" {
			h.send(tc.explicit)
		}
		h.waitPopup(tc.label)
		h.send(tc.accept)
		want := strings.Replace(tc.want, "|", "", 1)
		h.waitQuery(tc.name, want)
		// Insert mode, or its completion submode after the value list was asked for.
		h.waitMode(tc.name+" stays in Insert mode", func(mode string) bool { return strings.HasPrefix(mode, "i") })
		// The caret follows the inserted text (a byte column, as Neovim counts).
		var col int
		h.mustRaw(`return vim.api.nvim_win_get_cursor(...)[2]`, &col, h.window("query"))
		if caret := strings.Index(tc.want, "|"); col != caret {
			t.Errorf("%s: caret at byte %d, want %d", tc.name, col, caret)
		}
	}
}

// Dismissing the popup keeps the typed prefix, and leaving Insert mode cancels
// an unaccepted suggestion instead of inserting it.
func TestJourneyCompletionDismissKeepsTypedText(t *testing.T) {
	h := startCompletionJourney(t)
	h.setQuery("query { countries { | } }")
	h.typeText("na")
	h.waitPopup("name")
	h.send(esc)
	h.waitScreen("the popup to close", func(s *screen) bool { return !s.has("String!") })
	h.typeText("x")
	h.waitQuery("Escape preserves the typed prefix", "query { countries { nax } }")

	h.setQuery("query { countries { | } }")
	h.typeText("na")
	h.waitPopup("name")
	h.send(down)
	h.mustRaw(`vim.cmd('stopinsert')`, nil)
	h.waitQuery("Insert leave cancels the unaccepted completion", "query { countries { na } }")
	var shown bool
	h.mustRaw(`return vim.fn.pumvisible()==1`, &shown)
	if shown {
		t.Error("the popup is still open after leaving Insert mode")
	}
}

// Completion follows the schema Composer loads for the request: the profile
// restarts the request's client on veloql_schema_updated, and the new client
// reads the request directory's schema.
func TestJourneyCompletionFollowsComposerSchema(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.endpoint(srv.URL + "/schema")
	h.pane(paneComposer) // focusing Composer loads the schema
	h.waitText("user: User")
	x, y := h.waitText("Query  ") // the Query pane's title; its text is below
	h.click(x+2, y+2)
	h.waitModel("Query focus", func(m *Model) bool {
		return m.focusedEditorPane() == "query" && !m.neovimEditor.activation.pending
	})
	h.waitMode("Insert mode in Query", func(mode string) bool { return strings.HasPrefix(mode, "i") })
	h.setQuery("query { | }")
	h.typeText("us")
	h.waitPopup("user")
	var offered bool
	h.mustRaw(`for _,item in ipairs(vim.fn.complete_info({'items'}).items) do if item.word=='countries' then return true end end return false`, &offered)
	if offered {
		t.Error("the shared root schema's countries is offered beside the request's schema")
	}
}

// A save between a completion request and its reply moves changedtick without
// changing the text; the reply still opens its popup. Only a real edit, a
// caret move or a newer request makes it stale.
func TestJourneyCompletionSurvivesASaveBeforeItsReply(t *testing.T) {
	h := startCompletionJourney(t)
	h.setQuery("query { countries { na| } }")
	h.holdCompletions()
	var pending bool
	for deadline := time.Now().Add(5 * time.Second); !pending; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no completion request is pending")
		}
		h.send(ctrlE)
		time.Sleep(50 * time.Millisecond)
		h.raw(queryClientLua+`local c = queryClient(...)
			for _, r in pairs(c and c.requests or {}) do
				if r.method == 'textDocument/completion' and r.type == 'pending' then return true end
			end
			return false`, &pending, h.window("query"))
	}
	var ticks []int
	h.mustRaw(`local b=vim.api.nvim_win_get_buf(...)
		local before=vim.api.nvim_buf_get_changedtick(b)
		vim.bo[b].modified=true -- unsaved typing, as when autosave races a reply
		_G.veloql_save_buffer(b)
		return {before,vim.api.nvim_buf_get_changedtick(b)}`, &ticks, h.window("query"))
	if ticks[0] == ticks[1] {
		t.Fatalf("the save did not move changedtick (%v); the test needs it to", ticks)
	}
	h.releaseCompletions()
	h.waitPopup("name")
	h.waitQuery("the text is unchanged", "query { countries { na } }")
}

// The counterpart: a reply to a request made before a real edit is dropped.
func TestJourneyCompletionDropsAReplyAfterAnEdit(t *testing.T) {
	h := startCompletionJourney(t)
	h.setQuery("query { countries { na| } }")
	h.holdCompletions()
	h.mustRaw(`_G.veloql_test_popups=0
		local complete=vim.fn.complete
		vim.fn.complete=function(col,items)
			if type(items)=='table' and #items>0 then _G.veloql_test_popups=_G.veloql_test_popups+1 end
			return complete(col,items)
		end`, nil)
	t.Cleanup(func() { h.raw(`vim.fn.complete=nil`, nil) })
	var pending bool
	for deadline := time.Now().Add(5 * time.Second); !pending; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no completion request is pending")
		}
		h.send(ctrlE)
		time.Sleep(50 * time.Millisecond)
		h.raw(queryClientLua+`local c = queryClient(...)
			for _, r in pairs(c and c.requests or {}) do
				if r.method == 'textDocument/completion' and r.type == 'pending' then return true end
			end
			return false`, &pending, h.window("query"))
	}
	// Edit after the caret: the caret, the prefix and the edit range stay
	// valid, so only the guard can tell the reply is stale.
	h.mustRaw(`local win=...;local b=vim.api.nvim_win_get_buf(win)
		vim.api.nvim_buf_set_text(b,0,26,0,26,{' # edited'})
		vim.api.nvim_win_set_cursor(win,{1,22})`, nil, h.window("query"))
	h.releaseCompletions()
	time.Sleep(300 * time.Millisecond)
	var popups int
	h.mustRaw(`return _G.veloql_test_popups`, &popups)
	if popups != 0 {
		t.Fatalf("a reply for the edited text opened %d popups", popups)
	}
}

// The language service never makes Neovim wait on the host. Neovim answers a
// request nested in another only when the inner one is answered first, and the
// host answers each request on its own goroutine: an LSP request sent while
// another waited (a pane installation runs during the wait and opens a
// document) could be answered out of order, and Neovim closed the channel
// ("unknown request id"), leaving every editor blank. Messages go to the host
// as notifications and answers come back as calls, in order.
func TestJourneyLanguageServiceNeverWaitsOnTheHost(t *testing.T) {
	h := startCompletionJourney(t)
	h.mustRaw(`_G.test_requests=0;local request=vim.rpcrequest
		vim.rpcrequest=function(...) _G.test_requests=_G.test_requests+1;return request(...) end`, nil)
	h.setQuery("query { countries { | } }")
	h.typeText("na")
	h.waitPopup("name")
	h.send(enter)
	h.waitQuery("completion after the change", "query { countries { name } }")
	var requests int
	h.mustRaw(`return _G.test_requests`, &requests)
	if requests != 0 {
		t.Fatalf("Neovim made %d requests to the host for the language service, want none", requests)
	}
}
