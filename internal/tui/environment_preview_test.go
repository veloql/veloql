package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestEnvironmentResolverToggleAtEveryUseInBothModes(t *testing.T) {
	for _, vim := range []bool{false, true} {
		t.Run(map[bool]string{false: "nonmodal", true: "vim"}[vim], func(t *testing.T) {
			m := editorUsabilityFixture(t)
			if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{"host":"example.test","token":"preview-token","limit":25}}`), 0600); err != nil {
				t.Fatal(err)
			}
			m.current().Environment = "test"
			refreshEnvironmentCache(t, m)
			m.request().url.SetValue("https://{{host}}/graphql")
			m.State.VimMode = vim
			editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
			dir := filepath.Dir(m.request().queryPath)
			editorLua(t, m, `for path,text in pairs(...) do local b=vim.fn.bufadd(path);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{text}) end`, nil, map[string]string{filepath.Join(dir, "variables.json"): `{"a":"{{limit}}","b":"{{limit}}"}`, filepath.Join(dir, "headers.json"): `{"Authorization":"Bearer {{token}}"}`})
			m.focusEditorPane("variables")
			// At text level the toggle is a palette command (p is its pane key).
			m.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
			palette, ok := m.topOverlay().(*paletteDialog)
			if !ok {
				t.Fatal("Ctrl+K did not open the palette")
			}
			for i, item := range palette.visible() {
				if item.(paletteItem).command == "request_preview" {
					palette.selected = i
				}
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.environmentEditorOpen() != nil || !m.State.EnvironmentPreview {
				t.Fatal("the resolved-values command opened a modal instead of resolving references at their use sites")
			}
			var count int
			editorLua(t, m, `return #vim.api.nvim_buf_get_extmarks(vim.fn.bufnr(...),vim.api.nvim_create_namespace('veloql-environment-preview'),0,-1,{})`, &count, filepath.Join(dir, "variables.json"))
			if count != 0 {
				t.Fatalf("focused Variables retained %d previews", count)
			}
			m.focusEditorPane("query")
			m.syncEditorPanes()
			if marks := environmentPreviewMarks(t, m, filepath.Join(dir, "variables.json")); len(marks) != 2 {
				t.Fatalf("want both variable use sites restored after blur, got %v", marks)
			}
			frame, _ := m.layout()
			if !strings.Contains(frame, "example.test/graphql") {
				t.Fatal("URL resolution not displayed")
			}
		})
	}
}
func TestEnvironmentResolverBindingIsSharedInDialog(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	d := m.bindingsDialog()
	d.selectSection(bindingsNavigation)
	count := 0
	for i, c := range d.rows {
		if c.ID == "request_preview" {
			count++
			if d.table.Rows()[i][2] != "All modes" {
				t.Fatal("resolver advertised as a mode-specific shortcut", d.table.Rows()[i])
			}
		}
	}
	if count != 1 {
		t.Fatalf("want one shared resolver command, got %d", count)
	}
}

