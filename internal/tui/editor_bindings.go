package tui

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// One command catalogue drives the dialog, dry-run tester and live routing.
// Native Vim defaults are passed through; only explicit customizations map them.
type editorCommand struct{ ID, Label, Context, Keys, Native string }
type editorBindingProfiles struct {
	Nonmodal map[string]string `json:"nonmodal,omitempty"`
	Vim      map[string]string `json:"vim,omitempty"`
	Global   map[string]string `json:"global,omitempty"`
}

func (p editorBindingProfiles) forMode(vim bool) map[string]string {
	profile := p.Nonmodal
	if vim {
		profile = p.Vim
	}
	if len(p.Global) == 0 {
		return profile
	}
	merged := cloneBindings(profile)
	for key, value := range p.Global {
		merged[key] = value
	}
	return merged
}

// dropUnknown removes saved overrides for command IDs this version does not
// have (old nav:* entries, commands the Input spec replaced). They are
// ignored, and the next save leaves them out.
func (p *editorBindingProfiles) dropUnknown() {
	for _, entry := range []struct {
		profile map[string]string
		vim     bool
	}{{p.Nonmodal, false}, {p.Vim, true}, {p.Global, false}} {
		for id := range entry.profile {
			if !knownCommand(id, entry.vim) {
				delete(entry.profile, id)
			}
		}
	}
}

// renumberPanes moves saved pane-number overrides from the seven-pane
// numbering to the six panes after Tabs and the request bar merged into
// Request (Saved bindings): 3, which landed in the URL, becomes focus_url;
// 4–7 become 3–6; 1 and 2 keep their panes. A key keeps its target.
func (p *editorBindingProfiles) renumberPanes() {
	moves := [][2]string{{"pane_3", "focus_url"}, {"pane_4", "pane_3"}, {"pane_5", "pane_4"}, {"pane_6", "pane_5"}, {"pane_7", "pane_6"}}
	for _, profile := range []map[string]string{p.Nonmodal, p.Vim, p.Global} {
		if profile == nil {
			continue
		}
		old := map[string]string{}
		for _, move := range moves {
			if key, ok := profile[move[0]]; ok {
				old[move[0]] = key
				delete(profile, move[0])
			}
		}
		for _, move := range moves {
			if key, ok := old[move[0]]; ok {
				profile[move[1]] = key
			}
		}
	}
}

func knownCommand(id string, vim bool) bool {
	for _, c := range editorCommands(vim) {
		if c.ID == id {
			return true
		}
	}
	return false
}

func (p *editorBindingProfiles) normalizeShared() {
	if _, ok := p.Global["request_preview"]; !ok {
		value, found := p.Nonmodal["request_preview"]
		if !found {
			value, found = p.Vim["request_preview"]
		}
		if found {
			if p.Global == nil {
				p.Global = map[string]string{}
			}
			p.Global["request_preview"] = value
		}
	}
	delete(p.Nonmodal, "request_preview")
	delete(p.Vim, "request_preview")
}

// The command table is a constant of the program, so it is built once. Callers
// must treat it as read-only; the clipped capacity makes an append copy.
var editorCommandTables = [2][]editorCommand{
	slices.Clip(buildEditorCommands(false)),
	slices.Clip(buildEditorCommands(true)),
}

func editorCommands(vim bool) []editorCommand {
	if vim {
		return editorCommandTables[1]
	}
	return editorCommandTables[0]
}

// hasChordPrefix reports whether keys is a longer chord that starts with
// sequence followed by a space, without building that string.
func hasChordPrefix(keys, sequence string) bool {
	return len(keys) > len(sequence) && keys[len(sequence)] == ' ' && keys[:len(sequence)] == sequence
}

