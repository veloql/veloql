package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	ed "github.com/veloql/veloql/internal/editor"
)

// The numbered panes of the Input spec (docs/spec.md). A text pane (Query,
// Inputs, the URL) takes typing as soon as it has focus; the other panes take
// their local keys and the single-letter global pane keys. A pane is derived
// from (focus, contentFocus); there is no separate state.
type paneID int

const (
	paneNone paneID = iota
	paneWorkspaces
	paneRequest // the tab row and the request bar, one pane
	paneComposer
	paneQuery
	paneInputs
	paneResponse
)

var paneNames = [...]string{"", "Workspaces", "Request", "Composer", "Query", "Inputs", "Response"}

// lastPane is the highest pane number, the last digit key.
const lastPane = paneResponse

// onTabRow reports whether focus is on the Request pane's tab row, where the
// pane rests: not a text field, so letter keys act.
func (m *Model) onTabRow() bool {
	return m.contentFocus == actNone && m.focus != workspaces
}

// focusURL puts focus in the URL, typing, with the cursor at its end.
func (m *Model) focusURL() tea.Cmd {
	r := m.request()
	r.dropdown, r.methodDropdown = false, false
	m.setContentFocus(actRequestUrl)
	r.url.CursorEnd()
	return r.url.Focus()
}

// currentPane is the focused pane. Buttons and dividers fold into the pane
// they belong to; they are not focus stops of their own.
func (m *Model) currentPane() paneID {
	switch m.contentFocus {
	case actNone:
		if m.focus == workspaces {
			return paneWorkspaces
		}
		return paneRequest
	case actRequestSidebarDivider:
		return paneWorkspaces
	case actRequestMethod, actRequestUrl, actRequestEnvironment, actRequestSend:
		return paneRequest
	case actRequestQuery, actEditorQuery, actRequestHorizontal, actRequestOperation:
		return paneQuery
	case actRequestInputVariables, actRequestInputHeaders, actRequestVariables, actEditorVariables, actEditorHeaders, actRequestVertical:
		return paneInputs
	case actRequestResponse, actRequestJson, actRequestHttp, actRequestResponseDetails, actEditorResponse:
		return paneResponse
	}
	if m.contentFocus.isComposer() {
		return paneComposer
	}
	return paneRequest
}

// textLevel: keys go to a text field or the native editor. Default-mode
// Response is not a text pane; Vim mode gives Neovim every key in its panes.
func (m *Model) textLevel() bool {
	if m.contentFocus == actRequestUrl {
		return m.request().url.Focused()
	}
	switch m.focusedEditorPane() {
	case "query", "variables", "headers", "environments":
		return true
	case "response":
		return m.State.VimMode
	}
	return false
}

// paneShown: the pane is a Tab stop (not hidden or collapsed).
func (m *Model) paneShown(id paneID) bool {
	r := m.request()
	switch id {
	case paneWorkspaces:
		return !m.sidebarCollapsed()
	case paneRequest:
		return true
	case paneComposer:
		return m.composerEnabled && !m.composer().collapsed
	case paneQuery:
		return !r.queryCollapsed
	case paneInputs:
		return !r.queryCollapsed && !r.variablesCollapsed
	case paneResponse:
		return !r.responseCollapsed
	}
	return false
}

// stepPane moves to the next (delta 1) or previous (delta -1) shown pane.
func (m *Model) stepPane(delta int) tea.Cmd {
	current := m.currentPane()
	for i := 1; i <= len(paneNames); i++ {
		id := paneID((int(current)-1+delta*i+7*len(paneNames))%7 + 1)
		if m.paneShown(id) {
			return m.focusPane(id)
		}
	}
	return nil
}

