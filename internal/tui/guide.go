package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	helpStart = iota
	helpKeys
	helpLayouts
)

func (m *Model) openHelp() {
	if m.helpDialogOpen() == nil {
		m.pushOverlay(&helpOverlay{m: m})
	}
	m.helpChoice = 0
	if m.helpPage == helpLayouts {
		m.openTaskLayouts()
	}
}
func (m *Model) openTaskLayouts() {
	if m.helpDialogOpen() == nil {
		m.pushOverlay(&helpOverlay{m: m})
	}
	m.helpPage = helpLayouts
	m.helpChoice = 0
	if s := m.request().taskLayouts; s.Used {
		m.helpChoice = s.Active
	}
}

// helpStartActions are the Start page's buttons: two places to go, then the
// tour. The Layouts page tab opens the layouts.
var helpStartActions = []string{"Endpoint", "Query", "Take the tour"}

func (m *Model) helpChoiceCount() int {
	switch m.helpPage {
	case helpStart:
		return len(helpStartActions)
	case helpLayouts:
		return len(taskLayoutNames)
	}
	return 0
}
func (m *Model) helpKey(msg tea.KeyPressMsg) tea.Cmd {
	var overrides map[string]string
	if m.neovimEditor != nil {
		overrides = m.neovimEditor.bindings.forMode(m.State.VimMode)
	}
	if c, _ := resolveEditorBinding(m.State.VimMode, overrides, "pane", normalizeEditorKey(msg.String()), true); c != nil && c.ID == "quit_ctrl_q" {
		return m.quit()
	}
	switch msg.String() {
	case "f9":
		if m.neovimEditor != nil {
			m.closeOverlay(m.helpDialogOpen())
			m.openEditorBindings()
		}
	case "esc", "?", "f1":
		m.closeOverlay(m.helpDialogOpen())
	case "left", "right":
		delta := 1
		if msg.String() == "left" {
			delta = -1
		}
		m.helpPage = (m.helpPage + delta + 3) % 3
		m.helpChoice = 0
		if m.helpPage == helpLayouts {
			m.openTaskLayouts()
		}
	case "tab", "shift+tab", "up", "down":
		delta := 1
		if msg.String() == "shift+tab" || msg.String() == "up" {
			delta = -1
		}
		m.helpChoice = (m.helpChoice + delta + m.helpChoiceCount() + 1) % (m.helpChoiceCount() + 1)
	case "enter", " ":
		if m.helpChoice >= m.helpChoiceCount() {
			m.closeOverlay(m.helpDialogOpen())
			return nil
		}
		if m.helpPage == helpLayouts {
			return m.helpAction(actHelpLayout, m.helpChoice)
		}
		return m.helpAction(actHelpStart, m.helpChoice)
	}
	return nil
}
func (m *Model) helpAction(action uiAction, index int) tea.Cmd {
	switch action {
	case actCloseHelp:
		m.closeOverlay(m.helpDialogOpen())
	case actHelpPage:
		m.helpPage = min(max(index, 0), 2)
		m.helpChoice = 0
		if m.helpPage == helpLayouts {
			m.openTaskLayouts()
		}
	case actHelpLayout:
		m.closeOverlay(m.helpDialogOpen())
		return m.applyTaskLayout(index, true)
	case actHelpStart:
		switch index {
		case 0:
			m.closeOverlay(m.helpDialogOpen())
			return m.setContentFocus(actRequestUrl)
		case 1:
			m.closeOverlay(m.helpDialogOpen())
			return m.focusTaskEditor("query")
		case 2:
			m.closeOverlay(m.helpDialogOpen())
			return m.startTour()
		}
	}
	return nil
}
func (m *Model) paintHelpPages(s *scene, x, y, width int) {
	style := surface(colors.foreground, colors.panelBackground)
	for i, label := range []string{" Start ", " Keys ", " Layouts "} {
		st := style
		if m.helpPage == i {
			st = surface(colors.blue, colors.selection).Bold(true)
		}
		s.paint(x+3+i*11, y+2, label, st, actHelpPage, i)
	}
	if m.helpPage == helpKeys {
		return
	}
	muted := surface(colors.secondary, colors.panelBackground)
	if m.helpPage == helpLayouts {
		descriptions := []string{"Return to your previous manual arrangement", "Query and inputs; Response collapsed", "Response; Query and Composer collapsed", "Composer and Query; inputs and Response collapsed"}
		for i, name := range taskLayoutNames {
			label := fmt.Sprintf("%-9s %s", name, descriptions[i])
			if m.request().taskLayouts.Used && m.request().taskLayouts.Active == i {
				label = "• " + label
			} else {
				label = "  " + label
			}
			st := style
			if m.helpChoice == i {
				st = surface(colors.blue, colors.selection)
			}
			s.paint(x+3, y+3+i, padded(label, width-6), st, actHelpLayout, i)
		}
		s.paint(x+3, y+8, padded("Sizes and pane choices are remembered per request.", width-6), muted, actNone, 0)
	} else {
		for i, line := range m.helpLines() {
			s.paint(x+3, y+3+i, padded(line.text, width-6), muted, actNone, 0)
		}
		// Actions, drawn as buttons so they do not read as a second row of
		// page tabs; only the focused one is highlighted.
		s.paint(x+3, y+8, "Go to ", muted, actNone, 0)
		bx := x + 9
		for i, label := range helpStartActions {
			if i == 2 {
				s.paint(bx, y+8, "or ", muted, actNone, 0)
				bx += 3
			}
			st := surface(colors.foreground, colors.nameField)
			if m.helpChoice == i {
				st = surface(colors.blue, colors.focusedCancel)
			}
			s.paint(bx, y+8, " "+label+" ", st, actHelpStart, i)
			bx += lipgloss.Width(label) + 4
		}
	}
}