// The pane and Anywhere commands, in the Input spec's order (the palette lists
// them this way). A command holds one key sequence, so each alias is a command
// of its own. Pane keys apply outside text panes; Anywhere keys are handled before
// a text field or Neovim sees the key (docs/spec.md).
func paneCommands(vim bool) []editorCommand {
	c := []editorCommand{
		{"send", "Send request", "pane", "s", ""}, {"send_ctrl_j", "Send request (Ctrl+J)", "anywhere", "ctrl+j", ""}, {"send_f5", "Send request (F5)", "anywhere", "f5", ""}, {"send_ctrl_enter", "Send request (Ctrl+Enter)", "anywhere", "ctrl+enter", ""},
		{"cancel_request", "Cancel request", "pane", "c", ""},
		{"palette", "Command palette", "pane", ":", ""}, {"palette_ctrl_k", "Command palette (Ctrl+K)", "anywhere", "ctrl+k", ""},
		{"switcher", "Switch tabs", "pane", "/", ""},
		{"help", "Keys for this pane", "pane", "?", ""}, {"help_f1", "Help (F1)", "anywhere", "f1", ""},
		{"pane_next", "Next pane", "pane", "tab", ""}, {"pane_prev", "Previous pane", "pane", "shift+tab", ""}, {"pane_next_f6", "Next pane (F6)", "anywhere", "f6", ""}, {"pane_prev_f6", "Previous pane (Shift+F6)", "anywhere", "shift+f6", ""},
	}
	if !vim {
		// Vim mode has Normal Space for this and keeps Insert Ctrl-O.
		c = append(c, editorCommand{"pane_key", "Pane key: run the next key as a pane key, even while typing", "anywhere", "ctrl+o", ""})
	}
	for i, name := range paneNames[1:] {
		c = append(c, editorCommand{fmt.Sprintf("pane_%d", i+1), "Go to " + name, "pane", fmt.Sprint(i + 1), ""})
	}
	c = append(c, editorCommand{"new_item", "New workspace or tab", "pane", "n", ""})
	if !vim {
		c = append(c, editorCommand{"new_item_ctrl_t", "New workspace or tab (Ctrl+T)", "pane", "ctrl+t", ""}, editorCommand{"new_item_ctrl_n", "New workspace or tab (Ctrl+N)", "pane", "ctrl+n", ""})
	}
	c = append(c, editorCommand{"close_item", "Close workspace or tab", "pane", "x", ""})
	if !vim {
		c = append(c, editorCommand{"close_item_ctrl_w", "Close workspace or tab (Ctrl+W)", "pane", "ctrl+w", ""})
	}
	c = append(c, editorCommand{"reopen_item", "Reopen the last closed workspace or tab", "pane", "z", ""})
	return append(c,
		editorCommand{"rename_item", "Rename workspace or tab", "pane", "r", ""}, editorCommand{"rename_item_f2", "Rename workspace or tab (F2)", "pane", "f2", ""},
		editorCommand{"item_menu", "Item actions", "pane", "m", ""}, editorCommand{"item_menu_shift_f10", "Item actions (Shift+F10)", "pane", "shift+f10", ""},
		editorCommand{"prev_tab", "Previous request", "pane", "[", ""}, editorCommand{"next_tab", "Next request", "pane", "]", ""},
		editorCommand{"prev_tab_alt", "Previous request (Ctrl+PgUp)", "pane", "ctrl+pgup", ""}, editorCommand{"next_tab_alt", "Next request (Ctrl+PgDn)", "pane", "ctrl+pgdown", ""},
		editorCommand{"move_earlier", "Move earlier", "pane", "{", ""}, editorCommand{"move_later", "Move later", "pane", "}", ""},
		editorCommand{"focus_url", "Go to the URL", "pane", "u", ""},
		editorCommand{"operation", "Choose the operation Send runs", "pane", "o", ""},
		editorCommand{"environment", "Select workspace environment", "pane", "e", ""}, editorCommand{"environments", "Edit global environments", "pane", "shift+e", ""},
		editorCommand{"request_preview", "Toggle resolved environment values", "pane", "p", ""},
		editorCommand{"sidebar", "Toggle sidebar", "pane", "b", ""},
		editorCommand{"layout_next", "Next layout", "pane", "+", ""}, editorCommand{"layout_prev", "Previous layout", "pane", "_", ""},
		editorCommand{"vim", "Toggle Vim mode", "anywhere", "f7", ""},
		editorCommand{"keys", "Keybindings", "anywhere", "f9", ""},
		editorCommand{"quit", "Quit VeloQL", "pane", "q", ""}, editorCommand{"quit_ctrl_q", "Quit VeloQL (Ctrl+Q)", "pane", "ctrl+q", ""}, editorCommand{"quit_ctrl_c", "Quit, or cancel a running request (Ctrl+C)", "pane", "ctrl+c", ""},
		// Palette entries with no default key.
		editorCommand{"focus_variables", "Edit Variables", "pane", "", ""}, editorCommand{"focus_headers", "Edit Headers", "pane", "", ""}, editorCommand{"focus_response", "Focus Response", "pane", "", ""},
		editorCommand{"request_inspect", "Open resolved request", "pane", "", ""}, editorCommand{"response_details", "Open response details", "pane", "", ""}, editorCommand{"task_layouts", "Choose remembered task layout", "pane", "", ""},
		editorCommand{"request_history", "Request history", "pane", "", ""}, editorCommand{"copy_curl", "Copy as cURL", "pane", "", ""}, editorCommand{"import_curl", "Import cURL", "pane", "", ""},
		editorCommand{"tour", "Take the tour", "pane", "", ""},
	)
}

