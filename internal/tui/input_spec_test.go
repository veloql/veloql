package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// Every pane and Anywhere command is reachable at each level (Input spec,
// Tests): at pane level by a printable key or the palette, and at text level
// by Esc and then that path, or by an Anywhere key.
func TestInputSpecEveryCommandHasAPrintableOrPalettePath(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		m := fixture()
		m.State.VimMode = vim
		palette := map[string]bool{}
		for _, item := range m.paletteCommands() {
			palette[item.(paletteItem).command] = true
		}
		anywhere := map[string]bool{}
		for _, c := range paneCommands(vim) {
			if c.Context == "anywhere" && c.Keys != "" {
				anywhere[c.ID] = true
			}
		}
		for _, c := range paneCommands(vim) {
			id := c.ID
			if primary, ok := paletteAliases[id]; ok {
				id = primary
			}
			printable := c.Context == "pane" && len([]rune(keyLabel(c.Keys))) == 1
			for level, ok := range map[string]bool{
				"pane": printable || palette[id],
				"text": anywhere[c.ID] || (anywhere["palette_ctrl_k"] && palette[id]) || printable,
			} {
				if !ok {
					t.Errorf("vim=%v %s level: %s (%s) has no printable key or palette entry", vim, level, c.ID, c.Keys)
				}
			}
		}
		if !anywhere["palette_ctrl_k"] || !anywhere["pane_next_f6"] {
			t.Fatalf("vim=%v: the palette and pane step need Anywhere keys", vim)
		}
		// Every palette entry runs a real command.
		for _, item := range m.paletteCommands() {
			id := item.(paletteItem).command
			if id == "quit" || id == "vim" || id == "keys" {
				continue
			}
			run := fixture()
			run.State.VimMode = vim
			for _, c := range paneCommands(vim) {
				if c.ID == id {
					run.runPaneCommand(c)
				}
			}
			if strings.HasPrefix(run.status, "No command") {
				t.Errorf("vim=%v: palette entry %s runs nothing", vim, id)
			}
		}
	}
}

// No default uses a key the collision matrix marks Drop, and the keys the
// Input spec removed have no command.
func TestInputSpecNoDefaultUsesADroppedKey(t *testing.T) {
	t.Parallel()
	drop := map[string]bool{"ctrl+p": true, "ctrl+b": true, "f11": true}
	removed := map[string]bool{"f4": true, "alt+left": true, "alt+right": true, "ctrl+tab": true, "ctrl+shift+tab": true, "ctrl+k ctrl+s": true, "ctrl+k ctrl+i": true}
	for _, vim := range []bool{false, true} {
		for _, c := range editorCommands(vim) {
			for _, stroke := range strings.Fields(c.Keys) {
				if drop[stroke] {
					t.Errorf("vim=%v: %s defaults to dropped key %s", vim, c.ID, stroke)
				}
			}
			if removed[c.Keys] {
				t.Errorf("vim=%v: %s keeps removed key %s", vim, c.ID, c.Keys)
			}
			if (c.Context == "pane" || c.Context == "anywhere") && (c.Keys == "f12" || c.Keys == "alt+up" || c.Keys == "alt+down") {
				t.Errorf("vim=%v: pane command %s keeps removed key %s", vim, c.ID, c.Keys)
			}
			if strings.HasPrefix(c.ID, "nav:") || strings.HasPrefix(c.ID, "controls_") || c.ID == "focus" || c.ID == "leave" || c.ID == "composer" {
				t.Errorf("vim=%v: removed command %s remains", vim, c.ID)
			}
		}
		if err := validateEditorBindings(vim, nil); err != nil {
			t.Fatal(err)
		}
	}
}

