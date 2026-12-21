package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The Response viewer colors a pretty-printed body from its per-line token
// cache with the same final colors Neovim's own JSON syntax gives each byte,
// without loading that syntax into the Response buffer.
func TestResponseViewerColorsTokensLikeNeovimJSON(t *testing.T) {
	m := editorUsabilityFixture(t)
	runtime := stockRuntime(t)
	var documents [][]string
	for _, value := range []any{
		map[string]any{"text": "hello\nworld", "number": -1.25e3, "array": []any{true, false, nil, 42}},
		map[string]any{"": "", "quoted\"key": "a\"b\\c", "unicode": "界 → café", "nested": []any{map[string]any{"x": json.Number("9007199254740993")}}},
		[]any{strings.Repeat("x", 1000), strings.Repeat("quoted\"\\", 100), "", nil, false},
		map[string]any{"colon:key": "ends with \\", "quote:key": "\"", "brackets": ":[]{}\\\"", "literals": "true false null 1e30"},
		map[string]any{"escapes": "\u00e9\t\r/\b\f", "empty": map[string]any{}, "list": []any{}},
		[]any{json.RawMessage(`"\ud83d\ude00"`), json.RawMessage(`1.50`), json.RawMessage(`-0`), json.RawMessage(`2E+10`)},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var pretty bytes.Buffer
		if err = json.Indent(&pretty, data, "", "  "); err != nil {
			t.Fatal(err)
		}
		documents = append(documents, strings.Split(pretty.String(), "\n"))
	}
	var mismatch struct {
		Document, Row, Col int
		Stock, Viewer      string
	}
	editorLua(t, m, `
 local runtime,documents=...
 local stock=vim.api.nvim_create_buf(false,true)
 local warnings=vim.g.vim_json_warnings
 vim.g.vim_json_warnings=0
 vim.api.nvim_buf_call(stock,function() vim.cmd('source '..vim.fn.fnameescape(runtime..'/syntax/json.vim')) end)
 vim.g.vim_json_warnings=warnings
 local function attrs(name)
  if name=='' then return {} end
  return vim.api.nvim_get_hl(0,{name=name,link=false})
 end
 local result={Document=0,Row=0,Col=0,Stock='',Viewer=''}
 for d,lines in ipairs(documents) do
  vim.api.nvim_buf_set_lines(stock,0,-1,false,lines)
  vim.api.nvim_buf_call(stock,function()
   for row,line in ipairs(lines) do
    local viewer={}
    local t=_G.veloql_json_line_tokens(line)
    for k=1,#t,3 do for c=t[k]+1,t[k+1] do if not viewer[c] or t[k+2]=='Special' then viewer[c]=t[k+2] end end end
    for col=1,#line do
     local name=vim.fn.synIDattr(vim.fn.synIDtrans(vim.fn.synID(row,col,1)),'name')
     if not vim.deep_equal(attrs(name),attrs(viewer[col] or '')) then
      result={Document=d,Row=row,Col=col,Stock=name,Viewer=viewer[col] or ''}
      return
     end
    end
   end
  end)
  if result.Document>0 then break end
 end
 vim.api.nvim_buf_delete(stock,{force=true})
 return result`, &mismatch, runtime, documents)
	if mismatch.Document != 0 {
		t.Fatalf("document %d line %d byte %d: Neovim's JSON syntax gives %q, the viewer %q", mismatch.Document, mismatch.Row, mismatch.Col, mismatch.Stock, mismatch.Viewer)
	}
	// Where Neovim's syntax leaves a token uncolored (part of a very long line,
	// a document that is one scalar), the viewer still colors it.
	key, value := strings.Repeat("key", 400), strings.Repeat("value", 400)
	for line, want := range map[string][]any{
		`  "` + key + `": "` + value + `"`: {3, 3 + len(key), "Label", 7 + len(key), 7 + len(key) + len(value), "String"},
		`42`:                               {0, 2, "Number"},
		`"root"`:                           {1, 5, "String"},
		`true`:                             {0, 4, "Boolean"},
	} {
		var got []any
		editorLua(t, m, `return _G.veloql_json_line_tokens(...)`, &got, line)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("tokens of %.20q: %v, want %v", line, got, want)
		}
	}
}

