package tui

import (
	"context"
	"github.com/veloql/veloql/internal/composer"
	"net/http"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// requestLayout holds per-tab presentation and editor request state.
type requestLayout struct {
	taskLayouts                                           taskLayoutState
	composer                                              *composerState
	queryPath                                             string
	pathKeys                                              []string
	responseGeneration                                    uint64
	responsePending                                       bool
	responseAvailable                                     bool
	responseStatus                                        string
	responsePhase                                         attemptPhase
	responseErr                                           string
	responseLoadErr                                       string // Display failure, separate from a newer attempt's outcome.
	responseCancel                                        context.CancelFunc
	responseClient                                        *http.Client
	responseCommit                                        bool
	responseCommitWork                                    *responseCommitWork
	responseSnapshot                                      *responseSnapshot
	responsePath, inputPath                               documentPathMemo
	responsePreparedID                                    string // Native residency only; never persisted.
	responseFailureView                                   int    // Explicit view changes may retry a failed load.
	disposed                                              bool
	closing                                               bool
	url                                                   textinput.Model
	queryWidth, editorHeight                              int
	queryCollapsed, responseCollapsed, variablesCollapsed bool
	responseView                                          int
	inputView                                             int // 0: Variables, 1: Headers; shared lower pane.
	operations                                            []string
	operationDocument                                     string
	syntax                                                *composer.Syntax
	savedOperation                                        string
	operation, option                                     int
	dropdown                                              bool
	operationOffset, methodOffset                         int
	operationChoices, methodChoices                       choiceList
	method, methodOption                                  int
	methodDropdown                                        bool
}

const requestToolbarHeight = 3

// The shared separator is additional to the three-cell collapsed interior.
const collapsedRequestWidth = 3

var requestMethods = [...]string{"POST", "GET"}

type requestGeometry struct{ x, y, width, height, query, response, split int }

func (g requestGeometry) responseX() int { return g.x + g.query + 1 }

func (m *Model) request() *requestLayout {
	t := &m.current().Tabs[m.current().Active]
	if layoutOf(t.Host) == nil {
		t.Host = newRequestLayout()
	}
	return layoutOf(t.Host)
}

func newRequestLayout() *requestLayout {
	u := textinput.New()
	u.Prompt = ""
	u.Placeholder = "https://api.example.com/graphql"
	u.CharLimit = 2048
	styles := textinput.DefaultDarkStyles()
	styles.Focused.Text = surface(colors.foreground, colors.panelBackground)
	styles.Blurred.Text = surface(colors.foreground, colors.panelBackground)
	styles.Focused.Placeholder = surface(colors.secondary, colors.panelBackground)
	styles.Blurred.Placeholder = surface(colors.secondary, colors.panelBackground)
	styles.Cursor.Color = paletteColor(colors.blue)
	u.SetStyles(styles)
	return &requestLayout{url: u}
}

func (m *Model) requestGeometry() requestGeometry {
	r := m.request()
	top := tabBarHeight + requestToolbarHeight
	g := requestGeometry{x: m.sidebarWidth(), y: top, width: m.width - m.sidebarWidth(), height: m.height - top - 2}
	if width := m.composerWidth(); width > 0 {
		g.x += width + 1
		g.width -= width + 1
	}
	g.query = (g.width - 1) / 2
	if r.queryWidth > 0 {
		g.query = r.queryWidth
	}
	g.query = min(max(14, g.query), g.width-15)
	if r.queryCollapsed {
		g.query = collapsedRequestWidth
	}
	if r.responseCollapsed {
		g.query = g.width - collapsedRequestWidth - 2
	}
	g.response = g.width - g.query - 1
	g.split = max(2, (g.height-2)*3/4)
	if r.editorHeight > 0 {
		g.split = r.editorHeight
	}
	minimum, maximum := m.requestSplitLimits(g.height)
	g.split = min(max(minimum, g.split), maximum)
	if r.variablesCollapsed {
		g.split = g.height - 1
	}
	return g
}

func (m *Model) requestSplitLimits(height int) (int, int) {
	// Native panes need a visible text row plus host command padding.
	if m.neovimEditor != nil {
		return 5, max(5, height-3)
	}
	return 3, max(3, height-3)
}

func (m *Model) requestControl(s *scene, x, y, width int, label string, action uiAction, selected bool) {
	style := surface(colors.secondary, colors.background)
	if selected {
		style = surface(colors.blue, colors.selection)
	}
	if action == actRequestInputVariables || action == actRequestInputHeaders {
		style = style.Bold(true)
	}
	if m.contentFocus == action {
		style = style.Foreground(paletteColor(colors.blue))
		if action != actRequestVariables && action != actRequestInputVariables && action != actRequestInputHeaders && !action.isComposer() {
			style = style.Underline(true)
		}
	}
	s.paint(x, y, padded(label, width), style, action, 0)
}

func (m *Model) requestView(s *scene) {
	r, g := m.request(), m.requestGeometry()
	if len(r.operations) < 2 {
		r.dropdown = false
	}
	muted := surface(colors.secondary, colors.background)
	border := surface(colors.divider, colors.background)
	toolbarY := tabBarHeight
	toolbarX, toolbarWidth := m.sidebarWidth(), m.width-m.sidebarWidth()
	urlX := toolbarX + 9
	urlWidth := toolbarWidth - 9 - 9
	environmentX, environmentWidth, environmentLabel := m.environmentChip()
	urlWidth -= environmentWidth + 1
	// Reserve one left-padding cell and Bubbles' extra cursor cell.
	r.url.SetWidth(max(1, urlWidth-2))
	field := surface(colors.foreground, colors.panelBackground)
	for row := 0; row < requestToolbarHeight; row++ {
		text := field.Render(strings.Repeat(" ", urlWidth))
		if row == requestToolbarHeight/2 && !s.geometryOnly {
			text = field.Render(" ") + r.url.View()
			text += field.Render(strings.Repeat(" ", max(0, urlWidth-lipgloss.Width(text))))
		}
		s.paint(urlX, toolbarY+row, text, lipgloss.NewStyle(), actNone, 0)
	}
	if !s.geometryOnly && m.State.EnvironmentPreview {
		if preview, failed := m.environmentURLPreview(); preview != "" {
			style := surface(colors.secondary, colors.panelBackground)
			if failed {
				style = surface(colors.errorText, colors.panelBackground)
			}
			s.paint(urlX+1, toolbarY+requestToolbarHeight-1, padded(preview, max(0, urlWidth-2)), style, actNone, 0)
		}
	}
	s.hits = append(s.hits, hit{urlX, toolbarY, urlWidth, actRequestUrl, 0, requestToolbarHeight})
	m.toolbarControl(s, toolbarX, toolbarY, 8, " "+requestMethods[r.method]+" ▾", actRequestMethod, r.methodDropdown)
	m.toolbarControl(s, environmentX, toolbarY, environmentWidth, environmentLabel, actRequestEnvironment, m.environmentPickerOpen() != nil)
	sendAction := actNone
	sendLabel := "  Send  "
	if m.neovimEditor != nil {
		sendAction = actRequestSend
		if r.responsePending {
			sendLabel = " Cancel "
			if r.responseCommit {
				sendLabel = "Saving…"
			}
		}
	}
	m.toolbarControl(s, toolbarX+toolbarWidth-8, toolbarY, 8, sendLabel, sendAction, false)
	if g.height < 3 {
		return
	}
	if !s.preserveComposer {
		m.paintComposer(s)
	}
	if r.queryCollapsed {
		m.paintCollapsedPane(s, g.x, g.y, g.height, "Q", actRequestQuery)
	} else {
		m.paintPaneHeading(s, g.x, g.y, g.query, "Query", "«", actRequestQuery, paneQuery)
		m.paintOperationSelector(s)
		vy := g.y + g.split
		if !r.variablesCollapsed {
			// A bottom-edge stroke leaves the following cell for the tabs,
			// rather than a blank row beneath a top-edge divider stroke.
			s.paint(g.x, g.y+g.split-2, strings.Repeat("▁", g.query), border, actRequestVertical, 0)
			vy--
		}
		s.paint(g.x, vy, strings.Repeat(" ", g.query), muted, actNone, 0)
		icon := "︾"
		if r.variablesCollapsed {
			icon = "︽"
		}
		// Padding toggles/drags the shared pane; its tabs select a document.
		s.hits = append(s.hits, hit{g.x, vy, g.query, actRequestVertical, 0, 1})
		// The first tab's first cell holds the pane number.
		label, headersLabel := "  Variables", " Headers "
		variablesWidth, headersWidth, tabGap, toggleWidth := 11, 9, 1, 4
		if g.query < 25 {
			label, variablesWidth = "  Vars", 6
		}
		if g.query < 22 {
			toggleWidth = 2
		}
		if g.query < 18 {
			label, headersLabel = "Vars", "Headers"
			variablesWidth, headersWidth, tabGap = 5, 7, 0
		}
		headersX := g.x + variablesWidth + tabGap
		if gap := g.query - variablesWidth - tabGap - headersWidth - toggleWidth; gap > 0 {
			s.hits = append(s.hits, hit{headersX + headersWidth, vy, gap, actRequestVariablesHeader, 0, 1})
		}
		m.requestControl(s, g.x, vy, variablesWidth, label, actRequestInputVariables, r.inputView == 0)
		if label != "Vars" {
			// The number replaces the tab's leading padding cell.
			background := colors.background
			if r.inputView == 0 {
				background = colors.selection
			}
			m.paintPaneNumber(s, g.x, vy, paneInputs, background, actRequestInputVariables)
		}
		m.requestControl(s, headersX, vy, headersWidth, headersLabel, actRequestInputHeaders, r.inputView == 1)
		m.requestControl(s, g.x+g.query-toggleWidth, vy, toggleWidth, lipgloss.PlaceHorizontal(toggleWidth, lipgloss.Center, icon), actRequestVariables, false)
	}
	rx := g.responseX()
	if r.responseCollapsed {
		m.paintCollapsedPane(s, rx, g.y, g.height, "R", actRequestResponse)
	} else {
		m.paintPaneHeading(s, rx, g.y, g.response, "Response", "»", actRequestResponse, paneResponse)
		// The pane number takes two cells before the title (Input spec).
		ty, tx := g.y, rx+12
		if g.response < 28 {
			ty, tx = g.y+1, rx
		}
		m.requestControl(s, tx, ty, 6, " JSON ", actRequestJson, r.responseView == 0)
		m.requestControl(s, tx+7, ty, 6, " HTTP ", actRequestHttp, r.responseView == 1)
		// The response header is in the status bar only; the title row
		// keeps the read-only label.
		if m.neovimEditor != nil && g.response >= 42 {
			s.paint(rx+27, g.y, "read-only", muted, actNone, 0)
		}
	}
	dividerGlyph := "▏"
	if r.queryCollapsed {
		dividerGlyph = "▕"
	}
	for y := g.y; y < g.y+g.height; y++ {
		s.paint(g.x+g.query, y, dividerGlyph, border, actRequestHorizontal, 0)
	}
	s.paint(toolbarX, m.height-2, strings.Repeat("▔", toolbarWidth), border, actNone, 0)
	if m.neovimEditor != nil {
		m.paintNeovimEditor(s)
	} else {
		m.paintResponseEmptyState(s)
	}
	// Dropdown is painted last so it captures clicks above the body.
	if r.dropdown && len(r.operations) > 1 {
		x, width := m.operationSelector()
		r.operationChoices.configure(&r.option, &r.operationOffset, len(r.operations), m.operationChoiceCapacity(), false)
		m.requestDropdown(s, x, g.y+1, width, r.operations, r.option, r.operationOffset, actRequestOption)
	}
	if r.methodDropdown {
		r.methodChoices.configure(&r.methodOption, &r.methodOffset, len(requestMethods), m.requestChoiceCapacity(), false)
		m.requestDropdown(s, toolbarX, g.y, 8, requestMethods[:], r.methodOption, r.methodOffset, actRequestMethodOption)
	}

}

// operationSelector is the Operation selector's x and width in Query's
// heading, after the title and before the collapse chevron: the operation
// belongs to the query document, not the request bar (Request area). Width 0
// means Query is too narrow to show it.
func (m *Model) operationSelector() (int, int) {
	g := m.requestGeometry()
	x := g.x + 1 + lipgloss.Width(" Query") + 2
	width := min(20, g.x+g.query-3-1-x)
	if width < 8 {
		return x, 0
	}
	return x, width
}

// paintOperationSelector draws the Operation selector in Query's heading
// while the document has more than one operation.
func (m *Model) paintOperationSelector(s *scene) {
	r := m.request()
	x, width := m.operationSelector()
	if len(r.operations) < 2 || width == 0 {
		return
	}
	r.operation = min(r.operation, len(r.operations)-1)
	style := requestChoiceStyle(r.dropdown, m.contentFocus == actRequestOperation)
	s.paint(x, m.requestGeometry().y, padded(" "+r.operations[r.operation]+" ▾", width), style, actRequestOperation, 0)
}

// Titles remain inside their own panes so labels and content share a boundary.
func (m *Model) paintPaneHeading(s *scene, x, y, width int, label, chevron string, action uiAction, pane paneID) {
	m.paintPaneNumber(s, x, y, pane, colors.background, actNone)
	s.paint(x+1, y, " "+label, surface(colors.foreground, colors.background).Bold(true), actNone, 0)
	m.requestControl(s, x+width-3, y, 3, " "+chevron+" ", action, false)
}

// Preserve the original top chevron and centered label placement. Only the
// former stacked word changes: each collapsed pane now has one regular initial.
func (m *Model) paintCollapsedPane(s *scene, x, y, height int, initial string, action uiAction) {
	style := surface(colors.foreground, colors.background)
	if m.contentFocus == action {
		style = style.Foreground(paletteColor(colors.blue))
	}
	for row := 0; row < height; row++ {
		s.paint(x, y+row, "   ", surface(colors.foreground, colors.background), actNone, 0)
	}
	top := y + 1 + max(0, (height-2)/2)
	s.paint(x+1, top, initial, surface(colors.foreground, colors.background), actNone, 0)
	chevron := "»"
	if action == actRequestResponse {
		chevron = "«"
	}
	s.paint(x+1, y, chevron, style, actNone, 0)
	s.hits = append(s.hits, hit{x, y, collapsedRequestWidth, action, 0, height})
}

// Dropdown triggers and options share the same focus/selection treatment.
func requestChoiceStyle(selected, focused bool) lipgloss.Style {
	style := surface(colors.foreground, colors.panelBackground)
	if selected {
		style = surface(colors.blue, colors.selection)
	}
	if focused {
		style = style.Foreground(paletteColor(colors.blue))
	}
	return style
}

// Three-row toolbar controls share a centered text row.
func (m *Model) toolbarControl(s *scene, x, y, width int, label string, action uiAction, selected bool) {
	style := requestChoiceStyle(selected, action != actNone && m.contentFocus == action)
	if action == actNone {
		style = surface(colors.secondary, colors.tabBackground)
	}
	for row := 0; row < requestToolbarHeight; row++ {
		text := strings.Repeat(" ", width)
		if row == requestToolbarHeight/2 {
			text = padded(label, width)
		}
		s.paint(x, y+row, text, style, actNone, 0)
	}
	if action != actNone {
		s.hits = append(s.hits, hit{x, y, width, action, 0, requestToolbarHeight})
	}
}

func (m *Model) requestChoiceCapacity() int {
	return max(1, m.height-2-m.requestGeometry().y)
}

// operationChoiceCapacity is the rows the Operation list has: it opens under
// Query's heading, a row below the method list.
func (m *Model) operationChoiceCapacity() int {
	return max(1, m.requestChoiceCapacity()-1)
}

func (m *Model) requestDropdown(s *scene, x, y, width int, options []string, selected, offset int, action uiAction) {
	capacity := m.requestChoiceCapacity()
	if action == actRequestOption {
		capacity = m.operationChoiceCapacity()
	}
	for i := offset; i < min(len(options), offset+capacity); i++ {
		if y+i-offset >= m.height-2 {
			break
		}
		style := requestChoiceStyle(i == selected, false)
		s.paint(x, y+i-offset, padded(" "+options[i], width), style, action, i)
	}
}

// requestChoiceWheel is called before background wheel routing. It consumes
// wheels while a dropdown owns input and never changes selection or focus.
func (m *Model) requestChoiceWheel(point tea.Mouse) bool {
	r := m.request()
	if !r.dropdown && !r.methodDropdown {
		return false
	}
	target := hitAt(m.retainedHits(), point)
	if target == nil {
		return true
	}
	delta := 0
	switch point.Button {
	case tea.MouseWheelUp:
		delta = -1
	case tea.MouseWheelDown:
		delta = 1
	}
	switch target.action {
	case actRequestOption:
		r.operationChoices.wheel(&r.operationOffset, len(r.operations), delta)
	case actRequestMethodOption:
		r.methodChoices.wheel(&r.methodOffset, len(requestMethods), delta)
	}
	return true
}

func (m *Model) setContentFocus(action uiAction) tea.Cmd {
	r := m.request()
	r.url.Blur()
	m.contentFocus = action
	if action != actRequestMethod {
		r.methodDropdown = false
	}
	if action != actRequestOperation {
		r.dropdown = false
	}
	m.focus = tabs
	if action == actRequestUrl {
		return r.url.Focus()
	}
	return nil
}

func (m *Model) requestAction(action uiAction, index int) tea.Cmd {
	r := m.request()
	switch action {
	case actRequestComposer, actRequestComposerToggle, actRequestComposerRefresh, actRequestComposerInfo, actRequestComposerInfoToggle, actRequestComposerInfoDivider, actRequestComposerDivider:
		return m.composerAction(action, index)
	case actRequestSend:
		if r.responsePending {
			m.cancelRequest(r)
			return m.setContentFocus(action)
		}
		return tea.Batch(m.setContentFocus(action), m.sendEditorRequest())
	case actRequestResponseDetails:
		m.openResponseDetails()
		return nil
	case actRequestEnvironment:
		m.setContentFocus(action)
		return m.environmentPickerCmd(m.State.Active)
	case actEditorQuery:
		return m.focusEditorPane("query")
	case actEditorVariables:
		return m.focusEditorPane("variables")
	case actEditorHeaders:
		return m.focusEditorPane("headers")
	case actEditorResponse:
		return m.focusEditorPane("response")
	case actRequestQuery:
		// Restoring returns the split as it was before the collapse.
		r.queryCollapsed = !r.queryCollapsed
		if r.queryCollapsed {
			r.responseCollapsed = false
		}
	case actRequestResponse:
		r.responseCollapsed = !r.responseCollapsed
		if r.responseCollapsed {
			r.queryCollapsed = false
		}
	case actRequestVariables:
		r.variablesCollapsed = !r.variablesCollapsed
		r.editorHeight = 0
	case actRequestInputVariables, actRequestInputHeaders:
		r.inputView = 0
		if action == actRequestInputHeaders {
			r.inputView = 1
		}
		r.variablesCollapsed = false
	case actRequestJson:
		r.responseView = 0
	case actRequestHttp:
		r.responseView = 1
	case actRequestMethod:
		r.methodDropdown = !r.methodDropdown
		r.methodOption = r.method
		r.methodChoices.configure(&r.methodOption, &r.methodOffset, len(requestMethods), m.requestChoiceCapacity(), true)
	case actRequestMethodOption:
		r.method = index
		r.methodDropdown = false
		action = actRequestMethod
	case actRequestOperation:
		r.dropdown = !r.dropdown
		r.option = r.operation
		r.operationChoices.configure(&r.option, &r.operationOffset, len(r.operations), m.operationChoiceCapacity(), true)
	case actRequestOption:
		r.operation = index
		r.dropdown = false
		action = actRequestOperation
	case actRequestHorizontal, actRequestVertical:
		// Divider focus is also used by keyboard resizing.
	}
	return m.setContentFocus(action)
}

func (r *requestLayout) inputPane() string {
	if r.inputView == 1 {
		return "headers"
	}
	return "variables"
}

func (m *Model) resizeRequest(x, y int) {
	r, g := m.request(), m.requestGeometry()
	if m.resizingRequest == actRequestComposerDivider {
		c := m.composer()
		c.width = min(max(20, x-m.sidebarWidth()), max(20, m.width-m.sidebarWidth()-29))
		c.collapsed = false
		return
	}
	if m.resizingRequest == actRequestComposerInfoDivider {
		c := m.composer()
		c.infoSplit = min(max(4, y-g.y+2), max(4, g.height-3))
		return
	}
	if m.resizingRequest == actRequestHorizontal {
		width := x - g.x
		r.queryCollapsed = width <= 4
		r.responseCollapsed = g.width-width <= 5
		if r.queryCollapsed || r.responseCollapsed {
			r.queryWidth = m.queryDragStart // dragged shut: restore as it was
		} else {
			r.queryWidth = min(max(14, width), g.width-15)
		}
	} else if m.resizingRequest == actRequestVertical {
		r.variablesCollapsed = false
		minimum, maximum := m.requestSplitLimits(g.height)
		r.editorHeight = min(max(minimum, y-g.y+2), maximum)
	}
}

// paintPaneNumber draws pane's number at its top-left cell: muted, or for
// the focused pane a blue chip like the active tab, the one focus mark every
// pane shares; no pane tints its background (Panes).
func (m *Model) paintPaneNumber(s *scene, x, y int, pane paneID, background string, action uiAction) {
	style := surface(colors.secondary, background)
	if m.paneKeyPending() {
		// The next key may be a number: every number stands out.
		style = surface(colors.blue, background).Bold(true)
	}
	if m.currentPane() == pane && !m.overlayOpen() {
		style = surface(colors.onAccent, colors.blue).Bold(true)
		if m.monochrome {
			style = style.Reverse(true)
		}
	}
	s.paint(x, y, strconv.Itoa(int(pane)), style, action, 0)
}

// environmentChip is the request bar's environment selector, just before
// Send: its x, its width (the name's, 10 to 28 cells and at most a quarter
// of the bar) and its label. The environment belongs to the workspace.
func (m *Model) environmentChip() (int, int, string) {
	toolbarX, toolbarWidth := m.sidebarWidth(), m.width-m.sidebarWidth()
	name := "No environment"
	if len(m.State.Workspaces) > 0 {
		if env := cleanName(m.current().Environment); env != "" {
			name = env
		}
	}
	// "env" tells the chip from the other selectors (Request area).
	width := min(max(14, lipgloss.Width(name)+9), max(14, min(32, toolbarWidth/4)))
	label := " env " + ansi.Truncate(name, width-9, "…") + " ▾"
	return toolbarX + toolbarWidth - 8 - 1 - width, width, label
}
