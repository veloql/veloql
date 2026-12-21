package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
)

// The 25 journeys of the review's make e2e list, in its order. Journeys whose
// behavior does not exist yet are stubs that name the item that turns them on.
// Each asserts cells, model state or files, never a substring of a frame.

// tabNames and workspaceNames read the model on the program goroutine.
func (h *journeyHost) tabNames() (names []string, active int) {
	h.with(func(m *Model) {
		for _, tab := range m.current().Tabs {
			names = append(names, tab.Name)
		}
		active = m.current().Active
	})
	return
}

func (h *journeyHost) workspaceNames() (names []string, active int) {
	h.with(func(m *Model) {
		for _, w := range m.State.Workspaces {
			names = append(names, w.Name)
		}
		active = m.State.Active
	})
	return
}

func equalNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// navigate goes to the workspace sidebar, pane 1.
func (h *journeyHost) navigate() {
	h.t.Helper()
	h.pane(paneWorkspaces)
}

// 1. First launch with empty state.
func TestJourney01FirstLaunch(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	s := h.waitScreen("the default workspace with its editors", func(s *screen) bool {
		return s.has("Local") && s.has("Query 1") && s.has("   1 {}")
	})
	for _, text := range []string{"Composer", "Query", "Response", "Variables", "Headers", "No response yet", "Not sent"} {
		if !s.has(text) {
			t.Errorf("first launch does not show %q\n%s", text, s.dump())
		}
	}
	// Variables starts as {} and Query starts blank (a line number and tildes).
	if x, y, ok := s.find("   1 {}"); !ok || x < 40 || y < 19 {
		t.Errorf("Variables does not start as {}\n%s", s.dump())
	}
	names, active := h.workspaceNames()
	if !equalNames(names, []string{"Local"}) || active != 0 {
		t.Errorf("workspaces = %v active %d", names, active)
	}
	h.quitKeys()
	<-h.done
	state, err := Load(h.state)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Workspaces) != 1 || state.Workspaces[0].Name != "Local" || state.Workspaces[0].Tabs[0].Name != "Query 1" {
		t.Errorf("saved session = %+v, want the default workspace and tab", state)
	}
}

// 2. Create a workspace and a tab.
func TestJourney02CreateWorkspaceAndTab(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.navigate() // navigation starts on the workspace sidebar
	h.send("n")
	h.waitText("Create")
	h.send("Billing")
	h.send(enter)
	h.waitNoText("Create")
	h.waitModel("the new workspace", func(m *Model) bool { return len(m.State.Workspaces) == 2 })
	wsNames, wsActive := h.workspaceNames()
	if !equalNames(wsNames, []string{"Local", "Billing"}) || wsActive != 1 {
		t.Fatalf("workspaces = %v active %d", wsNames, wsActive)
	}
	if x, _ := h.waitText("Billing"); x > 22 {
		t.Errorf("Billing is at column %d, want it in the sidebar", x)
	}
	h.send(tab) // Tab moves navigation to the tab strip
	h.send("n")
	h.waitText("Create")
	h.send("Invoices")
	h.send(enter)
	h.waitNoText("Create")
	h.waitModel("the new tab", func(m *Model) bool { return len(m.current().Tabs) == 2 })
	names, active := h.tabNames()
	if !equalNames(names, []string{"Query 1", "Invoices"}) || active != 1 {
		t.Fatalf("tabs = %v active %d, want the new tab selected", names, active)
	}
	if x, y := h.waitText("Invoices"); y != 0 || x < 23 {
		t.Errorf("Invoices is at %d,%d, want it in the tab strip", x, y)
	}
}

// threeTabs seeds a session with one workspace and three tabs.
func threeTabs() *State {
	return &State{Workspaces: []Workspace{{Name: "Local", Tabs: []Tab{{Name: "Alpha"}, {Name: "Beta"}, {Name: "Gamma"}}}}}
}

// 3. Rename and reorder.
func TestJourney03RenameAndReorder(t *testing.T) {
	h := startJourney(t, threeTabs(), 100, 30)
	h.waitText("Gamma")
	h.navigate()
	h.send(tab) // tab strip
	h.send("r")
	h.waitModel("the rename dialog", func(m *Model) bool { return m.namePrompt() != nil })
	h.send(ctrlA + "\x0b" + "Renamed") // clear the field, then type
	h.send(enter)
	h.waitModel("the rename dialog to close", func(m *Model) bool { return m.namePrompt() == nil })
	names, active := h.tabNames()
	if !equalNames(names, []string{"Renamed", "Beta", "Gamma"}) || active != 0 {
		t.Fatalf("after rename tabs = %v active %d", names, active)
	}
	h.send("}")
	h.waitModel("the tab to move later", func(m *Model) bool { return m.current().Tabs[1].Name == "Renamed" })
	names, active = h.tabNames()
	if !equalNames(names, []string{"Beta", "Renamed", "Gamma"}) || active != 1 {
		t.Fatalf("after } tabs = %v active %d, want the renamed tab still selected", names, active)
	}
	h.send("{")
	h.waitModel("the tab to reach the front", func(m *Model) bool { return m.current().Tabs[0].Name == "Renamed" })
	// The strip draws them in that order.
	s := h.waitScreen("the strip to show Renamed, Beta, Gamma in order", func(s *screen) bool {
		x1, y1, ok1 := s.find("Renamed")
		x2, y2, ok2 := s.find("Beta")
		x3, y3, ok3 := s.find("Gamma")
		return ok1 && ok2 && ok3 && y1 == 0 && y2 == 0 && y3 == 0 && x1 < x2 && x2 < x3
	})
	_ = s
}

// queryDocument returns the Query buffer's text and the file it saves to.
func (h *journeyHost) queryDocument() (buffer, file string) {
	path := h.queryPath()
	r, _ := h.documents()
	buffer = r["query"]
	data, _ := os.ReadFile(path)
	return buffer, string(data)
}

// editQuery focuses Query, which takes typing at once, and types into it.
func (h *journeyHost) editQuery(text string) {
	h.t.Helper()
	h.pane(paneQuery)
	h.waitModel("Query focus", func(m *Model) bool {
		return m.focusedEditorPane() == "query" && !m.neovimEditor.activation.pending
	})
	// A fast language service can open its popup on the empty buffer as Query
	// takes focus, which reports "ic"; close it so a typed Enter breaks the line
	// instead of accepting an item.
	h.waitMode("Insert mode in Query", func(mode string) bool { return strings.HasPrefix(mode, "i") })
	h.mustRaw(`if vim.fn.pumvisible()==1 then pcall(vim.fn.complete,vim.fn.col('.'),{}) end`, nil)
	h.typeText(text)
}

// 4. Close and reopen with z.
func TestJourney04CloseAndReopenWithZ(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.pane(paneRequest)
	h.send("n")
	h.waitText("Create")
	h.send("Keep")
	h.send(enter)
	h.waitNoText("Create")
	h.waitModel("the new tab", func(m *Model) bool { return len(m.current().Tabs) == 2 })
	h.editQuery("query Kept { a }")
	h.waitDocuments("the typed query", func(r map[string]string) bool { return r["query"] == "query Kept { a }" })
	path := h.queryPath()
	h.pane(paneRequest)
	h.send("x")
	h.waitModel("the tab closed", func(m *Model) bool { return len(m.current().Tabs) == 1 })
	h.send("z")
	h.waitModel("the tab reopened", func(m *Model) bool { return len(m.current().Tabs) == 2 && m.current().Active == 1 })
	if names, active := h.tabNames(); !equalNames(names, []string{"Query 1", "Keep"}) || active != 1 {
		t.Fatalf("tabs after z = %v active %d", names, active)
	}
	h.waitDocuments("the reopened query", func(r map[string]string) bool {
		return r["query"] == "query Kept {\n  a\n}" || r["query"] == "query Kept { a }"
	})
	if got := h.queryPath(); got != path {
		t.Errorf("the reopened tab edits %s, want its own %s", got, path)
	}
}

// 5. Switch tabs through the palette.
func TestJourney05SwitchTabsThroughThePalette(t *testing.T) {
	h := startJourney(t, threeTabs(), 100, 30)
	h.waitText("Gamma")
	h.editQuery("")
	// Ctrl+K is an Anywhere key: it opens over Query's text level.
	h.send("\x0b")
	h.waitModel("the palette", func(m *Model) bool { _, ok := m.topOverlay().(*paletteDialog); return ok })
	h.waitText("Commands")
	h.waitText("Send request") // commands first, in the table's order
	h.typeText("gam")
	h.waitScreen("Gamma matched", func(s *screen) bool { _, _, ok := s.findIn("Gamma", 18, 3, 82, 10); return ok })
	h.send(enter)
	h.waitModel("Gamma selected", func(m *Model) bool { return m.current().Active == 2 && len(m.overlays) == 0 })
	// / in panes 1 to 3 is the same list scoped to tabs.
	h.pane(paneRequest)
	h.send("/")
	h.waitText("Switch tab")
	h.typeText("alp")
	h.send(enter)
	h.waitModel("Alpha selected", func(m *Model) bool { return m.current().Active == 0 && len(m.overlays) == 0 })
	// : opens the palette at pane level; a command runs from it.
	h.send(":")
	h.waitText("Commands")
	h.typeText("next request")
	h.send(enter)
	h.waitModel("the next request", func(m *Model) bool { return m.current().Active == 1 })
}

