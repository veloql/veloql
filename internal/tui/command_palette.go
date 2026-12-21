package tui

import (
	"strings"
	"sync"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// paletteAliases names each alias command's primary: the palette lists an
// action once, with all of its keys.
var paletteAliases = map[string]string{
	"send_ctrl_j": "send", "send_f5": "send", "send_ctrl_enter": "send", "palette_ctrl_k": "palette", "help_f1": "help",
	"pane_next_f6": "pane_next", "pane_prev_f6": "pane_prev", "new_item_ctrl_t": "new_item", "new_item_ctrl_n": "new_item", "close_item_ctrl_w": "close_item",
	"rename_item_f2": "rename_item", "item_menu_shift_f10": "item_menu", "prev_tab_alt": "prev_tab", "next_tab_alt": "next_tab",
	"quit_ctrl_q": "quit", "quit_ctrl_c": "quit",
}

// paletteItem is a command or a tab. The Bubbles list filters on its title.
type paletteItem struct {
	title, keys    string
	command        string // command ID, or "" for a tab
	workspace, tab int
}

func (i paletteItem) FilterValue() string { return i.title }

// paletteDialog is the command palette (Ctrl+K or :) and the tab switcher
// (/), the same list scoped to tabs. The Bubbles list holds the items and
// runs the fuzzy filter; the dialog paints the visible rows itself so every
// cell has an explicit background.
type paletteDialog struct {
	m        *Model
	tabsOnly bool
	input    textinput.Model
	list     list.Model
	commands []list.Item
	tabs     []list.Item
	choices  choiceList
	selected int
	offset   int
}

func (m *Model) openPalette(tabsOnly bool) tea.Cmd {
	d := &paletteDialog{m: m, tabsOnly: tabsOnly}
	d.input = textinput.New()
	d.input.Prompt = ""
	d.input.CharLimit = 120
	styles := textinput.DefaultDarkStyles()
	styles.Focused.Text = surface(colors.foreground, colors.nameField)
	styles.Focused.Placeholder = surface(colors.secondary, colors.nameField)
	d.input.SetStyles(styles)
	d.input.Placeholder = "Type a command or tab name"
	if tabsOnly {
		d.input.Placeholder = "Type a tab name"
	}
	if !tabsOnly {
		d.commands = m.paletteCommands()
	}
	d.list = paletteList()
	d.filter()
	m.pushOverlay(d)
	return d.input.Focus()
}

// emptyPaletteList is the palette's filter list as configured, built once:
// building and configuring a Bubbles list was most of opening the palette.
var emptyPaletteList = sync.OnceValue(func() list.Model {
	l := list.New(nil, list.NewDefaultDelegate(), 0, 0)
	l.Filter = list.DefaultFilter
	l.SetShowFilter(false)
	l.SetShowHelp(false)
	l.SetShowStatusBar(false)
	l.SetShowTitle(false)
	l.SetShowPagination(false)
	return l
})

// paletteList is a copy of the empty list; SetItems gives a copy items of
// its own.
func paletteList() list.Model { return emptyPaletteList() }

// paletteCommands are the pane and Anywhere commands in the table's order,
// one row per action, each with its keys.
func (m *Model) paletteCommands() []list.Item {
	var items []list.Item
	index := map[string]int{}
	for _, c := range paneCommands(m.State.VimMode) {
		id := c.ID
		if primary, ok := paletteAliases[id]; ok {
			id = primary
		}
		label := ""
		if key := effectiveKey(c, m.bindingOverrides()); key != "" {
			label = keyLabel(key)
		}
		if i, ok := index[id]; ok {
			item := items[i].(paletteItem)
			if label != "" {
				item.keys = strings.TrimPrefix(item.keys+" · "+label, " · ")
			}
			items[i] = item
			continue
		}
		index[id] = len(items)
		items = append(items, paletteItem{title: c.Label, keys: label, command: id})
	}
	return items
}

// tabItems lists every tab, the first time a filter needs them: opening the
// palette shows only commands, and thousands of tab rows delayed it.
func (d *paletteDialog) tabItems() []list.Item {
	if d.tabs == nil {
		d.tabs = []list.Item{}
		for w, workspace := range d.m.State.Workspaces {
			for t, tab := range workspace.Tabs {
				d.tabs = append(d.tabs, paletteItem{title: cleanName(tab.Name), keys: cleanName(workspace.Name), workspace: w, tab: t})
			}
		}
	}
	return d.tabs
}

// filter shows every command (or every tab) for an empty query, and the
// fuzzy matches of commands and tabs together otherwise.
func (d *paletteDialog) filter() {
	query := strings.TrimSpace(d.input.Value())
	items := d.commands
	if d.tabsOnly || query != "" {
		items = append(append([]list.Item{}, d.commands...), d.tabItems()...)
	}
	d.list.SetItems(items)
	if query == "" {
		d.list.ResetFilter()
	} else {
		d.list.SetFilterText(query)
	}
	d.selected, d.offset = 0, 0
}

func (d *paletteDialog) visible() []list.Item { return d.list.VisibleItems() }

func (d *paletteDialog) geometry() (x, y, width, height, rows int) {
	m := d.m
	width = min(64, m.width-4)
	rows = max(1, min(len(d.visible()), m.height-10, 14))
	height = rows + 6
	x = max(0, (m.width-width)/2)
	y = max(0, min(3, m.height-height))
	return
}

func (d *paletteDialog) run(index int) tea.Cmd {
	items := d.visible()
	if index < 0 || index >= len(items) {
		return nil
	}
	item := items[index].(paletteItem)
	d.m.closeOverlay(d)
	if item.command == "" {
		m := d.m
		m.State.Active = item.workspace
		m.current().Active = item.tab
		m.focus = tabs
		m.reveal()
		return nil
	}
	for _, c := range paneCommands(d.m.State.VimMode) {
		if c.ID == item.command {
			return d.m.runPaneCommand(c)
		}
	}
	return nil
}

func (d *paletteDialog) Update(msg tea.Msg) (overlay, tea.Cmd) {
	_, _, _, _, rows := d.geometry()
	count := len(d.visible())
	d.choices.configure(&d.selected, &d.offset, count, rows, false)
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			return d, d.m.quit()
		case "esc":
			d.m.closeOverlay(d)
			return nil, nil
		case "enter":
			cmd := d.run(d.selected)
			return stillOpen(d.m, d), cmd
		case "up", "down", "pgup", "pgdown":
			d.choices.key(msg.String(), &d.selected, &d.offset, count, false)
			return d, nil
		}
		before := d.input.Value()
		var cmd tea.Cmd
		d.input, cmd = d.input.Update(msg)
		if d.input.Value() != before {
			d.filter()
		}
		return d, cmd
	case tea.PasteMsg:
		var cmd tea.Cmd
		d.input, cmd = d.input.Update(msg)
		d.filter()
		return d, cmd
	case tea.MouseWheelMsg:
		delta := 1
		if msg.Button == tea.MouseWheelUp {
			delta = -1
		}
		d.choices.wheel(&d.offset, count, delta)
		return d, nil
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return d, nil
		}
		x, y, width, height, _ := d.geometry()
		if target := d.HitTest(msg.X, msg.Y); target != nil && target.action == actPaletteOption {
			cmd := d.run(target.index)
			return stillOpen(d.m, d), cmd
		}
		if msg.X < x || msg.X >= x+width || msg.Y < y || msg.Y >= y+height {
			d.m.closeOverlay(d)
			return nil, nil
		}
		return d, nil
	}
	if isInput(msg) {
		return d, nil
	}
	return passed{d}, nil
}

