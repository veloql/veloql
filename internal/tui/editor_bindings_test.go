package tui

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"encoding/json"
	uv "github.com/charmbracelet/ultraviolet"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBindingResolverAndConflicts(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		if err := validateEditorBindings(vim, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateEditorBindings(true, map[string]string{"vim_undo": "g"}); err == nil {
		t.Fatal("custom native prefix stole gg")
	}
	draft := map[string]string{"save": "f12"}
	c, prefix := resolveEditorBinding(false, draft, "editor", "f12", true)
	if c == nil || c.ID != "save" || prefix {
		t.Fatal("remapped save not resolved")
	}
	c, _ = resolveEditorBinding(false, draft, "editor", "ctrl+s", true)
	if c != nil {
		t.Fatal("old key still resolves")
	}
	if err := validateEditorBindings(false, map[string]string{"save": "f5", "send_f5": "f5"}); err == nil {
		t.Fatal("Anywhere collision accepted")
	}
	if err := validateEditorBindings(false, map[string]string{"save": "ctrl+k", "format": "ctrl+k ctrl+f"}); err == nil {
		t.Fatal("chord prefix collision accepted")
	}
	// A saved override of Ctrl+J or Ctrl+K wins over the new Anywhere default.
	if err := validateEditorBindings(false, map[string]string{"save": "ctrl+k"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := resolveEditorBinding(false, map[string]string{"save": "ctrl+k"}, "editor", "ctrl+k", true); c == nil || c.ID != "save" {
		t.Fatalf("saved Ctrl+K lost to the palette default: %+v", c)
	}
	if err := validateEditorBindings(true, map[string]string{"vim_undo": "f9"}); err == nil {
		t.Fatal("recovery key accepted")
	}
	chord := map[string]string{"format": "ctrl+shift+k ctrl+f"}
	c, prefix = resolveEditorBinding(false, chord, "editor", "ctrl+shift+k", true)
	if c != nil || !prefix {
		t.Fatal("missing chord prefix")
	}
	c, _ = resolveEditorBinding(false, chord, "editor", "ctrl+shift+k ctrl+f", true)
	if c == nil || c.ID != "format" {
		t.Fatal("missing chord command")
	}
	c, _ = resolveEditorBinding(true, nil, "normal", "u", true)
	if c != nil {
		t.Fatal("native default intercepted")
	}
	c, _ = resolveEditorBinding(true, map[string]string{"vim_undo": "z"}, "normal", "z", false)
	if c == nil || c.ID != "vim_undo" {
		t.Fatal("native tester mismatch")
	}
	c, _ = resolveEditorBinding(false, nil, "pane", "ctrl+c", true)
	if c == nil || c.ID != "quit_ctrl_c" {
		t.Fatal("pane-level Ctrl+C quit missing from resolver")
	}
}
func TestBindingPreferencesPreserveProfilesOnToggle(t *testing.T) {
	t.Parallel()
	p := &neovimEditor{preferencesPath: filepath.Join(t.TempDir(), "settings.json"), bindings: editorBindingProfiles{Nonmodal: map[string]string{"save": "f12"}, Vim: map[string]string{"vim_undo": "z"}}}
	for _, vim := range []bool{true, false} {
		if err := p.saveEditorPreferences(vim); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(p.preferencesPath)
		if err != nil {
			t.Fatal(err)
		}
		var prefs editorPreferences
		if err = json.Unmarshal(data, &prefs); err != nil {
			t.Fatal(err)
		}
		if prefs.VimMode == nil || *prefs.VimMode != vim || prefs.Bindings.Nonmodal["save"] != "f12" || prefs.Bindings.Vim["vim_undo"] != "z" {
			t.Fatal("preferences lost")
		}
	}
}
func TestBindingDialogDraftTesterAndBackground(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	d := m.bindingsDialog()
	d.draft["save"] = "f12"
	d.testing = true
	handled, _ := m.updateEditorBindings(tea.KeyPressMsg{Code: tea.KeyF12})
	if !handled || !strings.Contains(d.report, "Save") {
		t.Fatal(d.report)
	}
	d.context = "pane"
	handled, _ = m.updateEditorBindings(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	if !handled || !strings.Contains(d.report, "Quit VeloQL") {
		t.Fatal("tester executed or failed to resolve quit")
	}
	if m.neovimEditor.bindings.Nonmodal != nil {
		t.Fatal("draft applied prematurely")
	}
	d.testing = false
	m.updateEditorBindings(tea.KeyPressMsg{Code: tea.KeyF2})
	m.updateEditorBindings(tea.KeyPressMsg{Code: tea.KeyF2})
	if d.draft["save"] != "f12" {
		t.Fatal("profile switch lost draft")
	}
	frame, _ := m.layout()
	cells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(frame).Draw(cells, cells.Bounds())
	width, height := min(82, m.width-4), min(24, m.height-4)
	x, y := (m.width-width)/2, (m.height-height)/2
	for row := y + 1; row < y+height-1; row++ {
		for col := x + 1; col < x+width-1; col++ {
			cell := cells.CellAt(col, row)
			if cell == nil || cell.Style.Bg == nil {
				t.Fatalf("missing background at %d,%d frame=%q", col, row, frame)
			}
			r, g, b, _ := cell.Style.Bg.RGBA()
			pr, pg, pb, _ := lipgloss.Color(colors.panelBackground).RGBA()
			sr, sg, sb, _ := lipgloss.Color("#343649").RGBA()
			if !(r == pr && g == pg && b == pb || r == sr && g == sg && b == sb) {
				t.Fatalf("wrong panel background at %d,%d: %v", col, row, cell.Style.Bg)
			}
		}
	}
	selected := cells.CellAt(x+2, y+8)
	r, g, b, _ := selected.Style.Bg.RGBA()
	sr, sg, sb, _ := lipgloss.Color("#343649").RGBA()
	if r != sr || g != sg || b != sb {
		t.Fatal("selected command is not highlighted")
	}
	m.updateEditorBindings(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.bindingsDialog() != nil || m.neovimEditor.bindings.Nonmodal != nil {
		t.Fatal("cancel applied draft")
	}
}

func TestBindingTesterReportsInvalidDraft(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.neovimEditor = &neovimEditor{}
	m.openEditorBindings()
	d := m.bindingsDialog()
	d.draft["save"] = "f5"
	d.draft["send_f5"] = "f5"
	d.testing = true
	m.updateEditorBindings(tea.KeyPressMsg{Code: tea.KeyF5})
	if !strings.Contains(d.report, "Draft conflict") {
		t.Fatal("tester chose an ambiguous command:", d.report)
	}
}

func TestNativeOperatorRemapPreservesRepeatedOperator(t *testing.T) {
	t.Parallel()
	entries := nativeBindingEntries(map[string]string{"vim_delete": "f12"})
	found := false
	for _, entry := range entries {
		if entry["key"] == "dd" && entry["old"] == "" && entry["rhs"] == "dd" {
			found = true
		}
	}
	if !found {
		t.Fatal("remapping d would disable the unchanged dd command")
	}
	if len(nativeBindingEntries(nil)) != 0 {
		t.Fatal("default Vim maps changed")
	}
}

// Saved settings from before F5 became Send must still load: the Vim
// completion command keeps its ID with no default key.
func TestLegacyVimCompleteOverrideStillLoads(t *testing.T) {
	t.Parallel()
	if err := validateEditorBindings(true, map[string]string{"complete": "f8"}); err != nil {
		t.Fatalf("legacy Vim complete override rejected: %v", err)
	}
	for _, c := range editorCommands(true) {
		if c.ID == "complete" && c.Keys != "" {
			t.Fatalf("Vim complete must have no default key, got %q", c.Keys)
		}
	}
}