// The Response buffer is the stored file loaded with no undo, swap file,
// filetype or syntax, and its visible lines are colored from the token cache
// in the drawn grid. The HTTP view is the same buffer below its status and
// header lines, drawn uncolored; a body that is not JSON says so.
func TestResponseViewerDrawsOneBufferInBothViews(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	r.responseGeneration++
	r.responsePending = true
	finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", `{"name":"x","n":1}`))
	r.responseView = 0
	m.syncEditorPanes()
	p := m.neovimEditor
	grid := func() (editorGridFrame, bool) {
		for _, g := range p.snapshotFrame().grids {
			if g.win == p.windows["response"] && g.cells != nil {
				return g, true
			}
		}
		return editorGridFrame{}, false
	}
	// waitRows waits until the response grid's first rows read want.
	waitRows := func(want ...string) editorGridFrame {
		t.Helper()
		var g editorGridFrame
		editorWait(t, m, func() bool {
			var ok bool
			if g, ok = grid(); !ok || g.height < len(want) {
				return false
			}
			for y, line := range want {
				if strings.TrimSpace(rowText(g, y)) != line {
					return false
				}
			}
			return true
		})
		return g
	}
	var colors struct{ Label, String, Normal int }
	var buffer struct {
		Swap, Filetype, Syntax string
		Undo                   int
		Modifiable             bool
	}
	editorLua(t, m, `local function fg(n) return vim.api.nvim_get_hl(0,{name=n,link=false}).fg end
 return {Label=fg('Label'),String=fg('String'),Normal=fg('Normal')}`, &colors)
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...)
 return {Swap=vim.fn.swapname(b),Filetype=vim.bo[b].filetype,Syntax=vim.bo[b].syntax,Undo=vim.bo[b].undolevels,Modifiable=vim.bo[b].modifiable}`, &buffer, p.windows["response"])
	if buffer.Swap != "" || buffer.Filetype != "" || buffer.Syntax != "" || buffer.Undo != -1 || buffer.Modifiable {
		t.Fatalf("Response buffer is not a bare read-only load: %+v", buffer)
	}
	fg := func(g editorGridFrame, y int, text string) int {
		t.Helper()
		row := rowText(g, y)
		x := strings.Index(row, text)
		if x < 0 {
			t.Fatalf("row %d %q has no %q", y, row, text)
		}
		c := g.cells.CellAt(x, y)
		if c == nil || c.Style.Fg == nil {
			return colors.Normal
		}
		r, gr, b, _ := c.Style.Fg.RGBA()
		return int(r>>8)<<16 | int(gr>>8)<<8 | int(b>>8)
	}
	g := waitRows("1 {", `2   "name": "x",`)
	if fg(g, 1, "name") != colors.Label || fg(g, 1, `x"`) != colors.String || fg(g, 1, `"name`) != colors.Normal {
		t.Fatalf("JSON view colors: key %06x, value %06x, quote %06x; want %06x, %06x, %06x",
			fg(g, 1, "name"), fg(g, 1, `x"`), fg(g, 1, `"name`), colors.Label, colors.String, colors.Normal)
	}
	r.responseView = 1
	m.syncEditorPanes()
	g = waitRows("HTTP/1.1 200 OK", "", "1 {", `2   "name": "x",`)
	if fg(g, 3, "name") != colors.Normal {
		t.Fatal("the HTTP view colors its body")
	}
	r.responseGeneration++
	r.responsePending = true
	finishEditorResponse(t, m, stagedEditorResponse(t, r, "502 Bad Gateway", "<html>down</html>"))
	r.responseView = 0
	m.syncEditorPanes()
	waitRows("Not JSON; shown as received.", "1 <html>down</html>")
}