func buildEditorCommands(vim bool) []editorCommand {
	c := paneCommands(vim)
	comment := editorCommand{"comment", "Toggle line comment", "editor", "ctrl+/", ""}
	if vim {
		c = append(c, comment)
		c = append(c, editorCommand{"hover", "Hover documentation", "editor", "f2", ""}, editorCommand{"diagnostic", "Diagnostic details", "editor", "f3", ""}, editorCommand{"complete", "Request suggestions", "insert", "", ""}, editorCommand{"complete_space", "Request suggestions (Ctrl+Space)", "insert", "ctrl+space", ""}, editorCommand{"newline", "New line / accept suggestion", "insert", "enter", ""}, editorCommand{"indent", "Indent / accept suggestion", "insert", "tab", ""}, editorCommand{"unindent", "Unindent / previous snippet", "insert", "shift+tab", ""})
		for _, row := range []editorCommand{
			{"vim_insert", "Insert before cursor", "normal", "i", "i"}, {"vim_append", "Append after cursor", "normal", "a", "a"}, {"vim_insert_line", "Insert at line start", "normal", "shift+i", "I"}, {"vim_append_line", "Append at line end", "normal", "shift+a", "A"},
			{"vim_normal", "Return to Normal mode", "insert", "esc", "<Esc>"}, {"vim_normal_visual", "Leave Visual mode", "visual", "esc", "<Esc>"}, {"vim_visual", "Visual selection", "normal", "v", "v"}, {"vim_visual_line", "Select line", "normal", "shift+v", "V"},
			{"vim_left", "Move left", "normal", "h", "h"}, {"vim_down", "Move down", "normal", "j", "j"}, {"vim_up", "Move up", "normal", "k", "k"}, {"vim_right", "Move right", "normal", "l", "l"},
			{"vim_word", "Next word", "normal", "w", "w"}, {"vim_back_word", "Previous word", "normal", "b", "b"}, {"vim_word_end", "End of word", "normal", "e", "e"}, {"vim_line_start", "Start of line", "normal", "0", "0"}, {"vim_line_end", "End of line", "normal", "$", "$"},
			{"vim_top", "Start of buffer", "normal", "g g", "gg"}, {"vim_bottom", "End of buffer", "normal", "shift+g", "G"}, {"vim_open", "Open line below", "normal", "o", "o"}, {"vim_open_above", "Open line above", "normal", "shift+o", "O"},
			{"vim_delete", "Delete operator", "normal", "d", "d"}, {"vim_delete_line", "Delete line", "normal", "d d", "dd"}, {"vim_change", "Change operator", "normal", "c", "c"}, {"vim_yank", "Yank operator", "normal", "y", "y"}, {"vim_yank_line", "Yank line", "normal", "y y", "yy"},
			{"vim_paste", "Paste after", "normal", "p", "p"}, {"vim_paste_before", "Paste before", "normal", "shift+p", "P"}, {"vim_delete_char", "Delete character", "normal", "x", "x"}, {"vim_undo", "Undo", "normal", "u", "u"}, {"vim_redo", "Redo", "normal", "ctrl+r", "<C-r>"},
			{"vim_page_forward", "Page forward", "normal", "ctrl+f", "<C-f>"}, {"vim_search", "Search forward", "normal", "/", "/"}, {"vim_next", "Next search match", "normal", "n", "n"}, {"vim_prev", "Previous search match", "normal", "shift+n", "N"}, {"vim_join", "Join lines", "normal", "shift+j", "J"},
		} {
			c = append(c, row)
		}
		return c
	}
	for _, row := range []editorCommand{
		{"select_all", "Select all", "editor", "ctrl+a", ""}, {"copy", "Copy selection", "editor", "ctrl+c", ""}, {"cut", "Cut selection", "editor", "ctrl+x", ""}, {"paste", "Paste", "editor", "ctrl+v", ""},
		{"undo", "Undo", "editor", "ctrl+z", ""}, {"redo", "Redo", "editor", "ctrl+y", ""}, {"redo_alt", "Redo (alternate)", "editor", "ctrl+shift+z", ""}, {"save", "Save", "editor", "ctrl+s", ""},
		{"find", "Find", "editor", "ctrl+f", ""}, {"replace", "Replace", "editor", "ctrl+h", ""}, {"goto", "Go to line", "editor", "ctrl+g", ""}, {"next_match", "Next match", "editor", "f3", ""}, {"prev_match", "Previous match", "editor", "shift+f3", ""},
		{"complete", "Request suggestions", "editor", "ctrl+space", ""}, {"complete_alt", "Request suggestions (fallback)", "editor", "ctrl+e", ""}, {"hover", "Hover documentation", "editor", "f12", ""}, {"diagnostic", "Diagnostic details", "editor", "ctrl+shift+m", ""},
		{"next_error", "Next diagnostic", "editor", "f8", ""}, {"prev_error", "Previous diagnostic", "editor", "shift+f8", ""}, {"rename", "Rename symbol", "editor", "f2", ""},
		{"format", "Format document", "editor", "alt+shift+f", ""}, {"format_alt", "Format document (fallback)", "editor", "f10", ""}, comment,
		{"line_select", "Select line", "editor", "ctrl+l", ""}, {"line_move_up", "Move line up", "editor", "alt+up", ""}, {"line_move_down", "Move line down", "editor", "alt+down", ""}, {"line_copy_up", "Copy line up", "editor", "alt+shift+up", ""}, {"line_copy_down", "Copy line down", "editor", "alt+shift+down", ""},
		{"left", "Move left", "editor", "left", ""}, {"right", "Move right", "editor", "right", ""}, {"up", "Move up", "editor", "up", ""}, {"down", "Move down", "editor", "down", ""}, {"word_left", "Previous word", "editor", "ctrl+left", ""}, {"word_right", "Next word", "editor", "ctrl+right", ""},
		{"select_left", "Select left", "editor", "shift+left", ""}, {"select_right", "Select right", "editor", "shift+right", ""}, {"select_up", "Select up", "editor", "shift+up", ""}, {"select_down", "Select down", "editor", "shift+down", ""}, {"select_word_left", "Select previous word", "editor", "ctrl+shift+left", ""}, {"select_word_right", "Select next word", "editor", "ctrl+shift+right", ""},
		{"home", "Start of line", "editor", "home", ""}, {"end", "End of line", "editor", "end", ""}, {"top", "Start of document", "editor", "ctrl+home", ""}, {"bottom", "End of document", "editor", "ctrl+end", ""}, {"select_home", "Select to line start", "editor", "shift+home", ""}, {"select_end", "Select to line end", "editor", "shift+end", ""}, {"select_top", "Select to document start", "editor", "ctrl+shift+home", ""}, {"select_bottom", "Select to document end", "editor", "ctrl+shift+end", ""},
		{"backspace", "Delete backward", "editor", "backspace", ""}, {"delete", "Delete forward", "editor", "delete", ""}, {"delete_word_left", "Delete previous word", "editor", "ctrl+backspace", ""}, {"delete_word_right", "Delete next word", "editor", "ctrl+delete", ""},
		{"newline", "New line / accept suggestion", "editor", "enter", ""}, {"indent", "Indent / accept suggestion", "editor", "tab", ""}, {"unindent", "Unindent", "editor", "shift+tab", ""}, {"dismiss", "Dismiss popup or selection, then leave to the pane", "editor", "esc", ""},
		{"page_up", "Page up", "editor", "pgup", ""}, {"page_down", "Page down", "editor", "pgdown", ""}, {"format_linux", "Format document (Linux)", "editor", "ctrl+shift+i", ""},
	} {
		c = append(c, row)
	}
	return c
}
func effectiveKey(c editorCommand, overrides map[string]string) string {
	if c.ID == "keys" {
		return "f9" // always reachable: it recovers the keybindings dialog
	}
	if key, ok := overrides[c.ID]; ok {
		return key
	}
	// A default never steals a saved custom shortcut (Input spec, Migrating
	// saved bindings): it yields when a saved override takes the same key.
	// Native Vim keys do not yield; a clash with them is a conflict.
	if c.Keys != "" && c.Native == "" {
		for id, assigned := range overrides {
			if id != c.ID && assigned == c.Keys {
				return ""
			}
		}
	}
	return c.Keys
}

