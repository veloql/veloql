package tui

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestTaskLayoutsRememberEachTaskAndManualAcrossRestart(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.composerEnabled = true
	r := m.request()
	r.queryWidth = 31
	r.editorHeight = 8
	r.inputView = 1
	c := m.composer()
	c.width = 29
	c.infoSplit = 7
	c.collapsed = false
	manual := capturePaneLayout(r)
	r.url.SetValue("https://example.test/graphql")
	m.applyTaskLayout(1, true)
	if !r.responseCollapsed || r.queryCollapsed || r.variablesCollapsed || !c.collapsed {
		t.Fatal("Compose does not expose Query and inputs")
	}
	r.queryWidth = 38
	r.editorHeight = 9
	r.variablesCollapsed = true
	compose := capturePaneLayout(r)
	m.applyTaskLayout(2, true)
	if !r.queryCollapsed || r.responseCollapsed || !c.collapsed {
		t.Fatal("Inspect does not expose Response")
	}
	m.applyTaskLayout(3, true)
	if r.queryCollapsed || !r.responseCollapsed || c.collapsed || !r.variablesCollapsed {
		t.Fatal("Explore does not expose Composer and Query")
	}
	m.applyTaskLayout(1, true)
	if capturePaneLayout(r) != compose {
		t.Fatal("task customization lost")
	}
	// Capture immutable metadata, mutate the live request, then reload that snapshot.
	data, err := json.Marshal(m.State)
	if err != nil {
		t.Fatal(err)
	}
	m.applyTaskLayout(2, true)
	var restored State
	if err = json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	next := New(restored)
	next.width, next.height = 72, 14
	next.composerEnabled = true
	if capturePaneLayout(next.request()) != compose {
		t.Fatal("active layout lost on restart")
	}
	next.applyTaskLayout(0, true)
	if capturePaneLayout(next.request()) != manual {
		t.Fatal("original manual layout lost")
	}
	if next.request().url.Value() != "https://example.test/graphql" {
		t.Fatal("layout changed request data")
	}
	next.selectIndex(1)
	if next.request().taskLayouts.Used {
		t.Fatal("task state leaked between requests")
	}
	// Old requests keep their compact schema and default geometry.
	unused := fixture()
	unused.request()
	data, _ = json.Marshal(unused.State)
	if strings.Contains(string(data), "task_layouts") {
		t.Fatal("unused task state serialized")
	}
}
func TestWorkflowHelpPagesCaptureInputAndPreserveBackdrop(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{72, 14}, {100, 30}, {140, 42}} {
		m := fixture()
		m.width, m.height = size[0], size[1]
		before, _ := m.layout()
		base := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(before).Draw(base, base.Bounds())
		press(m, tea.KeyF1, 0)
		if m.helpDialogOpen() == nil {
			t.Fatal("guide unavailable")
		}
		for page := 0; page < 3; page++ {
			m.helpPage = page
			view, hits := m.layout()
			screen := uv.NewScreenBuffer(m.width, m.height)
			uv.NewStyledString(view).Draw(screen, screen.Bounds())
			if !screen.CellAt(1, 0).Equal(base.CellAt(1, 0)) {
				t.Fatal("help changed active backdrop")
			}
			x, y := (m.width-min(66, m.width-4))/2, (m.height-11)/2
			// Test actual painted padding and border backgrounds, not just text.
			for _, point := range [][2]int{{x, y}, {x + 2, y + 4}, {x + min(66, m.width-4) - 1, y + 9}} {
				cell := screen.CellAt(point[0], point[1])
				if cell == nil || cell.Style.Bg == nil || !reflect.DeepEqual(cell.Style.Bg, lipgloss.Color(colors.panelBackground)) {
					t.Fatalf("page %d missing background at %v: %+v", page, point, cell)
				}
			}
			for _, h := range hits {
				if h.x < 0 || h.y < 0 || h.x+h.width > m.width || h.y+max(1, h.height) > m.height {
					t.Fatalf("help hit outside terminal: %+v", h)
				}
			}
			selection := m.State.Active
			m.Update(tea.MouseWheelMsg{X: 3, Y: 6, Button: tea.MouseWheelDown})
			if selection != m.State.Active || m.workspaceOffset != 0 {
				t.Fatal("guide leaked wheel input")
			}
		}
		m.helpPage = helpStart
		m.helpChoice = 0
		press(m, tea.KeyEnter, 0)
		if m.helpDialogOpen() != nil || m.contentFocus != actRequestUrl {
			t.Fatal("guide endpoint action did not focus URL")
		}
		press(m, tea.KeyF1, 0)
		press(m, tea.KeyRight, 0)
		press(m, tea.KeyRight, 0)
		press(m, tea.KeyDown, 0)
		press(m, tea.KeyEnter, 0)
		if m.helpDialogOpen() != nil || !m.request().responseCollapsed {
			t.Fatal("keyboard task chooser failed")
		}
	}
}