// 6. Type a query and accept a completion from the language service.
func TestJourney06TypeAndAcceptCompletion(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("query { cou")
	// The language service starts with the editor and can take long on a cold
	// machine; wait for it to be ready, then ask until it answers.
	t.Logf("language service ready after %s", h.waitLanguageService())
	var popup *screen
	for i := 0; i < 40 && popup == nil; i++ {
		h.send(ctrlE)
		time.Sleep(200 * time.Millisecond)
		if s := h.screen(); s.has("countries") && s.has("country") {
			popup = s
		}
	}
	if popup == nil {
		t.Fatal("no completion popup\n" + h.dump())
	}
	// Both schema fields that start with "cou" are offered, below the cursor.
	_, yCountries, _ := popup.find("countries")
	_, yCountry, _ := popup.find("country")
	if yCountries <= 5 || yCountry <= 5 {
		t.Errorf("popup rows %d, %d are not below the query line\n%s", yCountries, yCountry, popup.dump())
	}
	h.send(tab) // Tab accepts the selected suggestion
	h.waitDocuments("the accepted completion", func(r map[string]string) bool {
		return r["query"] == "query { countries}" || r["query"] == "query { country}"
	})
	h.waitNoText("countries [")
}

// 7. See a diagnostic on an invalid query, then see it clear.
func TestJourney07DiagnosticOnInvalidQuery(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("query { nope }")
	s := h.waitScreen("an error sign beside the invalid line", func(s *screen) bool {
		x, y, ok := s.find("query { nope")
		if !ok {
			return false
		}
		sign := s.buf.CellAt(x-6, y)
		return sign != nil && sign.Content == "E"
	})
	_ = s
	h.waitModel("one reported error", func(m *Model) bool { return m.neovimEditor.state.Errors == 1 })
	// Replace the text with a valid field: the sign and the count clear.
	h.send(ctrlA)
	h.typeText("{ __typename }")
	h.waitModel("no errors", func(m *Model) bool { return m.neovimEditor.state.Errors == 0 })
	h.waitScreen("the error sign to clear", func(s *screen) bool {
		x, y, ok := s.find("{ __typename")
		if !ok {
			return false
		}
		sign := s.buf.CellAt(x-6, y)
		return sign != nil && sign.Content != "E"
	})
}

// Hover documentation and diagnostic details render with no tree-sitter
// parser on the runtime path. Neovim highlights a markdown hover
// with tree-sitter, so the language service sends hover as plain text.
func TestJourneyHoverAndDiagnosticsWithoutParsers(t *testing.T) {
	h := startJourney(t, nil, 160, 40)
	h.waitText("Query 1")
	var parsers int
	h.mustRaw(`return #vim.api.nvim_get_runtime_file('parser/*', true)`, &parsers)
	if parsers != 0 {
		t.Fatalf("%d tree-sitter parsers on the runtime path", parsers)
	}
	h.editQuery("query { countries { nope } }")
	h.waitLanguageService()
	h.waitDocuments("the typed Query", func(r map[string]string) bool { return r["query"] == "query { countries { nope } }" })
	// Move the cursor first: a float closes on the CursorMoved that a move in
	// the same call would queue.
	float := func(action string, col int) {
		h.mustRaw(`local win,col=...;vim.api.nvim_win_set_cursor(win,{1,col})`, nil, h.window("query"), col)
		time.Sleep(100 * time.Millisecond)
		h.mustRaw(`local win,action=...
 vim.api.nvim_win_call(win, function()
  if action=='hover' then vim.lsp.buf.hover({focusable=false}) else vim.diagnostic.open_float({focusable=false}) end
 end)`, nil, h.window("query"), action)
	}
	hover := "countries(filter: Country" // the float wraps at the pane's edge
	for i := 0; i < 40 && !h.screen().has(hover); i++ {
		float("hover", 9)
		time.Sleep(200 * time.Millisecond)
	}
	s := h.waitScreen("the hover float", func(s *screen) bool { return s.has(hover) })
	if s.has("```") || s.has("Parser could not be created") || s.has("Error") {
		t.Fatalf("hover rendered as markdown or failed\n%s", s.dump())
	}
	h.waitModel("the unknown field's error", func(m *Model) bool { return m.neovimEditor.state.Errors == 1 })
	float("diagnostic", 20)
	h.waitScreen("the diagnostic float", func(s *screen) bool { return s.has("1. Cannot query field") })
}