// focusPane focuses pane id, restoring it if collapsed. Text panes take
// typing at once: Query and Inputs focus their native editor, the request
// bar its URL field.
func (m *Model) focusPane(id paneID) tea.Cmd {
	r := m.request()
	r.dropdown, r.methodDropdown = false, false
	switch id {
	case paneWorkspaces:
		if m.sidebarCollapsed() {
			m.toggleSidebar()
		}
		m.setContentFocus(actNone)
		m.focus = workspaces
		return nil
	case paneRequest:
		// The pane rests on its tab row; u, Down or Enter go on to the URL.
		if m.currentPane() == paneRequest {
			return nil
		}
		m.setContentFocus(actNone)
		return nil
	case paneComposer:
		if !m.composerEnabled {
			m.status = "Composer is unavailable"
			return nil
		}
		return m.composerAction(actRequestComposer, 0)
	case paneQuery:
		r.queryCollapsed = false
		if m.neovimEditor != nil {
			return m.focusEditorPane("query")
		}
		return m.setContentFocus(actRequestQuery)
	case paneInputs:
		r.queryCollapsed, r.variablesCollapsed = false, false
		if m.neovimEditor != nil {
			return m.focusEditorPane(r.inputPane())
		}
		return m.setContentFocus(actRequestVariables)
	case paneResponse:
		r.responseCollapsed = false
		if m.neovimEditor != nil {
			if cmd := m.focusEditorPane("response"); m.focusedEditorPane() == "response" {
				return cmd
			}
		}
		return m.setContentFocus(actRequestResponse)
	}
	return nil
}

// bindingOverrides are the saved overrides of the current mode.
func (m *Model) bindingOverrides() map[string]string {
	if m.neovimEditor == nil {
		return nil
	}
	return m.neovimEditor.bindings.forMode(m.State.VimMode)
}

// paneCommand is the command context bound to key, if any.
func (m *Model) paneCommand(context, key string) *editorCommand {
	c, _ := resolveEditorBinding(m.State.VimMode, m.bindingOverrides(), context, key, true)
	return c
}

// routeKey applies the Input spec's key routing order below the overlays:
// Anywhere keys, a text pane, the focused pane's local keys, global pane keys.
// It reports false only for text-pane keys, which go on to the URL field or
// the native editor.
func (m *Model) routeKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	key := normalizeEditorKey(msg.String())
	r := m.request()
	m.resizingRequest, m.resizingSidebar = actNone, false
	if m.drag != nil {
		m.drag = nil
		m.status = "Drag cancelled"
		if key == "esc" {
			return true, nil
		}
	}
	if p := m.neovimEditor; p != nil && p.pendingBinding != "" {
		return false, nil
	}
	if m.leaderPending {
		return true, m.leaderKey(msg)
	}
	if c := m.paneCommand("anywhere", key); c != nil {
		return true, m.runPaneCommand(*c)
	}
	if r.dropdown || r.methodDropdown {
		return true, m.dropdownKey(msg)
	}
	if p := m.neovimEditor; p != nil && p.capture.active {
		if kept, cmd := m.heldKey(msg); kept {
			return true, cmd
		}
	}
	if !m.State.VimMode && textPaneAliases[key] && m.textLevel() {
		if c := m.paneCommand("pane", key); c != nil {
			return true, m.runPaneCommand(*c)
		}
	}
	if m.contentFocus == actRequestUrl && r.url.Focused() {
		switch key {
		case "esc":
			return true, nil // nothing to dismiss; the field keeps focus
		case "up":
			// A one-line field: Up goes back to the tab row above it.
			r.url.Blur()
			m.setContentFocus(actNone)
			return true, nil
		case "left", "right":
			// At either end of the text the arrows move on to the bar's
			// neighbouring control, as in a toolbar.
			atStart, atEnd := r.url.Position() == 0, r.url.Position() >= len([]rune(r.url.Value()))
			if key == "left" && atStart || key == "right" && atEnd {
				m.paneLocalKey(msg)
				return true, nil
			}
		case "tab":
			return true, m.stepPane(1)
		case "shift+tab":
			return true, m.stepPane(-1)
		}
		var cmd tea.Cmd
		r.url, cmd = r.url.Update(msg)
		return true, cmd
	}
	if m.textLevel() {
		return false, nil
	}
	if handled, cmd := m.paneLocalKey(msg); handled {
		return true, cmd
	}
	if c := m.paneCommand("pane", key); c != nil {
		return true, m.runPaneCommand(*c)
	}
	return true, nil
}