// F6 follows the pane order, skips collapsed panes and never stops on a
// divider; the URL, a text pane, takes typing as soon as it has focus.
func TestWorkflowPaneCycleSkipsCollapsedPanesAndDividers(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.composerEnabled = true
	m.composer().collapsed = false
	m.contentFocus, m.focus = actNone, workspaces
	var order []paneID
	for i := 0; i < 6; i++ {
		order = append(order, m.currentPane())
		// Request rests on its tab row: no pane takes typing on arrival
		// except an editor (none here).
		if text := m.textLevel(); text {
			t.Fatalf("pane %v takes typing: %v", m.currentPane(), text)
		}
		switch m.contentFocus {
		case actRequestSidebarDivider, actRequestHorizontal, actRequestVertical, actRequestComposerDivider, actRequestComposerInfoDivider:
			t.Fatalf("Tab stopped on divider %v", m.contentFocus)
		}
		press(m, tea.KeyF6, 0)
	}
	if want := []paneID{1, 2, 3, 4, 5, 6}; !reflect.DeepEqual(order, want) {
		t.Fatalf("pane order %v, want %v", order, want)
	}
	if m.currentPane() != paneWorkspaces {
		t.Fatalf("Tab did not wrap: %v", m.currentPane())
	}
	press(m, tea.KeyTab, tea.ModShift)
	if m.currentPane() != paneResponse {
		t.Fatalf("Shift+Tab did not wrap back: %v", m.currentPane())
	}
	press(m, tea.KeyF6, 0)
	if m.currentPane() != paneWorkspaces {
		t.Fatalf("F6 did not step: %v", m.currentPane())
	}
	m.composer().collapsed = true
	m.request().variablesCollapsed = true
	order = nil
	for i := 0; i < 5; i++ {
		order = append(order, m.currentPane())
		press(m, tea.KeyTab, 0)
	}
	if want := []paneID{1, 2, 4, 6, 1}; !reflect.DeepEqual(order, want) {
		t.Fatalf("collapsed panes not skipped: %v, want %v", order, want)
	}
	// A number jumps and restores a collapsed pane.
	pressText(m, "5")
	if m.currentPane() != paneInputs || m.request().variablesCollapsed {
		t.Fatalf("5 did not restore Inputs: %v collapsed=%v", m.currentPane(), m.request().variablesCollapsed)
	}
	pressText(m, "3")
	if m.currentPane() != paneComposer || m.composer().collapsed {
		t.Fatalf("3 did not restore Composer: %v", m.currentPane())
	}
	m.composerEnabled = false
	pressText(m, "1")
	pressText(m, "3")
	if m.currentPane() != paneWorkspaces || m.status != "Composer is unavailable" {
		t.Fatalf("3 without Composer: pane %v status %q", m.currentPane(), m.status)
	}
	for _, vim := range []bool{false, true} {
		if err := validateEditorBindings(vim, nil); err != nil {
			t.Fatal(err)
		}
	}
}
func TestWorkflowNativeControlsAndLayoutsPreserveDocuments(t *testing.T) {
	m := editorUsabilityFixture(t)
	var before map[string][]string
	editorLua(t, m, `local out={};for name,w in pairs(...) do out[name]=vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(w),0,-1,false) end;return out`, &before, m.neovimEditor.windows)
	m.contentFocus, m.focus = actNone, workspaces
	press(m, tea.KeyF6, 0)
	if m.currentPane() != paneRequest {
		t.Fatal("native F6 did not reach Request")
	}
	for i := 0; i < 6; i++ {
		press(m, tea.KeyF6, 0) // through every pane, editors included
	}
	m.focusTaskEditor("query")
	m.syncEditorPanes()
	press(m, tea.KeyF1, 0)
	if m.helpDialogOpen() == nil {
		t.Fatal("F1 not available from editor")
	}
	press(m, tea.KeyEscape, 0)
	for _, index := range []int{1, 2, 0} {
		m.applyTaskLayout(index, true)
		m.syncEditorPanes()
	}
	var after map[string][]string
	editorLua(t, m, `local out={};for name,w in pairs(...) do if vim.api.nvim_win_is_valid(w) then out[name]=vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(w),0,-1,false) end end;return out`, &after, m.neovimEditor.windows)
	for name, lines := range before {
		if !reflect.DeepEqual(lines, after[name]) {
			t.Fatal("layout changed document", name)
		}
	}
	m.request().inputView = 1
	m.request().variablesCollapsed = false
	m.syncEditorPanes()
	m.setContentFocus(actRequestInputHeaders)
	press(m, tea.KeyEnter, 0)
	m.syncEditorPanes()
	if m.focusedEditorPane() != "headers" {
		t.Fatal("Enter did not edit the current Inputs pane")
	}
	press(m, tea.KeyF1, 0)
	press(m, tea.KeyF9, 0)
	if m.helpDialogOpen() != nil || m.bindingsDialog() == nil {
		t.Fatal("F9 recovery unavailable from guide")
	}
	m.closeOverlay(m.bindingsDialog())
}