// helpLine is one line of the help page and the commands whose keys it
// names, so a test can require each to exist.
type helpLine struct {
	text     string
	commands []string
}

func (m *Model) helpLines() []helpLine {
	return []helpLine{
		{"1  Set the GraphQL endpoint in the request toolbar.", nil},
		{"2  Write a query: click Query, or " + m.editorKeyLabel("pane_4") + " from a list, and type.", []string{"pane_4"}},
		{"3  " + m.sendKeyLabel() + " sends; inspect status and Response details.", []string{"send"}},
		m.helpPanesLine(),
	}
}

// helpPanesLine says how to move between panes: F6 from any pane, the pane
// keys outside a text pane, where they type (Input spec, Text panes).
func (m *Model) helpPanesLine() helpLine {
	moves := "Panes: " + m.editorKeyLabel("pane_next_f6") + " from any pane; "
	last := fmt.Sprintf("pane_%d", lastPane)
	numbers := m.editorKeyLabel("pane_1") + "-" + m.editorKeyLabel(last)
	if m.State.VimMode {
		return helpLine{moves + "Normal Space leads pane keys.", []string{"pane_next_f6"}}
	}
	return helpLine{moves + numbers + ", or " + m.editorKeyLabel("pane_key") + " then " + numbers + " in an editor.", []string{"pane_next_f6", "pane_1", last, "pane_key"}}
}

// footerItem is one footer hint: the key it shows, its label, and the key
// binding a click presses, so a click does what the key does.
type footerItem struct{ key, label, press string }

// commandItem is the footer item for command id, labelled with its key.
func (m *Model) commandItem(id, label string) (footerItem, bool) {
	binding := m.commandBinding(id)
	if binding == "" || strings.Contains(binding, " ") {
		return footerItem{}, false
	}
	return footerItem{keyLabel(binding), label, binding}, true
}

// footerItems is the footer line for the current level (Input spec, Footer):
// the level's own keys (footerParts), then Actions and Help.
func (m *Model) footerItems() []footerItem {
	own, rest := m.footerParts()
	return append(own, rest...)
}

