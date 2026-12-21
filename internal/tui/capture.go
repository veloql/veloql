package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	ed "github.com/veloql/veloql/internal/editor"
)

// Neovim decides the level changes that depend on its mode: default-mode
// Esc with nothing to dismiss, and Vim Normal Space and Ctrl+W, are mappings
// in the profile that notify veloql_capture and start holding keys. Keys the
// host had already sent come back as "key" notifications instead of being
// typed; the host acts, releases the hold, and at "end" replays the bounced
// keys and then the keys that arrived from the terminal meanwhile, in order.
type editorCapture struct{ kind, key string }

type editorKeyCapture struct {
	active   bool
	mode     string // "leave", "space" or "window"
	consumed bool   // the space or window key has run
	bounced  []string
	direct   []tea.KeyPressMsg
}

func (p *neovimEditor) receiveCapture(kind, key string) {
	p.captures <- editorCapture{kind, key}
}

// receiveEditorCapture applies one veloql_capture notification.
func (m *Model) receiveEditorCapture(v editorCapture) tea.Cmd {
	p := m.neovimEditor
	c := &p.capture
	switch v.kind {
	case "leave":
		// Esc with nothing to dismiss: an editor keeps focus (there is no
		// pane level to leave to); the environment editor closes, as a
		// dialog does.
		*c = editorKeyCapture{active: true, mode: "leave", consumed: true}
		var cmd tea.Cmd
		if m.environmentEditorOpen() != nil {
			cmd = m.closeEnvironmentEditor()
		}
		p.client.Post(ed.FnReleaseCapture)
		return cmd
	case "space", "window":
		*c = editorKeyCapture{active: true, mode: v.kind}
		if v.kind == "space" {
			m.status = "Pane key…"
		}
	case "key":
		if !c.active {
			return nil
		}
		if c.consumed {
			c.bounced = append(c.bounced, v.key)
			return nil
		}
		c.consumed = true
		var cmd tea.Cmd
		if key, ok := keyFromNotation(v.key); ok {
			if c.mode == "space" {
				cmd = m.spaceKey(key)
			} else {
				cmd = m.windowKey(key)
			}
		}
		if m.status == "Pane key…" {
			m.status = "Ready"
		}
		p.client.Post(ed.FnReleaseCapture)
		return cmd
	case "end":
		held := *c
		*c = editorKeyCapture{}
		cmds := []tea.Cmd{}
		replay := func(key tea.KeyPressMsg) {
			_, cmd := m.update(key)
			cmds = append(cmds, cmd)
		}
		for _, notation := range held.bounced {
			if key, ok := keyFromNotation(notation); ok {
				replay(key)
			}
		}
		for _, key := range held.direct {
			replay(key)
		}
		return tea.Batch(cmds...)
	}
	return nil
}

// heldKey takes a key from the terminal while a hold is on, and reports
// whether it kept it. Until the Space or Ctrl+W target is known, the key goes
// to Neovim as usual: keys sent before it may still be on their way (a "Z"
// waits for the ZZ and ZQ guards' timeout), and Neovim bounces them all back
// in the order typed, so the first bounced key is the target. After the
// target, and during a leave hold, keys wait for "end".
func (m *Model) heldKey(key tea.KeyPressMsg) (bool, tea.Cmd) {
	c := &m.neovimEditor.capture
	if c.mode != "leave" && !c.consumed {
		return false, nil
	}
	c.direct = append(c.direct, key)
	return true, nil
}

// spaceKey runs the pane key after Vim Normal Space once. Esc and unbound
// keys cancel.
func (m *Model) spaceKey(key tea.KeyPressMsg) tea.Cmd {
	if c := m.paneCommand("pane", normalizeEditorKey(key.String())); c != nil {
		return m.runPaneCommand(*c)
	}
	return nil
}

// leaderKey runs the key after Ctrl+O (pane_key) once as a pane key, the way
// Vim Normal Space does, but from any pane, a text pane included: the one
// path to the single-letter commands while typing. Esc and unbound keys
// cancel; a repeated Ctrl+O cancels too.
func (m *Model) leaderKey(key tea.KeyPressMsg) tea.Cmd {
	m.leaderPending = false
	if m.status == "Pane key…" {
		m.status = "Ready"
	}
	if c := m.paneCommand("anywhere", normalizeEditorKey(key.String())); c != nil && c.ID == "pane_key" {
		return nil
	}
	return m.spaceKey(key)
}

// paneKeyPending reports whether the next key runs as a pane key: after
// Ctrl+O, or Vim Normal Space before its key.
func (m *Model) paneKeyPending() bool {
	if m.leaderPending {
		return true
	}
	p := m.neovimEditor
	return p != nil && p.capture.active && p.capture.mode == "space" && !p.capture.consumed
}

// windowKey runs the window command after Vim Normal Ctrl+W.
func (m *Model) windowKey(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "w":
		return m.stepPane(1)
	case "W", "shift+w":
		return m.stepPane(-1)
	case "h", "j", "k", "l":
		if id := m.nearestPane(key.String()); id != paneNone {
			return m.focusPane(id)
		}
	case "q":
		if m.environmentEditorOpen() != nil {
			return m.closeEnvironmentEditor()
		}
	}
	return nil
}

