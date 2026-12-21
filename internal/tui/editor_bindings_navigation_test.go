package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestBindingsSearchClickAndTyping(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	m.bindingsDialog().searchFocus = false
	m.bindingsDialog().search.Blur()
	m.layout()
	width, height := min(82, m.width-4), min(24, m.height-4)
	x, y := (m.width-width)/2, (m.height-height)/2
	m.updateEditorBindings(tea.MouseClickMsg{X: x + 12, Y: y + 3, Button: tea.MouseLeft})
	for _, r := range "undo" {
		m.updateEditorBindings(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if m.bindingsDialog().search.Value() != "undo" {
		t.Fatalf("clicking visible search field and typing did not search: got %q", m.bindingsDialog().search.Value())
	}
	frame, _ := m.layout()
	if !strings.Contains(frame, "Undo") {
		t.Fatal("matching command is not visible")
	}
}

func TestBindingsBoundaryWheelFrameIsStable(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	before, _ := m.layout()
	for i := 0; i < 20; i++ {
		m.updateEditorBindings(tea.MouseWheelMsg{X: 40, Y: 10, Button: tea.MouseWheelUp})
		after, _ := m.layout()
		if before != after {
			t.Fatalf("top-boundary wheel changed the frame at event %d", i)
		}
	}
	for i := 0; i < 20; i++ {
		m.updateEditorBindings(tea.MouseWheelMsg{X: 40, Y: 10, Button: tea.MouseWheelDown})
		a, _ := m.layout()
		b, _ := m.layout()
		if a != b {
			t.Fatalf("rendering shifted the scroll frame without new input at event %d", i)
		}
	}
}

func TestBindingsWheelPreservesCommandSelection(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	m.layout()
	before := m.bindingsDialog().table.Cursor()
	m.updateEditorBindings(tea.MouseWheelMsg{X: 40, Y: 10, Button: tea.MouseWheelDown})
	if m.bindingsDialog().table.Cursor() != before {
		t.Fatal("wheel input moved the selected command instead of only scrolling one row")
	}
}
func TestBindingsBackdropDoesNotFlickerOnEditorState(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	before, _ := m.layout()
	m.updateNeovimEditor(editorState{Errors: 999, LSP: true, Mode: "i"})
	after, _ := m.layout()
	if before != after {
		t.Fatal("editor state redraw changed the visible backdrop while the bindings dialog was open")
	}
}

func TestBindingsSearchJumpsAcrossSectionsAndModes(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	d := m.bindingsDialog()
	d.search.SetValue("vim undo")
	d.searchAll()
	d.configure(m.width, m.height)
	if d.section != bindingsVim || !d.vim || d.rows[d.table.Cursor()].ID != "vim_undo" {
		t.Fatal("global search did not select Vim undo")
	}
	if d.table.Cursor() < d.viewport.YOffset() || d.table.Cursor() >= d.viewport.YOffset()+d.viewport.Height() {
		t.Fatal("search result was left offscreen")
	}
	if m.State.VimMode {
		t.Fatal("browsing Vim section changed editing mode")
	}
	d.selectSection(bindingsNavigation)
	d.search.SetValue("ctrl+s")
	d.searchAll()
	d.configure(m.width, m.height)
	if d.section != bindingsNonmodal || d.rows[d.table.Cursor()].ID != "save" {
		t.Fatal("search by shortcut did not jump to nonmodal Save")
	}
	d.search.SetValue("undo")
	d.selectSection(bindingsNonmodal)
	d.searchAll()
	d.configure(m.width, m.height)
	d.jumpMatch(d.matchIndex + 1)
	if d.section != bindingsVim || d.rows[d.table.Cursor()].ID != "vim_undo" {
		t.Fatal("next search result did not cross to Vim")
	}
	d.search.SetValue("no matching command anywhere")
	d.searchAll()
	if d.report != "No matching commands" {
		t.Fatal("empty result has no feedback")
	}
}
func TestBindingsWheelOneRowReversalAndHitMapping(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	d := m.bindingsDialog()
	for i := 0; i < 8; i++ {
		m.updateEditorBindings(tea.MouseWheelMsg{X: 40, Y: 10, Button: tea.MouseWheelDown})
		if d.viewport.YOffset() != i+1 {
			t.Fatal("wheel skipped rows", d.viewport.YOffset())
		}
	}
	before, _ := m.layout()
	for i := 0; i < 10; i++ {
		after, _ := m.layout()
		if after != before {
			t.Fatal("rendering moved the viewport")
		}
	}
	m.updateEditorBindings(tea.MouseWheelMsg{X: 40, Y: 10, Button: tea.MouseWheelUp})
	if d.viewport.YOffset() != 7 {
		t.Fatal("reversal did not respond immediately")
	}
	_, hits := m.layoutFor(true)
	var first *hit
	for i := range hits {
		if hits[i].action == actBindingsRow {
			first = &hits[i]
			break
		}
	}
	if first == nil || first.index != 7 {
		t.Fatal("mouse hit does not identify the visible row")
	}
	m.updateEditorBindings(tea.MouseClickMsg{X: first.x, Y: first.y, Button: tea.MouseLeft})
	if d.table.Cursor() != 7 {
		t.Fatal("click selected the wrong command")
	}
	offset := d.viewport.YOffset()
	m.updateEditorBindings(tea.MouseWheelMsg{X: 1, Y: 1, Button: tea.MouseWheelDown})
	if d.viewport.YOffset() != offset {
		t.Fatal("wheel outside list scrolled it")
	}
}
func TestBindingsBothSectionDraftsSurviveSwitching(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	d := m.bindingsDialog()
	d.draft["save"] = "f12"
	d.selectSection(bindingsVim)
	d.draft["vim_undo"] = "f11"
	d.selectSection(bindingsApp)
	d.selectSection(bindingsNonmodal)
	if d.draft["save"] != "f12" || d.profiles.Vim["vim_undo"] != "f11" {
		t.Fatal("changing sections lost mode-specific drafts")
	}
}

func TestBindingsCtrlFFocusesSearchFromList(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	d := m.bindingsDialog()
	d.searchFocus = false
	d.search.Blur()
	d.selectSection(bindingsApp)
	handled, _ := m.updateEditorBindings(tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	if !handled || !d.searchFocus || !d.search.Focused() {
		t.Fatal("Ctrl+F did not focus search")
	}
	for _, r := range "vim undo" {
		m.updateEditorBindings(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if d.search.Value() != "vim undo" || d.section != bindingsVim || d.rows[d.table.Cursor()].ID != "vim_undo" {
		t.Fatal("typing after Ctrl+F did not search across sections")
	}
}

func TestBindingsSearchHintIdentifiesDialogScope(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.State.VimMode = true
	m.openEditorBindings()
	frame, _ := m.layout()
	if !strings.Contains(frame, "Ctrl+F searches this dialog") {
		t.Fatal("search hint does not distinguish dialog search from Vim buffer search")
	}
	m.neovimEditor.bindings.Vim = map[string]string{"vim_search": "f12"}
	frame, _ = m.layout()
	if !strings.Contains(frame, "query search: F12 (Vim)") {
		t.Fatal("query search hint ignores the live saved binding")
	}
	command, prefix := resolveEditorBinding(true, nil, "normal", "ctrl+f", false)
	if command == nil || command.ID != "vim_page_forward" || prefix {
		t.Fatal("Vim shortcut list/tester does not identify Ctrl+F page forward")
	}
	command, _ = resolveEditorBinding(true, nil, "normal", "ctrl+f", true)
	if command != nil {
		t.Fatal("default Vim Ctrl+F must remain native")
	}
}