// One case per row of the Key routing order; the first match wins.
func TestInputSpecKeyRoutingOrder(t *testing.T) {
	t.Parallel()
	t.Run("1 open overlay", func(t *testing.T) {
		m := fixture()
		m.openHelp()
		pressText(m, "q")
		press(m, tea.KeyF6, 0)
		if m.quitting || m.helpDialogOpen() == nil || m.currentPane() != paneWorkspaces {
			t.Fatalf("an overlay let keys through: quitting=%v pane=%v", m.quitting, m.currentPane())
		}
		press(m, tea.KeyEscape, 0)
		if m.helpDialogOpen() != nil {
			t.Fatal("Esc did not close the top overlay")
		}
	})
	t.Run("2 Anywhere before text level", func(t *testing.T) {
		m, f := fakeEditorModel(t)
		m.focusEditorPane("query")
		keys := len(f.keys)
		press(m, tea.KeyF6, 0)
		if m.currentPane() != paneInputs || len(f.keys) != keys {
			t.Fatalf("F6 at text level: pane %v, Neovim got %v", m.currentPane(), f.keys[keys:])
		}
		m.focusEditorPane("query")
		press(m, 'k', tea.ModCtrl)
		if _, ok := m.topOverlay().(*paletteDialog); !ok || len(f.keys) != keys {
			t.Fatalf("Ctrl+K at text level did not open the palette; Neovim got %v", f.keys[keys:])
		}
	})
	t.Run("3 a text pane gives keys to the field or Neovim", func(t *testing.T) {
		m, f := fakeEditorModel(t)
		m.focusEditorPane("query")
		keys := len(f.keys)
		pressText(m, "qx2")
		if m.quitting || m.currentPane() != paneQuery || !reflect.DeepEqual(f.keys[keys:], []string{"q", "x", "2"}) {
			t.Fatalf("text-level keys: quitting=%v pane=%v Neovim got %v", m.quitting, m.currentPane(), f.keys[keys:])
		}
		u := fixture()
		u.focusPane(paneRequest)
		press(u, tea.KeyEnter, 0)
		pressText(u, "q2")
		if u.quitting || u.request().url.Value() != "q2" || u.currentPane() != paneRequest {
			t.Fatalf("URL text level: %q quitting=%v", u.request().url.Value(), u.quitting)
		}
	})
	t.Run("4 local keys win over global pane keys", func(t *testing.T) {
		m, f := fakeEditorModel(t)
		m.focusPane(paneResponse)
		executed := len(f.callsTo("veloql_execute"))
		pressText(m, "n")
		calls := f.callsTo("veloql_execute")[executed:]
		if len(calls) != 1 || calls[0].Args[0] != "next_match" || m.namePrompt() != nil {
			t.Fatalf("n in Response ran %v (name prompt %v)", calls, m.namePrompt() != nil)
		}
		c := fixture()
		c.composerEnabled = true
		c.composer().collapsed = false
		c.focusPane(paneComposer)
		pressText(c, "r")
		if c.namePrompt() != nil {
			t.Fatal("r in Composer renamed instead of refreshing")
		}
	})
	t.Run("5 global pane keys", func(t *testing.T) {
		m := fixture()
		m.focusPane(paneRequest)
		pressText(m, "n")
		if p := m.namePrompt(); p == nil || p.kind != "new-tab" {
			t.Fatal("n in Tabs did not start a new tab")
		}
		w := fixture()
		w.focusPane(paneWorkspaces)
		pressText(w, "n")
		if p := w.namePrompt(); p == nil || p.kind != "new-workspace" {
			t.Fatal("n in Workspaces did not start a new workspace")
		}
	})
	t.Run("6 anything else does nothing", func(t *testing.T) {
		m := fixture()
		m.focusPane(paneRequest)
		before := m.State
		focus, content := m.focus, m.contentFocus
		pressText(m, "w")
		press(m, tea.KeyF4, 0)
		press(m, tea.KeyF11, 0)
		if m.focus != focus || m.contentFocus != content || m.overlayOpen() || !reflect.DeepEqual(before.Workspaces, m.State.Workspaces) {
			t.Fatal("an unbound key changed state")
		}
	})
}

// Default-mode Esc with nothing to dismiss does nothing in an editor: there
// is no pane level to leave to, so the editor keeps focus and the keys after
// Esc are typed, with no hold and no save (decision 2026-11-23).
func TestInputSpecEscInAnEditorKeepsTyping(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	m.focusEditorPane("query")
	keys := len(f.keys)
	blurs := len(f.callsTo("veloql_blur"))
	press(m, tea.KeyEscape, 0)
	m.Update(printableKey('2', 0))
	if got := f.keys[keys:]; !reflect.DeepEqual(got, []string{"<Esc>", "2"}) {
		t.Fatalf("Neovim got %v, want <Esc> then 2", got)
	}
	if m.focusedEditorPane() != "query" || !m.textLevel() || m.neovimEditor.capture.active {
		t.Fatalf("after Esc: pane %q, text %v, hold %v", m.focusedEditorPane(), m.textLevel(), m.neovimEditor.capture.active)
	}
	if n := len(f.callsTo("veloql_blur")); n != blurs {
		t.Fatal("Esc blurred (saved) the document")
	}
}