// footerParts is the footer line in two parts: the keys of the focused pane
// or level, which keep their room ahead of the status text, and the rest. A
// pane shows its local keys (Send follows); a text pane Send, F6 Next pane (Esc
// Close in the environment editor, Space Keys or Esc Normal in Vim mode) and
// Ctrl+O Pane keys; after Ctrl+O or Vim Normal Space, the pane keys it runs.
func (m *Model) footerParts() (own, rest []footerItem) {
	var send footerItem
	for _, id := range []string{"send_ctrl_j", "send_f5", "send"} {
		if item, ok := m.commandItem(id, "Send"); ok {
			send = item
			break
		}
	}
	add := func(items *[]footerItem, id, label string) {
		if item, ok := m.commandItem(id, label); ok {
			*items = append(*items, item)
		}
	}
	if m.paneKeyPending() {
		own = append(own, footerItem{fmt.Sprintf("1-%d", lastPane), "Panes", "1"})
		for _, entry := range []struct{ id, label string }{{"help", "Keys"}, {"send", "Send"}, {"palette", "Actions"}, {"new_item", "New"}, {"close_item", "Close"}, {"switcher", "Tabs"}, {"sidebar", "Sidebar"}, {"layout_next", "Layout"}, {"quit", "Quit"}} {
			add(&own, entry.id, entry.label)
		}
		return append(own, footerItem{"Esc", "Cancel", "esc"}), nil
	}
	if m.textLevel() {
		if send.press != "" {
			own = append(own, send)
		}
		if m.State.VimMode && m.focusedEditorPane() != "" {
			mode := ""
			if m.neovimEditor != nil {
				mode = m.neovimEditor.state.Mode
			}
			if mode == "" || strings.HasPrefix(mode, "n") {
				own = append(own, footerItem{"Space", "Keys", "space"})
			} else {
				own = append(own, footerItem{"Esc", "Normal", "esc"})
			}
		} else if m.environmentEditorOpen() != nil {
			own = append(own, footerItem{"Esc", "Close", "esc"})
		} else {
			own = append(own, footerItem{"F6", "Next pane", "f6"})
		}
		if m.environmentEditorOpen() == nil {
			add(&own, "pane_key", "Pane keys")
		}
		add(&rest, "palette_ctrl_k", "Actions")
		return own, rest
	}
	switch m.currentPane() {
	case paneWorkspaces:
		own = []footerItem{{"↑↓", "Select", "down"}}
	case paneRequest:
		own = []footerItem{{"←→", "Request", "right"}, {"↓", "Bar", "down"}}
		if !m.onTabRow() {
			own = []footerItem{{"←→", "Choose", "right"}, {"Enter", "Activate", "enter"}, {"↑", "Tabs", "up"}}
		}
	case paneComposer:
		own = []footerItem{{"Space", "Add/remove", "space"}, {"e", "Source", "e"}, {"r", "Refresh", "r"}, {"i", "Info", "i"}}
		if m.contentFocus == actRequestComposerInfo {
			own = []footerItem{{"↑↓", "Scroll", "down"}, {"i", "Tree", "i"}}
		}
	case paneQuery:
		own = []footerItem{{"Enter", "Edit", "enter"}, {"/", "Find", "/"}}
		if m.contentFocus == actRequestOperation {
			own = []footerItem{{"Enter", "Operation", "enter"}, {"i", "Edit", "i"}}
		}
	case paneInputs:
		own = []footerItem{{"←→", "Variables/Headers", "right"}, {"Enter", "Edit", "enter"}}
	case paneResponse:
		own = []footerItem{{"/", "Find", "/"}, {"y", "Copy", "y"}, {"t", "View", "t"}, {"d", "Details", "d"}}
	}
	if send.press != "" {
		rest = append(rest, send)
	}
	add(&rest, "help", "Keys")
	add(&rest, "palette", "Actions")
	return own, rest
}

// contextualHint is the footer line, every item.
func (m *Model) contextualHint() string {
	return joinFooter(m.footerItems())
}

func joinFooter(items []footerItem) string {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = item.key + " " + item.label
	}
	return strings.Join(parts, " · ")
}

// fittingItems is as many footer items as fit in width, in order.
func (m *Model) fittingItems(width int) []footerItem {
	items := m.footerItems()
	for n := len(items); n > 0; n-- {
		if lipgloss.Width(joinFooter(items[:n])) <= width {
			return items[:n]
		}
	}
	return nil
}

// fittingHint is the footer line with as many items as fit in width.
func (m *Model) fittingHint(width int) string {
	return joinFooter(m.fittingItems(width))
}

// clickFooterItem presses the key footer item i shows.
func (m *Model) clickFooterItem(i int) tea.Cmd {
	items := m.footerItems()
	if i < 0 || i >= len(items) {
		return nil
	}
	key, ok := keyFromBinding(items[i].press)
	if !ok {
		return nil
	}
	_, cmd := m.update(key)
	return cmd
}

// keysLine is one line of the Keys page: a heading, or key and action pairs.
type keysLine struct {
	heading bool
	text    string
	pairs   []tourKeyRow
}