// contextMatches: a command of context command applies where keys arrive in
// context. Anywhere keys apply at every level; editor keys in every editor
// context of both modes (Vim's insert, normal and visual included).
func contextMatches(command, context string) bool {
	return command == "anywhere" || command == context || command == "editor" && editorContext(context)
}

func editorContext(context string) bool {
	return context == "editor" || context == "insert" || context == "normal" || context == "visual"
}

// contextsOverlap: keys of the two contexts can arrive at the same time.
func contextsOverlap(a, b string) bool {
	return a == b || a == "anywhere" || b == "anywhere" || a == "editor" && editorContext(b) || b == "editor" && editorContext(a)
}
func resolveEditorBinding(vim bool, overrides map[string]string, context, sequence string, live bool) (*editorCommand, bool) {
	var exact *editorCommand
	prefix := false
	commands := editorCommands(vim)
	for i := range commands {
		c := commands[i]
		if !contextMatches(c.Context, context) || live && c.Native != "" {
			continue
		}
		key := effectiveKey(c, overrides)
		if key == "" {
			continue
		}
		if key == sequence {
			exact = &commands[i] // read-only table entry; no per-key copy
		}
		if hasChordPrefix(key, sequence) {
			prefix = true
		}
	}
	return exact, prefix
}
func normalizeEditorKey(key string) string {
	if key == "ctrl+_" {
		return "ctrl+/"
	}
	if key == "ctrl+@" || key == "ctrl+space" {
		return "ctrl+space"
	}
	if len(key) == 1 && key[0] >= 'A' && key[0] <= 'Z' {
		return "shift+" + strings.ToLower(key)
	}
	return key
}
func validateEditorBindings(vim bool, overrides map[string]string) error {
	commands := editorCommands(vim)
	known := map[string]bool{}
	for _, c := range commands {
		known[c.ID] = true
	}
	for id := range overrides {
		if !known[id] {
			return fmt.Errorf("unknown command %q", id)
		}
	}
	for i, a := range commands {
		ak := effectiveKey(a, overrides)
		if ak == "" {
			continue
		}
		if len(strings.Fields(ak)) > 2 {
			return fmt.Errorf("%s: use one key or a two-key chord", a.Label)
		}
		for _, stroke := range strings.Fields(ak) {
			if !validBindingStroke(stroke) {
				return fmt.Errorf("%s: invalid key %q", a.Label, stroke)
			}
			if stroke == "f9" && a.ID != "keys" {
				return fmt.Errorf("F9 is reserved to recover the keybindings dialog")
			}
		}
		if ak != strings.Join(strings.Fields(ak), " ") {
			return fmt.Errorf("%s: invalid key spacing", a.Label)
		}
		if ak == "f9" && a.ID != "keys" {
			return fmt.Errorf("F9 is reserved to recover the keybindings dialog")
		}
		for _, b := range commands[i+1:] {
			bk := effectiveKey(b, overrides)
			if bk == "" {
				continue
			}
			overlap := contextsOverlap(a.Context, b.Context)
			if overlap && ak == bk {
				return fmt.Errorf("%s conflicts with %s (%s)", a.Label, b.Label, ak)
			}
			// Native operators intentionally prefix repeated operators (d / dd).
			if overlap && !(a.Native != "" && b.Native != "" && ak == a.Keys && bk == b.Keys) && (strings.HasPrefix(ak, bk+" ") || strings.HasPrefix(bk, ak+" ")) {
				return fmt.Errorf("%s overlaps a chord for %s", a.Label, b.Label)
			}
		}
	}
	return nil
}