// An editor keeps every key but the Anywhere keys, so moving on is F6 and
// Shift+F6: there is no pane level to step out to first.
func TestInputSpecF6AndShiftF6LeaveAnEditor(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	m.focusEditorPane("query")
	press(m, tea.KeyF6, tea.ModShift)
	if m.currentPane() != paneRequest || !m.onTabRow() {
		t.Fatalf("Shift+F6 from Query: pane %v, tab row %v", m.currentPane(), m.onTabRow())
	}
	press(m, tea.KeyF6, 0)
	if m.focusedEditorPane() != "query" || !m.textLevel() {
		t.Fatalf("F6 from Request: pane %q", m.focusedEditorPane())
	}
}

// With no pane level to step out to, the default-mode Ctrl and Shift+F10
// aliases act in a text pane too; they have no editor meaning there. F2
// (hover) and Ctrl+C (copy) stay the editor's. Vim mode keeps them Neovim's.
func TestInputSpecAliasesWorkInTextPanes(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	m.focusEditorPane("query")
	tabs := len(m.current().Tabs)
	keys := len(f.keys)
	press(m, 't', tea.ModCtrl)
	if len(m.current().Tabs) == tabs && m.namePrompt() == nil {
		t.Fatalf("Ctrl+T in Query made no tab; Neovim got %v", f.keys[keys:])
	}
	press(m, tea.KeyEscape, 0)
	m.focusPane(paneRequest)
	active := m.current().Active
	press(m, tea.KeyPgDown, tea.ModCtrl)
	if m.current().Active == active {
		t.Fatal("Ctrl+PgDn in the URL did not move to the next request")
	}
	m.focusEditorPane("query")
	press(m, tea.KeyF2, 0)
	if m.namePrompt() != nil || m.focusedEditorPane() != "query" {
		t.Fatal("F2 in Query renamed the tab instead of staying the editor's")
	}
	setVimMode(t, m, true)
	m.focusEditorPane("query")
	active = m.current().Active
	press(m, tea.KeyPgDown, tea.ModCtrl)
	if m.current().Active != active {
		t.Fatal("Ctrl+PgDn left Vim mode's Query")
	}
}

// In the environment editor Esc with nothing to dismiss closes it. Keys that
// were on their way (bounced) and keys typed during the hold replay after,
// in order, into the editor that has focus again.
func TestInputSpecCaptureReplaysBouncedThenDirectKeys(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	m.focusEditorPane("query")
	m.openEnvironmentEditor()
	m.update(editorCapture{"leave", ""}) // posts the release; the fake answers "end"
	if !m.neovimEditor.capture.active || m.environmentEditorOpen() != nil {
		t.Fatal("leave did not close the environment editor and start the hold")
	}
	keys := len(f.keys)
	m.update(editorCapture{"key", "6"})
	m.Update(printableKey('3', 0))
	if len(f.keys) != keys {
		t.Fatalf("a held key was typed before the end of the hold: %v", f.keys[keys:])
	}
	pumpCaptures(m) // "end": 6 then 3
	if got := f.keys[keys:]; !reflect.DeepEqual(got, []string{"6", "3"}) || m.focusedEditorPane() != "query" {
		t.Fatalf("replay: pane %q, Neovim got %v; want 6 then 3 in Query", m.focusedEditorPane(), got)
	}
}

// Vim Normal Space runs one pane key; Ctrl+W one window command.
func TestInputSpecVimSpaceAndWindowKeys(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	setVimMode(t, m, true)
	m.focusEditorPane("query")
	m.update(editorCapture{"space", ""})
	if line := m.contextualHint(); !strings.Contains(line, "Panes") {
		t.Fatalf("Space did not show the pane keys: %q", line)
	}
	m.update(editorCapture{"key", "6"})
	releases := len(f.callsTo("veloql_release_capture"))
	pumpCaptures(m)
	if m.focusedEditorPane() != "response" || releases != 1 || m.neovimEditor.capture.active {
		t.Fatalf("Space 6: pane %q releases %d", m.focusedEditorPane(), releases)
	}
	m.update(editorCapture{"window", ""})
	m.update(editorCapture{"key", "h"})
	pumpCaptures(m)
	if m.focusedEditorPane() != "query" {
		t.Fatalf("Ctrl+W h from Response went to %q, want query", m.focusedEditorPane())
	}
	m.update(editorCapture{"window", ""})
	m.update(editorCapture{"key", "<Esc>"})
	pumpCaptures(m)
	if m.focusedEditorPane() != "query" || m.neovimEditor.capture.active {
		t.Fatal("Ctrl+W Esc did not cancel")
	}
}

