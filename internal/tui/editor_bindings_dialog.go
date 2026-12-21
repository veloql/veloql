package tui

import (
	"encoding/json"
	ed "github.com/veloql/veloql/internal/editor"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type editorBindingsDialog struct {
	m                                *Model
	vim                              bool
	section                          bindingSection
	rowVim                           []bool
	viewport                         viewport.Model
	header                           string
	matches                          []bindingMatch
	matchIndex                       int
	backdrop                         *uv.ScreenBuffer
	backdropWidth, backdropHeight    int
	profiles                         editorBindingProfiles
	draft                            map[string]string
	rows                             []editorCommand
	table                            table.Model
	search                           textinput.Model
	searchFocus, testing             bool
	context, sequence, report, error string
	capture                          string
	strokes                          []string
	chord                            bool
	prompt                           string
	replace                          textinput.Model
	inputFocus                       int
}

func bindingTextInput() textinput.Model {
	input := textinput.New()
	input.SetVirtualCursor(false)
	styles := input.Styles()
	for _, state := range []*textinput.StyleState{&styles.Focused, &styles.Blurred} {
		state.Text = surface(colors.foreground, colors.panelBackground)
		state.Placeholder = surface(colors.secondary, colors.panelBackground)
		state.Prompt = surface(colors.foreground, colors.panelBackground)
		state.Suggestion = surface(colors.secondary, colors.panelBackground)
	}
	input.SetStyles(styles)
	return input
}

// fieldTextInput is a text prompt's input, drawn on the input background
// like the name dialog's.
func fieldTextInput() textinput.Model {
	input := bindingTextInput()
	styles := input.Styles()
	for _, state := range []*textinput.StyleState{&styles.Focused, &styles.Blurred} {
		state.Text = surface(colors.foreground, colors.nameField)
		state.Placeholder = surface(colors.secondary, colors.nameField)
		state.Prompt = surface(colors.foreground, colors.nameField)
		state.Suggestion = surface(colors.secondary, colors.nameField)
	}
	input.SetStyles(styles)
	return input
}
func cloneBindings(source map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range source {
		out[k] = v
	}
	return out
}
func (m *Model) openEditorBindings() {
	m.drag = nil
	m.resizingSidebar = false
	m.resizingRequest = actNone
	d := &editorBindingsDialog{m: m, vim: m.State.VimMode, context: "editor"}
	if d.vim {
		d.context = "normal"
	}
	d.profiles = editorBindingProfiles{Nonmodal: cloneBindings(m.neovimEditor.bindings.Nonmodal), Vim: cloneBindings(m.neovimEditor.bindings.Vim), Global: cloneBindings(m.neovimEditor.bindings.Global)}
	d.draft = d.profiles.forMode(d.vim)
	d.search = bindingTextInput()
	d.search.Prompt = ""
	d.search.Placeholder = "Search all sections by command or key"
	d.search.SetWidth(60)
	d.table = table.New(table.WithColumns([]table.Column{{Title: "Command", Width: 32}, {Title: "Key", Width: 25}, {Title: "Context", Width: 10}}), table.WithHeight(10), table.WithFocused(true))
	styles := table.DefaultStyles()
	styles.Header = surface(colors.secondary, colors.panelBackground).Bold(true)
	styles.Cell = lipgloss.NewStyle().Foreground(paletteColor(colors.foreground))
	styles.Selected = surface(colors.foreground, colors.dialogSelection)
	if m.monochrome {
		styles.Selected = styles.Selected.Reverse(true)
	}
	d.table.SetStyles(styles)
	d.viewport = newBindingViewport()
	d.section = bindingsNonmodal
	if d.vim {
		d.section = bindingsVim
	}
	m.captureBindingBackdrop(d)
	m.pushOverlay(d)
	d.configure(m.width, m.height)
	d.selectSection(d.section)
	d.searchFocus = true
	d.search.Focus()
}
func (m *Model) refreshEditorBindings() {
	d := m.bindingsDialog()
	d.refreshRows()
	if d.search.Value() != "" {
		d.searchAll()
	}
	d.configure(m.width, m.height)
}
func (m *Model) openEditorTextPrompt(command string) {
	d := &editorBindingsDialog{m: m, prompt: command}
	d.search = fieldTextInput()
	d.search.Prompt = ""
	d.search.SetWidth(48)
	d.search.Focus()
	d.replace = fieldTextInput()
	d.replace.Prompt = ""
	d.replace.SetWidth(48)
	m.captureBindingBackdrop(d)
	m.pushOverlay(d)
}

// editorTextPromptAction names a text prompt's action in a status.
func editorTextPromptAction(prompt string) string {
	switch prompt {
	case "goto":
		return "Go to line"
	case "":
		return "Text action"
	}
	return strings.ToUpper(prompt[:1]) + prompt[1:]
}

func (m *Model) saveEditorBindings() {
	d, p := m.bindingsDialog(), m.neovimEditor
	if err := validateEditorBindings(d.vim, d.draft); err != nil {
		d.error = err.Error()
		return
	}
	d.storeDraft()
	for _, vim := range []bool{false, true} {
		if err := validateEditorBindings(vim, d.profiles.forMode(vim)); err != nil {
			d.error = err.Error()
			return
		}
	}
	old := p.bindings
	p.bindings = d.profiles
	if err := p.saveEditorPreferences(m.State.VimMode); err != nil {
		p.bindings = old
		d.error = "Could not save: " + err.Error()
		return
	}
	if err := m.applyEditorBindings(); err != nil {
		p.bindings = old
		_ = m.applyEditorBindings()
		_ = p.saveEditorPreferences(m.State.VimMode)
		d.error = err.Error()
		return
	}
	m.closeOverlay(m.bindingsDialog())
	m.status = "Keybindings saved"
}
func (m *Model) updateEditorBindings(msg tea.Msg) (bool, tea.Cmd) {
	d := m.bindingsDialog()
	if d == nil {
		return false, nil
	}
	switch event := msg.(type) {
	case tea.WindowSizeMsg:
		return false, nil
	case tea.MouseClickMsg:
		_, hits := m.layoutFor(true)
		point := event.Mouse()
		for _, h := range hits {
			if point.X >= h.x && point.X < h.x+h.width && point.Y >= h.y && point.Y < h.y+max(1, h.height) {
				switch h.action {
				case actBindingsSave:
					m.saveEditorBindings()
				case actBindingsClose:
					m.closeOverlay(m.bindingsDialog())
				case actBindingsRow:
					d.capture = ""
					d.strokes = nil
					d.searchFocus = false
					d.search.Blur()
					d.selectRow(h.index, false)
				case actBindingsSearch:
					d.searchFocus = true
					return true, d.search.Focus()
				case actBindingsSection:
					d.searchFocus = false
					d.search.Blur()
					d.selectSection(bindingSection(h.index))
					d.configure(m.width, m.height)
				case actBindingsTest:
					d.capture = ""
					d.strokes = nil
					d.searchFocus = false
					d.search.Blur()
					d.testing = !d.testing
					d.sequence = ""
				}
				break
			}
		}
		return true, nil
	case tea.MouseWheelMsg:
		if d.prompt != "" || d.capture != "" || d.testing {
			return true, nil
		}
		point := event.Mouse()
		_, hits := m.layoutFor(true)
		overList := false
		for _, h := range hits {
			if h.action == actBindingsList && point.X >= h.x && point.X < h.x+h.width && point.Y >= h.y && point.Y < h.y+h.height {
				overList = true
				break
			}
		}
		if !overList {
			return true, nil
		}
		switch point.Button {
		case tea.MouseWheelUp, tea.MouseWheelLeft:
			d.viewport.ScrollUp(1)
		case tea.MouseWheelDown, tea.MouseWheelRight:
			d.viewport.ScrollDown(1)
		}
		return true, nil
	case tea.KeyPressMsg:
		key := normalizeEditorKey(event.String())
		if d.prompt != "" {
			if key == "esc" || key == "f9" {
				m.closeOverlay(m.bindingsDialog())
				return true, nil
			}
			if key == "tab" && d.prompt == "replace" {
				d.inputFocus = 1 - d.inputFocus
				if d.inputFocus == 0 {
					d.search.Focus()
					d.replace.Blur()
				} else {
					d.replace.Focus()
					d.search.Blur()
				}
				return true, nil
			}
			if key == "enter" {
				if m.refuseEditorEdit(editorTextPromptAction(d.prompt)) {
					d.error = m.status
					return true, nil
				}
				var result string
				err := m.neovimEditor.client.Call(ed.FnTextAction, &result, d.prompt, d.search.Value(), d.replace.Value(), m.focusedEditorDocument())
				if err != nil {
					d.error = err.Error()
				} else if result != "" {
					d.error = result
				} else {
					m.closeOverlay(m.bindingsDialog())
				}
				return true, nil
			}
			var cmd tea.Cmd
			if d.inputFocus == 0 {
				d.search, cmd = d.search.Update(event)
			} else {
				d.replace, cmd = d.replace.Update(event)
			}
			return true, cmd
		}
		if d.capture != "" {
			if key == "f9" {
				d.capture = ""
				d.strokes = nil
				return true, nil
			}
			d.strokes = append(d.strokes, key)
			if !d.chord || len(d.strokes) == 2 {
				updated := cloneBindings(d.draft)
				updated[d.capture] = strings.Join(d.strokes, " ")
				if err := validateEditorBindings(d.vim, updated); err != nil {
					d.error = err.Error()
				} else {
					d.draft = updated
					d.error = ""
					m.refreshEditorBindings()
				}
				d.capture = ""
				d.strokes = nil
			}
			return true, nil
		}
		if d.testing {
			if key == "f9" {
				d.testing = false
				d.sequence = ""
				return true, nil
			}
			if err := validateEditorBindings(d.vim, d.draft); err != nil {
				d.sequence = ""
				d.report = "Received: " + event.String() + " | Draft conflict: " + err.Error()
				return true, nil
			}
			sequence := key
			if d.sequence != "" {
				sequence = d.sequence + " " + key
			}
			command, prefix := resolveEditorBinding(d.vim, d.draft, d.context, sequence, false)
			d.report = "Received: " + event.String() + " | " + sequence + " → "
			d.sequence = ""
			if prefix {
				d.sequence = sequence
				d.report += "Waiting for next key"
				if command != nil {
					d.report += " (" + command.Label + " prefix)"
				}
			} else if command != nil {
				d.report += command.Label + " [" + command.Context + "]"
			} else {
				d.report += "No configured command"
				if d.vim && d.context != "pane" {
					d.report += "; native Vim input passes through"
				}
			}
			return true, nil
		}
		// Dialog controls remain available while the search owns text input.
		switch key {
		case "ctrl+f":
			d.searchFocus = true
			return true, d.search.Focus()
		case "ctrl+r":
			d.draft = map[string]string{}
			d.error = ""
			m.refreshEditorBindings()
			return true, nil
		case "ctrl+s":
			m.saveEditorBindings()
			return true, nil
		case "f9":
			m.closeOverlay(m.bindingsDialog())
			return true, nil
		case "f2":
			section := bindingsVim
			if d.section == bindingsVim {
				section = bindingsNonmodal
			}
			d.selectSection(section)
			d.configure(m.width, m.height)
			return true, nil
		case "f3":
			contexts := []string{"pane", "editor"}
			if d.vim {
				contexts = []string{"pane", "normal", "insert", "visual"}
			}
			for i, c := range contexts {
				if c == d.context {
					d.context = contexts[(i+1)%len(contexts)]
					break
				}
			}
			return true, nil
		case "f4":
			d.searchFocus = false
			d.search.Blur()
			d.testing = true
			d.report = "Press any key/chord · F9 exits tester · commands never execute"
			d.sequence = ""
			return true, nil
		case "f5", "shift+f5":
			delta := 1
			if key == "shift+f5" {
				delta = -1
			}
			if d.matchIndex < 0 {
				d.jumpMatch(0)
			} else {
				d.jumpMatch(d.matchIndex + delta)
			}
			d.configure(m.width, m.height)
			return true, nil
		}
		if d.searchFocus {
			if key == "esc" {
				m.closeOverlay(m.bindingsDialog())
				return true, nil
			}
			if key == "enter" || key == "down" || key == "tab" {
				d.searchFocus = false
				d.search.Blur()
				d.selectRow(d.table.Cursor(), true)
				return true, nil
			}
			if key == "/" && d.search.Value() == "" {
				return true, nil
			}
			var cmd tea.Cmd
			d.search, cmd = d.search.Update(event)
			d.searchAll()
			d.configure(m.width, m.height)
			return true, cmd
		}
		switch key {
		case "esc", "f9":
			m.closeOverlay(m.bindingsDialog())
		case "/", "ctrl+f":
			d.searchFocus = true
			return true, d.search.Focus()
		case "enter", "c":
			if len(d.rows) > 0 {
				d.capture = d.rows[d.table.Cursor()].ID
				d.chord = key == "c"
				d.strokes = nil
				d.error = ""
			}
		case "backspace":
			if len(d.rows) > 0 {
				d.draft[d.rows[d.table.Cursor()].ID] = ""
				m.refreshEditorBindings()
			}
		case "r":
			if len(d.rows) > 0 {
				delete(d.draft, d.rows[d.table.Cursor()].ID)
				d.error = ""
				if err := validateEditorBindings(d.vim, d.draft); err != nil {
					d.error = err.Error()
				}
				m.refreshEditorBindings()
			}
		case "ctrl+r":
			d.draft = map[string]string{}
			d.error = ""
			m.refreshEditorBindings()
		case "left", "shift+tab":
			d.selectSection((d.section + 3) % 4)
			d.configure(m.width, m.height)
		case "right", "tab":
			d.selectSection((d.section + 1) % 4)
			d.configure(m.width, m.height)
		case "up", "k":
			d.selectRow(d.table.Cursor()-1, true)
		case "down", "j":
			d.selectRow(d.table.Cursor()+1, true)
		case "home":
			d.selectRow(0, true)
		case "end":
			d.selectRow(len(d.rows)-1, true)
		case "pgup":
			d.selectRow(d.table.Cursor()-d.viewport.Height(), true)
		case "pgdown":
			d.selectRow(d.table.Cursor()+d.viewport.Height(), true)
		default:
			return true, nil
		}
		return true, nil
	case tea.PasteMsg:
		var cmd tea.Cmd
		if d.prompt != "" || d.searchFocus {
			if d.prompt == "replace" && d.inputFocus == 1 {
				d.replace, cmd = d.replace.Update(event)
			} else {
				d.search, cmd = d.search.Update(event)
			}
			if d.prompt == "" {
				m.refreshEditorBindings()
			}
		}
		return true, cmd
	case tea.MouseMsg:
		return true, nil
	default:
		return false, nil
	}
}

// editorBindingsView paints the bindings dialog over s, or over the screen it
// opened over while the terminal keeps that size.
func (m *Model) editorBindingsView(s *scene) {
	d := m.bindingsDialog()
	var base *uv.ScreenBuffer
	if d.backdropWidth == m.width && d.backdropHeight == m.height {
		base = d.backdrop
	}
	width := min(82, m.width-4)
	height := min(24, m.height-4)
	if width < 42 || height < 10 || d.prompt == "" && height < 16 {
		x, y := m.modal(s, base, max(1, width), max(1, height))
		s.paint(x+1, y+1, "Enlarge terminal · Esc closes", surface(colors.foreground, colors.panelBackground), actNone, 0)
		s.hits = nil
		return
	}
	if d.prompt != "" {
		// Title, field and underline, error, hint; replace adds a labelled
		// second field.
		if d.prompt == "replace" {
			height = min(height, 13)
		} else {
			height = min(height, 9)
		}
	}
	x, y := m.modal(s, base, width, height)
	paint := func(col, row int, text string, style lipgloss.Style, action uiAction, index int) {
		s.paint(col, row, ansi.Truncate(text, max(0, x+width-1-col), "…"), style, action, index)
	}
	style := surface(colors.foreground, colors.panelBackground)
	muted := surface(colors.secondary, colors.panelBackground)
	if d.prompt != "" {
		labels := map[string]string{"find": "Find text", "replace": "Replace all matches", "goto": "Go to line", "rename": "Rename symbol"}
		paint(x+2, y+1, labels[d.prompt], style.Bold(true), actNone, 0)
		// The fields look like the name dialog's: input background, then an
		// underline in focus blue while the field has focus.
		field := func(row int, input *textinput.Model) {
			fieldStyle := surface(colors.foreground, colors.nameField)
			// A leading space, the input, and a trailing cell for the cursor.
			input.SetWidth(max(1, width-6))
			view := input.View()
			paint(x+2, row, fieldStyle.Render(" ")+view+fieldStyle.Render(strings.Repeat(" ", max(0, width-5-lipgloss.Width(view)))), fieldStyle, actNone, 0)
			underline := colors.fieldBorder
			if input.Focused() {
				underline = colors.blue
			}
			paint(x+2, row+1, strings.Repeat("─", width-4), surface(underline, colors.panelBackground), actNone, 0)
		}
		// A blank row under the title when there is room for it.
		// A blank row between title, fields and hint when there is room;
		// in a short terminal an error takes the hint's row.
		top, gap, errorRow := y+3, 1, y+height-3
		if d.prompt == "replace" && height < 13 {
			top, gap, errorRow = y+3, 0, y+height-2
		}
		field(top, &d.search)
		hint := "Enter apply · Esc cancel"
		if d.prompt == "replace" {
			paint(x+2, top-1, "Find", muted, actNone, 0)
			paint(x+2, top+2+gap, "Replace with", muted, actNone, 0)
			field(top+3+gap, &d.replace)
			hint = "Enter apply · Tab next field · Esc cancel"
		}
		if errorRow != y+height-2 || d.error == "" {
			paint(x+2, y+height-2, hint, muted, actNone, 0)
		}
		paint(x+2, errorRow, ansi.Truncate(d.error, width-4, "…"), surface(colors.errorText, colors.panelBackground), actNone, 0)
		return
	}
	paint(x+2, y+1, "Keybindings · "+bindingSectionNames[d.section], style.Bold(true), actNone, 0)
	paint(x+2, y+3, padded("Search: "+d.search.View(), width-4), style, actBindingsSearch, 0)
	querySearch := m.editorKeyLabel("find") + " (Nonmodal)"
	if m.State.VimMode {
		querySearch = m.editorKeyLabel("vim_search") + " (Vim)"
	}
	paint(x+2, y+4, "Ctrl+F searches this dialog · query search: "+querySearch, muted, actNone, 0)
	tabX := x + 2
	for index, title := range bindingSectionNames {
		tabStyle := muted
		if bindingSection(index) == d.section {
			tabStyle = surface(colors.foreground, colors.dialogSelection).Bold(true)
			if m.monochrome {
				tabStyle = tabStyle.Reverse(true)
			}
		}
		label := " " + title + " "
		paint(tabX, y+5, label, tabStyle, actBindingsSection, index)
		tabX += lipgloss.Width(label) + 1
	}
	paint(x+2, y+7, padded(d.header, width-4), muted.Bold(true), actNone, 0)
	content := d.viewport.View()
	cells := uv.NewScreenBuffer(width-4, d.viewport.Height())
	uv.NewStyledString(content).Draw(cells, cells.Bounds())
	for row := 0; row < cells.Height(); row++ {
		for col := 0; col < cells.Width(); col++ {
			cell := uv.Cell{Content: " ", Width: 1}
			if c := cells.CellAt(col, row); c != nil {
				cell = *c
			}
			if d.viewport.YOffset()+row == d.table.Cursor() {
				cell.Style.Bg = paletteColor(colors.dialogSelection)
				cells.SetCell(col, row, &cell)
			} else if cell.Style.Bg == nil {
				cell.Style.Bg = paletteColor(colors.panelBackground)
				cells.SetCell(col, row, &cell)
			}
		}
	}
	s.draw(x+2, y+8, cells.Render())
	for i := 0; i < d.viewport.Height() && d.viewport.YOffset()+i < len(d.rows); i++ {
		s.hits = append(s.hits, hit{x: x + 2, y: y + 8 + i, width: width - 4, height: 1, action: actBindingsRow, index: d.viewport.YOffset() + i})
	}
	s.hits = append(s.hits, hit{x: x + 2, y: y + 8, width: width - 4, height: d.viewport.Height(), action: actBindingsList})
	status := d.error
	if status == "" {
		status = d.report
	}
	if d.capture != "" {
		status = "Recording " + d.capture + ": " + strings.Join(d.strokes, " ") + " · F9 cancels"
		if d.chord {
			status += " · two keys"
		}
	}
	paint(x+2, y+height-6, ansi.Truncate(status, width-4, "…"), style, actNone, 0)
	paint(x+2, y+height-4, "Enter record · c chord · Backspace unbind · r reset", muted, actNone, 0)
	paint(x+2, y+height-3, "←/→ sections · Ctrl+R reset mode · F4 test", muted, actNone, 0)
	paint(x+2, y+height-2, " Ctrl+S Save ", style.Bold(true), actBindingsSave, 0)
	profile := "Nonmodal"
	if d.vim {
		profile = "Vim"
	}
	paint(x+19, y+height-2, " Test: "+profile+" / "+d.context+" (F3) ", muted, actBindingsTest, 0)
	paint(x+width-14, y+height-2, " Esc Cancel ", muted, actBindingsClose, 0)
}

type editorPreferences struct {
	VimMode  *bool                 `json:"vim_mode"`
	Bindings editorBindingProfiles `json:"bindings,omitempty"`
	// Mouse false turns mouse reporting off (Input spec, Mouse). It has no
	// control in the app; a save keeps what the file said.
	Mouse *bool `json:"mouse,omitempty"`
	// PaneNumbers is the pane numbering the bindings were saved under: 0 for
	// the seven panes before Tabs and the request bar merged, 6 after.
	PaneNumbers int `json:"pane_numbers,omitempty"`
}

func (p *neovimEditor) saveEditorPreferences(vim bool) error {
	data, err := json.MarshalIndent(editorPreferences{&vim, p.bindings, p.mouse, int(lastPane)}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(p.preferencesPath), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(p.preferencesPath), ".editor-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), p.preferencesPath)
}
func keySequenceNotation(sequence string) string {
	var out strings.Builder
	for _, key := range strings.Fields(sequence) {
		if utf8.RuneCountInString(key) == 1 {
			out.WriteString(strings.ReplaceAll(key, "<", "<LT>"))
			continue
		}
		parts := strings.Split(key, "+")
		name := parts[len(parts)-1]
		if len(parts) == 1 && len(name) == 1 {
			out.WriteString(strings.ReplaceAll(name, "<", "<LT>"))
			continue
		}
		names := map[string]string{"enter": "CR", "esc": "Esc", "backspace": "BS", "delete": "Del", "pgup": "PageUp", "pgdown": "PageDown", "space": "Space"}
		if n, ok := names[name]; ok {
			name = n
		}
		mods := ""
		for _, part := range parts[:len(parts)-1] {
			switch part {
			case "ctrl":
				mods += "C-"
			case "alt":
				mods += "A-"
			case "shift":
				mods += "S-"
			case "super":
				mods += "D-"
			case "meta":
				mods += "M-"
			}
		}
		out.WriteString("<" + mods + name + ">")
	}
	return out.String()
}
func nativeBindingEntries(overrides map[string]string) []map[string]string {
	entries := []map[string]string{}
	commands := editorCommands(true)
	for _, c := range commands {
		if c.Native == "" {
			continue
		}
		key, custom := overrides[c.ID]
		old := c.Keys
		if !custom || key == c.Keys {
			custom = false
			key = c.Keys
			for _, other := range commands {
				if changed, ok := overrides[other.ID]; ok && changed != other.Keys && other.Native != "" && other.Context == c.Context && strings.HasPrefix(c.Keys, other.Keys+" ") {
					custom = true
					old = ""
					break
				}
			}
		}
		if custom {
			mode := map[string]string{"normal": "n", "insert": "i", "visual": "x"}[c.Context]
			entries = append(entries, map[string]string{"mode": mode, "old": keySequenceNotation(old), "key": keySequenceNotation(key), "rhs": c.Native})
			if c.ID == "vim_delete" || c.ID == "vim_yank" || c.ID == "vim_change" {
				entries = append(entries, map[string]string{"mode": "o", "old": keySequenceNotation(old), "key": keySequenceNotation(key), "rhs": c.Native})
			}
		}
	}
	return entries
}
func (m *Model) applyEditorBindings() error {
	return m.neovimEditor.client.Call(ed.FnApplyNativeBindings, nil, m.editorBindingEntries())
}

// editorBindingEntries are the native mappings for the current editing mode.
func (m *Model) editorBindingEntries() []map[string]string {
	if m.State.VimMode {
		return nativeBindingEntries(m.neovimEditor.bindings.Vim)
	}
	return []map[string]string{}
}
func (m *Model) editorBindingContext() string {
	if !m.textLevel() || m.focusedEditorPane() == "" {
		return "pane"
	}
	if !m.State.VimMode {
		return "editor"
	}
	mode := m.neovimEditor.state.Mode
	if strings.HasPrefix(mode, "i") {
		return "insert"
	}
	if strings.HasPrefix(mode, "v") || strings.HasPrefix(mode, "s") || mode == "V" {
		return "visual"
	}
	return "normal"
}
func (m *Model) executeEditorBinding(c editorCommand) (tea.Cmd, error) {
	p := m.neovimEditor
	if m.focusedEditorPane() == "response" && (c.ID == "replace" || c.ID == "rename") {
		m.status = "Response is read-only"
		return nil, nil
	}
	if m.focusedEditorPane() == "response" && p != nil && p.client != nil && p.windows["response"] == 0 && c.Context != "pane" && c.Context != "anywhere" && c.ID != "save" {
		m.status = responseUnavailableMessage
		return nil, nil
	}
	if c.ID == "comment" && (m.focusedEditorPane() == "variables" || m.focusedEditorPane() == "headers") {
		m.status = "JSON does not support comments"
		return nil, nil
	}
	switch c.ID {
	case "request_preview":
		m.State.EnvironmentPreview = !m.State.EnvironmentPreview
		m.environmentContext = environmentSignature{}
		m.syncEnvironmentContext()
		m.status = "Environment previews OFF"
		if m.State.EnvironmentPreview {
			m.status = "Environment previews ON"
		}
		return m.environmentActionCmd("refresh"), nil
	case "request_inspect":
		return m.environmentActionCmd("preview"), nil
	case "environments":
		return m.environmentActionCmd("editor"), nil
	case "environment":
		return m.environmentPickerCmd(m.State.Active), nil
	case "response_details":
		m.openResponseDetails()
		return nil, nil
	case "save":
		if err := m.checkpointSession(true); err != nil {
			return nil, err
		}
		return m.SaveSession(), nil
	case "keys":
		m.openEditorBindings()
	case "help":
		m.openHelp()
		return nil, nil
	case "task_layouts":
		m.openTaskLayouts()
		return nil, nil
	case "focus_variables":
		return m.focusTaskEditor("variables"), nil
	case "focus_headers":
		return m.focusTaskEditor("headers"), nil
	case "focus_response":
		return m.focusTaskEditor("response"), nil
	case "vim":
		enabled := !m.State.VimMode
		// The toggle must not queue behind a command Neovim is still reading.
		if settler, ok := p.client.(interface{ Settle(bool) bool }); ok {
			settler.Settle(p.pendingLiteral() != "")
		}
		if err := p.client.Call(ed.FnSetVimMode, nil, enabled); err != nil {
			return nil, err
		}
		m.State.VimMode = enabled
		if err := m.applyEditorBindings(); err != nil {
			return nil, err
		}
		// Outside an editor nothing else on screen changes.
		m.status = "Vim mode off"
		if enabled {
			m.status = "Vim mode on"
		}
		return nil, p.saveEditorPreferences(enabled)
	case "find", "replace", "goto", "rename":
		m.openEditorTextPrompt(c.ID)
	default:
		if c.Context == "pane" || c.Context == "anywhere" {
			return m.runPaneCommand(c), nil
		}
		if keys, ok := desktopKeys[c.ID]; ok {
			pane, shown := m.editorPane(m.focusedEditorPane())
			if (shown && pane.readonly) || m.focusedEditorPane() == "response" {
				if !desktopReadOnlyKeys[c.ID] {
					return nil, nil
				}
			}
			if _, err := p.client.Input(keys); err != nil {
				return nil, err
			}
			p.lastKey = c.Keys
			p.rememberKey(c.Keys)
			return nil, nil
		}
		if m.refuseEditorEdit(c.Label) {
			return nil, nil
		}
		var refused string
		if err := p.client.Call(ed.FnExecute, &refused, c.ID, m.focusedEditorDocument()); err != nil {
			return nil, err
		}
		if refused != "" {
			m.status = refused
		}
	}
	return nil, nil
}
func (m *Model) routeEditorBinding(event tea.KeyPressMsg) (bool, tea.Cmd) {
	p := m.neovimEditor
	if !m.textLevel() {
		return false, nil // pane-level keys went through routeKey
	}
	key := normalizeEditorKey(event.String())
	context := m.editorBindingContext()
	sequence := key
	if p.pendingBinding != "" {
		if key == "esc" {
			p.pendingBinding = ""
			return true, nil
		}
		sequence = p.pendingBinding + " " + key
	}
	command, prefix := resolveEditorBinding(m.State.VimMode, p.bindings.forMode(m.State.VimMode), context, sequence, true)
	if prefix {
		p.pendingBinding = sequence
		m.status = "Chord: " + sequence + " … (Esc cancels)"
		return true, nil
	}
	wasPending := p.pendingBinding != ""
	p.pendingBinding = ""
	if command != nil {
		m.status = "Ready"
		cmd, err := m.executeEditorBinding(*command)
		if err != nil {
			m.status = err.Error()
		}
		return true, cmd
	}
	if wasPending {
		m.status = "No command for " + sequence
		return true, nil
	}
	// A reassigned desktop key must not leak into mswin.vim's old mapping.
	{
		for _, c := range editorCommands(m.State.VimMode) {
			if (c.Keys == key || hasChordPrefix(c.Keys, key)) && contextMatches(c.Context, context) && effectiveKey(c, p.bindings.forMode(m.State.VimMode)) != c.Keys && c.Native == "" {
				return true, nil
			}
		}
	}
	return false, nil
}

// sendKeyLabel names a Send key that basic terminals can deliver. Ctrl+Enter
// arrives as plain Enter there, so it is only shown when nothing else is bound.
func (m *Model) sendKeyLabel() string {
	for _, id := range []string{"send_ctrl_j", "send_f5", "send"} {
		if label := m.editorKeyLabel(id); label != "Unassigned" {
			return label
		}
	}
	return "Unassigned"
}

// commandBinding is command id's effective key, or "" when it has none.
func (m *Model) commandBinding(id string) string {
	for _, c := range editorCommands(m.State.VimMode) {
		if c.ID == id {
			var overrides map[string]string
			if m.neovimEditor != nil {
				overrides = m.neovimEditor.bindings.forMode(m.State.VimMode)
			}
			return effectiveKey(c, overrides)
		}
	}
	return ""
}

func (m *Model) editorKeyLabel(id string) string {
	for _, c := range editorCommands(m.State.VimMode) {
		if c.ID == id {
			var overrides map[string]string
			if m.neovimEditor != nil {
				overrides = m.neovimEditor.bindings.forMode(m.State.VimMode)
			}
			key := effectiveKey(c, overrides)
			if key == "" {
				return "Unassigned"
			}
			return keyLabel(key)
		}
	}
	return ""
}