// textPaneAliases are the default-mode alias keys that act in a text pane as
// well: they have no meaning to the editor or the URL field there, and a text
// pane has no other level to run them from. F2 (hover) and Ctrl+C (copy)
// stay the editor's; Vim mode leaves every one to Neovim.
var textPaneAliases = map[string]bool{"ctrl+q": true, "ctrl+t": true, "ctrl+n": true, "ctrl+w": true, "ctrl+pgup": true, "ctrl+pgdown": true, "shift+f10": true}

// dropdownKey is a request-bar dropdown's input; it holds keys like a popup.
func (m *Model) dropdownKey(msg tea.KeyPressMsg) tea.Cmd {
	r := m.request()
	pressed := msg.String()
	if pressed == "esc" {
		r.dropdown, r.methodDropdown = false, false
		return nil
	}
	if r.methodDropdown {
		r.methodChoices.configure(&r.methodOption, &r.methodOffset, len(requestMethods), m.requestChoiceCapacity(), false)
		if pressed == "enter" {
			r.method = r.methodOption
			r.methodDropdown = false
		} else {
			r.methodChoices.key(pressed, &r.methodOption, &r.methodOffset, len(requestMethods), true)
		}
		return nil
	}
	r.operationChoices.configure(&r.option, &r.operationOffset, len(r.operations), m.operationChoiceCapacity(), false)
	if pressed == "enter" {
		r.operation = r.option
		r.dropdown = false
	} else {
		r.operationChoices.key(pressed, &r.option, &r.operationOffset, len(r.operations), true)
	}
	return nil
}

// requestBarStops are the request bar's choices, left to right.
func (m *Model) requestBarStops() []uiAction {
	stops := []uiAction{actRequestMethod, actRequestUrl, actRequestEnvironment}
	if m.neovimEditor != nil {
		stops = append(stops, actRequestSend)
	}
	return stops
}

// paneLocalKey runs key if it is local to the focused pane.
func (m *Model) paneLocalKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	key := normalizeEditorKey(msg.String())
	switch m.currentPane() {
	case paneRequest, paneWorkspaces:
		if m.currentPane() == paneRequest && !m.onTabRow() {
			return m.requestBarKey(msg)
		}
		along := map[string]int{"up": -1, "k": -1, "down": 1, "j": 1}
		if m.currentPane() == paneRequest {
			along = map[string]int{"left": -1, "h": -1, "right": 1, "l": 1}
			switch key {
			case "down", "j", "enter":
				// From the tab row into the bar below it, at the URL.
				return true, m.focusURL()
			}
		}
		if delta, ok := along[key]; ok {
			m.selectRelative(delta)
			return true, nil
		}
		switch key {
		case "home":
			m.selectIndex(0)
		case "end":
			if m.focus == workspaces {
				m.selectIndex(len(m.State.Workspaces) - 1)
			} else {
				m.selectIndex(len(m.current().Tabs) - 1)
			}
		case "pgup":
			return true, m.pageScroll(-1)
		case "pgdown":
			return true, m.pageScroll(1)
		default:
			return false, nil
		}
		return true, nil
	case paneComposer:
		return m.composerLocalKey(msg)
	case paneQuery, paneInputs:
		return m.textPaneLocalKey(msg)
	case paneResponse:
		return m.responseLocalKey(key)
	}
	return false, nil
}