func TestKeyFromNotation(t *testing.T) {
	t.Parallel()
	for notation, want := range map[string]string{"a": "a", "E": "shift+e", "2": "2", "<Tab>": "tab", "<S-Tab>": "shift+tab", "<C-J>": "ctrl+j", "<F6>": "f6", "<S-F10>": "shift+f10", "<lt>": "<", "<Space>": "space", "<Esc>": "esc", "<C-PageDown>": "ctrl+pgdown", ":": ":", "{": "{"} {
		key, ok := keyFromNotation(notation)
		if got := normalizeEditorKey(key.String()); !ok || got != want {
			t.Errorf("%s: %q, want %q", notation, got, want)
		}
	}
}

// A Space target that reaches the host after it learned of the hold runs at
// once: Neovim never sees it, so nothing would bounce it back.
func TestInputSpecSpaceTargetFromTheTerminal(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	setVimMode(t, m, true)
	m.focusEditorPane("query")
	f.startHold("space")
	pumpCaptures(m)
	pressText(m, "6") // the terminal's key goes to Neovim, which bounces it
	pumpCaptures(m)
	if m.focusedEditorPane() != "response" || m.neovimEditor.capture.active || f.holding {
		t.Fatalf("Space then a terminal 6: pane %q, host hold %v, Neovim hold %v", m.focusedEditorPane(), m.neovimEditor.capture.active, f.holding)
	}
}

// Keys keep their order across a Space hold. "Z" was sent before the host
// learned of the hold but reaches on_key late (the ZZ/ZQ guards' timeout), and
// "i" arrives from the terminal meanwhile: Z is the target (unbound, so it
// cancels) and i is typed after the hold, entering Insert. Journey 21 failed
// one run in five when the host took i as the target and Z ran natively.
func TestInputSpecHeldKeysKeepTheirOrder(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	setVimMode(t, m, true)
	m.focusEditorPane("query")
	f.startHold("space")
	pumpCaptures(m)
	keys := len(f.keys)
	pressText(m, "i") // from the terminal while Neovim still holds Z
	f.mu.Lock()
	bounced := f.holding
	f.mu.Unlock()
	if !bounced {
		t.Fatal("the hold ended before Neovim bounced Z")
	}
	m.update(editorCapture{"key", "Z"}) // Z reaches on_key after its timeout
	pumpCaptures(m)
	if m.neovimEditor.capture.active || f.holding {
		t.Fatal("the hold did not end")
	}
	if got := f.keys[keys:]; len(got) != 1 || got[0] != "i" || m.focusedEditorPane() != "query" {
		t.Fatalf("after Space Z i, Neovim was typed %q and focus is %q; want i typed in Query", got, m.focusedEditorPane())
	}
}

// Pane numbers sit in the titles; the focused pane's number is the focus
// blue and the others the secondary color, each on a painted background.
func TestInputSpecPaneNumbersShowFocus(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width, m.height = 120, 30
	m.composerEnabled = true
	m.composer().collapsed = false
	for _, focused := range []paneID{paneWorkspaces, paneComposer, paneQuery, paneInputs, paneResponse} {
		m.focusPane(focused)
		frame, _ := m.layout()
		cells := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(frame).Draw(cells, cells.Bounds())
		g := m.requestGeometry()
		at := map[paneID][2]int{paneWorkspaces: {2, 0}, paneComposer: {m.sidebarWidth(), g.y}, paneQuery: {g.x, g.y}, paneInputs: {g.x, g.y + g.split - 1}, paneResponse: {g.responseX(), g.y}}
		for id, p := range at {
			cell := cells.CellAt(p[0], p[1])
			if cell == nil || cell.Content != fmt.Sprint(int(id)) {
				t.Fatalf("focus %v: pane %v number cell %+v", focused, id, cell)
			}
			// Muted on its title's background, or for the focused pane a
			// blue chip.
			next := cells.CellAt(p[0]+1, p[1])
			fg, bg := lipgloss.Color(colors.secondary), next.Style.Bg
			if id == focused {
				fg, bg = lipgloss.Color(colors.onAccent), lipgloss.Color(colors.blue)
			}
			if !reflect.DeepEqual(cell.Style.Fg, fg) || cell.Style.Bg == nil || !reflect.DeepEqual(cell.Style.Bg, bg) {
				t.Fatalf("focus %v: pane %v number fg %v bg %v, want %v on %v", focused, id, cell.Style.Fg, cell.Style.Bg, fg, bg)
			}
		}
	}
}