// The profile's modules load from bytecode, and the rarely used ones load on
// first use.
func TestJourneyProfileModulesLoadFromBytecode(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	var problems []string
	h.mustRaw(`local problems={}
 -- The chunk name of bytecode is its source's path: <profile>/lua/veloql/state.lua.
 local profile=vim.fs.dirname(vim.fs.dirname(vim.fs.dirname(debug.getinfo(require('veloql.state').close_popup,'S').source:sub(2))))
 if not vim.loader.enabled then problems[#problems+1]='vim.loader is off' end
 local loaded=0
 for name in pairs(package.loaded) do
  if name:match('^veloql%.') then
   loaded=loaded+1
   local source=vim.fs.normalize(profile..'/lua/'..name:gsub('%.','/')..'.lua')
   -- vim.loader's cache file for the source (loader.lua, cache_filename).
   local cached=vim.fn.stdpath('cache')..'/luac/'..vim.uri_encode(source,'rfc2396')..'c'
   if vim.fn.filereadable(cached)~=1 then problems[#problems+1]=name..' has no bytecode at '..cached end
  end
 end
 if loaded<5 then problems[#problems+1]='only '..loaded..' modules loaded' end
 -- Composer and the request lifecycle load on first use: their host
 -- functions are init.lua's stubs (the journeys share one Neovim, so an
 -- earlier one may have loaded the modules already).
 for _,name in ipairs({'veloql_composer_apply','veloql_trim_requests'}) do
  if not debug.getinfo(_G[name],'S').source:match('/init%.lua$') then problems[#problems+1]=name..' is not a lazy stub' end
 end
 return problems`, &problems)
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

// Neovim runs on the trimmed copy of its runtime.
func TestJourneyNeovimRunsOnTheTrimmedRuntime(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	var state struct {
		Runtime string
		Doc     int
		C       int
	}
	h.mustRaw(`local r=vim.env.VIMRUNTIME return {Runtime=r, Doc=vim.fn.isdirectory(r..'/doc'), C=vim.fn.filereadable(r..'/syntax/c.vim')}`, &state)
	if !strings.Contains(filepath.Base(state.Runtime), "nvim-runtime-") || state.Doc != 0 || state.C != 0 {
		t.Fatalf("Neovim runs on %+v, not the trimmed runtime", state)
	}
}

// VeloQL sets each document's filetype itself: no filetype
// detection, filetype plugin or indent script is sourced, and typing a
// bracket and Enter still indents as those scripts did.
func TestJourneyFiletypesWithoutDetectionScripts(t *testing.T) {
	h := startJourney(t, nil, 160, 40)
	h.waitText("Query 1")
	var sourced []string
	h.mustRaw(`local out={}
 for _,s in ipairs(vim.fn.getscriptinfo()) do
  local base=vim.fs.basename(s.name)
  if base=='ftplugin.vim' or base=='indent.vim' or s.name:match('/ftplugin/') or s.name:match('/indent/') or s.name:match('/ftdetect/') or base=='filetype.lua' or base=='filetype.vim' then out[#out+1]=s.name end
 end
 return out`, &sourced)
	if len(sourced) != 0 {
		t.Fatalf("filetype scripts were sourced: %v", sourced)
	}
	var filetypes []string
	h.mustRaw(`local out={}
 for _,name in ipairs({'query.graphql','variables.json','headers.json'}) do
  local b=vim.fn.bufnr(vim.fs.joinpath(vim.fs.dirname(vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(...))),name))
  out[#out+1]=b>0 and vim.bo[b].filetype..' '..vim.bo[b].indentexpr or 'missing'
 end
 return out`, &filetypes, h.window("query"))
	if strings.Join(filetypes, "|") != "graphql v:lua.veloql_indent()|json v:lua.veloql_indent()|json v:lua.veloql_indent()" {
		t.Fatalf("filetypes %q", filetypes)
	}
	// Reindenting (=) and opening a line (o) follow the brackets; a bracket in
	// a comment or a string does not count.
	indent := func(name string, lines []string) []string {
		var out []string
		h.mustRaw(`local win,name,lines=...
 local b=vim.fn.bufnr(vim.fs.joinpath(vim.fs.dirname(vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(win))),name))
 local saved=vim.api.nvim_buf_get_lines(b,0,-1,false)
 vim.api.nvim_buf_set_lines(b,0,-1,false,lines)
 vim.api.nvim_buf_call(b,function() vim.cmd('silent normal! gg=G') vim.api.nvim_win_set_cursor(0,{1,0}) vim.cmd('silent normal! oz') end)
 local out=vim.api.nvim_buf_get_lines(b,0,-1,false)
 vim.api.nvim_buf_set_lines(b,0,-1,false,saved)
 return out`, &out, h.window("query"), name, lines)
		return out
	}
	if got := strings.Join(indent("query.graphql", []string{"query {", "# {", `x(a: "(") {`, "y", "}", "}"}), "|"); got != `query {|  z|  # {|  x(a: "(") {|    y|  }|}` {
		t.Errorf("GraphQL indent %q", got)
	}
	if got := strings.Join(indent("variables.json", []string{"{", `"a": [`, `"]"`, "]", "}"}), "|"); got != `{|  z|  "a": [|    "]"|  ]|}` {
		t.Errorf("JSON indent %q", got)
	}
}

// 8. Leaving an editor saves the text as typed; the Format command (F10)
// formats; invalid text stays exactly as typed.
func TestJourney08FormatCommandAndSaveOnBlur(t *testing.T) {
	e2eEnabled(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	typed := "query Q{country(code:\"IN\"){name}}"
	h.editQuery("")
	h.paste(typed) // verbatim: typing would pair brackets and open completion
	h.waitDocuments("the pasted query", func(r map[string]string) bool { return r["query"] == typed })
	h.send(f6)                          // leave the editor
	time.Sleep(1500 * time.Millisecond) // a formatter run would finish well inside this
	if buffer, file := h.queryDocument(); buffer != typed || file != typed+"\n" {
		t.Fatalf("after leaving: buffer %q, file %q, want the text as typed %q", buffer, file, typed)
	}
	h.editQuery("") // back into Query, typing nothing
	h.send(f10)
	want := "query Q {\n  country(code: \"IN\") {\n    name\n  }\n}"
	deadline := time.Now().Add(8 * time.Second)
	for {
		buffer, file := h.queryDocument()
		if buffer == want && file == want+"\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after Format: buffer %q, file %q, want %q", buffer, file, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Text that does not parse is kept byte for byte, never rewritten.
	h.editQuery("")
	h.send(ctrlA)
	h.typeText("query {{ nope(")
	h.waitDocuments("the typed text", func(r map[string]string) bool {
		return r["query"] == "query {{ nope()}}"
	})
	invalid, _ := h.queryDocument()
	h.send(f10)
	time.Sleep(1500 * time.Millisecond)
	if buffer, file := h.queryDocument(); buffer != invalid || file != invalid+"\n" {
		t.Errorf("invalid query changed by Format: typed %q, buffer %q, file %q", invalid, buffer, file)
	}
}

// waitOperation returns the first request the server saw for an operation.
func (s *e2eServer) waitOperation(t *testing.T, name string) e2eRequest {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		for _, r := range s.received() {
			if r.Operation == name {
				return r
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server never saw operation %s", name)
	return e2eRequest{}
}

// 9. Edit Variables and send them.
func TestJourney09EditVariablesAndSend(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.endpoint(srv.URL + "/ok")
	h.editQuery("")
	h.paste("query Q($c: ID!) { country(code: $c) { name } }")
	h.click(50, 21) // the Variables pane
	h.waitModel("Variables focus", func(m *Model) bool { return m.focusedEditorPane() == "variables" })
	h.replaceAll(`{"c": "IN"}`)
	h.send(ctrlJ)
	r := srv.waitOperation(t, "Q")
	// Send sends the documents as they are (decision 2026-11-23).
	if r.Variables != `{"c":"IN"}` || r.Query != "query Q($c: ID!) { country(code: $c) { name } }" {
		t.Errorf("server got query %q variables %q", r.Query, r.Variables)
	}
	h.waitText(`"country": {`)
	h.waitText("200 · ") // the status bar's response header
}

// setEnvironments writes the global environments through the editor dialog
// and picks one for the workspace.
// clickEnvironmentChip clicks the request bar's environment chip.
func (h *journeyHost) clickEnvironmentChip() {
	h.t.Helper()
	var x int
	h.waitModel("the environment chip", func(m *Model) bool { x, _, _ = m.environmentChip(); return true })
	h.click(x+1, tabBarHeight+1)
}

func (h *journeyHost) setEnvironments(jsonc, pick string) {
	h.t.Helper()
	h.paneLevel()
	h.send("E")
	h.waitModel("the environments editor", func(m *Model) bool { return m.environmentEditorOpen() != nil })
	h.waitText("   1 {") // its document is drawn
	h.replaceAll(jsonc)
	h.send(f6) // Close
	h.waitModel("the environments editor to close", func(m *Model) bool { return m.environmentEditorOpen() == nil })
	if pick == "" {
		return
	}
	h.clickEnvironmentChip()
	var x, y int
	h.waitScreen("the environment list", func(s *screen) bool {
		var ok bool
		x, y, ok = s.findIn(pick, 0, tabBarHeight+requestToolbarHeight+2, s.width, s.height) // the picker's options, not the chip or its title
		return ok && s.has("Edit environments")
	})
	h.click(x, y)
	h.waitModel("the environment to be selected", func(m *Model) bool { return m.current().Environment == pick })
}

// 10. Use a header with an environment reference.
func TestJourney10HeaderWithEnvironmentReference(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.setEnvironments(`{"Local": {"token": "abc123", "endpoint": "`+srv.URL+`/ok", "id": "00123", "limit": 25, "active": false, "cursor": null, "filter": {"active": true}}}`, "Local")
	h.endpoint("{{endpoint}}")
	h.editQuery("")
	h.paste("query Q($id: ID!) { country(code: $id) { name } }")
	// Variables hold references; the request carries the typed values.
	h.click(50, 21) // the Variables pane
	h.waitModel("Variables focus", func(m *Model) bool { return m.focusedEditorPane() == "variables" })
	h.replaceAll("{\n  \"id\": \"{{id}}\",\n  \"limit\": \"{{limit}}\",\n  \"active\": \"{{active}}\",\n  \"cursor\": \"{{cursor}}\",\n  \"filter\": \"{{filter}}\"\n}")
	h.waitDocuments("the variables text", func(r map[string]string) bool {
		return strings.Contains(r["variables"], "{{filter}}")
	})
	hx, hy := h.waitText("Headers")
	h.click(hx, hy) // the Headers tab
	h.waitModel("Headers view", func(m *Model) bool { return m.request().inputView == 1 })
	h.click(50, 21)
	h.waitModel("Headers focus", func(m *Model) bool { return m.focusedEditorPane() == "headers" })
	h.replaceAll(`{"Authorization": "Bearer {{token}}"}`)
	h.send(ctrlJ)
	r := srv.waitOperation(t, "Q")
	if got := r.Header.Get("Authorization"); got != "Bearer abc123" {
		t.Errorf("Authorization header = %q, want the token substituted", got)
	}
	if r.Path != "/ok" {
		t.Errorf("request went to %q, want the endpoint from the environment", r.Path)
	}
	var sent map[string]interface{}
	if err := json.Unmarshal([]byte(r.Variables), &sent); err != nil {
		t.Fatalf("sent variables %q do not parse: %v", r.Variables, err)
	}
	want := map[string]interface{}{"id": "00123", "limit": float64(25), "active": false, "cursor": nil, "filter": map[string]interface{}{"active": true}}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("sent variables %v, want the typed values %v", sent, want)
	}
	// The stored document keeps its references.
	h.waitModel("the stored variables", func(m *Model) bool {
		data, _ := os.ReadFile(requestDocumentPath(m.request().queryPath, "variables.json"))
		return strings.Contains(string(data), "{{id}}")
	})
	h.waitText("200 · ") // the status bar's response header
}

// p shows the resolved values next to the references. The pane that has
// focus hides its own previews so they never cover what is being typed.
func TestJourney10EnvironmentPreviewFollowsFocus(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.setEnvironments(`{"Local": {"endpoint": "`+srv.URL+`/ok", "n": 25}}`, "Local")
	h.endpoint("{{endpoint}}")
	h.click(50, 21) // Variables
	h.waitModel("Variables focus", func(m *Model) bool { return m.focusedEditorPane() == "variables" })
	h.replaceAll("{\n  \"n\": \"{{n}}\"\n}")
	h.paneLevel()
	h.send("p")
	h.waitScreen("both previews", func(s *screen) bool { return s.has("= 25") && s.has("→ http://") })
	if s := h.screen(); s.has("Resolved request") {
		t.Error("the inline preview opened the resolved-request dialog")
	}
	x, y := h.waitText(`"n":`)
	h.click(x, y) // focus Variables
	h.waitScreen("Variables hides its own previews", func(s *screen) bool { return !s.has("= 25") && s.has("→ http://") })
	h.click(55, 2) // focus the URL
	h.waitScreen("the URL hides only its own preview", func(s *screen) bool { return s.has("= 25") && !s.has("→ http://") })
	h.click(60, 8) // focus Query
	h.waitScreen("previews return when focus leaves", func(s *screen) bool { return s.has("= 25") && s.has("→ http://") })
	h.paneLevel()
	h.send("p")
	h.waitScreen("previews off", func(s *screen) bool { return !s.has("= 25") })
}

// 11. Send successfully and read the header line.
func TestJourney11SendAndReadHeaderLine(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 160, 30)
	h.waitText("Query 1")
	h.sendQuery(srv, "/ok", "Q")
	h.waitText(`"country": {`)
	got := h.waitHeader(`^200 · \d+ ms · \d+ B$`)
	if strings.Contains(got, "error") {
		t.Errorf("a response without errors counts some: %q", got)
	}
}

// waitHeader waits for the response header cells to match pattern and
// returns them: the status bar's left end, the only place it is shown.
func (h *journeyHost) waitHeader(pattern string) string {
	h.t.Helper()
	re := regexp.MustCompile(pattern)
	var got string
	h.waitScreen("the Response header "+pattern, func(s *screen) bool {
		var start, end, y int
		h.with(func(m *Model) {
			start, y = m.sidebarWidth(), m.height-1
			end = start + m.footerResponseWidth() - 1
		})
		row := []rune(s.row(y))
		if end >= len(row) || start < 0 {
			return false
		}
		got = strings.TrimSpace(string(row[start : end+1]))
		return re.MatchString(got)
	})
	return got
}

// 12. Cancel an in-flight request.
func TestJourney12CancelInFlightRequest(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.endpoint(srv.URL + "/slow")
	h.editQuery("")
	h.paste("query Slow { country(code: \"IN\") { name } }")
	h.send(ctrlJ)
	srv.waitOperation(t, "Slow")
	x, y := h.waitText("Cancel")
	if y != 2 {
		t.Errorf("Cancel is at row %d, want the Send control's row 2", y)
	}
	h.click(x, y)
	select {
	case <-srv.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("the server never saw the client give up\n" + h.dump())
	}
	h.waitModel("the request to stop", func(m *Model) bool { return !m.request().responsePending })
	h.waitText("Send") // the control is Send again
	h.waitScreen("a cancelled status", func(s *screen) bool { return s.has("Cancelled") || s.has("cancelled") })
}

// 13. See an HTTP failure in full.
func TestJourney13HTTPFailureInFull(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.endpoint(srv.URL + "/fail")
	h.editQuery("")
	h.paste("query Q { country(code: \"IN\") { name } }")
	h.send(ctrlJ)
	srv.waitOperation(t, "Q")
	h.waitText(`"detail"`) // the failing body is shown in Response
	h.waitText("500 · ")   // the status bar's response header
	h.click(28, 29)        // the status opens the response details
	h.waitText("500 Internal Server Error · ")
	h.waitText("66 bytes")
	h.send(esc) // Esc closes the top overlay
	h.waitNoText("Response details")
}

// 14. See GraphQL errors counted.
func TestJourney14GraphQLErrorsCounted(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 160, 30)
	h.waitText("Query 1")
	h.sendQuery(srv, "/errors", "Q")
	h.waitText("first failure")
	// The time and size give way to the count when the span is short.
	h.waitHeader(`^200( · \d+ ms)?( · \d+ B)? · 2 errors$`)
}

// topline reads the first visible line of a native window.
func (h *journeyHost) topline(pane string) (top int) {
	h.raw(`return vim.api.nvim_win_call(...,function() return vim.fn.winsaveview().topline end)`, &top, h.window(pane))
	return top
}

// sendQuery points the app at path and sends a query through the keyboard.
func (h *journeyHost) sendQuery(srv *e2eServer, path, name string) {
	h.t.Helper()
	h.endpoint(srv.URL + path)
	h.editQuery("")
	h.paste("query " + name + " { country(code: \"IN\") { name } }")
	h.send(ctrlJ)
	srv.waitOperation(h.t, name)
}

// 15. Search and copy in Response.
func TestJourney15SearchAndCopyInResponse(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.sendQuery(srv, "/ok", "Q")
	h.waitText(`"country": {`)
	h.click(80, 8)
	h.waitModel("Response focus", func(m *Model) bool { return m.focusedEditorPane() == "response" })
	h.send("/") // find works in default mode
	h.waitModel("the find prompt", func(m *Model) bool { return m.bindingsDialog() != nil && m.bindingsDialog().prompt == "find" })
	h.typeText("India")
	h.send(enter)
	h.waitModel("the find prompt to close", func(m *Model) bool { return m.bindingsDialog() == nil })
	// U14: y with no selection copies the whole response.
	var whole string
	h.mustRaw(`return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false),'\n')..'\n'`, &whole, h.window("response"))
	h.mustRaw(`vim.fn.setreg('"','')`, nil)
	h.send("y")
	deadline := time.Now().Add(5 * time.Second)
	for {
		var copied string
		h.raw(`return vim.fn.getreg('"')`, &copied)
		if copied == whole {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("copied %q, want the whole response %q", copied, whole)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// With a selection made by dragging, y copies only the selection.
	h.mustRaw(`vim.fn.setreg('"','')`, nil)
	var rx, ry int
	h.with(func(m *Model) {
		pane, _ := m.editorPane("response")
		rx, ry = pane.x, pane.y
	})
	// A person's drag is spread over time. A press, motion and release in
	// one read select nothing, which is a known limitation.
	h.send(sgr(left0, rx+2, ry+1, true))
	time.Sleep(200 * time.Millisecond)
	h.send(sgr(left0+32, rx+8, ry+2, true))
	time.Sleep(200 * time.Millisecond)
	h.send(sgr(left0, rx+8, ry+2, false))
	h.waitMode("a mouse selection", func(mode string) bool { return mode == "v" || mode == "s" })
	h.send("y")
	deadline = time.Now().Add(5 * time.Second)
	for {
		var copied string
		h.raw(`return vim.fn.getreg('"')`, &copied)
		if copied != "" {
			if copied == whole || !strings.Contains(whole, strings.TrimSuffix(copied, "\n")) {
				t.Fatalf("y with a selection copied %q, want part of the response", copied)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("y with a selection copied nothing")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if h.m != nil {
		h.with(func(m *Model) {
			if m.focusedEditorPane() != "response" {
				t.Errorf("searching and copying moved focus to %q", m.focusedEditorPane())
			}
		})
	}
	// U9: n and N follow Neovim's own search, and Esc ends it.
	h.send("/")
	h.waitModel("the find prompt", func(m *Model) bool { return m.bindingsDialog() != nil && m.bindingsDialog().prompt == "find" })
	h.typeText(`"`)
	h.send(enter)
	h.waitModel("the find prompt to close", func(m *Model) bool { return m.bindingsDialog() == nil })
	cursor := func() (at []int) {
		h.raw(`return vim.api.nvim_win_get_cursor(...)`, &at, h.window("response"))
		return at
	}
	waitCursor := func(what string, ok func([]int) bool) []int {
		deadline := time.Now().Add(5 * time.Second)
		for {
			if at := cursor(); len(at) == 2 && ok(at) {
				return at
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: cursor %v", what, cursor())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	first := waitCursor("the first match", func([]int) bool { return true })
	h.send("n")
	next := waitCursor("n to move", func(at []int) bool { return at[0] != first[0] || at[1] != first[1] })
	h.send("N")
	waitCursor("N to come back", func(at []int) bool { return at[0] == first[0] && at[1] == first[1] })
	_ = next
	var highlight int
	h.mustRaw(`return vim.v.hlsearch`, &highlight)
	if highlight != 1 {
		t.Errorf("v:hlsearch after a find is %d, want 1", highlight)
	}
	h.send(esc)
	deadline = time.Now().Add(5 * time.Second)
	for h.mustRaw(`return vim.v.hlsearch`, &highlight); highlight != 0; h.mustRaw(`return vim.v.hlsearch`, &highlight) {
		if time.Now().After(deadline) {
			t.Fatal("Esc in Response did not end the search highlight")
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.with(func(m *Model) {
		if m.focusedEditorPane() != "response" {
			t.Errorf("n, N and Esc moved focus to %q", m.focusedEditorPane())
		}
	})
}

// 16. Open a response near the 16 MiB limit and scroll it.
func TestJourney16Open16MiBResponseAndScroll(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.sendQuery(srv, "/big", "Q")
	h.waitText(`"rows": [`)
	h.click(80, 8)
	h.waitModel("Response focus", func(m *Model) bool { return m.focusedEditorPane() == "response" })
	before := h.topline("response")
	for i := 0; i < 5; i++ {
		h.send(sgr(wheelDown, 80, 10, true))
	}
	deadline := time.Now().Add(8 * time.Second)
	for h.topline("response") != before+5 {
		if time.Now().After(deadline) {
			t.Fatalf("five wheel events moved the view from line %d to %d, want %d", before, h.topline("response"), before+5)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for i := 0; i < 5; i++ {
		h.send(x10(wheelUp, 80, 10))
	}
	for h.topline("response") != before {
		if time.Now().After(deadline) {
			t.Fatalf("reversing moved the view to line %d, want %d", h.topline("response"), before)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The rows are the generated 0123456789abcdef text: the body is really there.
	if !h.screen().has("0123456") {
		t.Error("the large response is not drawn\n" + h.dump())
	}
}

// 17. Load Composer and toggle a field.
func TestJourney17ComposerToggleField(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.endpoint(srv.URL + "/schema")
	h.pane(paneComposer)
	h.waitModel("Composer focus", func(m *Model) bool { return m.contentFocus == actRequestComposer })
	h.waitText("user: User") // the schema's root fields are listed
	if !h.screen().has("□") {
		t.Error("no unselected field marker in the Composer tree")
	}
	h.send(down)
	h.send(" ")
	h.waitScreen("a partly selected user field", func(s *screen) bool { return s.has("◧ user") })
	h.waitDocuments("the composed query", func(r map[string]string) bool {
		return r["query"] == "query ($user_id: ID!) {\n  user(id: $user_id) {\n    __typename\n  }\n}"
	})
}

// 18. Refresh the schema with r.
func TestJourney18RefreshSchemaWithR(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.endpoint(srv.URL + "/schema")
	h.pane(paneComposer)
	h.waitText("user: User")
	count := func() (n int) {
		for _, r := range srv.received() {
			if r.Operation == "IntrospectionQuery" {
				n++
			}
		}
		return n
	}
	before := count()
	if before == 0 {
		t.Fatal("the schema was never fetched")
	}
	h.send("r")
	deadline := time.Now().Add(8 * time.Second)
	for count() != before+1 {
		if time.Now().After(deadline) {
			t.Fatalf("r made %d new schema requests, want 1", count()-before)
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.waitText("Schema refreshed")
}

// 19. Pick and edit an environment.
func TestJourney19PickAndEditEnvironment(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	envFile := filepath.Join(e2eShared.root, "environments.jsonc")
	readEnv := func() []byte {
		data, _ := os.ReadFile(envFile)
		return data
	}
	// The dialog keeps its border strokes under native content.
	h.paneLevel()
	h.send("E")
	h.waitModel("the environments editor", func(m *Model) bool { return m.environmentEditorOpen() != nil })
	h.waitText("   1 {")
	h.assertModalBorder()
	// A JSONC comment survives autosave, and the dialog stays open meanwhile.
	h.send(ctrlA)
	h.paste("{\n // the comment survives\n \"Local\": {\"token\": \"one\", \"endpoint\": \"" + srv.URL + "/ok\"},\n}\n")
	h.waitModel("autosave", func(*Model) bool { return strings.Contains(string(readEnv()), "// the comment survives") })
	// The Ctrl+/ byte a basic terminal sends comments and uncomments in both
	// editing modes, and the source comes back exactly.
	before := readEnv()
	for _, vim := range []bool{false, true} {
		name := map[bool]string{false: "nonmodal", true: "Vim"}[vim]
		if vim {
			h.send(f7)
			h.waitModel("Vim mode", func(m *Model) bool { return m.State.VimMode })
			h.send("gg0")
		} else {
			h.send(ctrlHome)
		}
		h.send(ctrlSlash)
		h.waitModel(name+" comment", func(*Model) bool { return bytes.HasPrefix(readEnv(), []byte("// {")) })
		h.send(ctrlSlash)
		h.waitModel(name+" uncomment", func(*Model) bool { return bytes.Equal(readEnv(), before) })
	}
	h.send(f7)
	h.waitModel("nonmodal again", func(m *Model) bool { return !m.State.VimMode })
	h.send(f6)
	h.waitModel("the environments editor to close", func(m *Model) bool { return m.environmentEditorOpen() == nil })
	if !bytes.Contains(readEnv(), []byte("// the comment survives")) {
		t.Error("closing the dialog lost the comment")
	}
	h.clickEnvironmentChip()
	var lx, ly int
	h.waitScreen("the environment list", func(s *screen) bool {
		var ok bool
		lx, ly, ok = s.findIn("Local", 0, tabBarHeight+requestToolbarHeight+2, s.width, s.height)
		return ok && s.has("Edit environments")
	})
	h.click(lx, ly)
	h.waitModel("Local selected", func(m *Model) bool { return m.current().Environment == "Local" })
	h.waitScreen("Local shown in the request bar", func(s *screen) bool {
		_, _, ok := s.findIn(" Local ▾", 0, tabBarHeight, s.width, tabBarHeight+requestToolbarHeight)
		return ok
	})
	// Open the picker again and edit the environments from it.
	h.clickEnvironmentChip()
	x, y := h.waitText("Edit environments")
	h.click(x, y)
	h.waitModel("the environments editor", func(m *Model) bool { return m.environmentEditorOpen() != nil })
	h.waitText("   1 {")
	h.replaceAll(`{"Local": {"token": "two"}, "Staging": {"token": "s"}}`)
	h.send(f6)
	h.waitModel("the environments editor to close", func(m *Model) bool { return m.environmentEditorOpen() == nil })
	h.clickEnvironmentChip()
	var sx, sy int
	h.waitScreen("both environments listed", func(s *screen) bool {
		var ok bool
		sx, sy, ok = s.findIn("Staging", 0, tabBarHeight+requestToolbarHeight+2, s.width, s.height)
		return ok
	})
	h.click(sx, sy)
	h.waitModel("Staging to be selected", func(m *Model) bool { return m.current().Environment == "Staging" })
	saved, err := parseEnvironments(readEnv())
	if err != nil {
		t.Fatalf("saved environments do not parse: %v\n%s", err, readEnv())
	}
	if len(saved) != 2 || saved["Local"]["token"] != "two" || saved["Staging"]["token"] != "s" {
		t.Errorf("environments file holds %v, want the edited Local and the new Staging", saved)
	}
	// None resolves nothing: a request that needs a key is blocked, unsent.
	h.endpoint(srv.URL + "/{{path}}")
	h.editQuery("")
	h.paste("query Q { country(code: \"IN\") { name } }")
	h.clickEnvironmentChip()
	var nx, ny int
	h.waitScreen("None in the list", func(s *screen) bool {
		var ok bool
		nx, ny, ok = s.findIn("None", 0, tabBarHeight+requestToolbarHeight+2, s.width, s.height)
		return ok && s.has("Edit environments")
	})
	h.click(nx, ny)
	h.waitModel("None selected", func(m *Model) bool { return m.current().Environment == "" })
	h.send(ctrlJ)
	h.waitText("Missing environment key")
	if n := len(srv.received()); n != 0 {
		t.Errorf("the server saw %d requests, want the send blocked", n)
	}
	h.waitExit()
	if data, err := os.ReadFile(h.state); err != nil || !strings.Contains(string(data), `"Staging"`) && !strings.Contains(string(data), `"environment"`) {
		t.Logf("session after exit: %s %v", data, err)
	}
}

// 20. Toggle Vim mode and keep the text and the undo history.
func TestJourney20ToggleVimModeKeepsTextAndUndo(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("abc")
	h.waitDocuments("abc typed", func(r map[string]string) bool {
		return r["query"] == "abc"
	})
	h.send(" def")
	h.waitDocuments("abc def typed", func(r map[string]string) bool {
		return r["query"] == "abc def"
	})
	h.send(f7)
	h.waitModel("Vim mode", func(m *Model) bool { return m.State.VimMode })
	h.waitScreen("the Vim Normal footer", func(s *screen) bool { return s.has("Space Keys") })
	if buffer, _ := h.queryDocument(); buffer != "abc def" {
		t.Errorf("toggling Vim changed the text to %q", buffer)
	}
	h.send("u") // Normal-mode undo reaches back through the nonmodal typing
	h.waitDocuments("undo", func(r map[string]string) bool {
		return r["query"] != "abc def" && strings.HasPrefix("abc def", r["query"]) && strings.HasPrefix(r["query"], "abc")
	})
	h.send("\x12") // Ctrl+R
	h.waitDocuments("redo", func(r map[string]string) bool {
		return r["query"] == "abc def"
	})
	h.send(f7)
	h.waitModel("nonmodal again", func(m *Model) bool { return !m.State.VimMode })
	h.waitScreen("the default editor footer", func(s *screen) bool { return s.has("F6 Next pane") })
}

// 21. Vim Space and Ctrl+W routing, and default-mode Esc. Neovim
// decides from its mode; keys typed after the mapping are not typed.
func TestJourney21VimSpaceAndCtrlWRouting(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("{ a }")
	h.waitDocuments("the typed query", func(r map[string]string) bool { return r["query"] == "{ a }" })
	// Default mode: Esc with a float open closes it and stays in the text.
	h.mustRaw(`local b=vim.api.nvim_create_buf(false,true)
 vim.api.nvim_open_win(b,false,{relative='cursor',row=1,col=0,width=5,height=1,focusable=false})`, nil)
	h.send(esc)
	var floats int
	h.waitModel("the float to close", func(*Model) bool {
		h.raw(`local n=0 for _,w in ipairs(vim.api.nvim_list_wins()) do if vim.api.nvim_win_get_config(w).relative~='' then n=n+1 end end return n`, &floats)
		return floats == 0
	})
	h.with(func(m *Model) {
		if m.focusedEditorPane() != "query" || !m.textLevel() {
			t.Errorf("Esc with a float open left the text: pane %q", m.focusedEditorPane())
		}
	})
	// Esc with nothing to dismiss does nothing: Query keeps focus and a key
	// typed after it is text. (A terminal sends Esc and a key that follows
	// at once as Alt+key, so the two are sent apart.)
	var insert string
	h.with(func(m *Model) { insert = m.neovimEditor.state.Mode })
	h.send(esc)
	h.waitMode("Insert after Esc", func(mode string) bool { return mode == insert })
	h.send("2")
	h.waitDocuments("the 2 typed into Query", func(r map[string]string) bool { return strings.Contains(r["query"], "2") })
	h.with(func(m *Model) {
		if m.focusedEditorPane() != "query" || !m.textLevel() {
			t.Errorf("Esc left Query: pane %q", m.focusedEditorPane())
		}
	})
	// Vim mode: Space runs one pane key from Normal mode.
	h.editQuery("")
	h.send(f7)
	h.waitModel("Vim mode", func(m *Model) bool { return m.State.VimMode })
	h.waitMode("Normal mode", func(mode string) bool { return mode == "n" })
	before, _ := h.queryDocument()
	h.send(" ")
	h.waitScreen("the pane keys in the footer", func(s *screen) bool { return s.has("1-6 Panes") })
	h.send("6")
	h.waitModel("Response", func(m *Model) bool { return m.focusedEditorPane() == "response" && !m.neovimEditor.capture.active })
	// Ctrl+W h is the nearest pane to the left, by painted rectangle.
	h.send(ctrlW)
	h.send("h")
	h.waitModel("Query from Ctrl+W h", func(m *Model) bool { return m.focusedEditorPane() == "query" && !m.neovimEditor.capture.active })
	h.waitMode("Normal mode", func(mode string) bool { return mode == "n" })
	h.send(ctrlW)
	h.send("w")
	h.waitModel("the next pane from Ctrl+W w", func(m *Model) bool { return m.currentPane() == paneInputs })
	h.send(ctrlW)
	h.send("k")
	h.waitModel("Query from Ctrl+W k", func(m *Model) bool { return m.focusedEditorPane() == "query" })
	h.waitMode("Normal mode", func(mode string) bool { return mode == "n" })
	// Space with an unbound key cancels; nothing is typed.
	h.send(" ")
	h.send("Z")
	h.waitModel("the hold to end", func(m *Model) bool { return !m.neovimEditor.capture.active })
	if after, _ := h.queryDocument(); after != before {
		t.Errorf("Space and Ctrl+W keys changed the query: %q -> %q", before, after)
	}
	// Insert mode keeps Space and Ctrl+W native.
	h.send("i")
	h.waitMode("Insert mode", func(mode string) bool { return strings.HasPrefix(mode, "i") })
	h.send("x y")
	h.waitDocuments("a typed space", func(r map[string]string) bool { return strings.Contains(r["query"], "x y") })
	h.send(ctrlW)
	h.waitDocuments("Ctrl+W deleting a word", func(r map[string]string) bool {
		return strings.Contains(r["query"], "x ") && !strings.Contains(r["query"], "x y")
	})
	h.with(func(m *Model) {
		if m.focusedEditorPane() != "query" {
			t.Errorf("Insert-mode Space or Ctrl+W moved focus to %q", m.focusedEditorPane())
		}
	})
	h.send(esc)
	h.waitMode("Normal mode", func(mode string) bool { return mode == "n" })
	h.send(f7)
	h.waitModel("nonmodal again", func(m *Model) bool { return !m.State.VimMode })
}

// focusTabs moves navigation focus to the tab strip.
func (h *journeyHost) focusTabs() {
	h.t.Helper()
	h.navigate()
	for i := 0; i < 3; i++ {
		var focus region
		h.with(func(m *Model) { focus = m.focus })
		if focus == tabs {
			return
		}
		h.send(tab)
		h.waitModel("Tab to move navigation focus", func(m *Model) bool { return m.focus != focus })
	}
	h.t.Fatal("never reached the tab strip\n" + h.dump())
}

// 22. Restart and restore the session.
func TestJourney22RestartAndRestore(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, threeTabs(), 100, 30)
	h.waitText("Gamma")
	h.endpoint(srv.URL + "/ok")
	h.editQuery("")
	h.paste("{ __typename }")
	h.focusTabs() // leaving Query saves it as typed (decision 2026-11-23: no format on blur)
	h.waitDocuments("the saved query", func(r map[string]string) bool {
		return r["query"] == "{ __typename }"
	})
	h.send(right)
	h.waitModel("Beta selected", func(m *Model) bool { return m.current().Active == 1 })
	h.restart()
	h.waitText("Gamma")
	names, active := h.tabNames()
	if !equalNames(names, []string{"Alpha", "Beta", "Gamma"}) || active != 1 {
		t.Errorf("restored tabs = %v active %d, want Beta selected", names, active)
	}
	// Alpha's work comes back when it is selected again.
	h.send(left)
	h.waitModel("Alpha selected", func(m *Model) bool { return m.current().Active == 0 })
	h.waitModel("Alpha's URL", func(m *Model) bool { return m.request().url.Value() == srv.URL+"/ok" })
	h.waitDocuments("Alpha's query", func(r map[string]string) bool {
		return r["query"] == "{ __typename }"
	})
	h.waitText("__typename")
}

// journeyTabs seeds thirty workspaces of forty tabs each.
func journeyTabs() *State {
	s := &State{}
	for w := 0; w < 30; w++ {
		ws := Workspace{Name: fmt.Sprintf("Space %02d", w)}
		for i := 0; i < 40; i++ {
			ws.Tabs = append(ws.Tabs, Tab{Name: fmt.Sprintf("Request %02d", i)})
		}
		s.Workspaces = append(s.Workspaces, ws)
	}
	return s
}

// 23. Wheel in both directions across panes, SGR and X10.
func TestJourney23WheelAcrossPanes(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, journeyTabs(), 100, 30)
	h.waitText("Request 00")
	h.sendQuery(srv, "/lines", "Q")
	h.waitText(`"items": [`)
	h.click(60, 8)
	h.waitModel("Query focus", func(m *Model) bool { return m.focusedEditorPane() == "query" })
	h.paste(strings.Repeat("{ a }\n", 60))
	encoders := map[string]func(button, x, y int) string{
		"SGR": func(button, x, y int) string { return sgr(button, x, y, true) },
		"X10": x10,
	}
	offsets := func() (tabs, rows int) {
		h.with(func(m *Model) { tabs, rows = m.tabOffset, m.workspaceOffset })
		return
	}
	// Each case: where to wheel and how to read what moved.
	for _, name := range []string{"SGR", "X10"} {
		enc := encoders[name]
		t.Run(name, func(t *testing.T) {
			active := func() (a, w int, focus string) {
				h.with(func(m *Model) { a, w, focus = m.current().Active, m.State.Active, m.contentFocus.String() })
				return
			}
			a0, w0, f0 := active()
			// Tab strip: over a tab, over the gap between tabs, and over another tab.
			for _, at := range [][2]int{{40, 0}, {34, 0}, {70, 0}} {
				base, _ := offsets()
				for i := 1; i <= 3; i++ {
					h.send(enc(wheelDown, at[0], at[1]))
					h.waitModel("one tab per event", func(m *Model) bool { return m.tabOffset == base+i })
				}
				for i := 1; i <= 3; i++ { // immediate reversal
					h.send(enc(wheelUp, at[0], at[1]))
					h.waitModel("one tab back per event", func(m *Model) bool { return m.tabOffset == base+3-i })
				}
			}
			// A burst clamps at the end without skipping or leaving the bounds.
			for i := 0; i < 80; i++ {
				h.send(enc(wheelDown, 40, 0))
			}
			var max int
			h.with(func(m *Model) { max = m.maxTabOffset() })
			h.waitModel("the burst to land on the last tab", func(m *Model) bool { return m.tabOffset == max })
			for i := 0; i < 80; i++ {
				h.send(enc(wheelUp, 40, 0))
			}
			h.waitModel("the burst to return", func(m *Model) bool { return m.tabOffset == 0 })
			// Sidebar: one row per event.
			_, rows := offsets()
			for i := 1; i <= 3; i++ {
				h.send(enc(wheelDown, 5, 10))
				h.waitModel("one sidebar row per event", func(m *Model) bool { return m.workspaceOffset == rows+i })
			}
			for i := 1; i <= 3; i++ {
				h.send(enc(wheelUp, 5, 10))
				h.waitModel("one sidebar row back per event", func(m *Model) bool { return m.workspaceOffset == rows+3-i })
			}
			// Response and Query: one native row per event, either direction.
			for _, pane := range []struct {
				name string
				x, y int
			}{{"response", 80, 10}, {"query", 60, 8}} {
				top := h.topline(pane.name)
				for i := 0; i < 4; i++ {
					h.send(enc(wheelDown, pane.x, pane.y))
				}
				waitTop(t, h, pane.name, top+4)
				for i := 0; i < 4; i++ {
					h.send(enc(wheelUp, pane.x, pane.y))
				}
				waitTop(t, h, pane.name, top)
			}
			// Nothing above changed what is selected or focused.
			if a, w, f := active(); a != a0 || w != w0 || f != f0 {
				t.Errorf("wheel changed selection or focus: tab %d->%d workspace %d->%d focus %q->%q", a0, a, w0, w, f0, f)
			}
		})
	}
}

func waitTop(t *testing.T, h *journeyHost, pane string, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for h.topline(pane) != want {
		if time.Now().After(deadline) {
			t.Fatalf("%s top line is %d, want %d", pane, h.topline(pane), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 24. Keyboard-only primary journey with the Input spec keys: numbers to
// panes outside text, typing as soon as a text pane has focus, F6 to the
// next pane, Ctrl+J to send.
func TestJourney24KeyboardOnlyPrimary(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.waitModel("startup focus on the workspaces", func(m *Model) bool { return m.currentPane() == paneWorkspaces })
	h.send("2") // Request, on its tab row
	h.waitModel("Request's tab row", func(m *Model) bool { return m.currentPane() == paneRequest && m.onTabRow() })
	h.send("n") // a new tab
	h.waitModel("the name dialog", func(m *Model) bool { return m.namePrompt() != nil })
	h.send("Primary")
	h.send(enter)
	h.waitModel("the new tab", func(m *Model) bool { return len(m.current().Tabs) == 2 && m.current().Active == 1 })
	h.send("u") // the URL, typing
	h.waitModel("the URL", func(m *Model) bool { return m.currentPane() == paneRequest && m.contentFocus == actRequestUrl })
	h.typeText(srv.URL + "/ok")
	h.waitModel("the URL typed", func(m *Model) bool { return m.request().url.Value() == srv.URL+"/ok" })
	h.send(f6) // the Composer
	h.waitModel("the Composer", func(m *Model) bool { return m.currentPane() == paneComposer })
	h.send(f6)
	h.waitModel("Query typing", func(m *Model) bool { return m.focusedEditorPane() == "query" && !m.neovimEditor.activation.pending })
	h.paste("query Key { country(code: \"IN\") { name } }")
	h.send(ctrlJ)
	h.waitText(`"country": {`)
	h.waitText("200 · ") // the status bar's response header
	r := srv.waitOperation(t, "Key")
	if r.Path != "/ok" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("request %+v", r)
	}
}

// 25. Mouse plus typing primary journey with no hotkey.
func TestJourney25MouseAndTypingPrimary(t *testing.T) {
	srv := newE2EServer(t)
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.click(40, 2) // the URL field
	h.waitModel("URL focus", func(m *Model) bool { return m.contentFocus == actRequestUrl })
	h.waitModel("URL at its end", func(m *Model) bool { return m.request().url.Position() == len([]rune(m.request().url.Value())) })
	h.send(strings.Repeat("\x7f", len([]rune(h.urlValue())))) // clear it with Backspace: typing, no hotkey
	h.typeText(srv.URL + "/ok")
	h.click(60, 8) // the Query pane
	h.waitModel("Query focus", func(m *Model) bool { return m.focusedEditorPane() == "query" })
	h.paste("query Click { country(code: \"IN\") { name } }")
	sx, sy := h.waitText("Send")
	h.click(sx, sy) // the Send control
	r := srv.waitOperation(t, "Click")
	if r.Path != "/ok" {
		t.Errorf("request went to %q", r.Path)
	}
	h.waitText(`"country": {`)
}

var _ = os.Stat
var _ = filepath.Join

// Select all, then paste: the paste replaces the selection and Neovim ends in
// plain Insert, so the next typed key is text, not swallowed.
func TestJourneyPasteOverSelectAllKeepsInsert(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("old")
	h.send(ctrlA)
	h.paste("new")
	h.waitDocuments("the pasted text", func(r map[string]string) bool {
		return r["query"] == "new"
	})
	var mode string
	h.mustRaw(`return vim.api.nvim_get_mode().mode`, &mode)
	if mode != "i" {
		t.Errorf("mode after pasting over a select-all is %q, want i", mode)
	}
	h.typeText("abc")
	h.waitDocuments("every typed key to land", func(r map[string]string) bool {
		return r["query"] == "newabc"
	})
}

// Lessons that only a real Neovim can show, in one launch: bracket pairing,
// autosave while typing, long lines scrolling instead of wrapping, the ruler
// staying in its pane after a resize, the selection surviving the resize, and
// Vim exit commands that cannot close the editor. Each guards a rule in
// docs/spec.md; neovimTestGates (gates_test.go) lists the tests it stands in for.
func TestNativeEditorInOneLaunch(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	lua := func(code string, out interface{}) {
		h.t.Helper()
		h.mustRaw(code, out)
	}
	h.editQuery("")
	h.paste("")
	// Pairing: the pair is typed, the cursor sits inside, the closer is skipped.
	h.typeText("{")
	h.waitDocuments("the pair", func(r map[string]string) bool {
		return r["query"] == "{}"
	})
	var cursor []int
	lua(`return vim.api.nvim_win_get_cursor(0)`, &cursor)
	if len(cursor) != 2 || cursor[1] != 1 {
		t.Errorf("cursor after { is %v, want inside the pair at column 1", cursor)
	}
	h.typeText("}")
	h.typeText("x")
	// Autosave: the text reaches the file with no blur and no explicit save.
	deadline := time.Now().Add(5 * time.Second)
	for {
		buffer, file := h.queryDocument()
		if buffer == "{}x" && file == "{}x\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("autosave while typing: buffer %q, file %q, want {}x", buffer, file)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A long line scrolls sideways; it never wraps.
	h.typeText(strings.Repeat("abcdefghij", 20))
	var wrap bool
	var leftcol int
	h.waitMode("the view to follow the cursor", func(string) bool {
		h.raw(`return vim.fn.winsaveview().leftcol`, &leftcol)
		return leftcol > 0
	})
	lua(`return vim.wo.wrap`, &wrap)
	if wrap {
		t.Error("the Query window wraps long lines")
	}
	// Select all, then shrink the terminal: the selection and the ruler stay.
	h.send(ctrlA)
	h.waitMode("a selection", func(mode string) bool { return mode == "S" || mode == "s" })
	h.with(func(m *Model) { m.Update(tea.WindowSizeMsg{Width: 80, Height: 24}) })
	var mode string
	lua(`return vim.api.nvim_get_mode().mode`, &mode)
	if mode != "S" && mode != "s" {
		t.Errorf("the selection did not survive the resize: mode %q", mode)
	}
	h.send("z") // replaces the selection and returns to plain Insert
	h.waitDocuments("a replaced selection", func(r map[string]string) bool {
		return r["query"] == "z"
	})
	h.waitScreen("the ruler inside the Query pane", func(s *screen) bool {
		var pane editorPane
		h.with(func(m *Model) { pane, _ = m.editorPane("query") })
		footer := cellsText(s.buf, pane.x, pane.y+pane.height-1, pane.width)
		return strings.Contains(footer, "1,2") && strings.TrimRight(footer, " ") != "" && len([]rune(footer)) <= pane.width*2
	})
	// Vim mode: native exit commands are reported, not executed.
	h.send(f7)
	h.waitModel("Vim mode", func(m *Model) bool { return m.State.VimMode })
	for _, keys := range []string{":q!\r", ":qa!\r", ":wq\r", ":close\r", "ZZ"} {
		h.send("\x1b" + keys)
		time.Sleep(60 * time.Millisecond)
	}
	var windows int
	lua(`return #vim.api.nvim_list_wins()`, &windows)
	if windows < 3 {
		t.Errorf("a native exit command closed an editor window: %d windows", windows)
	}
	h.with(func(m *Model) {
		if m.quitting || m.neovimEditor.closed {
			t.Error("a native exit command ended the app")
		}
	})
	h.send(f7)
	h.waitModel("nonmodal again", func(m *Model) bool { return !m.State.VimMode })
}

// Select all keeps its meaning in Insert: the whole buffer is selected, and the
// next navigation key or typed character leaves the selection the usual way.
// Ctrl+A through Normal mode (the f33da8b mapping) made Right or Esc leave
// Normal-mode state behind: "abc/def" + Ctrl+A, Right, X gave "abc/deXf".
func TestJourneySelectAllThenLeaveSelection(t *testing.T) {
	for _, tc := range []struct{ name, key string }{
		{"right", "\x1b[C"},
		{"escape", "\x1b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startJourney(t, nil, 100, 30)
			h.waitText("Query 1")
			h.editQuery("abc\rdef")
			h.waitDocuments("two lines", func(r map[string]string) bool {
				return r["query"] == "abc\ndef"
			})
			h.send(ctrlA)
			h.send(tc.key)
			h.typeText("X")
			h.waitDocuments("X after the end of the text", func(r map[string]string) bool {
				return r["query"] == "abc\ndefX"
			})
		})
	}
}

// M1: a completion request that is still pending when the pane loses focus
// must not open a popup afterwards, and the file is saved as typed. The
// reply is held inside Neovim by a Lua hook on the language client's transport,
// so the request stays pending exactly as a slow server leaves it; the held
// reply is delivered right after the blur. No process is stopped. Removing the cancellation from
// veloql_blur makes the late reply open a popup, which this records.
func TestJourneyBlurCancelsPendingCompletion(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("")
	h.paste("query{country(code:\"IN\"){na}}")
	h.send("\x1b[D\x1b[D") // the caret sits after "na"
	h.waitDocuments("the pasted query", func(r map[string]string) bool {
		return r["query"] == "query{country(code:\"IN\"){na}}"
	})
	// The language client takes seconds to initialize on a cold machine; wait for
	// it, then ask until it answers.
	h.waitLanguageService()
	for shown, deadline := false, time.Now().Add(30*time.Second); !shown; time.Sleep(200 * time.Millisecond) {
		h.send(ctrlE)
		time.Sleep(100 * time.Millisecond)
		h.raw(`return vim.fn.pumvisible()==1`, &shown)
		if !shown && time.Now().After(deadline) {
			t.Fatal("the language service never offered a completion\n" + h.dump())
		}
	}
	h.send("\x1b") // dismiss the popup
	// Hold the reply inside Neovim: the client's transport hands a completion
	// reply to a queue instead of to the client until the test releases it. No
	// operating-system process is stopped, so a test timeout cannot orphan one.
	h.holdCompletions()
	var pending bool
	// Record every non-empty candidate list the completion engine shows.
	h.mustRaw(`
			_G.veloql_test_popups = 0
			local complete = vim.fn.complete
			vim.fn.complete = function(col, items)
				if type(items) == 'table' and #items > 0 then _G.veloql_test_popups = _G.veloql_test_popups + 1 end
				return complete(col, items)
			end`, nil)
	for deadline := time.Now().Add(5 * time.Second); !pending; time.Sleep(20 * time.Millisecond) {
		h.send(ctrlE) // explicit completion: the held reply never arrives
		time.Sleep(50 * time.Millisecond)
		h.raw(`
			for _, c in ipairs(vim.lsp.get_clients({ name = 'veloql-graphql' })) do
				for _, r in pairs(c.requests) do
					if r.method == 'textDocument/completion' and r.type == 'pending' then return true end
				end
			end
			return false`, &pending)
		if time.Now().After(deadline) {
			t.Fatal("no completion request is pending")
		}
	}
	// Blur exactly as the host does, then let the reply through.
	h.mustRaw(`_G.veloql_blur(...)`, nil, h.queryPath())
	h.releaseCompletions()
	time.Sleep(500 * time.Millisecond) // the reply has long arrived and been dropped
	// Leaving saves and never formats.
	if buffer, file := h.queryDocument(); buffer != "query{country(code:\"IN\"){na}}" || file != buffer+"\n" {
		t.Fatalf("after the blur: buffer %q, file %q, want the text as typed", buffer, file)
	}
	var shown int
	var open bool
	h.mustRaw(`return _G.veloql_test_popups`, &shown)
	h.mustRaw(`return vim.fn.pumvisible()==1`, &open)
	if shown != 0 || open {
		t.Errorf("the reply to a completion cancelled by the blur opened a popup (shown %d times, open now %v)", shown, open)
	}
}

// M2: a blur remembered for a buffer ends when the user comes back, by any
// route. Left set, a later explicit completion (Ctrl+Space types no character)
// could have its popup closed by a formatter result.
func TestJourneyRefocusClearsTheBlur(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("query{country(code:\"IN\"){name}}")
	path := h.queryPath()
	blurred := func(string) bool {
		var b bool
		h.raw(`return _G.veloql_blurred(...)`, &b, path)
		return b
	}
	for _, tc := range []struct {
		name        string
		leave, back string
	}{
		{"terminal focus", "\x1b[O", "\x1b[I"},
		{"help", f1, "\x1b"},
	} {
		h.send(tc.leave)
		h.waitMode(tc.name+": the blur is remembered", blurred)
		h.send(tc.back)
		h.waitMode(tc.name+": the blur is forgotten on return", func(mode string) bool { return !blurred(mode) })
	}
}

// M2: when the user's own completion list stays open, the formatter gives up
// after its wait, says so, and leaves the list and the buffer as they were.
func TestJourneyFormatWaitGivingUpIsVisible(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("")
	h.paste("query{country(code:\"IN\"){name}}")
	h.waitDocuments("the pasted query", func(r map[string]string) bool {
		return r["query"] == "query{country(code:\"IN\"){name}}"
	})
	var popup bool
	// A short wait keeps the journey fast; the product waits two seconds.
	h.mustRaw(`_G.veloql_format_wait_attempts=3;pcall(vim.fn.complete,vim.fn.col('.'),{'Mine'});_G.veloql_format(...);return vim.fn.pumvisible()==1`, &popup, h.queryPath())
	if !popup {
		t.Fatal("the fixture did not open a popup")
	}
	h.waitModel("a status message about the skipped format", func(m *Model) bool {
		return strings.Contains(m.status, "completion list")
	})
	var open bool
	h.mustRaw(`return vim.fn.pumvisible()==1`, &open)
	if !open {
		t.Error("the user's popup was closed")
	}
	buffer, _ := h.queryDocument()
	if buffer != "query{country(code:\"IN\"){name}}" {
		t.Errorf("the buffer changed under the popup: %q", buffer)
	}
}

// F7, gg0ix, Esc, F7 in one terminal write sometimes left Neovim waiting for
// the rest of a command while the host sat in a synchronous request that only
// that command's next key could release. The journey sends that burst
// repeatedly, with a wheel over Query between the two g keys: the wheel is a
// synchronous host request (veloql_scroll) that Neovim cannot run until the
// second g arrives. Measured on this journey without the wheel, the host made
// no synchronous request during bursts 2 to 8, and the earlier version's hang
// came from its own probe, an ExecLua on the program goroutine between keys.
// This journey reads Neovim only through the raw connection (nvim_get_mode is
// a fast call: it answers even while Neovim waits for input), never through
// the host's guarded requests, so the guard cannot settle what it checks.
//
// Bubble Tea decodes an ESC and F7 that arrive together as one alt+f7 (the
// usual terminal encoding of Alt+F7): that is not the Vim toggle, and Neovim
// takes the unmapped <A-F7> as <Esc><F7>. The earlier version sent Esc on its
// own after each burst, which merged with the next burst's F7 the same way
// when it came within Ultraviolet's 50 ms escape timeout. Each burst after the
// first now carries that Esc itself, so the decoding does not depend on
// timing: the first burst toggles Vim mode on, and every burst inserts an x at
// the start of the document and ends in Normal mode, in Vim mode on both sides.
//
// After each burst Neovim must not be waiting for input, the host must still
// answer, host and Neovim must agree on Vim mode once every deferred request
// has run, and the document must hold exactly what was typed.
func TestJourneyVimToggleBurstKeepsEditorAnswering(t *testing.T) {
	h := startJourney(t, nil, 100, 30)
	h.waitText("Query 1")
	h.editQuery("")
	raw := e2eShared.c
	var path string
	var wheelX, wheelY int
	h.with(func(m *Model) {
		path = m.request().queryPath
		pane, _ := m.editorPane("query")
		wheelX, wheelY = pane.x+pane.width/2, pane.y+pane.height/2
	})
	rawMode := func() *nvim.Mode {
		answer := make(chan *nvim.Mode, 1)
		go func() {
			mode, err := raw.Mode()
			if err != nil {
				mode = nil
			}
			answer <- mode
		}()
		select {
		case mode := <-answer:
			return mode
		case <-time.After(2 * time.Second):
			return nil
		}
	}
	// hostAnswers runs fn on the program goroutine, or reports that the host is
	// stuck. A stuck host is released with Escape so the run can end; that
	// Escape is the test's, sent after the failure is decided.
	hostAnswers := func(fn func(*Model)) bool {
		done := make(chan struct{})
		go h.prog.Send(e2eInspect{fn: fn, done: done})
		select {
		case <-done:
			return true
		case <-time.After(5 * time.Second):
			raw.Input("<Esc>")
			return false
		}
	}
	// settled waits until Neovim is not waiting for input, the host answers
	// with no deferred request pending, both sides are in the wanted mode,
	// Neovim is in Normal and the document holds want. The host may still be
	// reading the burst when the text already matches (the trailing Escape
	// comes after x), so Normal is waited for, not read once.
	settled := func(step string, vim bool, want string) {
		t.Helper()
		var mode *nvim.Mode
		var hostVim, pending, nonmodal bool
		var text string
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if !hostAnswers(func(m *Model) {
				hostVim, pending = m.State.VimMode, editorRequestsPending(m.neovimEditor.client)
			}) {
				t.Fatalf("%s: the host stopped answering (Neovim mode %+v)", step, rawMode())
			}
			mode = rawMode()
			// Only a Neovim that is not waiting for input can run a request.
			if mode != nil && !mode.Blocking {
				if err := raw.ExecLua(`local b=vim.fn.bufnr(...);return {vim.g.veloql_nonmodal==true,table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')}`, &[]interface{}{&nonmodal, &text}, path); err != nil {
					t.Fatal(err)
				}
				if text == want && !pending && hostVim == vim && nonmodal == !vim && mode.Mode == "n" {
					return
				}
			}
			if time.Now().After(deadline) {
				if mode == nil || mode.Blocking {
					raw.Input("<Esc>")
				}
				t.Fatalf("%s: Neovim mode %+v, want Normal; Query holds %q, want %q; host Vim mode %t with requests pending %t; Neovim nonmodal %t; want Vim mode %t on both sides",
					step, mode, text, want, hostVim, pending, nonmodal, vim)
			}
		}
	}
	for burst := 1; burst <= 8; burst++ {
		keys := f7 + "g" + sgr(wheelDown, wheelX, wheelY, true) + "g0ix" + "\x1b" + f7
		if burst > 1 {
			keys = "\x1b" + keys
		}
		h.send(keys)
		step := fmt.Sprintf("burst %d", burst)
		settled(step, true, strings.Repeat("x", burst))
	}
}
