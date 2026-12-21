package tui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestEnvironmentEditorSharesNativeSemantics(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.contentFocus = actEditorQuery
	query := m.request().queryPath
	var before string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &before, query)
	m.contentFocus = actRequestQuery // E is a pane key
	handled, command := m.routeKey(tea.KeyPressMsg{Code: 'e', ShiftedCode: 'E', Text: "E", Mod: tea.ModShift})
	if !handled || command == nil {
		t.Fatal("E did not schedule environments")
	}
	m.updateEnvironmentFreshness(command())
	if m.environmentEditorOpen() == nil || m.focusedEditorPane() != "environments" {
		t.Fatal("E did not open editor")
	}
	var ft string
	editorLua(t, m, `return vim.bo.filetype`, &ft)
	if ft != "jsonc" {
		t.Fatalf("filetype %q", ft)
	}
	document := "{\n // retain this comment\n \"test\": {\"limit\": 25, \"cursor\": null,},\n}"
	editorLua(t, m, `vim.api.nvim_buf_set_lines(0,0,-1,false,vim.split(...,'\n',{plain=true}));_G.veloql_save_buffer(vim.api.nvim_get_current_buf())`, nil, document)
	m.validateEnvironmentEditor()
	if m.environmentEditorOpen().error != "" {
		t.Fatal(m.environmentEditorOpen().error)
	}
	content, _ := m.layout()
	if !strings.Contains(ansi.Strip(content), "Environments · environments.jsonc") {
		t.Fatal("missing modal heading")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF9})
	if m.bindingsDialog() == nil {
		t.Fatal("F9 recovery route unavailable in environment editor")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.bindingsDialog() != nil || m.environmentEditorOpen() == nil {
		t.Fatal("keybindings dialog did not return to environment editor")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF7})
	if !m.State.VimMode {
		t.Fatal("shared Vim toggle not available")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
	if m.environmentEditorOpen() != nil || m.contentFocus != actRequestQuery {
		t.Fatal("F6 did not restore the focus E opened from")
	}
	data, err := os.ReadFile(m.environmentsPath())
	if err != nil || !strings.Contains(string(data), "// retain this comment") {
		t.Fatalf("comments lost: %s %v", data, err)
	}
	var after string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &after, query)
	if before != after {
		t.Fatal("environment editing changed query")
	}
	m.openEnvironmentEditor()
	editorLua(t, m, `vim.api.nvim_buf_set_lines(0,0,-1,false,{'{ invalid'});_G.veloql_save_buffer(vim.api.nvim_get_current_buf())`, nil)
	m.validateEnvironmentEditor()
	if m.environmentEditorOpen().error == "" {
		t.Fatal("invalid environment not diagnosed")
	}
	m.closeEnvironmentEditor()
	if m.environmentEditorOpen() != nil {
		t.Fatal("invalid edits trapped user in modal")
	}
	m.current().Environment = "test"
	refreshEnvironmentCache(t, m)
	if _, err := m.environmentValues(); err == nil {
		t.Fatal("invalid environment silently accepted")
	}
	if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{"limit":26}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.openEnvironmentEditor()
	var text string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')`, &text)
	if !strings.Contains(text, "26") || m.environmentEditorOpen().error != "" {
		t.Fatal("external edit was not reloaded", text, m.environmentEditorOpen().error)
	}
	var errors int
	editorLua(t, m, `return #vim.diagnostic.get(0,{namespace=vim.api.nvim_create_namespace('veloql-environments')})`, &errors)
	if errors != 0 {
		t.Fatal("stale diagnostics survived external correction")
	}
	m.closeEnvironmentEditor()

}
func TestWorkspaceEnvironmentPickerMouseKeyboardAndScroll(t *testing.T) {
	m := hostFixture(t)
	m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: "Other", Tabs: []Tab{{Name: "One"}}})
	var entries []string
	for i := 0; i < 40; i++ {
		entries = append(entries, fmt.Sprintf(`"env-%02d":{"n":%d}`, i, i))
	}
	if err := os.WriteFile(m.environmentsPath(), []byte("{"+strings.Join(entries, ",")+"}"), 0600); err != nil {
		t.Fatal(err)
	}
	// The request bar's environment chip picks the active workspace's
	// environment.
	m.State.Active = 1
	_, hits := m.layoutFor(true)
	var target *hit
	for i := range hits {
		if hits[i].action == actRequestEnvironment {
			target = &hits[i]
			break
		}
	}
	if target == nil {
		t.Fatal("missing environment chip target")
	}
	refreshEnvironmentCache(t, m)
	_, command := m.Update(tea.MouseClickMsg{X: target.x, Y: target.y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: target.x, Y: target.y + 1, Button: tea.MouseLeft})
	if command == nil {
		t.Fatal("missing picker freshness action")
	}
	m.updateEnvironmentFreshness(command())
	if m.environmentPickerOpen() == nil || m.State.Active != 1 {
		t.Fatal("dropdown changed the active workspace")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.State.Workspaces[1].Environment != "env-00" || m.State.Workspaces[0].Environment == "env-00" || m.State.Active != 1 {
		t.Fatal("wrong environment ownership")
	}
	refreshEnvironmentCache(t, m)
	m.openEnvironmentPicker(0)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if m.environmentPickerOpen().selected != 41 {
		t.Fatal("edit action unreachable")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	selected := m.environmentPickerOpen().selected
	_, hits = m.layoutFor(true)
	var option hit
	for _, h := range hits {
		if h.action == actEnvironmentOption {
			option = h
			break
		}
	}
	m.Update(tea.MouseWheelMsg{X: option.x, Y: option.y, Button: tea.MouseWheelDown})
	if m.environmentPickerOpen().offset != 1 || m.environmentPickerOpen().selected != selected {
		t.Fatal("wheel changed selection")
	}
	m.layout()
	if m.environmentPickerOpen().offset != 1 {
		t.Fatal("render snapped scrolling")
	}
	m.Update(tea.MouseWheelMsg{X: option.x, Y: option.y, Button: tea.MouseWheelUp})
	if m.environmentPickerOpen().offset != 0 {
		t.Fatal("reverse was not immediate")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.environmentPickerOpen() != nil {
		t.Fatal("escape did not close picker")
	}
}
func TestEnvironmentSendUsesLiveTypedValuesAndPreview(t *testing.T) {
	m := editorUsabilityFixture(t)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("wrong header", r.Header)
		}
		var body struct {
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Variables["limit"] != float64(25) || body.Variables["id"] != "00123" || body.Variables["cursor"] != nil {
			t.Error(body.Variables)
		}
		fmt.Fprint(w, `{"data":{"ok":true}}`)
	}))
	defer server.Close()
	data := fmt.Sprintf(`{"test":{"endpoint":%q,"token":"test-token","limit":25,"id":"00123","cursor":null}}`, server.URL)
	if err := os.WriteFile(m.environmentsPath(), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "test"
	refreshEnvironmentCache(t, m)
	m.request().url.SetValue("{{endpoint}}")
	dir := filepath.Dir(m.request().queryPath)
	editorLua(t, m, `for path,text in pairs(...) do local b=vim.fn.bufadd(path);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{text}) end`, nil, map[string]string{m.request().queryPath: "query { ok }", filepath.Join(dir, "variables.json"): `{"limit":"{{limit}}","id":"{{id}}","cursor":"{{cursor}}"}`, filepath.Join(dir, "headers.json"): `{"Authorization":"Bearer {{token}}"}`})
	cmd := m.sendEditorRequest()
	if cmd == nil {
		t.Fatal(m.status)
	}
	result := cmd().(editorHTTPResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	finishEditorResponse(t, m, result)
	m.openRequestPreview()
	if m.environmentEditorOpen() == nil || !m.environmentEditorOpen().preview {
		t.Fatal(m.status)
	}
	var preview string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')`, &preview)
	// The Resolved request sheet: resolved values, the default headers.
	rows := map[string]string{}
	for _, line := range strings.Split(preview, "\n") {
		if name, value, ok := strings.Cut(line, "   "); ok {
			rows[name] = strings.TrimSpace(value)
		}
	}
	if !strings.Contains(preview, `"limit": 25`) || rows["POST"] != server.URL || rows["Accept"] == "" || rows["Content-Type"] != "application/json" {
		t.Fatal(preview)
	}
	var modifiable bool
	editorLua(t, m, `return vim.bo.modifiable`, &modifiable)
	if modifiable {
		t.Fatal("preview is mutable")
	}
	m.closeEnvironmentEditor()
	m.request().url.SetValue("{{missing}}")
	if pending := m.sendEditorRequest(); pending == nil || pending().(editorHTTPResult).err == nil || calls != 1 {
		t.Fatal("missing key allowed network call")
	}
}

func TestEnvironmentCompletionShowsTypeAndAcceptsReference(t *testing.T) {
	m := editorUsabilityFixture(t)

	if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{"limit":25,"id":"00123"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "test"
	refreshEnvironmentCache(t, m)
	m.syncEnvironmentContext()
	m.focusEditorPane("variables")
	editorLua(t, m, `_G.veloql_set_vim_mode(true)`, nil)
	editorWait(t, m, func() bool {
		var mode string
		editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
		return mode == "n"
	})
	editorLua(t, m, `local w=...;vim.api.nvim_set_current_win(w);vim.api.nvim_buf_set_lines(0,0,-1,false,{'{"limit":""}'});vim.api.nvim_win_set_cursor(w,{1,10})`, nil, m.neovimEditor.windows["variables"])
	if _, err := m.neovimEditor.client.Input("i{{li"); err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool {
		var visible bool
		editorLua(t, m, `local info=vim.fn.complete_info();for _,item in ipairs(info.items or {}) do if item.abbr=='limit' and item.menu=='number' then return vim.fn.pumvisible()==1 end end;return false`, &visible)
		return visible
	})
	if _, err := m.neovimEditor.client.Input("<CR>"); err != nil {
		t.Fatal(err)
	}
	editorWait(t, m, func() bool {
		var text string
		editorLua(t, m, `return vim.api.nvim_get_current_line()`, &text)
		return text == `{"limit":"{{limit}}"}`
	})
}

func TestEnvironmentModalPreservesBackdropAndPaintsCells(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.focus = workspaces
	before, _ := m.layout()
	beforeCells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(before).Draw(beforeCells, beforeCells.Bounds())
	m.openEnvironmentEditor()
	editorWait(t, m, func() bool {
		for _, g := range m.neovimEditor.frame.grids {
			if g.win == m.neovimEditor.windows["environments"] && strings.Contains(ansi.Strip(g.render()), "localhost") {
				return true
			}
		}
		return false
	})
	frame, _ := m.layout()
	cells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(frame).Draw(cells, cells.Bounds())
	for y := 2; y < 4; y++ {
		for x := 0; x < 18; x++ {
			a, b := beforeCells.CellAt(x, y), cells.CellAt(x, y)
			if a == nil || b == nil || a.Style.Bg == nil || b.Style.Bg == nil {
				t.Fatal("unpainted selected workspace")
			}
			ar, ag, ab, aa := a.Style.Bg.RGBA()
			br, bg, bb, ba := b.Style.Bg.RGBA()
			if ar != br || ag != bg || ab != bb || aa != ba {
				t.Fatal("modal changed workspace highlight")
			}
		}
	}
	x, y, w, h := m.environmentEditorGeometry()
	for row := y; row < y+h+2; row++ {
		for col := x; col < x+w+2; col++ {
			if cell := cells.CellAt(col, row); cell == nil || cell.Style.Bg == nil {
				t.Fatalf("unpainted modal cell %d,%d", col, row)
			}
		}
	}
	if r, _, _, _ := cells.CellAt(x+1, y+1).Style.Bg.RGBA(); r == 0 {
		t.Fatal("unexpected modal background")
	}
	// One row in the expanded list; the collapsed boxes retain three rows.
	m.closeEnvironmentEditor()
	if m.workspaceRowHeight() != 1 {
		t.Fatal("expanded workspace is not one row")
	}
	m.sidebarSize = collapsedSidebarWidth
	if m.workspaceRowHeight() != 3 {
		t.Fatal("collapsed proportions changed")
	}
}

func TestEnvironmentIntrospectionUsesResolvedEndpointAndHeaders(t *testing.T) {
	m := editorUsabilityFixture(t)
	schemaData, err := os.ReadFile("../../schema/testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("introspection headers: %v", r.Header)
		}
		var request struct{ OperationName string }
		json.NewDecoder(r.Body).Decode(&request)
		w.Header().Set("Content-Type", "application/json")
		if request.OperationName == "VeloqlCapabilities" {
			fmt.Fprint(w, `{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`)
			return
		}
		w.Write(schemaData)
	}))
	defer server.Close()
	if err := os.WriteFile(m.environmentsPath(), []byte(fmt.Sprintf(`{"test":{"endpoint":%q,"token":"test-token"}}`, server.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "test"
	refreshEnvironmentCache(t, m)
	m.request().url.SetValue("{{endpoint}}")
	m.composerEnabled = true
	dir := filepath.Dir(m.request().queryPath)
	editorLua(t, m, `local path=...;local b=vim.fn.bufadd(path);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{"Authorization":"Bearer {{token}}"}'})`, nil, filepath.Join(dir, "headers.json"))
	refreshEnvironmentCache(t, m)
	cmd := m.syncComposerSchema(true)
	if cmd == nil {
		t.Fatal(m.composer().err)
	}
	result := cmd().(composerSchemaResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	m.receiveComposerSchema(result)
	if calls == 0 || m.composer().schema == nil || m.composer().endpoint != server.URL {
		t.Fatalf("resolved schema rejected: calls=%d error=%s", calls, m.composer().err)
	}
	if cmd := m.syncComposerSchema(false); cmd != nil {
		t.Fatal("unchanged environment bypassed schema fast path")
	}
	// An external edit must invalidate the resolved header/cache identity too.
	if err := os.WriteFile(m.environmentsPath(), []byte(fmt.Sprintf(`{"test":{"endpoint":%q}}`, server.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	refreshEnvironmentCache(t, m)
	if cmd := m.syncComposerSchema(false); cmd != nil || m.composer().schema != nil || !strings.Contains(m.composer().err, "token") {
		t.Fatal("missing header key retained stale schema", m.composer().err)
	}
	oldGeneration := m.composer().generation
	m.invalidateEnvironmentSchema()
	if m.composer().schema != nil || m.composer().generation <= oldGeneration {
		t.Fatal("environment change retained schema")
	}
	m.receiveComposerSchema(result)
	if m.composer().schema != nil {
		t.Fatal("stale introspection result accepted")
	}
}

// The environment is chosen in the request bar, beside the URL it resolves:
// a workspace entry is one row with no environment, so no sidebar row opens
// a picker. The chip names the active workspace's environment, and its
// picker opens under it.
func TestEnvironmentChipIsInTheRequestBar(t *testing.T) {
	m := hostFixture(t)
	m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: "Other", Environment: "Staging", Tabs: []Tab{{Name: "One"}}})
	m.State.Active = 0
	f := m.frameCells()
	if got := cellsAt(f, 2, 3, len("Other")); got != "Other" {
		t.Fatalf("the second workspace's row reads %q, want Other right under the first", got)
	}
	x, width, _ := m.environmentChip()
	if got := cellsAt(f, x, tabBarHeight+1, width); got != padded(" env No environment ▾", width) {
		t.Fatalf("chip reads %q, want the active workspace's environment", got)
	}
	if send := cellsAt(f, x+width+1, tabBarHeight+1, 8); send != "  Send  " {
		t.Fatalf("after the chip comes %q, want Send", send)
	}
	m.State.Active = 1
	x, width, _ = m.environmentChip()
	if got := cellsAt(m.frameCells(), x, tabBarHeight+1, width); got != padded(" env Staging ▾", width) {
		t.Fatalf("chip reads %q after switching workspace, want Staging", got)
	}
	_, hits := m.layoutFor(true)
	for _, h := range hits {
		if h.action == actWorkspace && h.height != 1 {
			t.Fatalf("workspace %d's target is %d rows, want 1", h.index, h.height)
		}
	}
	refreshEnvironmentCache(t, m)
	_, command := m.Update(tea.MouseClickMsg{X: x + 1, Y: tabBarHeight + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: x + 1, Y: tabBarHeight + 1, Button: tea.MouseLeft})
	if command == nil {
		t.Fatal("the chip opened no picker")
	}
	m.updateEnvironmentFreshness(command())
	d := m.environmentPickerOpen()
	if d == nil || d.workspace != 1 {
		t.Fatal("no picker for the active workspace")
	}
	px, py, pw, _ := m.environmentPickerGeometry(len(d.names))
	f = m.frameCells()
	if f.CellAt(px, py).Content != "╭" || px+pw != x+width || py != tabBarHeight+requestToolbarHeight {
		t.Fatalf("picker at %d,%d (%d wide), want under the chip ending at column %d", px, py, pw, x+width)
	}
}