// The help page names keys only of commands that exist, in both modes; it
// named the removed focus and control-group commands after the Input spec.
func TestInputSpecHelpNamesOnlyExistingCommands(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		m := fixture()
		m.State.VimMode = vim
		known := map[string]bool{}
		for _, c := range editorCommands(vim) {
			known[c.ID] = true
		}
		for _, line := range m.helpLines() {
			for _, id := range line.commands {
				if !known[id] {
					t.Errorf("vim %t: help line %q names the key of missing command %q", vim, line.text, id)
				}
			}
		}
	}
}

// mouse = false in editor-settings.json turns mouse reporting off, even when
// the terminal answered the hover probe, and saving the other preferences
// keeps it (Input spec, Mouse). Absent, it defaults to true.
func TestInputSpecMouseSettingTurnsReportingOff(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, file string
		want       tea.MouseMode
	}{
		{"absent", `{"vim_mode": false}`, tea.MouseModeCellMotion},
		{"true", `{"vim_mode": false, "mouse": true}`, tea.MouseModeCellMotion},
		{"false", `{"vim_mode": false, "mouse": false}`, tea.MouseModeNone},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "editor-settings.json")
			if err := os.WriteFile(path, []byte(c.file), 0600); err != nil {
				t.Fatal(err)
			}
			m := fixture()
			if err := m.attachEditorHost(&neovimEditor{root: root, preferencesPath: path}); err != nil {
				t.Fatal(err)
			}
			if got := m.viewFor("").MouseMode; got != c.want {
				t.Fatalf("mouse mode %v, want %v", got, c.want)
			}
			m.supportsHover = true
			if got := m.viewFor("").MouseMode; c.want == tea.MouseModeNone && got != tea.MouseModeNone {
				t.Fatalf("hover support turned reporting back on: %v", got)
			}
			if err := m.neovimEditor.saveEditorPreferences(true); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var saved map[string]any
			if err := json.Unmarshal(data, &saved); err != nil {
				t.Fatal(err)
			}
			if mouse, ok := saved["mouse"]; c.name == "false" && mouse != false || c.name == "absent" && ok {
				t.Fatalf("saved settings %s: mouse %v (present %t)", data, mouse, ok)
			}
		})
	}
}

// footerSnapshot is what a footer click or its key can change.
type footerSnapshot struct {
	pane     paneID
	text     bool
	overlay  string
	status   string
	active   int
	sidebar  int
	selected int
}

func snapFooter(m *Model) footerSnapshot {
	overlay := ""
	if o := m.topOverlay(); o != nil {
		overlay = fmt.Sprintf("%T", o)
	}
	return footerSnapshot{m.currentPane(), m.textLevel(), overlay, m.status, m.State.Active, m.sidebarWidth(), m.current().Active}
}