func validBindingStroke(key string) bool {
	if key == "+" {
		return true
	}
	parts := strings.Split(key, "+")
	name := parts[len(parts)-1]
	seen := map[string]bool{}
	for _, mod := range parts[:len(parts)-1] {
		if seen[mod] || mod != "ctrl" && mod != "alt" && mod != "shift" && mod != "super" && mod != "meta" {
			return false
		}
		seen[mod] = true
	}
	if utf8.RuneCountInString(name) == 1 {
		return true
	}
	switch name {
	case "enter", "esc", "tab", "backspace", "delete", "insert", "home", "end", "up", "down", "left", "right", "pgup", "pgdown", "space":
		return true
	}
	var n int
	if _, err := fmt.Sscanf(name, "f%d", &n); err == nil && name == fmt.Sprintf("f%d", n) && n >= 1 && n <= 24 {
		return true
	}
	return false
}

// desktopKeys are the keys a desktop-mode command sends to the editor. The
// host owns key mapping: these go through the writer as ordinary keys, in
// order with typing, so they are never refused while a request handed back
// may still run. Copy and cut are not here: without a selection they copy
// the line, which the editor decides (veloql_execute).
var desktopKeys = map[string]string{
	"select_all": "<C-a>", "paste": "<C-v>", "undo": "<C-z>", "redo": "<C-y>", "redo_alt": "<C-y>",
	"left": "<Left>", "right": "<Right>", "up": "<Up>", "down": "<Down>", "word_left": "<C-Left>", "word_right": "<C-Right>",
	"select_left": "<S-Left>", "select_right": "<S-Right>", "select_up": "<S-Up>", "select_down": "<S-Down>", "select_word_left": "<C-S-Left>", "select_word_right": "<C-S-Right>",
	"home": "<Home>", "end": "<End>", "top": "<C-Home>", "bottom": "<C-End>", "select_home": "<S-Home>", "select_end": "<S-End>", "select_top": "<C-S-Home>", "select_bottom": "<C-S-End>",
	"backspace": "<BS>", "delete": "<Del>", "delete_word_left": "<C-w>", "delete_word_right": "<C-o>dw", "newline": "<CR>", "indent": "<Tab>", "unindent": "<S-Tab>", "dismiss": "<Esc>", "page_up": "<PageUp>", "page_down": "<PageDown>",
}

// desktopReadOnlyKeys are the desktop commands that also act in a read-only
// pane (Response, previews): they move, select or dismiss, and change no text.
var desktopReadOnlyKeys = map[string]bool{
	"select_all": true, "left": true, "right": true, "up": true, "down": true, "word_left": true, "word_right": true,
	"select_left": true, "select_right": true, "select_up": true, "select_down": true, "select_word_left": true, "select_word_right": true,
	"home": true, "end": true, "top": true, "bottom": true, "select_home": true, "select_end": true, "select_top": true, "select_bottom": true,
	"page_up": true, "page_down": true, "dismiss": true,
}