func TestWorkflowBindingsRespectLegacyHelpAndChoiceCapture(t *testing.T) {
	for _, vim := range []bool{false, true} {
		// Old navigation-only overrides are unknown now: ignored, then
		// dropped on the next save (Input spec, Migrating saved bindings).
		profiles := editorBindingProfiles{Nonmodal: map[string]string{"nav:f1": "ctrl+g", "send": "ctrl+t"}, Vim: map[string]string{"nav:f1": "ctrl+g"}}
		profiles.dropUnknown()
		overrides := profiles.forMode(vim)
		if _, ok := overrides["nav:f1"]; ok {
			t.Fatal("legacy navigation override was kept")
		}
		if err := validateEditorBindings(vim, overrides); err != nil {
			t.Fatal(err)
		}
		if c, _ := resolveEditorBinding(vim, overrides, "editor", "ctrl+g", true); c != nil && c.ID != "goto" {
			t.Fatalf("legacy help customization still resolves: %+v", c)
		}
		if !vim && profiles.Nonmodal["send"] != "ctrl+t" {
			t.Fatal("dropping unknown IDs lost a known override")
		}
	}
	m := hostFixture(t)
	m.request().operations = []string{"First", "Second", "Third"}
	m.requestAction(actRequestOperation, 0)
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.contentFocus != actRequestOperation || m.request().option != 2 {
		t.Fatal("control group stole operation paging")
	}
	m.request().dropdown = false
	m.requestAction(actRequestMethod, 0)
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.contentFocus != actRequestMethod || m.request().methodOption != 1 {
		t.Fatal("control group stole Method paging")
	}
}

func TestWorkflowNewPagingDefaultsYieldToSavedBindings(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		overrides := map[string]string{"send": "pgdown"}
		if !vim {
			overrides["page_down"] = ""
		}
		if err := validateEditorBindings(vim, overrides); err != nil {
			t.Fatal("new default invalidated a saved profile", err)
		}
		c, _ := resolveEditorBinding(vim, overrides, "pane", "pgdown", true)
		if c == nil || c.ID != "send" {
			t.Fatal("new paging default stole saved key")
		}
	}
	m := fixture()
	m.helpPage = helpLayouts
	m.helpChoice = 3
	m.openHelp()
	if m.helpChoice != 0 {
		t.Fatal("chooser reused another request's selection")
	}
}
