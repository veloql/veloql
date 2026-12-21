package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	ed "github.com/veloql/veloql/internal/editor"
)

// stockRuntime is the full runtime of the provisioned Neovim, whose syntax
// files VeloQL no longer loads: they are the reference the tokenizer matches.
func stockRuntime(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("VELOQL_NVIM")
	if binary == "" {
		matches, _ := filepath.Glob("../../.cache/neovim/nvim-*/bin/nvim")
		if len(matches) == 0 {
			t.Skip("provision Neovim with make setup-editor")
		}
		binary = matches[0]
	}
	dir := ed.SourceRuntime(binary)
	if abs, err := filepath.Abs(dir); err == nil && dir != "" {
		dir = abs
	}
	if dir == "" {
		t.Skip("no runtime beside " + binary)
	}
	return dir
}

// stockColorsLua colors documents with Neovim's own syntax file for a
// language, sourced from the full runtime into a scratch buffer, and with the
// profile's tokenizer, and returns the first byte whose final highlight
// attributes differ. jsonc runs the stock syntax without its trailing-comma
// error, which VeloQL's JSONC accepts.
const stockColorsLua = `
local runtime,language,documents=...
local tokens=require('veloql.highlight')
local stock=vim.api.nvim_create_buf(false,true)
local function attrs(name)
 if name=='' then return {} end
 return vim.api.nvim_get_hl(0,{name=name,link=false})
end
local result={Document=0,Row=0,Col=0,Stock='',Tokens='',Line=''}
for d,document in ipairs(documents) do
 local lines=vim.split(document,'\n',{plain=true})
 vim.api.nvim_buf_set_lines(stock,0,-1,false,lines)
 vim.api.nvim_buf_call(stock,function()
  vim.cmd('syntax clear');vim.b.current_syntax=nil
  vim.bo.iskeyword=language=='graphql' and '@,48-57,_,192-255,$,@-@' or '@,48-57,_,192-255'
  local rtp=vim.o.runtimepath
  vim.o.runtimepath=runtime
  vim.cmd('source '..vim.fn.fnameescape(runtime..'/syntax/'..language..'.vim'))
  vim.o.runtimepath=rtp
  if language=='jsonc' then vim.cmd('silent! syntax clear jsonTrailingCommaError') end
  vim.cmd('syntax sync fromstart')
  local states=tokens.document(language,lines)
  for row,line in ipairs(lines) do
   local mine={}
   local t=states[row]
   for k=1,#t,4 do if t[k+2] then for c=t[k]+1,t[k+1] do mine[c]=t[k+2] end end end
   for col=1,#line do
    local name=vim.fn.synIDattr(vim.fn.synIDtrans(vim.fn.synID(row,col,1)),'name')
    if not vim.deep_equal(attrs(name),attrs(mine[col] or '')) then
     result={Document=d,Row=row,Col=col,Stock=name,Tokens=mine[col] or '',Line=line}
     return
    end
   end
  end
 end)
 if result.Document>0 then break end
end
vim.api.nvim_buf_delete(stock,{force=true})
return result`

// The editable documents are colored by the profile's Lua tokenizer from a
// decoration provider, with the final colors Neovim's own GraphQL,
// JSON and JSONC syntax gave each byte, including JSON's error warnings.
func TestEditorTokensMatchStockSyntax(t *testing.T) {
	m := editorUsabilityFixture(t)
	runtime := stockRuntime(t)
	sdl, err := os.ReadFile("testdata/schema/tokens.graphql")
	if err != nil {
		t.Fatal(err)
	}
	json := []string{
		`{"key":"value","number":-1.25e3,"array":[true,false,null,42]}`,
		`{"":"","quoted\"key":"a\"b\\c","unicode":"界 → café"}`,
		"{\n \"long\": \"" + strings.Repeat("x", 160) + "\"\n}",
		`{"key":"value",}`, `{"number":01}`, `{"key":'invalid'}`, `{missing:"quote"}`,
		`{"fraction": .1, "number": 01.2}`, `{"a":"v" "b":1}`, `{"a":25 "b":1}`,
		`{"a":[] "b":1}`, `{"a":{} "b":1}`, `[{} {}]`, `{"a":true "b":false "c":1}`,
		"{\n \"a\": 1,\n \"b\": [\n  1,\n  2\n ],\n \"c\": {\"d\": null}\n}",
		"{\n \"a\": \"x\",\n}", "{\n \"a\": \"x\"\n \"b\": 2\n}", `{"semi":1;}`, `{"triple":"""}`,
		`{"escapes":"\n\té\\\/","bad":"\q"}`, `{"a":true,"b":false,"c":null,"d":-0,"e":2E+10}`,
		"{\n // line comment\n \"key\": \"value\" // comment after value\n}",
		"{\n \"key\": \"value\" /* block\n comment */\n}",
		"{\n /* before */ \"quoted\": \"/* text */ // text \\\"\",\n // trailing comma accepted in JSONC\n}",
		"{\n \"Authorization\": \"Bearer {{token}}\",\n \"X-Limit\": \"{{limit}}\"\n}",
		`{}`, ``, `{"unterminated`, `{"a":1}}`, `{"TODO":"// FIXME"}`,
		"[\n {}\n {}\n]", "{\n \"a\": {}\n\n \"b\": 1\n}", "{\n \"a\": true\n \"b\": 25\n \"c\": [1]\n \"d\": 2\n}",
		"{\n \"a\": 1 ,\n\n ]", "{ \"a\"\n : 1, \"b\": \"x\"\n , \"c\": 1e5 }", "{\"a\": \"x\" // c\n // d\n}",
		"{\"a\": \"x\" /* c */ }", "\t{\"tab\":\t\"x\"\t}\r", `{"x":"a\u00e9b\u12"}`, `{"n":-01.5,"m":0.5e,"k":-}`,
		`{"a":"","b":1}`, `["", "", ""]`, `{"":"" "b":1}`, `{"a":"""":1}`, `{"a":""}`, "{\"a\": \"\"\n \"b\": \"\"\n}",
	}
	graphql := []string{
		string(sdl),
		"query Big($id: ID!, $limit: Int = 10) {\n  user(id: $id) { ...F @include(if: true) friends(first: $limit) { id name } }\n  type: users(filter: {role: ADMIN, active: false, name: null}) { __typename }\n}\nfragment F on User { id }",
		"mutation Rename { rename(id: \"002\", name: \"Zed \\\"q\\\" \\\\\") { name } }",
		"# comment {\nquery { a(s: \"# not a comment\", n: -1.5e3) b(list: [1, 2, $x]) }",
		"\"\"\"\nBlock description with \"quotes\" and { braces }\n\\\"\"\" still inside\n\"\"\"\ntype Query { a: String }",
		"directive @auth(requires: Role = ADMIN) repeatable on FIELD_DEFINITION | OBJECT\nextend type Query { b: [String!]! @deprecated(reason: \"no\") }",
		"schema { query: Query mutation: Mutation }\nunion U = A | B\nenum Role { ADMIN VIEWER }\ninput I { a: Int = 1 }\ninterface N implements M & O { id: ID! }",
		"subscription OnEvent { event { ... on Click { x } } }\nscalar Date\nquery { _private _Upper u_nder field2 10abc }",
		"{ a(s: \"unterminated\n  b }", "query { a @x(y: [@z]) }", "}", "{ query type fragment }", "",
	}
	for _, c := range []struct {
		language  string
		documents []string
	}{{"graphql", graphql}, {"json", json}, {"jsonc", json}} {
		t.Run(c.language, func(t *testing.T) {
			var mismatch struct {
				Document, Row, Col  int
				Stock, Tokens, Line string
			}
			editorLua(t, m, stockColorsLua, &mismatch, runtime, c.language, c.documents)
			if mismatch.Document != 0 {
				t.Fatalf("document %d line %d byte %d (%q): stock %s gives %q, the tokenizer %q",
					mismatch.Document, mismatch.Row, mismatch.Col, mismatch.Line, c.language, mismatch.Stock, mismatch.Tokens)
			}
		})
	}
}