// Every footer item is a click target over its own cells, and clicking it
// does what pressing the key it shows does (Input spec, Footer).
func TestInputSpecFooterItemsAreClickable(t *testing.T) {
	t.Parallel()
	scenes := map[string]func(*Model){
		"url text": func(m *Model) {
			m.focusPane(paneRequest)
			m.contentFocus = actRequestUrl
			m.request().url.Focus()
		},
	}
	for _, id := range []paneID{paneWorkspaces, paneRequest, paneRequest, paneComposer, paneQuery, paneInputs, paneResponse} {
		scenes[paneNames[id]] = func(m *Model) { m.focusPane(id) }
	}
	build := func(setup func(*Model)) *Model {
		m := fixture()
		m.width, m.height = 200, 30
		m.composerEnabled = true
		m.State.Workspaces[0].Tabs = append(m.State.Workspaces[0].Tabs, m.State.Workspaces[0].Tabs[0])
		setup(m)
		return m
	}
	for name, setup := range scenes {
		m := build(setup)
		items := m.footerItems()
		if !m.textLevel() && m.currentPane() != paneNames2(name) {
			t.Fatalf("%s: setup reached pane %v", name, m.currentPane())
		}
		_, hits := m.layoutFor(true)
		for i, item := range items {
			var target *hit
			for j := range hits {
				if hits[j].action == actFooterItem && hits[j].index == i {
					target = &hits[j]
				}
			}
			if target == nil || target.width != lipgloss.Width(item.key+" "+item.label) || target.y != m.height-1 {
				t.Errorf("%s: footer item %q has target %+v", name, item.key+" "+item.label, target)
				continue
			}
			press, ok := keyFromBinding(item.press)
			if !ok {
				t.Errorf("%s: footer item %q presses %q, which is no key", name, item.label, item.press)
				continue
			}
			clicked, pressed := build(setup), build(setup)
			clicked.Update(tea.MouseClickMsg{X: target.x + target.width/2, Y: target.y, Button: tea.MouseLeft})
			clicked.Update(tea.MouseReleaseMsg{X: target.x + target.width/2, Y: target.y, Button: tea.MouseLeft})
			pressed.Update(press)
			if got, want := snapFooter(clicked), snapFooter(pressed); got != want {
				t.Errorf("%s: clicking %q gave %+v, pressing %s gave %+v", name, item.key+" "+item.label, got, item.press, want)
			}
		}
	}
}

func paneNames2(name string) paneID {
	for id, n := range paneNames {
		if n == name {
			return paneID(id)
		}
	}
	return paneNone
}

// keyFromBinding round-trips every single-key default the footer can press.
func TestKeyFromBindingRoundTripsDefaults(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		for _, c := range editorCommands(vim) {
			if c.Context != "pane" && c.Context != "anywhere" || c.Keys == "" || strings.Contains(c.Keys, " ") {
				continue
			}
			key, ok := keyFromBinding(c.Keys)
			if got := normalizeEditorKey(key.String()); !ok || got != c.Keys {
				t.Errorf("%s %q: %q (%t)", c.ID, c.Keys, got, ok)
			}
		}
	}
}

// Right-clicking a workspace or tab opens the item menu m opens for that
// item once it is selected (Input spec, Mouse).
func TestInputSpecRightClickOpensTheItemMenu(t *testing.T) {
	t.Parallel()
	build := func() *Model {
		m := fixture()
		m.width, m.height = 120, 30
		m.State.Workspaces = append(m.State.Workspaces, m.State.Workspaces[0])
		m.State.Workspaces[0].Tabs = append(m.State.Workspaces[0].Tabs, m.State.Workspaces[0].Tabs[0])
		return m
	}
	for _, c := range []struct {
		action uiAction
		pane   paneID
		kind   region
	}{{actWorkspace, paneWorkspaces, workspaces}, {actTab, paneRequest, tabs}} {
		clicked := build()
		_, hits := clicked.layout()
		var target *hit
		for i := range hits {
			if hits[i].action == c.action && hits[i].index == 1 {
				target = &hits[i]
			}
		}
		if target == nil {
			t.Fatalf("no %v target for item 1", c.action)
		}
		clicked.Update(tea.MouseClickMsg{X: target.x + 1, Y: target.y, Button: tea.MouseRight})
		menu := clicked.contextMenuOpen()
		if menu == nil {
			t.Fatalf("right-click on %v opened no menu", c.action)
		}
		pressed := build()
		pressed.focusPane(c.pane)
		pressed.selectIndex(1)
		pressed.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
		want := pressed.contextMenuOpen()
		if want == nil || menu.kind != want.kind || menu.index != want.index || menu.kind != c.kind {
			t.Fatalf("right-click menu %+v, m menu %+v", menu, want)
		}
	}
}

