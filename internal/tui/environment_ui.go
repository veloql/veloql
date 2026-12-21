package tui

import (
	"encoding/json"
	"fmt"
	ed "github.com/veloql/veloql/internal/editor"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type environmentEditorDialog struct {
	m                   *Model
	validationRevision  string
	backdrop            *uv.ScreenBuffer
	error               string
	focus               uiAction // the content focus to restore on close
	title, documentPath string
	preview             bool
	lines               int // a read-only sheet's text lines, for its height
}
type environmentPicker struct {
	m                           *Model
	workspace, selected, offset int
	choices                     choiceList
	names                       []string
	error                       string
}

func (m *Model) workspaceRowHeight() int {
	if m.sidebarCollapsed() {
		return 3
	}
	return workspaceHeight
}

// environmentPickerGeometry opens the picker under the request bar's
// environment chip, right-aligned with it and kept on screen.
func (m *Model) environmentPickerGeometry(names int) (x, y, width, height int) {
	width, height = min(42, m.width-4), min(max(8, names+5), m.height-4)
	chipX, chipWidth, _ := m.environmentChip()
	x = max(m.sidebarWidth(), min(chipX+chipWidth-width, m.width-width))
	y = min(tabBarHeight+requestToolbarHeight, max(0, m.height-height))
	return x, y, width, height
}
func (m *Model) environmentEditorGeometry() (int, int, int, int) {
	w, h := min(100, max(1, m.width-6)), min(32, max(1, m.height-4))
	if d := m.environmentEditorOpen(); d != nil && d.preview && d.lines > 0 {
		// A sheet fits its text: title, gap, text, command row, gap, hint.
		h = min(h, max(10, d.lines+7))
	}
	return (m.width - w) / 2, (m.height - h) / 2, w, h
}
func (m *Model) openEnvironmentEditor() {
	if m.neovimEditor == nil || m.environmentEditorOpen() != nil {
		return
	}
	if err := createEditorDocument(m.environmentsPath(), initialEnvironments); err != nil {
		m.status = err.Error()
		return
	}
	m.closeOverlay(m.environmentPickerOpen())
	m.request().dropdown = false
	m.request().methodDropdown = false
	m.drag = nil
	m.resizingRequest = actNone
	m.resizingSidebar = false
	m.closeOverlay(m.contextMenuOpen())
	m.closeOverlay(m.helpDialogOpen())
	m.pushOverlay(&environmentEditorDialog{m: m, backdrop: m.backdropCells(), focus: m.contentFocus})
	m.contentFocus = actEditorEnvironments
	m.neovimEditor.pendingBinding = ""
	m.environmentDiagnostic = "\x00"
	m.syncEditorPanes()
	// Reload external edits when revisiting an already loaded environment buffer.
	if err := m.neovimEditor.client.Call(ed.FnReloadEnvironment, nil, m.environmentsPath()); err != nil {
		m.environmentEditorOpen().error = err.Error()
	}
	m.validateEnvironmentEditor()
	// Mark the environment this workspace uses, so the block being edited is
	// known; the mark moves with the text.
	if err := m.neovimEditor.client.Call(ed.FnMarkEnvironment, nil, m.environmentsPath(), m.current().Environment); err != nil {
		m.environmentEditorOpen().error = err.Error()
	}
}
func (m *Model) closeEnvironmentEditor() tea.Cmd {
	if m.environmentEditorOpen() == nil {
		return nil
	}
	if !m.environmentEditorOpen().preview {
		if err := m.neovimEditor.client.Call(ed.FnFormat, nil, m.environmentsPath()); err != nil {
			m.environmentEditorOpen().error = err.Error()
			return nil
		}
		m.validateEnvironmentEditor()
	}

	preview := m.environmentEditorOpen().preview
	problem := m.environmentEditorOpen().error
	m.contentFocus = m.environmentEditorOpen().focus
	m.closeOverlay(m.environmentEditorOpen())
	m.environmentDiagnostic = ""
	m.neovimEditor.paneConfig = paneSignature{}
	if !preview {
		m.invalidateEnvironmentSchema()
	}
	command := m.syncEditorPanes()
	m.status = "Environments saved"
	if preview {
		m.status = "Preview closed"
	}
	if problem != "" {
		m.status = problem
	}
	return command
}
func (m *Model) invalidateEnvironmentSchema() {
	for wi := range m.State.Workspaces {
		for ti := range m.State.Workspaces[wi].Tabs {
			r := layoutOf(m.State.Workspaces[wi].Tabs[ti].Host)
			if r != nil && r.composer != nil {
				c := r.composer
				previousKey := c.key
				if c.schemaCancel != nil {
					c.schemaCancel()
					c.schemaCancel = nil
				}
				c.headersDirty = true
				c.generation++
				c.loading = false
				c.key = ""
				c.endpoint = ""
				c.schema = nil
				c.tree = nil
				c.document = nil
				m.releaseSchema(previousKey)
			}
		}
	}
	m.environmentContext = environmentSignature{}
}
func (m *Model) openEnvironmentPicker(workspace int) {
	if workspace < 0 || workspace >= len(m.State.Workspaces) {
		return
	}
	m.request().dropdown = false
	m.request().methodDropdown = false
	environments, err := m.loadEnvironments()
	d := &environmentPicker{m: m, workspace: workspace, names: append([]string{""}, environmentNames(environments)...)}
	if err != nil {
		d.error = err.Error()
	}
	for i, name := range d.names {
		if name == m.State.Workspaces[workspace].Environment {
			d.selected = i
		}
	}
	m.pushOverlay(d)
	m.revealEnvironmentOption()
	m.neovimEditor.pendingBinding = ""
}
func (m *Model) chooseEnvironment() {
	d := m.environmentPickerOpen()
	if d == nil {
		return
	}
	if d.selected == len(d.names) {
		m.closeOverlay(m.environmentPickerOpen())
		m.openEnvironmentEditor()
		return
	}
	m.State.Workspaces[d.workspace].Environment = d.names[d.selected]
	m.MarkSessionDirty()
	m.closeOverlay(m.environmentPickerOpen())
	m.invalidateEnvironmentSchema()
	m.status = "Environment selected"
	m.syncEnvironmentContext()
}
func (m *Model) environmentPickerView(s *scene) {
	d := m.environmentPickerOpen()
	x, y, width, height := m.environmentPickerGeometry(len(d.names))
	m.openDialog(s, nil, x, y, width, height, colors.dialogBorder)
	text := surface(colors.foreground, colors.panelBackground)
	s.paint(x+2, y+1, padded("Environment · "+cleanName(m.State.Workspaces[d.workspace].Name), max(1, width-4)), text.Bold(true), actNone, 0)
	d.choices.configure(&d.selected, &d.offset, len(d.names)+1, m.environmentPickerCapacity(), false)
	capacity := d.choices.capacity
	for i := d.offset; i < min(len(d.names)+1, d.offset+capacity); i++ {
		label := "Edit environments…"
		if i < len(d.names) {
			label = cleanName(d.names[i])
			if label == "" {
				label = "None"
			}
			if d.names[i] == m.State.Workspaces[d.workspace].Environment {
				label = "✓ " + label
			}
		}
		style := requestChoiceStyle(i == d.selected, false)
		s.paint(x+1, y+2+i-d.offset, padded(" "+label, max(1, width-2)), style, actEnvironmentOption, i)
	}
	hint := "↑/↓ select · Enter apply · Esc close"
	if d.error != "" {
		hint = d.error
	}
	s.paint(x+2, y+height-2, ansi.Truncate(hint, max(1, width-4), "…"), text, actNone, 0)
}
func (m *Model) environmentEditorView(s *scene) {
	if d := m.bindingsDialog(); d != nil && d.backdropWidth == m.width && d.backdropHeight == m.height {
		m.editorBindingsView(s)
		return
	}
	d := m.environmentEditorOpen()
	_, _, w, h := m.environmentEditorGeometry()
	x, y := m.modal(s, d.backdrop, w, h)
	text := surface(colors.foreground, colors.panelBackground)
	title := "Environments · environments.jsonc"
	if d.title != "" {
		title = d.title
	}
	closeLabel := " F6 Close "
	closeX := x + w - 2 - lipgloss.Width(closeLabel)
	titleWidth := max(0, closeX-(x+2)-1)
	s.paint(x+2, y+1, padded(title, titleWidth), text.Bold(true), actNone, 0)
	s.paint(closeX, y+1, closeLabel, surface(colors.blue, colors.panelBackground), actEnvironmentClose, 0)
	if w < 35 || h < 10 {
		s.paint(x+1, y+3, "Resize terminal · F6 closes", text, actNone, 0)
	} else {
		m.paintEditorPanes(s)
		hint, hintStyle := "JSONC · comments + trailing commas · F6 close · F7 Vim mode", text
		if environments, err := m.loadEnvironments(); err == nil && !d.preview {
			// The file's state first: valid and how many, or its error.
			hint = fmt.Sprintf("✓ %d environments · JSONC: comments and trailing commas · F7 Vim mode", len(environments))
			if len(environments) == 1 {
				hint = strings.Replace(hint, "environments ·", "environment ·", 1)
			}
		}
		if d.preview {
			hint = m.sheetHint()
		}
		if d.error != "" {
			hint, hintStyle = d.error, surface(colors.errorText, colors.panelBackground)
		}
		s.paint(x+2, y+h-2, padded(ansi.Truncate(hint, w-4, "…"), w-4), hintStyle, actNone, 0)
	}
	if m.bindingsDialog() != nil {
		m.editorBindingsView(s)
	}
}
func (m *Model) validateEnvironmentEditor() {
	d := m.environmentEditorOpen()
	if d == nil || d.preview {
		return
	}
	var source struct {
		Revision, Text string
		Changed        bool
	}
	// Inspect changedtick first: cursor/redraw notifications do not copy or parse
	// environment text. Reopening the dialog starts a new validation identity.
	err := m.neovimEditor.client.Call(ed.FnEnvironmentSource, &source, m.environmentsPath(), d.validationRevision)
	if err == nil {
		if !source.Changed {
			return
		}
		d.validationRevision = source.Revision
		m.publishEnvironmentSource(m.environmentsPath(), source.Text, nil)
		_, err = m.loadEnvironments()
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	d.error = message
	if message != m.environmentDiagnostic {
		m.environmentDiagnostic = message
		_ = m.neovimEditor.client.Call(ed.FnSetEnvironmentDiagnostics, nil, m.environmentsPath(), message)
	}
}

// Values are supplied only while the user explicitly enables previews. They
// remain virtual text, separate from documents, autosave and language services.
// environmentSignature identifies the inputs of the native environment
// context. It is compared as a plain struct on every message, so an unchanged
// context costs no formatting or allocation.
type environmentSignature struct {
	root, environment, dir, focus string
	revision                      uint64
	preview                       bool
}

func (m *Model) editorEnvironmentContext() (environmentSignature, []interface{}) {
	if m.neovimEditor == nil || m.neovimEditor.client == nil || m.environmentEditorOpen() != nil {
		return environmentSignature{}, nil
	}
	c := &m.environmentCache
	dir := filepath.Dir(m.request().queryPath)
	signature := environmentSignature{m.neovimEditor.root, m.current().Environment, dir, m.focusedEditorPane(), c.revision, m.State.EnvironmentPreview}
	if signature == m.environmentContext {
		return environmentSignature{}, nil
	}
	values, err := m.environmentValues()
	types := map[string]string{}
	previews := map[string]string{}
	problem := ""
	if err == nil {
		flattenEnvironmentTypes(types, "", values)
		if m.State.EnvironmentPreview {
			for name := range types {
				value, e := lookupEnvironment(values, name)
				if e == nil {
					data, e := json.Marshal(value)
					if e == nil {
						previews[name] = string(data)
					}
				}
			}
		}
	} else {
		problem = err.Error()
	}
	return signature, []interface{}{types, previews, m.State.EnvironmentPreview, problem, dir, m.focusedEditorPane()}
}

func (m *Model) syncEnvironmentContext() {
	signature, args := m.editorEnvironmentContext()
	if args == nil {
		return
	}
	if err := m.neovimEditor.client.Call(ed.FnSetEnvironmentContext, nil, args...); err != nil {
		m.status = err.Error()
		return
	}
	m.environmentContext = signature
}

func (m *Model) environmentURLPreview() (string, bool) {
	text := m.request().url.Value()
	if !m.State.EnvironmentPreview || m.contentFocus == actRequestUrl || !environmentReference.MatchString(text) {
		return "", false
	}
	values, err := m.environmentValues()
	if err != nil {
		return err.Error(), true
	}
	text, err = resolveEnvironmentText(text, values)
	if err != nil {
		return err.Error(), true
	}
	return "→ " + text, false
}
func flattenEnvironmentTypes(result map[string]string, prefix string, values map[string]any) {
	for name, value := range values {
		if prefix == "" && strings.HasPrefix(name, "$") {
			continue // a setting, such as $timeoutSeconds, is not a variable
		}
		key := prefix + name
		kind := "null"
		switch v := value.(type) {
		case string:
			kind = "string"
		case json.Number:
			kind = "number"
		case bool:
			kind = "boolean"
		case []any:
			kind = "array"
		case map[string]any:
			kind = "object"
			flattenEnvironmentTypes(result, key+".", v)
		}
		result[key] = kind
	}
}

// updateEnvironments is the environment overlays' input.
func (m *Model) updateEnvironments(msg tea.Msg) (bool, tea.Cmd) {
	if d := m.environmentPickerOpen(); d != nil {
		return m.updateEnvironmentPicker(d, msg)
	}
	if d := m.environmentEditorOpen(); d != nil {
		return m.updateEnvironmentEditor(d, msg)
	}
	return false, nil
}

// updateEnvironmentPicker is the picker overlay's input.
func (m *Model) updateEnvironmentPicker(d *environmentPicker, msg tea.Msg) (bool, tea.Cmd) {
	switch event := msg.(type) {
	case tea.KeyPressMsg:
		switch event.String() {
		case "ctrl+q", "ctrl+c":
			return true, m.quit()
		case "esc":
			m.closeOverlay(m.environmentPickerOpen())
		case "enter":
			m.chooseEnvironment()
		case "f12":
			m.closeOverlay(m.environmentPickerOpen())
			m.openEnvironmentEditor()
		default:
			key := event.String()
			switch key {
			case "k":
				key = "up"
			case "j", "tab":
				key = "down"
			}
			d.choices.configure(&d.selected, &d.offset, len(d.names)+1, m.environmentPickerCapacity(), false)
			d.choices.key(key, &d.selected, &d.offset, len(d.names)+1, false)
		}
		if m.environmentPickerOpen() != nil {
			m.revealEnvironmentOption()
		}
		return true, nil
	case tea.PasteMsg:
		return true, nil
	case tea.MouseMsg:
		_, hits := m.layoutFor(true)
		target := hitAt(hits, event.Mouse())
		if wheel, ok := event.(tea.MouseWheelMsg); ok {
			if target != nil && target.action == actEnvironmentOption {
				delta := 0
				switch wheel.Button {
				case tea.MouseWheelUp:
					delta = -1
				case tea.MouseWheelDown:
					delta = 1
				}
				d.choices.wheel(&d.offset, len(d.names)+1, delta)
			}
		} else if _, ok := event.(tea.MouseClickMsg); ok && event.Mouse().Button == tea.MouseLeft {
			if target != nil && target.action == actEnvironmentOption {
				d.selected = target.index
				m.chooseEnvironment()
			} else {
				m.closeOverlay(m.environmentPickerOpen())
			}
		}
		return true, nil
	}
	return false, nil
}

// updateEnvironmentEditor is the environment editor overlay's input; keys
// and clicks on its pane go on to the native editor.
func (m *Model) updateEnvironmentEditor(d *environmentEditorDialog, msg tea.Msg) (bool, tea.Cmd) {
	switch event := msg.(type) {
	case editorState:
		m.validateEnvironmentEditor()
		return false, nil
	case tea.KeyPressMsg:
		if m.neovimEditor.capture.active {
			if kept, cmd := m.heldKey(event); kept {
				return true, cmd
			}
		}
		command, _ := resolveEditorBinding(m.State.VimMode, m.neovimEditor.bindings.forMode(m.State.VimMode), m.editorBindingContext(), normalizeEditorKey(event.String()), true)
		// A read-only preview has no text level: Esc closes it, like an overlay.
		if event.String() == "f6" || d.preview && event.String() == "esc" {
			return true, m.closeEnvironmentEditor()
		}
		if m.width < 41 || m.height < 14 {
			return true, nil
		}
		// Keep the normal native editor command set while capturing app actions.
		if command != nil && command.Context == "anywhere" && command.ID != "vim" && command.ID != "keys" {
			return true, nil
		}
	case tea.MouseMsg:
		_, hits := m.layoutFor(true)
		target := hitAt(hits, event.Mouse())
		if target != nil && target.action == actEnvironmentClose {
			if _, ok := event.(tea.MouseClickMsg); ok && event.Mouse().Button == tea.MouseLeft {
				return true, m.closeEnvironmentEditor()
			}
			return true, nil
		}
		if target == nil || !target.action.isEditorPane() {
			return true, nil
		}
	}
	return false, nil
}

// Cached resolution; callers requiring freshness await environmentFreshnessCmd
// first. Workers use the pure resolver with their captured snapshot values.
func (m *Model) resolvedRequestInputs(endpoint, variables, headers string) (string, string, string, error) {
	values, err := m.environmentValues()
	if err != nil {
		return "", "", "", err
	}
	return resolveRequestInputs(endpoint, variables, headers, values)
}

func (m *Model) environmentPickerCapacity() int {
	d := m.environmentPickerOpen()
	return max(1, min(max(8, len(d.names)+5), m.height-4)-4)
}
func (m *Model) revealEnvironmentOption() {
	d := m.environmentPickerOpen()
	if d == nil {
		return
	}
	d.choices.configure(&d.selected, &d.offset, len(d.names)+1, m.environmentPickerCapacity(), true)
}

func (m *Model) environmentDocumentPath() string {
	if d := m.environmentEditorOpen(); d != nil && d.documentPath != "" {
		return d.documentPath
	}
	return m.environmentsPath()
}
func (m *Model) openRequestPreview() {
	p := m.neovimEditor
	if p == nil || m.environmentEditorOpen() != nil {
		return
	}
	r := m.request()
	documents, err := p.readRequestDocuments(r.queryPath)
	if err != nil {
		m.status = err.Error()
		return
	}
	request, err := m.resolveRequestSnapshot(documents)
	if err != nil {
		m.status = err.Error()
		return
	}
	effective := defaultRequestHeaders(request.method)
	for name, values := range request.headers {
		effective[name] = values
	}
	headerValues := map[string]string{}
	for name, values := range effective {
		headerValues[name] = strings.Join(values, ", ")
	}
	title := "Resolved request"
	if name := cleanName(m.current().Environment); name != "" {
		title += " · " + name
	}
	m.openSheet("request-preview.txt", title, resolvedRequestSheet(request.method, request.endpoint, request.operation, request.query, request.variables, headerValues))
}

// sheetHint is a read-only dialog's hint: its find and copy keys as bound in
// the current mode, then Esc.
func (m *Model) sheetHint() string {
	hint := ""
	for _, c := range [][2]string{{"find", "find"}, {"copy", "copy"}} {
		if key := m.editorKeyLabel(c[0]); key != "" && key != "Unassigned" {
			hint += key + " " + c[1] + " · "
		}
	}
	return hint + "Esc close"
}
