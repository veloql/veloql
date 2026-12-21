package tui

import (
	"errors"
	ed "github.com/veloql/veloql/internal/editor"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// All panes share one Neovim process. External windows supply independent grids,
// buffers and undo histories; VeloQL owns their terminal-cell placement.
type editorPane struct {
	name, path, filetype string
	x, y, width, height  int
	readonly             bool
}

func (m *Model) editorPanes() []editorPane { return m.appendEditorPanes(nil) }

// maxEditorPanes bounds the request panes (Query, Variables or Headers, Response).
const maxEditorPanes = 3

// paneSignature is a comparable summary of pane placement and identity. It
// replaces formatted strings, so repeated messages compare it without allocating.
type paneSignature struct {
	focus string
	n     int
	panes [maxEditorPanes]paneSignatureEntry
}
type paneSignatureEntry struct {
	name, path, filetype string
	width, height        int
	readonly             bool
}

// appendEditorPanes lets hot callers pass a stack buffer instead of allocating.
func (m *Model) appendEditorPanes(panes []editorPane) []editorPane {
	if m.environmentEditorOpen() != nil {
		x, y, w, h := m.environmentEditorGeometry()
		filetype := "jsonc"
		readonly := m.environmentEditorOpen().preview
		if readonly {
			filetype = "json"
			if strings.HasSuffix(m.environmentDocumentPath(), ".txt") {
				filetype = "text"
			}
		}
		return append(panes, editorPane{"environments", m.environmentDocumentPath(), filetype, x + 2, y + 3, max(1, w-4), max(1, h-6), readonly})
	}
	r, g := m.request(), m.requestGeometry()
	if !r.queryCollapsed {
		queryHeight := g.split - 1
		if !r.variablesCollapsed {
			queryHeight -= 2 // Reserve the divider and raised tabs while open.
		}
		panes = append(panes, editorPane{"query", r.queryPath, "graphql", g.x, g.y + 1, g.query, queryHeight, false})
		if !r.variablesCollapsed {
			name := r.inputPane()
			panes = append(panes, editorPane{name, r.inputDocumentPath(name), "json", g.x, g.y + g.split + 1, g.query, g.height - g.split - 1, false})
		}
	}
	if !r.responseCollapsed {
		top := g.y + 1
		if g.response < 28 {
			top++
		}
		// Both views show the one stored body; the filetype names the view.
		ft := "json"
		if r.responseView == 1 {
			ft = "http"
		}
		panes = append(panes, editorPane{"response", r.responseDocumentPath(), ft, g.responseX(), top, g.response, g.y + g.height - top, true})
	}
	return panes
}
func (m *Model) focusedEditorPane() string {
	if name := editorPaneName(m.contentFocus); name != "" {
		return name
	}
	return ""
}

// editorPaneFocus is the focus of the editor pane named name.
func editorPaneFocus(name string) uiAction {
	for _, p := range editorPaneFocuses {
		if p.name == name {
			return p.focus
		}
	}
	return actNone
}

// editorPaneName is the editor pane focus names, or "".
func editorPaneName(focus uiAction) string {
	for _, p := range editorPaneFocuses {
		if p.focus == focus {
			return p.name
		}
	}
	return ""
}

// editorPaneFocuses pair each editor pane with its focus.
var editorPaneFocuses = []struct {
	name  string
	focus uiAction
}{{"environments", actEditorEnvironments}, {"query", actEditorQuery}, {"variables", actEditorVariables}, {"headers", actEditorHeaders}, {"response", actEditorResponse}}

func (m *Model) editorPane(name string) (editorPane, bool) {
	var paneBuffer [maxEditorPanes]editorPane
	for _, p := range m.appendEditorPanes(paneBuffer[:0]) {
		if p.name == name && p.width >= 3 && p.height >= 2 {
			return p, true
		}
	}
	return editorPane{}, false
}
func (m *Model) focusEditorPane(name string) tea.Cmd {
	p := m.neovimEditor
	if _, ok := m.editorPane(name); !ok {
		return nil
	}
	cmd := m.setContentFocus(editorPaneFocus(name))
	if name == "response" {
		m.status = "Response is read-only"
	}
	if win := p.windows[name]; win != 0 && (m.environmentEditorOpen() != nil || p.active == m.request().queryPath) {
		p.client.Post(ed.FnFocusPane, win)
	}
	return cmd
}
func (m *Model) paintEditorPanes(s *scene) {
	if m.environmentEditorOpen() == nil {
		defer m.paintResponseEmptyState(s)
	}
	p := m.neovimEditor
	frame := m.paintedFrame()
	var paneBuffer [maxEditorPanes]editorPane
	for _, pane := range m.appendEditorPanes(paneBuffer[:0]) {
		if pane.width < 3 || pane.height < 2 {
			continue
		}
		s.hits = append(s.hits, hit{x: pane.x, y: pane.y, width: pane.width, height: pane.height, action: editorPaneFocus(pane.name)})
		if s.geometryOnly {
			continue
		}
		if p.editorStarting() {
			m.paintEditorStarting(s, pane)
			continue
		}
		if !m.editorShowsDocument() {
			continue
		}
		gridID := 0
		var base editorGridFrame
		for id, grid := range frame.grids {
			if grid.win == p.windows[pane.name] && grid.win != 0 {
				gridID, base = id, grid
				break
			}
		}
		// A resize redraw arrives after the synchronous geometry update. Keep
		// the last complete grid clipped to the new pane until it arrives.
		if gridID == 0 {
			continue
		}
		// Neovim's command line is shared. Only the focused pane displays it.
		command := strings.Repeat(" ", pane.width)
		if m.focusedEditorPane() == pane.name {
			command = frame.commandRow()
		}
		commandActive := frame.cursorGrid == 1 || frame.cursorGrid == frame.commandGrid
		// A read-only dialog is a sheet on the panel, with no ruler.
		sheet := pane.name == "environments" && m.environmentEditorOpen() != nil && m.environmentEditorOpen().preview
		background := colors.background
		if sheet {
			background = colors.panelBackground
			if !commandActive {
				command = editorFooterWithoutRuler(command)
			}
		}
		command, _ = editorFooter(command, pane.width, commandActive, frame.cursorX)
		commandLine := uv.NewScreenBuffer(pane.width, 1)
		uv.NewStyledString(surface(colors.foreground, background).Render(command)).Draw(commandLine, commandLine.Bounds())
		// Native ANSI resets must not leave unpainted footer padding.
		fillMissingCellColors(commandLine, commandLine.Bounds(), paletteColor(colors.foreground), paletteColor(background))
		// Completion/hover grids are anchored to their editor grid, not the host.
		overlays := []editorGridFrame{}
		for _, overlay := range frame.grids {
			if overlay.anchor == gridID {
				overlays = append(overlays, overlay)
			}
		}
		sort.Slice(overlays, func(i, j int) bool {
			if overlays[i].z != overlays[j].z {
				return overlays[i].z < overlays[j].z
			}
			return overlays[i].win < overlays[j].win
		})
		s.composeCanvas()
		if base.width != pane.width || base.height != pane.height-1 {
			blank := uv.Cell{Content: " ", Width: 1, Style: uv.Style{Bg: paletteColor(colors.background)}}
			for y := pane.y; y < pane.y+pane.height-1; y++ {
				for x := pane.x; x < pane.x+pane.width; x++ {
					s.canvas.SetCell(x, y, &blank)
				}
			}
		}
		if len(overlays) == 0 {
			// The usual scrolling frame needs no temporary pane buffer.
			base.draw(s.canvas, uv.Rect(pane.x, pane.y, pane.width, pane.height-1))
			m.paintEcho(s.canvas, pane.x, pane.y, pane.name)
		} else {
			// Floats still compose inside a bounded pane so they cannot spill.
			cells := uv.NewScreenBuffer(pane.width, pane.height-1)
			base.draw(cells, uv.Rect(0, 0, pane.width, pane.height-1))
			m.paintEcho(cells, 0, 0, pane.name)
			for _, overlay := range overlays {
				overlay.draw(cells, uv.Rect(overlay.col, overlay.row, overlay.width, overlay.height))
			}
			cells.Draw(s.canvas, uv.Rect(pane.x, pane.y, pane.width, pane.height-1))
		}
		// A modal replaces native windows while retaining the styled backdrop.
		// Fill default-color native cells explicitly rather than exposing the host
		// terminal background through an otherwise opaque dialog.
		if pane.name == "environments" {
			fillMissingCellColors(s.canvas, uv.Rect(pane.x, pane.y, pane.width, pane.height-1), paletteColor(colors.foreground), paletteColor(background))
		}
		commandLine.Draw(s.canvas, uv.Rect(pane.x, pane.y+pane.height-1, pane.width, 1))
	}
}

// paintEditorStarting fills an editor pane whose Neovim is still starting,
// with its background and, in Query, a starting notice.
func (m *Model) paintEditorStarting(s *scene, pane editorPane) {
	background := surface(colors.foreground, colors.background)
	for row := pane.y; row < pane.y+pane.height; row++ {
		s.paint(pane.x, row, strings.Repeat(" ", pane.width), background, actNone, 0)
	}
	if pane.name != "query" {
		return
	}
	label := editorStartingLabel
	if lipgloss.Width(label) > pane.width {
		label = ansi.Truncate(label, pane.width, "…")
	}
	s.paint(pane.x+max(0, (pane.width-lipgloss.Width(label))/2), pane.y+max(0, (pane.height-1)/2), label, surface(colors.secondary, colors.background), actNone, 0)
}

const editorStartingLabel = "Starting editor…"

func (m *Model) paintResponseEmptyState(s *scene) {
	r, g := m.request(), m.requestGeometry()
	if r.responseCollapsed || r.responseAvailable || g.response < 3 || g.height < 5 {
		return
	}
	x, width := g.responseX(), g.response
	top := g.y + 1
	if width < 28 {
		top++
	}
	for row := top; row < g.y+g.height; row++ {
		s.paint(x, row, strings.Repeat(" ", width), surface(colors.foreground, colors.background), actNone, 0)
	}
	y := g.y + max(2, (g.height-2)/2)
	labels := []string{"No response yet", "Send a request to see the response."}
	if r.responsePending {
		labels = []string{"Sending request…", "Cancel from the request controls."}
	}
	if r.responsePhase == attemptFailed || r.responsePhase == attemptCancelled {
		labels = []string{r.responseSummary(), "Response details show the full error."}
	}
	if r.responseLoadErr != "" {
		labels[1] = "Switch JSON/HTTP to retry loading."
	}
	for i, label := range labels {
		text := padded(label, min(width, lipgloss.Width(label)))
		left := x + max(0, (width-lipgloss.Width(text))/2)
		style := surface(colors.secondary, colors.background)
		if i == 0 {
			style = surface(colors.foreground, colors.background).Bold(true)
		}
		s.paint(left, y+i, text, style, actNone, 0)
	}
}
func (m *Model) editorCursor() *tea.Cursor {
	pane, ok := m.editorPane(m.focusedEditorPane())
	if !ok {
		return nil
	}
	p := m.neovimEditor
	frame := m.paintedFrame()
	grid, ok := frame.grids[frame.cursorGrid]
	if !ok {
		return nil
	}
	row, col := frame.cursorY, frame.cursorX
	if frame.cursorGrid == 1 || frame.cursorGrid == frame.commandGrid {
		row = pane.height - 1
		col -= max(0, col-pane.width+1)
	} else if grid.win != p.windows[pane.name] {
		return nil
	}
	if _, echoed := m.echoShown(pane.name); echoed && frame.cursorGrid != 1 && frame.cursorGrid != frame.commandGrid {
		col += len(p.echo.text)
	}
	if row < 0 || row >= pane.height || col < 0 || col >= pane.width {
		return nil
	}
	c := tea.NewCursor(pane.x+col, pane.y+row)
	c.Shape, c.Blink = cursorShape(p.state.Mode), false
	return c
}

// cursorShape is the cursor editors draw in Neovim's mode: a bar while
// inserting or on the command line, an underline in Replace, otherwise a
// block. It is steady; whether a cursor blinks is the terminal's setting.
func cursorShape(mode string) tea.CursorShape {
	switch {
	case strings.HasPrefix(mode, "i"), strings.HasPrefix(mode, "c"):
		return tea.CursorBar
	case strings.HasPrefix(mode, "R"):
		return tea.CursorUnderline
	}
	return tea.CursorBlock
}
func (m *Model) syncEditorPanes() tea.Cmd {
	p := m.neovimEditor
	if m.quitting || p.client == nil || p.activation.pending {
		return nil
	}
	// The panes are configured again once an abandoned request has run: a
	// batch now would wait behind it, and one more would queue per Update.
	if editorRequestsPending(p.client) {
		m.holdEditorDocument(m.editorTarget())
		return nil
	}
	if p.activation.documentFailure != nil && p.activation.documentFailure != m.request() {
		p.activation.documentFailure = nil
	}
	if p.activation.responseOwner != m.request() {
		p.activation.responseOwner = nil
		p.activation.responseKey = ""
	}
	if p.activation.running && (m.request().queryPath == "" || m.needsEditorResponsePreparation()) {
		return m.prepareEditorDocuments()
	}
	if err := m.ensureEditorFile(); err != nil {
		m.status = err.Error()
		return nil
	}
	contextSignature, contextArgs := m.editorEnvironmentContext()
	var paneBuffer [maxEditorPanes]editorPane
	panes := m.appendEditorPanes(paneBuffer[:0])
	focus := m.focusedEditorPane()
	if focus == "" {
		focus = "query"
	}
	signature := paneSignature{focus: focus}
	for _, pane := range panes {
		if pane.width >= 3 && pane.height >= 2 {
			signature.panes[signature.n] = paneSignatureEntry{pane.name, pane.path, pane.filetype, pane.width, pane.height - 1, pane.readonly}
			signature.n++
		}
	}
	if signature.n == 0 {
		return nil
	}
	if signature == p.paneConfig || signature == p.activation.failedSignature {
		m.syncEnvironmentContext()
		return nil
	}
	configs := make([]map[string]interface{}, 0, signature.n)
	for _, e := range signature.panes[:signature.n] {
		configs = append(configs, map[string]interface{}{"name": e.name, "path": e.path, "filetype": e.filetype, "width": e.width, "height": e.height, "readonly": e.readonly})
	}
	responseReady := true
	if m.environmentEditorOpen() == nil && !m.request().responseCollapsed {
		previous := m.request().responseSnapshot
		if p.activation.running && p.activation.responseOwner == m.request() && p.activation.responseKey == editorResponseKey(m.request()) {
			responseReady = p.activation.responseReady
		} else {
			responseReady = m.prepareDisplayedResponse()
		}
		if previous != m.request().responseSnapshot {
			// An explicit retry selected a newer committed generation. Rebuild
			// the configuration from that pair before installing any windows.
			return m.syncEditorPanes()
		}
	}
	if !responseReady {
		visible := configs[:0]
		for _, config := range configs {
			if config["name"] != "response" {
				visible = append(visible, config)
			}
		}
		configs = visible
		// Cache the intended signature below, including its failed response,
		// so ordinary redraw/wheel events do not repeat a failing load.
	}
	identity := paneSignature{focus: focus}
	for _, pane := range panes {
		if pane.width >= 3 && pane.height >= 2 && (pane.name != "response" || responseReady) {
			identity.panes[identity.n] = paneSignatureEntry{name: pane.name, path: pane.path, filetype: pane.filetype, readonly: pane.readonly}
			identity.n++
		}
	}
	geometryOnly := identity == p.paneIdentity
	if !geometryOnly {
		m.primeEditorTextCache(m.request())
	}
	width, height := max(40, m.width), max(12, m.height)
	batch := p.client.NewBatch()
	if contextArgs != nil {
		batch.Call(ed.FnSetEnvironmentContext, nil, contextArgs...)
	}
	if width != p.width || height != p.height {
		batch.TryResizeUI(width, height)
	}
	var windows map[string]int
	if geometryOnly {
		batch.Call(ed.FnResizePanes, nil, configs)
	} else {
		batch.Call(ed.FnConfigurePanes, &windows, configs, focus)
	}
	var headers string
	captureHeaders := m.composerEnabled && !geometryOnly && m.environmentEditorOpen() == nil && p.active != m.request().queryPath
	if captureHeaders {
		batch.Call(ed.FnRequestHeaders, &headers, m.request().queryPath, requestDocumentPath(m.request().queryPath, "variables.json"), requestDocumentPath(m.request().queryPath, "headers.json"))
	}
	owners, trimPlan := m.editorTrimPlan()
	var trim editorTrimResult
	if trimPlan != nil {
		batch.Call(ed.FnTrimRequests, &trim, trimPlan, inactiveEditorRequests, inactiveEditorBytes)
	}
	active := m.editorTarget()
	// Initial/bootstrap calls remain synchronous until Init starts command
	// delivery. Geometry and focus on the installed owner retain their immediate
	// path; a different request must never block navigation on native I/O.
	if p.activation.running && !geometryOnly && active != p.active && m.environmentEditorOpen() == nil {
		result := editorActivation{environmentContext: contextSignature, owner: m.request(), width: width, height: height, identity: identity, signature: signature, active: active}
		if trimPlan != nil {
			result.owners = owners
		}
		p.activation.pending = true
		return m.startEditorWork(func() tea.Msg {
			markLatency("activation begin")
			result.err = batch.Execute()
			result.flushAt = p.flushes.Load()
			markLatency("activation executed")
			result.windows = windows
			result.trim = trim
			if captureHeaders {
				result.headers = &headers
			}
			return result
		})
	}
	if err := batch.Execute(); err != nil {
		m.status = err.Error()
		if editorHandedBack(err) {
			m.holdEditorDocument(active)
		}
		return nil
	}
	if !geometryOnly {
		p.windows = windows
	}
	p.width, p.height = width, height
	p.paneIdentity, p.paneConfig = identity, signature
	if trimPlan != nil {
		m.receiveEditorTrim(m.request(), owners, trim)
	}
	p.active, p.holding = active, false
	if captureHeaders {
		m.composer().activationHeaders = &headers
	}
	if contextArgs != nil {
		m.environmentContext = contextSignature
	}

	return nil
}

// editorTarget is the document whose panes the host means to show.
func (m *Model) editorTarget() string {
	if m.environmentEditorOpen() != nil {
		return m.environmentDocumentPath()
	}
	return m.request().queryPath
}

// editorShowsDocument reports whether the panes show a native document that
// takes keys, paste and clicks: the selected request's own, or, while Neovim
// finishes a command there, the document that holds it (holding).
func (m *Model) editorShowsDocument() bool {
	p := m.neovimEditor
	return m.environmentEditorOpen() != nil || p.active == m.request().queryPath || p.holding
}

// focusedEditorDocument is the path of the document in the focused pane: the
// target every host command that edits or moves within a document names, so
// Neovim can refuse it when another document is current by the time it runs.
func (m *Model) focusedEditorDocument() string {
	name := m.focusedEditorPane()
	var paneBuffer [maxEditorPanes]editorPane
	for _, pane := range m.appendEditorPanes(paneBuffer[:0]) {
		if pane.name == name {
			return pane.path
		}
	}
	return ""
}

// editorEditRefusedSuffix ends the status of a refused edit, so the resync can
// clear it.
const editorCloseAfterCommandStatus = "Close request: the tab closes once the editor finishes a command"

const editorEditRefusedSuffix = "not run: the editor is finishing a command; try again after it"

// refuseEditorEdit refuses a host command that edits a document (paste,
// comment and the other editor commands, text actions, Composer) while a
// document is held or a request handed back unfinished may still run. Such a
// command would queue behind them and run after the selected tab's document
// is installed, editing that one instead of the one shown. The user is told;
// nothing is queued.
func (m *Model) refuseEditorEdit(action string) bool {
	p := m.neovimEditor
	if p == nil || p.client == nil || (!p.holding && !editorRequestsPending(p.client)) {
		return false
	}
	m.status = action + " " + editorEditRefusedSuffix
	return true
}

// editorHandedBack: the request was handed back unfinished and may still run.
func editorHandedBack(err error) bool {
	return errors.Is(err, errEditorDeferred) || errors.Is(err, errEditorNotAnswering)
}

// holdEditorDocument keeps the installed document displayed and taking input
// when installing target was handed back unfinished: Neovim is finishing a
// command in the installed document, and only the user's next key ends it.
// The selected request is installed by the resync once the editor settles.
func (m *Model) holdEditorDocument(target string) {
	p := m.neovimEditor
	if p.active == "" || p.active == target || p.holding {
		return
	}
	p.holding = true
	m.status = editorHoldingStatus(p.lastKey)
}

// shownStatus is the status line's text. While a document is held for a
// pending command and another tab is selected, an action that resets the
// status to Ready (a tab click, F11) must not hide that: the holding status
// is derived from p.holding when drawing, not only set when holding begins.
func (m *Model) shownStatus() string {
	p := m.neovimEditor
	if (m.status == "Ready" || m.status == "") && p != nil && p.holding && p.active != m.editorTarget() {
		return editorHoldingStatus(p.lastKey)
	}
	return m.status
}

// editorHoldingSuffix ends every holding status, so the resync can clear it.
const editorHoldingSuffix = "in the document shown; this tab opens after it"

func editorHoldingStatus(lastKey string) string {
	if lastKey == "" {
		return "The editor is finishing a command " + editorHoldingSuffix
	}
	return editorKeyName(lastKey) + " is waiting for a key " + editorHoldingSuffix
}

// editorKeyName writes a Bubble Tea key string as the status names keys:
// ctrl+v is Ctrl-V.
func editorKeyName(key string) string {
	parts := strings.Split(key, "+")
	for i, part := range parts {
		if len([]rune(part)) == 1 {
			parts[i] = strings.ToUpper(part)
		} else if part != "" {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return strings.Join(parts, "-")
}

func (m *Model) editorPaneVisible(name string) bool { _, ok := m.editorPane(name); return ok }

// paintedFrame is the Neovim frame this model paints.
func (m *Model) paintedFrame() *editorFrame { return &m.neovimEditor.frame }