func environmentPreviewMarks(t *testing.T, m *Model, path string) []map[string]any {
	t.Helper()
	var result []map[string]any
	editorLua(t, m, `local result={};for _,mark in ipairs(vim.api.nvim_buf_get_extmarks(vim.fn.bufnr(...),vim.api.nvim_create_namespace('veloql-environment-preview'),0,-1,{details=true})) do table.insert(result,{text=mark[4].virt_text[1][1],highlight=mark[4].virt_text[1][2]}) end;return result`, &result, path)
	return result
}
func TestEnvironmentResolverValuesFollowContextAndNeverChangeDocuments(t *testing.T) {
	m := editorUsabilityFixture(t)
	path := m.environmentsPath()
	if err := os.WriteFile(path, []byte(`{"test":{"limit":25,"id":"00123","object":{"active":false},"nothing":null},"prod":{"limit":100}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "test"
	refreshEnvironmentCache(t, m)
	m.State.EnvironmentPreview = true
	dir := filepath.Dir(m.request().queryPath)
	vars := `{"limit":"{{limit}}","text":"prefix {{id}}","object":"{{object}}","null":"{{nothing}}","missing":"{{missing}}","{{limit}}":"literal"}`
	editorLua(t, m, `local p,text=...;local b=vim.fn.bufadd(p);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{text})`, nil, filepath.Join(dir, "variables.json"), vars)
	m.syncEditorPanes()
	marks := environmentPreviewMarks(t, m, filepath.Join(dir, "variables.json"))
	if len(marks) != 5 {
		t.Fatalf("wrong use sites: %+v", marks)
	}
	for i, want := range []string{" = 25", ` = "00123"`, ` = {"active":false}`, " = null", " = <missing>"} {
		if marks[i]["text"] != want {
			t.Fatalf("mark %d = %+v; want %s", i, marks[i], want)
		}
	}
	if marks[4]["highlight"] != "DiagnosticVirtualTextError" {
		t.Fatal("missing key not marked as error")
	}
	var actual string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &actual, filepath.Join(dir, "variables.json"))
	if actual != vars {
		t.Fatal("resolver mutated document", actual)
	}
	m.current().Environment = "prod"
	m.syncEditorPanes()
	marks = environmentPreviewMarks(t, m, filepath.Join(dir, "variables.json"))
	if marks[0]["text"] != " = 100" || marks[1]["text"] != " = <missing>" {
		t.Fatal("stale environment values", marks)
	}
	m.State.EnvironmentPreview = false
	m.syncEditorPanes()
	if marks = environmentPreviewMarks(t, m, filepath.Join(dir, "variables.json")); len(marks) != 0 {
		t.Fatal("off retained annotations", marks)
	}
}
func TestEnvironmentResolverHeaderTextRulesAndLiveEdits(t *testing.T) {
	m := editorUsabilityFixture(t)
	if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{"token":"secret","limit":25,"bad":{}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "test"
	refreshEnvironmentCache(t, m)
	m.State.EnvironmentPreview = true
	m.request().inputView = 1
	m.syncEditorPanes()
	m.focusEditorPane("headers")
	header := filepath.Join(filepath.Dir(m.request().queryPath), "headers.json")
	editorLua(t, m, `vim.api.nvim_buf_set_lines(0,0,-1,false,{'{"Authorization":"Bearer {{token}}","X-N":"{{limit}}","X-Bad":"{{bad}}"}'})`, nil)
	m.setContentFocus(actRequestSend)
	m.syncEditorPanes()
	editorWait(t, m, func() bool { return len(environmentPreviewMarks(t, m, header)) == 3 })
	marks := environmentPreviewMarks(t, m, header)
	if marks[0]["text"] != ` = "secret"` || marks[1]["text"] != ` = "25"` || marks[2]["text"] != " = <not valid in text>" {
		t.Fatal(marks)
	}
	editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.fn.bufnr(...),0,-1,false,{'{"X":"{{limit}}"}'})`, nil, header)
	editorWait(t, m, func() bool { return len(environmentPreviewMarks(t, m, header)) == 1 })
}
func TestEnvironmentResolverShortcutCustomizationIsGlobal(t *testing.T) {
	m := hostFixture(t)
	m.openEditorBindings()
	d := m.bindingsDialog()
	d.draft["request_preview"] = "alt+r"
	m.saveEditorBindings()
	if m.bindingsDialog() != nil {
		t.Fatal(d.error)
	}
	for _, vim := range []bool{false, true} {
		c, _ := resolveEditorBinding(vim, m.neovimEditor.bindings.forMode(vim), "pane", "alt+r", true)
		if c == nil || c.ID != "request_preview" {
			t.Fatal("custom shortcut is mode-specific")
		}
	}
	m.State.EnvironmentPreview = false
	m.composerEnabled = true
	m.contentFocus = actRequestComposer
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModAlt})
	if !m.State.EnvironmentPreview {
		t.Fatal("Composer swallowed global resolver key")
	}
	m.contentFocus = actRequestUrl
	m.request().url.SetValue("https://{{host}}/graphql")
	m.request().url.Focus()
	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModAlt})
	// Pane keys do not apply at text level (Input spec): the URL keeps it.
	if !m.State.EnvironmentPreview || m.request().url.Value() != "https://{{host}}/graphql" {
		t.Fatalf("a pane key acted at text level or changed the URL: preview=%v url=%q", m.State.EnvironmentPreview, m.request().url.Value())
	}
	data, err := os.ReadFile(m.neovimEditor.preferencesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"global"`) || !strings.Contains(string(data), `"request_preview": "alt+r"`) {
		t.Fatal("shared key not persisted", string(data))
	}
	m.openEditorBindings()
	m.bindingsDialog().draft["request_preview"] = "alt+t"
	m.updateEditorBindings(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.neovimEditor.bindings.Global["request_preview"] != "alt+r" {
		t.Fatal("cancel leaked global binding")
	}
	legacy := editorBindingProfiles{Vim: map[string]string{"request_preview": "alt+x"}}
	legacy.normalizeShared()
	if legacy.forMode(false)["request_preview"] != "alt+x" || legacy.forMode(true)["request_preview"] != "alt+x" {
		t.Fatal("legacy preview binding not shared")
	}
}

func TestEnvironmentResolverDefaultPreservesExistingCtrlPBinding(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		command, _ := resolveEditorBinding(vim, map[string]string{"send": "ctrl+p"}, "pane", "ctrl+p", true)
		if command == nil || command.ID != "send" {
			t.Fatalf("new resolver default stole existing Ctrl+P binding in vim=%v: %+v", vim, command)
		}
	}
}

func TestEnvironmentResolverFollowsInputFocus(t *testing.T) {
	for _, vim := range []bool{false, true} {
		t.Run(map[bool]string{false: "nonmodal", true: "vim"}[vim], func(t *testing.T) {
			m := editorUsabilityFixture(t)
			m.State.VimMode = vim
			editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, vim)
			if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{"host":"example.test","limit":25}}`), 0600); err != nil {
				t.Fatal(err)
			}
			m.current().Environment = "test"
			refreshEnvironmentCache(t, m)
			m.State.EnvironmentPreview = true
			m.request().url.SetValue("https://{{host}}/graphql")
			dir := filepath.Dir(m.request().queryPath)
			vars := filepath.Join(dir, "variables.json")
			headers := filepath.Join(dir, "headers.json")
			editorLua(t, m, `local b=vim.fn.bufadd(...);vim.fn.bufload(b);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{"limit":"{{limit}}"}'})`, nil, vars)
			check := func(focus string, wantVars int, wantURL bool) {
				t.Helper()
				m.setContentFocus(uiActionNamed(focus))
				m.syncEditorPanes()
				if n := len(environmentPreviewMarks(t, m, vars)); n != wantVars {
					t.Fatalf("focus %s: got %d variable previews; want %d", focus, n, wantVars)
				}
				preview, _ := m.environmentURLPreview()
				if (preview != "") != wantURL {
					t.Fatalf("focus %s: unexpected URL preview %q", focus, preview)
				}
				if !m.State.EnvironmentPreview {
					t.Fatal("focus changed global preview setting")
				}
			}
			check("editor-variables", 0, true)
			check("request-url", 1, false)
			check("editor-query", 1, true)
			m.request().inputView = 1
			m.syncEditorPanes()
			editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.fn.bufnr(...),0,-1,false,{'{"X-Limit":"{{limit}}"}'})`, nil, headers)
			check("editor-headers", 1, true)
			if n := len(environmentPreviewMarks(t, m, headers)); n != 0 {
				t.Fatalf("focused Headers retained %d previews", n)
			}
			check("", 1, true)
			if n := len(environmentPreviewMarks(t, m, headers)); n != 1 {
				t.Fatalf("Headers preview did not return after blur: %d", n)
			}
			m.State.EnvironmentPreview = false
			m.syncEditorPanes()
			m.setContentFocus(actRequestUrl)
			m.syncEditorPanes()
			m.setContentFocus(actNone)
			m.syncEditorPanes()
			if len(environmentPreviewMarks(t, m, headers)) != 0 {
				t.Fatal("focus restored previews while globally off")
			}
		})
	}
}

func TestEnvironmentResolverPreviewFollowsClosingQuote(t *testing.T) {
	m := editorUsabilityFixture(t)
	if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{"endpoint":"http://localhost:4000/graphql","token":"secret"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "test"
	refreshEnvironmentCache(t, m)
	m.State.EnvironmentPreview = true
	path := filepath.Join(filepath.Dir(m.request().queryPath), "variables.json")
	lines := []string{`{`, `  "a": "{{endpoint}}",`, `  "b": "prefix {{endpoint}} and {{token}}"`, `}`}
	editorLua(t, m, `local path,lines=...;vim.api.nvim_buf_set_lines(vim.fn.bufnr(path),0,-1,false,lines)`, nil, path, lines)
	m.syncEditorPanes()
	var marks []map[string]any
	editorLua(t, m, `local result={};for _,mark in ipairs(vim.api.nvim_buf_get_extmarks(vim.fn.bufnr(...),vim.api.nvim_create_namespace('veloql-environment-preview'),0,-1,{details=true})) do table.insert(result,{row=mark[2],col=mark[3],chunks=mark[4].virt_text}) end;return result`, &marks, path)
	if len(marks) != 2 {
		t.Fatalf("want one annotation after each quoted value, got %+v", marks)
	}
	for i, mark := range marks {
		// Extmark columns are zero based: one past the closing quote, before
		// the comma on the first value and at end of line on the second.
		want := strings.LastIndex(lines[i+1], `"`) + 1
		if int(mark["col"].(int64)) != want {
			t.Fatalf("preview splits quoted JSON on line %d: %+v; want column %d", i+2, mark, want)
		}
	}
	var suffix string
	editorLua(t, m, `local marks=vim.api.nvim_buf_get_extmarks(vim.fn.bufnr(...),vim.api.nvim_create_namespace('veloql-environment-preview'),0,-1,{details=true});local chunks={};for _,chunk in ipairs(marks[2][4].virt_text) do table.insert(chunks,chunk[1]) end;return table.concat(chunks)`, &suffix, path)
	if suffix != ` = "http://localhost:4000/graphql" = "secret"` {
		t.Fatal("embedded references lost their order or values", suffix)
	}
	editorWait(t, m, func() bool {
		for _, grid := range m.neovimEditor.frame.grids {
			if grid.win == m.neovimEditor.windows["variables"] && strings.Contains(ansi.Strip(grid.render()), `"{{endpoint}}" = "`) {
				return true
			}
		}
		return false
	})
	var actual []string
	editorLua(t, m, `return vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false)`, &actual, path)
	if strings.Join(actual, "\n") != strings.Join(lines, "\n") {
		t.Fatal("preview changed source JSON", actual)
	}
}