// requestBarKey is a key on the request bar's buttons: Left/Right (h/l) move
// along the bar, Enter activates, Up (k) goes back to the tab row.
func (m *Model) requestBarKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	key := normalizeEditorKey(msg.String())
	r := m.request()
	{
		if key == "up" || key == "k" {
			m.setContentFocus(actNone)
			return true, nil
		}
		stops := m.requestBarStops()
		i := 0
		for j, a := range stops {
			if a == m.contentFocus {
				i = j
			}
		}
		switch key {
		case "left", "h", "right", "l":
			delta := 1
			if key == "left" || key == "h" {
				delta = -1
			}
			next := stops[min(max(i+delta, 0), len(stops)-1)]
			if next == m.contentFocus {
				return true, nil
			}
			m.setContentFocus(next)
			r.url.Blur()
			if next == actRequestUrl {
				// The URL is a text field: arriving types at once, at the
				// end it was entered from.
				if delta > 0 {
					r.url.CursorStart()
				} else {
					r.url.CursorEnd()
				}
				return true, r.url.Focus()
			}
			return true, nil
		case "enter", "i":
			if m.contentFocus == actRequestUrl {
				return true, r.url.Focus()
			}
			if key == "enter" {
				return true, m.requestAction(m.contentFocus, 0)
			}
		}
		return false, nil
	}
}

// textPaneLocalKey is a key in Query or Inputs outside their editors: the
// Operation selector in Query's heading, Inputs' Variables/Headers choice,
// and Enter, i or / into the editor.
func (m *Model) textPaneLocalKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	key := normalizeEditorKey(msg.String())
	r := m.request()
	if m.contentFocus == actRequestOperation && (key == "enter" || key == "space" || key == " " || key == "down") {
		// The Operation selector, a button in Query's heading.
		return true, m.requestAction(actRequestOperation, 0)
	}
	if m.currentPane() == paneInputs && (key == "left" || key == "right") {
		r.inputView = 0
		if key == "right" {
			r.inputView = 1
		}
		return true, nil
	}
	if key != "enter" && key != "i" && key != "/" {
		return false, nil
	}
	if m.neovimEditor == nil {
		m.status = "Request editor unavailable"
		return true, nil
	}
	name := "query"
	if m.currentPane() == paneInputs {
		name = r.inputPane()
	}
	cmd := m.focusEditorPane(name)
	if key == "/" && m.focusedEditorPane() == name {
		m.openEditorTextPrompt("find")
	}
	return true, cmd
}

// responseLocalKey: default-mode Response keys. The viewer is
// native, so moves are sent as the matching desktop keys.
func (m *Model) responseLocalKey(key string) (bool, tea.Cmd) {
	moves := map[string]string{"up": "up", "k": "up", "down": "down", "j": "down", "left": "left", "right": "right", "pgup": "page_up", "pgdown": "page_down", "home": "top", "end": "bottom", "ctrl+home": "top", "ctrl+end": "bottom",
		// Keyboard selection, for y to copy part of the response.
		"shift+up": "select_up", "shift+down": "select_down", "shift+left": "select_left", "shift+right": "select_right",
		"shift+home": "select_home", "shift+end": "select_end", "ctrl+shift+home": "select_top", "ctrl+shift+end": "select_bottom"}
	command := ""
	switch key {
	case "/":
		command = "find"
	case "n":
		command = "next_match"
	case "shift+n":
		command = "prev_match"
	case "y":
		command = "copy_response" // the selection, or the whole response
	case "esc":
		command = "clear_search"
	case "t":
		action := actRequestHttp
		if m.request().responseView == 1 {
			action = actRequestJson
		}
		return true, m.requestAction(action, 0)
	case "d":
		m.openResponseDetails()
		return true, nil
	case "ctrl+c":
		// Copy a selection; with none, fall through to the pane-level Quit.
		// A failed call never quits.
		if m.focusedEditorPane() != "response" {
			return false, nil
		}
		var copied bool
		if err := m.neovimEditor.client.Call(ed.FnCopySelection, &copied, m.focusedEditorDocument()); err != nil {
			m.status = err.Error()
			return true, nil
		}
		if !copied {
			return false, nil
		}
		m.status = "Copied"
		return true, nil
	default:
		command = moves[key]
	}
	if command == "" {
		return false, nil
	}
	if m.focusedEditorPane() != "response" {
		return true, nil
	}
	cmd, err := m.executeEditorBinding(editorCommand{ID: command, Context: "editor"})
	if err != nil {
		m.status = err.Error()
	}
	return true, cmd
}