// The tokenizer's colors reach the screen: the decoration provider paints the
// editable panes' drawn cells, the JSON error warning included.
// Regex syntax is off, and starting without its files left no missing-file
// error (E484).
func TestEditorPanesDrawTokenColors(t *testing.T) {
	m := editorUsabilityFixture(t)
	p := m.neovimEditor
	var startup struct {
		SyntaxOn bool
		Errmsg   string
	}
	editorLua(t, m, `return {SyntaxOn=vim.g.syntax_on~=nil,Errmsg=vim.v.errmsg}`, &startup)
	if startup.SyntaxOn || strings.Contains(startup.Errmsg, "E484") {
		t.Fatalf("regex syntax on %v, startup error %q", startup.SyntaxOn, startup.Errmsg)
	}
	type rgb struct{ Fg, Bg int }
	var colors map[string]rgb
	editorLua(t, m, `local r={}
 for _,n in ipairs({'Normal','Structure','Identifier','String','Label','Error'}) do
  local h=vim.api.nvim_get_hl(0,{name=n,link=false});r[n]={Fg=h.fg or -1,Bg=h.bg or -1}
 end
 return r`, &colors)
	cell := func(g editorGridFrame, y int, text string) rgb {
		t.Helper()
		x := strings.Index(rowText(g, y), text)
		if x < 0 {
			t.Fatalf("row %d %q has no %q", y, rowText(g, y), text)
		}
		c := g.cells.CellAt(x, y)
		out := rgb{colors["Normal"].Fg, colors["Normal"].Bg}
		if c != nil && c.Style.Fg != nil {
			r, gr, b, _ := c.Style.Fg.RGBA()
			out.Fg = int(r>>8)<<16 | int(gr>>8)<<8 | int(b>>8)
		}
		if c != nil && c.Style.Bg != nil {
			r, gr, b, _ := c.Style.Bg.RGBA()
			out.Bg = int(r>>8)<<16 | int(gr>>8)<<8 | int(b>>8)
		}
		return out
	}
	want := func(group string) rgb {
		w := colors[group]
		if w.Fg < 0 {
			w.Fg = colors["Normal"].Fg
		}
		if w.Bg < 0 {
			w.Bg = colors["Normal"].Bg
		}
		return w
	}
	for _, c := range []struct {
		pane, line string
		cells      map[string]string
	}{
		{"query", `query Q { a(s: "x") }`, map[string]string{"query": "Structure", "Q {": "Identifier", `"x"`: "String"}},
		{"variables", `{"key":"v",}`, map[string]string{"key": "Label", `v"`: "String", ",}": "Error"}},
	} {
		editorLua(t, m, `local w,line=...;vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(w),0,-1,false,{line})`, nil, p.windows[c.pane], c.line)
		var g editorGridFrame
		editorWait(t, m, func() bool {
			for _, frame := range p.snapshotFrame().grids {
				if frame.win == p.windows[c.pane] && frame.cells != nil && frame.height > 0 && strings.Contains(rowText(frame, 0), c.line) {
					g = frame
					return true
				}
			}
			return false
		})
		for text, group := range c.cells {
			if got := cell(g, 0, text); got != want(group) {
				t.Errorf("%s %q drawn %06x on %06x, want %s %06x on %06x", c.pane, text, got.Fg, got.Bg, group, want(group).Fg, want(group).Bg)
			}
		}
	}
}
