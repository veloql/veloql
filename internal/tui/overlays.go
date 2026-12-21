package tui

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// stillOpen is o when it is still on the stack, else nil.
func stillOpen(m *Model, o overlay) overlay {
	for _, open := range m.overlays {
		if open == o {
			return o
		}
	}
	return nil
}

// isInput: messages an overlay consumes; everything else reaches the layout.
func isInput(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseMsg, tea.PasteMsg:
		return true
	}
	return false
}

// helpOverlay is the help dialog. Its page and choice live on Model, which
// remembers the page between openings.
type helpOverlay struct{ m *Model }

func (h *helpOverlay) Update(msg tea.Msg) (overlay, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return h, h.m.quit()
		}
		cmd := h.m.helpKey(msg)
		return stillOpen(h.m, h), cmd
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			if target := h.HitTest(msg.X, msg.Y); target != nil {
				cmd := h.m.helpAction(target.action, target.index)
				return stillOpen(h.m, h), cmd
			}
		}
	}
	if isInput(msg) {
		return h, nil
	}
	return passed{h}, nil
}

func (h *helpOverlay) Paint(s *scene, _ uv.Rectangle) {
	h.m.helpDialog(s)
}

func (h *helpOverlay) HitTest(x, y int) *hit { return h.m.overlayHitTest(x, y) }

// namePrompt is the dialog that names a new workspace or tab, or renames one.
type namePrompt struct {
	m      *Model
	kind   string // "new-workspace", "new-tab", "rename" or "import-curl"
	target contextMenu
	input  textinput.Model
	err    string
	focus  int // input, cancel, primary action
}

func nameInputWidth(width int) int { return max(1, min(54, width-8)-10) }

func newNameInput(width int) textinput.Model {
	input := textinput.New()
	input.CharLimit = 80
	input.Prompt = ""
	styles := textinput.DefaultDarkStyles()
	styles.Focused.Text = surface(colors.foreground, colors.nameField)
	styles.Blurred.Text = surface(colors.secondary, colors.nameField)
	styles.Focused.Placeholder = surface(colors.secondary, colors.nameField)
	styles.Blurred.Placeholder = surface(colors.secondary, colors.nameField)
	styles.Cursor.Color = paletteColor(colors.blue)
	input.SetStyles(styles)
	if width > 0 {
		input.SetWidth(nameInputWidth(width))
	}
	return input
}

func (p *namePrompt) Update(msg tea.Msg) (overlay, tea.Cmd) {
	m := p.m
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		pressed := msg.String()
		switch pressed {
		case "ctrl+c":
			return p, m.quit()
		case "esc":
			m.cancelName()
		case "tab", "shift+tab":
			delta := 1
			if pressed == "shift+tab" {
				delta = 2
			}
			p.focus = (p.focus + delta) % 3
			if p.focus == 0 {
				return p, p.input.Focus()
			}
			p.input.Blur()
		case "enter":
			if p.focus == 1 {
				m.cancelName()
			} else {
				m.commitName()
			}
		default:
			if p.focus != 0 {
				return p, nil
			}
			p.err = ""
			var cmd tea.Cmd
			p.input, cmd = p.input.Update(msg)
			return p, cmd
		}
		return stillOpen(m, p), nil
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			if target := p.HitTest(msg.X, msg.Y); target != nil {
				switch target.action {
				case actSave:
					m.commitName()
				case actCancel:
					m.cancelName()
				case actNameInput:
					p.focus = 0
					return p, p.input.Focus()
				}
			}
		}
		return stillOpen(m, p), nil
	case tea.PasteMsg:
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		return p, cmd
	case tea.MouseMsg:
		return p, nil
	}
	return passed{p}, nil
}

func (p *namePrompt) Paint(s *scene, _ uv.Rectangle) {
	p.m.nameDialog(s)
}

func (p *namePrompt) HitTest(x, y int) *hit { return p.m.overlayHitTest(x, y) }

// The context menu (contextMenu, in model.go) is the workspace or tab menu.
func (c *contextMenu) Update(msg tea.Msg) (overlay, tea.Cmd) {
	m := c.m
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			return c, m.quit()
		case "esc":
			return nil, nil
		case "up", "k":
			c.selected = (c.selected + len(contextMenuItems) - 1) % len(contextMenuItems)
		case "down", "j", "tab":
			c.selected = (c.selected + 1) % len(contextMenuItems)
		case "enter":
			cmd := m.menuAction(c.selected)
			return stillOpen(m, c), cmd
		case "r", "f2":
			cmd := m.menuAction(int(menuRename))
			return stillOpen(m, c), cmd
		}
		return c, nil
	case tea.MouseClickMsg:
		point := msg.Mouse()
		if point.Button == tea.MouseRight {
			// A right click elsewhere opens that item's menu instead.
			m.closeOverlay(c)
			_, backgroundHits := m.layoutFor(true)
			if h := hitAt(backgroundHits, point); h != nil && itemHit(*h) {
				m.openMenu(*h)
				m.contextMenuOpen().x, m.contextMenuOpen().y = point.X, point.Y+1
			}
			return nil, nil
		}
		if point.Button == tea.MouseLeft {
			if target := c.HitTest(point.X, point.Y); target != nil {
				cmd := m.menuAction(target.index)
				return stillOpen(m, c), cmd
			}
			return nil, nil
		}
		return c, nil
	}
	if isInput(msg) {
		return c, nil
	}
	return passed{c}, nil
}

func (c *contextMenu) Paint(s *scene, _ uv.Rectangle) { c.m.contextPopup(s) }

func (c *contextMenu) HitTest(x, y int) *hit { return c.m.overlayHitTest(x, y) }

// The bindings dialog consumes what updateEditorBindings handles.
func (d *editorBindingsDialog) Update(msg tea.Msg) (overlay, tea.Cmd) {
	handled, cmd := d.m.updateEditorBindings(msg)
	if !handled {
		return passed{d}, cmd
	}
	return stillOpen(d.m, d), cmd
}

func (d *editorBindingsDialog) Paint(s *scene, _ uv.Rectangle) {
	d.m.editorBindingsView(s)
}

func (d *editorBindingsDialog) HitTest(x, y int) *hit { return d.m.overlayHitTest(x, y) }

func (d *environmentPicker) Update(msg tea.Msg) (overlay, tea.Cmd) {
	handled, cmd := d.m.updateEnvironmentPicker(d, msg)
	if !handled {
		return passed{d}, cmd
	}
	return stillOpen(d.m, d), cmd
}

func (d *environmentPicker) Paint(s *scene, _ uv.Rectangle) {
	d.m.environmentPickerView(s)
}

func (d *environmentPicker) HitTest(x, y int) *hit { return d.m.overlayHitTest(x, y) }

// The environment editor hosts a native pane: keys and clicks it does not
// take go on to the editor.
func (d *environmentEditorDialog) Update(msg tea.Msg) (overlay, tea.Cmd) {
	handled, cmd := d.m.updateEnvironmentEditor(d, msg)
	if !handled {
		return passed{d}, cmd
	}
	return stillOpen(d.m, d), cmd
}

func (d *environmentEditorDialog) Paint(s *scene, _ uv.Rectangle) {
	d.m.environmentEditorView(s)
}

func (d *environmentEditorDialog) HitTest(x, y int) *hit { return d.m.overlayHitTest(x, y) }