// runPaneCommand runs a pane or Anywhere command.
func (m *Model) runPaneCommand(c editorCommand) tea.Cmd {
	m.status = "Ready"
	if m.drag != nil {
		m.drag = nil
		m.status = "Drag cancelled"
	}
	m.resizingRequest = actNone
	m.resizingSidebar = false
	var id int
	if _, err := fmt.Sscanf(c.ID, "pane_%d", &id); err == nil && id >= 1 && id < len(paneNames) {
		return m.focusPane(paneID(id))
	}
	switch c.ID {
	case "send", "send_ctrl_j", "send_f5", "send_ctrl_enter":
		if m.neovimEditor == nil {
			m.status = "Request editor unavailable"
			return nil
		}
		return m.sendEditorRequest()
	case "cancel_request":
		m.cancelRequest(m.request())
		if m.status == "Request already completed" {
			m.status = "No request is running"
		}
		return nil
	case "quit_ctrl_c":
		if r := m.request(); r.responsePending || r.responseCommit {
			m.cancelRequest(r)
			return nil
		}
		return m.quit()
	case "quit", "quit_ctrl_q":
		return m.quit()
	case "palette", "palette_ctrl_k":
		return m.openPalette(false)
	case "switcher":
		return m.openPalette(true)
	case "help", "help_f1":
		// While the tour runs, F1 returns to its card first.
		if c.ID == "help_f1" && m.focusTour() {
			return nil
		}
		if c.ID == "help" {
			// ? lists the focused pane's keys first (Overlays, palette and
			// footer); F1 keeps the page last shown.
			m.helpPage = helpKeys
		}
		m.openHelp()
		return nil
	case "focus_url":
		return m.focusURL()
	case "operation":
		r := m.request()
		if len(r.operations) < 2 {
			m.status = "The query has one operation; Send runs it"
			return nil
		}
		r.queryCollapsed = false
		if !r.dropdown {
			return m.requestAction(actRequestOperation, 0)
		}
		return nil
	case "pane_key":
		m.leaderPending = true
		m.status = "Pane key…"
		return nil
	case "tour":
		return m.startTour()
	case "pane_next", "pane_next_f6":
		return m.stepPane(1)
	case "pane_prev", "pane_prev_f6":
		return m.stepPane(-1)
	case "new_item", "new_item_ctrl_t", "new_item_ctrl_n":
		if m.currentPane() == paneWorkspaces {
			return m.startName(actNewWorkspace)
		}
		m.focus = tabs
		return m.startName(actNewTab)
	case "close_item", "close_item_ctrl_w":
		if m.currentPane() == paneWorkspaces {
			m.removeTarget(contextMenu{kind: workspaces, index: m.State.Active, workspace: m.State.Active})
		} else {
			m.removeTarget(contextMenu{kind: tabs, index: m.current().Active, workspace: m.State.Active})
		}
		return nil
	case "reopen_item":
		m.reopenClosed()
		return nil
	case "rename_item", "rename_item_f2":
		return m.startName(actRename)
	case "item_menu", "item_menu_shift_f10":
		m.openItemMenu()
		return nil
	case "next_tab", "next_tab_alt", "prev_tab", "prev_tab_alt":
		delta := 1
		if c.ID == "prev_tab" || c.ID == "prev_tab_alt" {
			delta = -1
		}
		w := m.current()
		w.Active = (w.Active + delta + len(w.Tabs)) % len(w.Tabs)
		m.reveal()
		return nil
	case "move_earlier":
		m.move(-1)
		return nil
	case "move_later":
		m.move(1)
		return nil
	case "sidebar":
		m.toggleSidebar()
		return nil
	case "layout_next", "layout_prev":
		s := m.request().taskLayouts
		delta := 1
		if c.ID == "layout_prev" {
			delta = -1
		}
		count := len(taskLayoutNames)
		if !m.composerEnabled {
			count-- // Explore needs Composer
		}
		return m.applyTaskLayout((s.Active+delta+count)%count, false)
	case "request_history":
		m.openRequestHistory()
		return nil
	case "copy_curl":
		m.copyAsCurl()
		return nil
	case "import_curl":
		return m.startImportCurl()
	case "vim", "keys":
		if m.neovimEditor == nil {
			m.status = "Request editor unavailable"
			return nil
		}
	case "environment", "environments", "request_preview", "request_inspect", "response_details", "task_layouts", "focus_variables", "focus_headers", "focus_response":
	default:
		m.status = "No command " + c.ID
		return nil
	}
	cmd, err := m.executeEditorBinding(c)
	if err != nil {
		m.status = err.Error()
	}
	return cmd
}