func (d *paletteDialog) Paint(s *scene, _ uv.Rectangle) {
	m := d.m
	x, y, width, height, rows := d.geometry()
	d.choices.configure(&d.selected, &d.offset, len(d.visible()), rows, false)
	m.openDialog(s, nil, x, y, width, height, colors.dialogBorder)
	text := surface(colors.foreground, colors.panelBackground)
	muted := surface(colors.secondary, colors.panelBackground)
	title := "Commands"
	if d.tabsOnly {
		title = "Switch tab"
	}
	s.paint(x+2, y+1, padded(title, max(1, width-4)), text.Bold(true), actNone, 0)
	fieldWidth := max(1, width-4)
	fieldStyle := surface(colors.foreground, colors.nameField)
	d.input.SetWidth(max(1, fieldWidth-2))
	input := d.input.View()
	field := fieldStyle.Render(" ") + input + fieldStyle.Render(strings.Repeat(" ", max(0, fieldWidth-1-lipgloss.Width(input))))
	s.paint(x+2, y+2, field, fieldStyle, actNone, 0)
	items := d.visible()
	if len(items) == 0 {
		s.paint(x+1, y+3, padded(" No matches", max(1, width-2)), muted, actNone, 0)
	}
	for i := d.offset; i < min(len(items), d.offset+rows); i++ {
		item := items[i].(paletteItem)
		selected := i == d.selected
		style := requestChoiceStyle(selected, false)
		keys := ansi.Truncate(item.keys, max(0, (width-4)/2), "…")
		// The row is the box's interior, width-2 cells: a space, the label,
		// the gap, the keys and a space.
		label := ansi.Truncate(item.title, max(1, width-5-lipgloss.Width(keys)), "…")
		gap := max(1, width-4-lipgloss.Width(label)-lipgloss.Width(keys))
		s.paint(x+1, y+3+i-d.offset, " "+label+strings.Repeat(" ", gap)+keys+" ", style, actPaletteOption, i)
	}
	hint := "↑/↓ select · Enter run · Esc close"
	s.paint(x+2, y+height-2, padded(ansi.Truncate(hint, max(1, width-4), "…"), max(1, width-4)), muted, actNone, 0)
}

func (d *paletteDialog) HitTest(x, y int) *hit { return d.m.overlayHitTest(x, y) }

// keyLabel is a key sequence as the footer, help and palette show it.
// keyNames are the display names of named keys.
var keyNames = map[string]string{"tab": "Tab", "shift+tab": "Shift+Tab", "enter": "Enter", "esc": "Esc", "space": "Space", "pgup": "PgUp", "pgdown": "PgDn", "home": "Home", "end": "End", "up": "↑", "down": "↓", "left": "←", "right": "→", "backspace": "Backspace", "delete": "Delete"}

func keyLabel(sequence string) string {
	var out []string
	for _, key := range strings.Fields(sequence) {
		parts := strings.Split(key, "+")
		last := parts[len(parts)-1]
		if len(parts) == 2 && parts[0] == "shift" && len(last) == 1 {
			out = append(out, strings.ToUpper(last))
			continue
		}
		for i, part := range parts {
			switch {
			case part == "ctrl":
				parts[i] = "Ctrl"
			case part == "alt":
				parts[i] = "Alt"
			case part == "shift":
				parts[i] = "Shift"
			case keyNames[part] != "":
				parts[i] = keyNames[part]
			case len(part) > 1 && part[0] == 'f' && part[1] >= '0' && part[1] <= '9':
				parts[i] = "F" + part[1:]
			case len(part) == 1 && i > 0:
				parts[i] = strings.ToUpper(part)
			}
		}
		out = append(out, strings.Join(parts, "+"))
	}
	return strings.Join(out, " ")
}