// paneKeyRows is pane's local keys, as the Panes table lists them.
func (m *Model) paneKeyRows(pane paneID) []tourKeyRow {
	vim := m.State.VimMode
	editor := func(extra ...tourKeyRow) []tourKeyRow {
		if vim {
			return append([]tourKeyRow{{"Vim", "keys"}, {"Space", "then a pane key, in Normal"}}, extra...)
		}
		rows := append([]tourKeyRow{{"Type", "to edit"}}, m.tourKeys("find", "find", "hover", "documentation", "format_alt", "format", "comment", "comment a line")...)
		return append(rows, extra...)
	}
	switch pane {
	case paneWorkspaces:
		return []tourKeyRow{{"↑↓", "select"}, {"Home End", "first, last"}, {"PgUp PgDn", "scroll"}, {"Drag", "reorder"}}
	case paneRequest:
		if !m.onTabRow() {
			return []tourKeyRow{{"Type", "the URL"}, {"←→", "past its ends, along the bar"}, {"Enter", "open the focused control"}, {"↑", "back to the tabs"}}
		}
		return append([]tourKeyRow{{"←→", "select a request"}, {"Home End", "first, last"}, {"↓ Enter", "into the bar, at the URL"}}, m.tourKeys("focus_url", "the URL from any pane")...)
	case paneComposer:
		if m.contentFocus == actRequestComposerInfo {
			return []tourKeyRow{{"↑↓", "scroll Info"}, {"i", "back to the tree"}}
		}
		return []tourKeyRow{{"↑↓", "move"}, {"→←", "expand, collapse"}, {"Space", "add or remove in Query"}, {"e", "show in Query"}, {"i", "Info"}, {"r", "reload the schema"}}
	case paneQuery:
		return editor()
	case paneInputs:
		return editor(tourKeyRow{"Click", "Variables or Headers"})
	case paneResponse:
		if vim {
			return editor()
		}
		return []tourKeyRow{{"/", "find"}, {"n N", "next, previous match"}, {"Shift+↑↓", "select"}, {"y", "copy"}, {"t", "JSON or HTTP"}, {"d", "details"}, {"Esc", "clear"}}
	}
	return nil
}

// keysPageLines is the Keys page, wrapped to width: the focused pane's keys
// first, then the keys that work anywhere, then the pane keys, which work
// outside text panes or after Ctrl+O.
func (m *Model) keysPageLines(width int) []keysLine {
	var lines []keysLine
	section := func(title string, rows []tourKeyRow) {
		if len(rows) == 0 {
			return
		}
		if len(lines) > 0 {
			lines = append(lines, keysLine{})
		}
		lines = append(lines, keysLine{heading: true, text: ansi.Truncate(title, width, "…")})
		line, used := keysLine{}, 0
		for _, row := range rows {
			w := lipgloss.Width(row.key) + 1 + lipgloss.Width(row.action)
			if len(line.pairs) > 0 && used+3+w > width {
				lines = append(lines, line)
				line, used = keysLine{}, 0
			}
			if len(line.pairs) > 0 {
				used += 3
			}
			line.pairs = append(line.pairs, row)
			used += w
		}
		lines = append(lines, line)
	}
	pane := m.currentPane()
	section(fmt.Sprintf("%d %s (focused)", pane, paneNames[pane]), m.paneKeyRows(pane))
	section("Anywhere, even while typing", append([]tourKeyRow{{m.sendKeyLabel(), "send"}}, m.tourKeys(
		"pane_key", "then a pane key",
		"palette_ctrl_k", "actions",
		"pane_next_f6 pane_prev_f6", "next, previous pane",
		"help_f1", "help",
		"keys", "every key",
		"vim", "Vim mode")...))
	paneKeys := append([]tourKeyRow{{m.tourKey("pane_1") + "-" + m.tourKey(fmt.Sprintf("pane_%d", lastPane)), "go to a pane"}}, m.tourKeys(
		"focus_url", "the URL",
		"send", "send",
		"cancel_request", "cancel",
		"switcher", "find a request",
		"new_item", "new",
		"close_item", "close",
		"reopen_item", "reopen the last closed",
		"rename_item", "rename",
		"item_menu", "item menu",
		"prev_tab next_tab", "previous, next request",
		"move_earlier move_later", "move",
		"operation", "operation",
		"environment", "environment",
		"environments", "edit environments",
		"request_preview", "resolved values",
		"sidebar", "sidebar",
		"layout_next layout_prev", "layouts",
		"palette", "actions",
		"help", "these keys",
		"quit", "quit")...)
	title := "Pane keys: outside text panes, or after " + m.tourKey("pane_key")
	if m.State.VimMode {
		title = "Pane keys: outside editors, or after Normal Space"
	}
	section(title, paneKeys)
	return lines
}