// openItemMenu opens the item menu (m) of the selected workspace or tab.
func (m *Model) openItemMenu() {
	m.reveal()
	kind := tabs
	if m.currentPane() == paneWorkspaces {
		kind = workspaces
	}
	_, hits := m.layout()
	for _, h := range hits {
		if (kind == workspaces && h.action == actWorkspace && h.index == m.State.Active) || (kind == tabs && h.action == actTab && h.index == m.current().Active) {
			m.focus = kind
			m.openMenu(h)
			return
		}
	}
}

// paneRect is pane id's painted rectangle.
func (m *Model) paneRect(id paneID) uv.Rectangle {
	g, sw := m.requestGeometry(), m.sidebarWidth()
	switch id {
	case paneWorkspaces:
		return uv.Rect(0, 0, max(0, sw-1), m.height)
	case paneRequest:
		return uv.Rect(sw, 0, m.width-sw, max(1, g.y)) // tab row and bar
	case paneComposer:
		return uv.Rect(sw, g.y, m.composerWidth(), g.height)
	case paneQuery:
		return uv.Rect(g.x, g.y, g.query, g.split)
	case paneInputs:
		return uv.Rect(g.x, g.y+g.split, g.query, g.height-g.split)
	case paneResponse:
		return uv.Rect(g.responseX(), g.y, g.response, g.height)
	}
	return uv.Rectangle{}
}

// nearestPane is the shown pane nearest the focused one in Vim direction
// h, j, k or l, by painted rectangle, or paneNone.
func (m *Model) nearestPane(direction string) paneID {
	from := m.paneRect(m.currentPane())
	best, bestScore := paneNone, 0
	for id := paneWorkspaces; id <= paneResponse; id++ {
		if id == m.currentPane() || !m.paneShown(id) {
			continue
		}
		to := m.paneRect(id)
		if to.Empty() {
			continue
		}
		var gap, offset int
		switch direction {
		case "h":
			gap, offset = from.Min.X-to.Max.X, overlapDistance(from.Min.Y, from.Max.Y, to.Min.Y, to.Max.Y)
		case "l":
			gap, offset = to.Min.X-from.Max.X, overlapDistance(from.Min.Y, from.Max.Y, to.Min.Y, to.Max.Y)
		case "k":
			gap, offset = from.Min.Y-to.Max.Y, overlapDistance(from.Min.X, from.Max.X, to.Min.X, to.Max.X)
		case "j":
			gap, offset = to.Min.Y-from.Max.Y, overlapDistance(from.Min.X, from.Max.X, to.Min.X, to.Max.X)
		}
		if gap < -1 { // shared divider cells count as touching
			continue
		}
		score := max(gap, 0)*1000 + offset
		if best == paneNone || score < bestScore {
			best, bestScore = id, score
		}
	}
	return best
}

// overlapDistance is 0 when [a0,a1) and [b0,b1) overlap, else the gap.
func overlapDistance(a0, a1, b0, b1 int) int {
	if b1 <= a0 {
		return a0 - b1 + 1
	}
	if b0 >= a1 {
		return b0 - a1 + 1
	}
	return 0
}