// keyFromNotation is the key press of one Neovim keytrans() key, such as
// "a", "E", "<Tab>", "<C-J>" or "<S-F10>".
func keyFromNotation(s string) (tea.KeyPressMsg, bool) {
	if s == "" {
		return tea.KeyPressMsg{}, false
	}
	if !strings.HasPrefix(s, "<") || len(s) == 1 {
		r, size := utf8.DecodeRuneInString(s)
		if size != len(s) {
			return tea.KeyPressMsg{}, false
		}
		return printableKey(r, 0), true
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(s, "<"), ">")
	var mod tea.KeyMod
	for len(inner) > 2 && inner[1] == '-' {
		switch inner[0] {
		case 'C':
			mod |= tea.ModCtrl
		case 'S':
			mod |= tea.ModShift
		case 'M', 'A':
			mod |= tea.ModAlt
		case 'D':
			mod |= tea.ModSuper
		default:
			return tea.KeyPressMsg{}, false
		}
		inner = inner[2:]
	}
	names := map[string]rune{
		"Space": tea.KeySpace, "Esc": tea.KeyEscape, "Tab": tea.KeyTab, "CR": tea.KeyEnter, "Enter": tea.KeyEnter, "BS": tea.KeyBackspace,
		"Del": tea.KeyDelete, "Insert": tea.KeyInsert, "Up": tea.KeyUp, "Down": tea.KeyDown, "Left": tea.KeyLeft, "Right": tea.KeyRight,
		"Home": tea.KeyHome, "End": tea.KeyEnd, "PageUp": tea.KeyPgUp, "PageDown": tea.KeyPgDown,
	}
	printable := map[string]rune{"lt": '<', "Bslash": '\\', "Bar": '|'}
	if r, ok := printable[inner]; ok {
		return printableKey(r, mod), true
	}
	if code, ok := names[inner]; ok {
		k := tea.KeyPressMsg{Code: code, Mod: mod}
		if code == tea.KeySpace && mod == 0 {
			k.Text = " "
		}
		return k, true
	}
	var n int
	if len(inner) > 1 && inner[0] == 'F' {
		for _, d := range inner[1:] {
			if d < '0' || d > '9' {
				return tea.KeyPressMsg{}, false
			}
			n = n*10 + int(d-'0')
		}
		if n >= 1 && n <= 20 {
			return tea.KeyPressMsg{Code: tea.KeyF1 + rune(n-1), Mod: mod}, true
		}
		return tea.KeyPressMsg{}, false
	}
	if r, size := utf8.DecodeRuneInString(inner); size == len(inner) {
		return printableKey(r, mod), true
	}
	return tea.KeyPressMsg{}, false
}

// keyFromBinding is the key press of one normalized binding, such as "s",
// "shift+e", "ctrl+j", "f5" or "shift+tab". A chord is not one key.
func keyFromBinding(s string) (tea.KeyPressMsg, bool) {
	if s == "" || strings.Contains(s, " ") {
		return tea.KeyPressMsg{}, false
	}
	if utf8.RuneCountInString(s) == 1 {
		return keyFromNotation(s)
	}
	parts := strings.Split(s, "+")
	if last := len(parts) - 1; last > 0 && parts[last] == "" {
		parts = append(parts[:last-1], "+") // "ctrl++"
	}
	name := parts[len(parts)-1]
	mods := parts[:len(parts)-1]
	if len(mods) == 1 && mods[0] == "shift" && utf8.RuneCountInString(name) == 1 && unicode.IsLower([]rune(name)[0]) {
		return keyFromNotation(strings.ToUpper(name))
	}
	prefix := ""
	for _, mod := range mods {
		letter, ok := map[string]string{"ctrl": "C-", "alt": "M-", "shift": "S-", "super": "D-"}[mod]
		if !ok {
			return tea.KeyPressMsg{}, false
		}
		prefix += letter
	}
	names := map[string]string{"enter": "CR", "tab": "Tab", "esc": "Esc", "space": "Space", "backspace": "BS", "delete": "Del", "insert": "Insert",
		"up": "Up", "down": "Down", "left": "Left", "right": "Right", "home": "Home", "end": "End", "pgup": "PageUp", "pgdown": "PageDown", "<": "lt"}
	if n, ok := names[name]; ok {
		name = n
	} else if len(name) > 1 && name[0] == 'f' {
		name = "F" + name[1:]
	} else if utf8.RuneCountInString(name) != 1 {
		return tea.KeyPressMsg{}, false
	}
	return keyFromNotation("<" + prefix + name + ">")
}

func printableKey(r rune, mod tea.KeyMod) tea.KeyPressMsg {
	if mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) != 0 {
		return tea.KeyPressMsg{Code: unicode.ToLower(r), Mod: mod}
	}
	if unicode.IsUpper(r) {
		return tea.KeyPressMsg{Code: unicode.ToLower(r), ShiftedCode: r, Text: string(r), Mod: tea.ModShift}
	}
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}
