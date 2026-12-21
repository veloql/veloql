package tui

import (
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Applying Neovim's line edits reproduces the text, including edits that grow
// and shrink the document, and an edit on a version the copy does not hold is
// refused without changing it.
func TestQueryDocumentAppliesLineEdits(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewSource(1))
	want := []string{"query {", "  a", "}"}
	d := newQueryDocument()
	if !d.update(true, strings.Join(want, "\n"), -1, 0, nil) {
		t.Fatal("full text refused")
	}
	for version := 1; version <= 2000; version++ {
		first := random.Intn(len(want) + 1)
		last := first + random.Intn(len(want)-first+1)
		lines := make([]string, random.Intn(4))
		for i := range lines {
			lines[i] = strings.Repeat("x", random.Intn(5))
		}
		if len(want)-(last-first)+len(lines) == 0 {
			lines = []string{""}
		}
		want = slices.Concat(want[:first:first], lines, want[last:])
		if !d.update(false, "", version-1, version, []queryEdit{{First: first, Last: last, Lines: lines}}) {
			t.Fatalf("edit %d refused", version)
		}
		if d.textNow() != strings.Join(want, "\n") {
			t.Fatalf("after edit %d: %q, want %q", version, d.textNow(), strings.Join(want, "\n"))
		}
	}
	before := d.textNow()
	if d.update(false, "", 5, 6, []queryEdit{{First: 0, Last: 0, Lines: []string{"stale"}}}) || d.textNow() != before {
		t.Fatal("an edit on another version changed the copy")
	}
	if d.update(false, "", d.version, d.version+1, []queryEdit{{First: 0, Last: len(want) + 1}}) || d.textNow() != before {
		t.Fatal("an edit past the end changed the copy")
	}
}

// The Update loop uses the Query the worker parsed; it does not parse it again.
func TestQueryStateCarriesItsParse(t *testing.T) {
	m := hostFixture(t)
	r := m.request()
	text := "query Parsed { a }"
	parsed := parseQuerySyntax(text)
	m.Update(editorState{Path: r.queryPath, QueryPath: r.queryPath, QueryText: text, Syntax: parsed})
	if r.syntax != parsed || !slices.Equal(r.operations, []string{"Parsed"}) {
		t.Fatalf("the loop reparsed the Query or lost its operations: %v %v", r.syntax == parsed, r.operations)
	}
}

// After the first full text, Neovim sends the Query's line edits, and the
// host's copy follows every kind of edit; a copy that falls out of step asks
// for the full text again.
func TestQueryMirrorFollowsEditsWithoutTheFullText(t *testing.T) {
	m := editorUsabilityFixture(t)
	p := m.neovimEditor
	// Neovim names the Query by its canonical path.
	path := canonicalDocumentPath(m.request().queryPath)
	win := p.windows["query"]
	editorLua(t, m, `_G.test_publishes={Full=0,Edits=0}
 local notify=vim.rpcnotify
 _G.test_rpcnotify=notify
 vim.rpcnotify=function(channel,method,...)
  if method=='veloql_state' then
   local args={...}
   if args[10] then
    if args[12] then _G.test_publishes.Full=_G.test_publishes.Full+1 else _G.test_publishes.Edits=_G.test_publishes.Edits+1 end
   end
  end
  return notify(channel,method,...)
 end`, nil)
	defer editorLua(t, m, `vim.rpcnotify=_G.test_rpcnotify`, nil)
	mirror := func() (string, bool) {
		p.queryMu.Lock()
		defer p.queryMu.Unlock()
		d, ok := p.queryTexts[path]
		if !ok {
			return "", false
		}
		return d.textNow(), true
	}
	steps := []string{
		`vim.api.nvim_buf_set_lines(b,0,-1,false,{'query First {','  a','  b','}'})`,
		`vim.api.nvim_buf_set_lines(b,2,2,false,{'  c','  d'})`,
		`vim.api.nvim_buf_set_text(b,1,2,1,3,{'alpha','  beta'})`,
		`vim.api.nvim_buf_set_lines(b,1,3,false,{})`,
		`vim.api.nvim_win_call(w,function() vim.cmd('normal! ggddp') end)`,
		`vim.api.nvim_win_call(w,function() vim.cmd('silent undo') end)`,
		`vim.api.nvim_buf_set_lines(b,-1,-1,false,{'','query Second { x }'})`,
		`vim.api.nvim_buf_set_lines(b,0,-1,false,{''})`,
		`vim.api.nvim_buf_set_lines(b,0,-1,false,{'query Last { z }'})`,
	}
	for i, step := range steps {
		if i == 6 {
			// Put the host's copy out of step: it must ask for the full text.
			p.queryMu.Lock()
			p.queryTexts[path].version += 1000
			p.queryMu.Unlock()
		}
		var want string
		editorLua(t, m, `local w=...;local b=vim.api.nvim_win_get_buf(w);`+step+`;_G.veloql_publish();return table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')`, &want, win)
		editorWait(t, m, func() bool {
			select {
			case s := <-p.states:
				m.Update(s)
			default:
			}
			text, ok := mirror()
			return ok && text == want
		})
	}
	var publishes struct{ Full, Edits int }
	editorLua(t, m, `return _G.test_publishes`, &publishes)
	// The first publish and the one after the host asked again send the full
	// text; every other edit sends only its lines.
	if publishes.Full > 2 || publishes.Edits < len(steps)-2 {
		t.Fatalf("publishes: %+v", publishes)
	}
	// The copy changes on the reader goroutine before its state message
	// reaches Update; the operations come from that message.
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Equal(m.request().operations, []string{"Last"}) {
		select {
		case s := <-p.states:
			m.Update(s)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("operations from the copy: %v", m.request().operations)
		}
	}
}

// A one-line edit to a 1 MiB Query must not rebuild the whole text where the
// edit arrives: receiveState runs on the RPC reader, ahead of Neovim's next
// redraw. The text is built once, by the parser, for the state it parses.
func TestQueryDocumentEditDoesNotCopyTheText(t *testing.T) {
	lines := []string{"query Big {"}
	for size := 0; size < 1<<20; size += 16 {
		lines = append(lines, fmt.Sprintf("  field%07d", len(lines)))
	}
	lines = append(lines, "}")
	d := newQueryDocument()
	d.update(true, strings.Join(lines, "\n"), -1, 0, nil)
	version := 0
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 0; i < 20; i++ {
		version++
		if !d.update(false, "", version-1, version, []queryEdit{{First: 1, Last: 2, Lines: []string{fmt.Sprintf("  edit%d", i)}}}) {
			t.Fatal("edit refused")
		}
	}
	runtime.ReadMemStats(&after)
	if bytes := after.TotalAlloc - before.TotalAlloc; bytes > 64<<10 {
		t.Fatalf("20 one-line edits to a 1 MiB Query allocated %d KiB", bytes>>10)
	}
	lines[1] = "  edit19"
	if got := d.textNow(); got != strings.Join(lines, "\n") {
		t.Fatal("the text built afterwards does not match the edits")
	}
}