// In a native editor, footer clicks act as the keys they show: Send keeps
// typing, F6 Next pane moves on.
func TestInputSpecFooterClicksInAnEditor(t *testing.T) {
	t.Parallel()
	for _, label := range []string{"Send", "Next pane", "Actions"} {
		run := func(click bool) footerSnapshot {
			m, _ := fakeEditorModel(t)
			m.width, m.height = 200, 30
			m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
			m.focusEditorPane("query")
			if !m.textLevel() {
				t.Fatal("Query is not at text level")
			}
			items := m.footerItems()
			index := -1
			for i, item := range items {
				if item.label == label {
					index = i
				}
			}
			if index < 0 {
				t.Fatalf("no %s item in %v", label, items)
			}
			if click {
				_, hits := m.layoutFor(true)
				for _, h := range hits {
					if h.action == actFooterItem && h.index == index {
						m.Update(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
						m.Update(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
					}
				}
			} else {
				key, _ := keyFromBinding(items[index].press)
				m.Update(key)
			}
			pumpCaptures(m)
			return snapFooter(m)
		}
		if got, want := run(true), run(false); got != want {
			t.Errorf("clicking %s gave %+v, its key gave %+v", label, got, want)
		}
	}
}

// U8: the Response header reads "200 · 412 ms · 1.3 MB · 2 errors". When it
// does not fit, the time goes first, then the size, then the error count; the
// status is cut only once the size is gone.
func TestResponseHeaderFormatAndFit(t *testing.T) {
	t.Parallel()
	ok := &responseSnapshot{Status: "200 OK", Duration: 412 * time.Millisecond, BodyBytes: 1_300_000, GraphQLErrors: true, GraphQLErrorCount: 2}
	cases := []struct {
		name  string
		setup func(*requestLayout)
		width int
		want  string
	}{
		{"full", func(r *requestLayout) { r.responseSnapshot, r.responseAvailable = ok, true }, 80, "200 · 412 ms · 1.3 MB · 2 errors"},
		{"time goes first", func(r *requestLayout) { r.responseSnapshot, r.responseAvailable = ok, true }, 31, "200 · 1.3 MB · 2 errors"},
		{"then the size", func(r *requestLayout) { r.responseSnapshot, r.responseAvailable = ok, true }, 20, "200 · 2 errors"},
		{"status only", func(r *requestLayout) { r.responseSnapshot, r.responseAvailable = ok, true }, 5, "200"},
		{"one error, seconds, bytes", func(r *requestLayout) {
			r.responseSnapshot = &responseSnapshot{Status: "500 Internal Server Error", Duration: 2345 * time.Millisecond, BodyBytes: 512, GraphQLErrors: true, GraphQLErrorCount: 1}
			r.responseAvailable = true
		}, 80, "500 · 2.3 s · 512 B · 1 error"},
		{"kilobytes, old snapshot without a count", func(r *requestLayout) {
			r.responseSnapshot = &responseSnapshot{Status: "200 OK", Duration: 9 * time.Millisecond, BodyBytes: 4_200, GraphQLErrors: true}
			r.responseAvailable = true
		}, 80, "200 · 9 ms · 4.2 kB · errors"},
		{"failed keeps the previous facts", func(r *requestLayout) {
			r.responseSnapshot, r.responseAvailable, r.responsePhase = ok, true, attemptFailed
		}, 80, "Failed — previous 200 · 412 ms · 1.3 MB · 2 errors"},
		{"failed fits before its size", func(r *requestLayout) {
			r.responseSnapshot, r.responseAvailable, r.responsePhase = ok, true, attemptFailed
		}, 26, "Failed — previous 200"},
		{"failed status cut last", func(r *requestLayout) {
			r.responseSnapshot, r.responseAvailable, r.responsePhase = ok, true, attemptFailed
		}, 12, "Failed — pr…"},
		{"failed with nothing before", func(r *requestLayout) { r.responsePhase = attemptFailed }, 80, "Failed"},
		{"not sent", func(r *requestLayout) {}, 80, "Not sent"},
	}
	for _, c := range cases {
		r := &requestLayout{}
		c.setup(r)
		if got := r.responseHeader(c.width); got != c.want || lipgloss.Width(got) > c.width {
			t.Errorf("%s at %d: %q, want %q", c.name, c.width, got, c.want)
		}
	}
}

// U8: the response header is shown once, in the status bar's left end,
// with as much of it as fits a third of the bar (18 to 32 cells); it opens the details on
// click. The Response title row and the right-hand status do not repeat it.
func TestResponseStatusIsShownOnce(t *testing.T) {
	for width, want := range map[int]string{100: "200 · 1.3 MB · 2 errors", 160: "200 · 412 ms · 1.3 MB · 2 errors", 220: "200 · 412 ms · 1.3 MB · 2 errors"} {
		m := hostFixture(t)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		r := m.request()
		r.responseSnapshot = &responseSnapshot{Status: "200 OK", Duration: 412 * time.Millisecond, BodyBytes: 1_300_000, GraphQLErrors: true, GraphQLErrorCount: 2}
		r.responseAvailable, r.responseStatus, m.status = true, "200 OK", "200 OK"
		f := m.frameCells()
		_, hits := m.layout()
		side := m.sidebarWidth()
		header := r.responseHeader(m.footerResponseWidth())
		if header != want {
			t.Fatalf("width %d: footer header %q, want %q", width, header, want)
		}
		if got := cellsAt(f, side, m.height-1, lipgloss.Width(header)); got != header {
			t.Fatalf("width %d: footer starts %q, want %q", width, got, header)
		}
		if h := hitAt(hits, tea.Mouse{X: side, Y: m.height - 1}); h == nil || h.action != actResponseDetails {
			t.Fatalf("width %d: the footer header is not a details target", width)
		}
		g := m.requestGeometry()
		if row := cellsAt(f, g.responseX(), g.y, g.response); strings.Contains(row, "200") {
			t.Fatalf("width %d: the Response title row repeats the status: %q", width, row)
		}
		if right := cellsAt(f, side+lipgloss.Width(header), m.height-1, m.width-side-lipgloss.Width(header)); strings.Contains(right, "200 OK") {
			t.Fatalf("width %d: the right of the status bar repeats the status: %q", width, right)
		}
	}
}

// F7 says what it did wherever it is pressed: outside an editor nothing else
// on screen changes (every input gives instant feedback).
func TestInputSpecVimToggleShowsItsState(t *testing.T) {
	t.Parallel()
	m, _ := fakeEditorModel(t)
	m.focusPane(paneWorkspaces)
	press(m, tea.KeyF7, 0)
	if !m.State.VimMode || m.status != "Vim mode on" {
		t.Fatalf("F7: Vim %v, status %q", m.State.VimMode, m.status)
	}
	press(m, tea.KeyF7, 0)
	if m.State.VimMode || m.status != "Vim mode off" {
		t.Fatalf("F7 again: Vim %v, status %q", m.State.VimMode, m.status)
	}
}

// Opening the palette builds no tab rows: they are found only once a query
// is typed, and with thousands of tabs building them delayed the palette
// (2.3 ms of Update in Ghostty). Typing still finds a tab.
func TestPaletteListsTabsOnlyForAQuery(t *testing.T) {
	t.Parallel()
	m := fixture()
	for i := 0; i < 2000; i++ {
		m.current().Tabs = append(m.current().Tabs, Tab{Name: fmt.Sprintf("Bulk %04d", i)})
	}
	m.openPalette(false)
	d, ok := m.topOverlay().(*paletteDialog)
	if !ok {
		t.Fatal("no palette")
	}
	if d.tabs != nil {
		t.Fatalf("opening the palette built %d tab rows", len(d.tabs))
	}
	pressText(m, "Bulk 1234")
	found := false
	for _, item := range d.visible() {
		if p := item.(paletteItem); p.command == "" && p.title == "Bulk 1234" {
			found = true
		}
	}
	if !found {
		t.Fatal("typing a tab name did not find it")
	}
}

// Each palette filters a list of its own: a query typed in one leaves the
// next palette showing every command.
func TestPaletteStartsUnfilteredAfterAQuery(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.openPalette(false)
	all := len(m.topOverlay().(*paletteDialog).visible())
	pressText(m, "Go to Q")
	if n := len(m.topOverlay().(*paletteDialog).visible()); n == 0 || n >= all {
		t.Fatalf("the query left %d of %d rows", n, all)
	}
	press(m, tea.KeyEscape, 0)
	m.openPalette(false)
	d := m.topOverlay().(*paletteDialog)
	if n := len(d.visible()); n != all {
		t.Fatalf("the next palette shows %d rows, want %d", n, all)
	}
	if d.list.FilterValue() != "" {
		t.Fatalf("the next palette's filter is %q", d.list.FilterValue())
	}
}

// Help's Start page names F6, the pane key that works in every pane: since
// text panes take typing on focus, Tab and the number keys type there and
// Esc no longer leaves an editor (Input spec, Text panes).
func TestInputSpecHelpNamesTheKeyThatLeavesATextPane(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		m := fixture()
		m.State.VimMode = vim
		found := false
		for _, line := range m.helpLines() {
			for _, id := range line.commands {
				found = found || id == "pane_next_f6"
			}
		}
		if !found {
			t.Errorf("vim %t: help's Start page does not name F6 (pane_next_f6)", vim)
		}
	}
}
