// Package tui provides the workspace/tab navigation shell and exposes request
// editing and execution through the isolated Neovim editor.
package tui

import (
	"charm.land/bubbles/v2/viewport"
	"github.com/veloql/veloql/internal/core"
	ed "github.com/veloql/veloql/internal/editor"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const (
	workspaces = core.Workspaces
	tabs       = core.Tabs
)

type hit struct {
	x, y, width int
	action      uiAction
	index       int
	height      int
}

type drag struct {
	kind             region
	index, workspace int
	target           int // insertion boundary: before item N, or after the last
}

type contextMenu struct {
	m                *Model // set on the open menu; a target copy may carry it
	kind             region
	index, workspace int
	x, y, selected   int
}

type Model struct {
	// The tab strip and workspace list clip through viewports kept across
	// frames: building them again cost a fifth of each frame's allocations.
	listView viewport.Model
	// editorStartErr stopped a start the launcher did not wait for (StartEditors).
	editorStartErr error
	// deferUntilStarted: StartEditors returned before Neovim was ready, and
	// every message until editorStartFinished waits in startupDeferred.
	deferUntilStarted bool
	startupDeferred   []tea.Msg
	startupSize       *[2]int // the size before the first deferred resize
	// canvas is the frame's cells, painted again in place for every frame.
	canvas     *lipgloss.Canvas
	switchHold switchHold // the screen held while another request installs
	// The sidebar and the tab strip keep their last cells (region_cache.go).
	sidebarRegion, tabRegion regionCache
	dialogBoxes              map[dialogBoxKey]uv.ScreenBuffer // drawn dialog boxes (drawDialogBox)
	paintStyles              map[paintStyleKey]uv.Style       // cell styles of text-only Lip Gloss styles
	quitting                 bool
	quitArmed                time.Time // a quit refused for a pending key; a second within quitAgainWindow quits
	pendingCloses            []pendingClose
	// closesAfterSettle: closes whose native release was handed back
	// unfinished; they finish when the editor settles (removeTarget).
	closesAfterSettle     []pendingClose
	lastClosed            *closedItem // what z reopens
	closedDirs            [][]string  // closed items' directories, deleted on a clean quit
	schemas               residentSchemas
	requestWorkers        map[*editorRequestWork]struct{}
	requestPaths          map[string]*requestLayout
	environmentCache      environmentCache
	environmentDiagnostic string
	environmentContext    environmentSignature
	sessionPath           string
	sessionWriter         *sessionWriter
	sessionSnapshot       *sessionSnapshot
	sessionDirty          uint64
	sessionSubmitted      uint64
	sessionAcknowledged   uint64
	sessionStructureDirty bool
	sessionWaiting        bool
	sessionObserved       sessionObservation
	sessionOwners         map[*requestLayout]sessionOwner
	neovimEditor          *neovimEditor
	composerEnabled       bool
	tabGeo                tabGeometry
	hitCache              hitCache
	hitGeneration         uint64
	pointerStateless      bool
	queryStateCurrent     bool
	State                 State
	width, height         int
	sidebarSize           int
	sidebarExpandedNarrow bool // b or a drag expanded the sidebar below sidebarAutoCollapseWidth
	// sidebarRestore is the width expanding the sidebar returns to: the
	// width it had before it collapsed (0: the default).
	sidebarRestore             int
	sidebarDragStart           int
	queryDragStart             int // the Query width when a divider drag began
	resizingSidebar            bool
	resizingRequest            uiAction
	variablesHeaderPress       *tea.Mouse
	contentFocus               uiAction
	focus                      region
	workspaceOffset, tabOffset int
	status                     string
	helpPage, helpChoice       int
	// leaderPending: Ctrl+O (pane_key) was pressed and the next key runs as
	// a pane key, from any pane (Input spec, Routing).
	leaderPending bool
	// noteText is the status when it was set by note: a confirmation that
	// gives way to the pane's keys in the footer. Any other status (an
	// error, a result) replaces it and keeps its room.
	noteText string
	// overlays are the open dialogs and popups, topmost last (overlay.go).
	overlays        []overlay
	tour            *tour // the running tour or its first-run offer (tour.go)
	monochrome      bool
	pointer         tea.Mouse
	pointerKnown    bool
	hoverSuppressed bool
	supportsHover   bool
	pointerShape    string
	drag            *drag
}

// note sets a confirmation as the status: the footer shortens it before the
// focused pane's own keys (Overlays, palette and footer).
func (m *Model) note(text string) {
	m.status, m.noteText = text, text
}

func New(s State) *Model {
	for wi := range s.Workspaces {
		for ti := range s.Workspaces[wi].Tabs {
			restoreRequestLayout(&s.Workspaces[wi].Tabs[ti])
		}
	}
	m := &Model{State: s, status: "Ready", sidebarSize: defaultSidebarWidth}
	if u := s.UI; u != nil {
		m.sidebarSize = max(collapsedSidebarWidth, u.SidebarSize)
		m.workspaceOffset = max(0, u.WorkspaceOffset)
		m.tabOffset = max(0, u.TabOffset)
		if u.TabsFocused {
			m.focus = tabs
		}
		m.contentFocus = uiActionNamed(restoredEditorFocus(u.ContentFocus))
		if m.contentFocus == actRequestUrl {
			m.request().url.Focus()
		}
	}
	return m
}

func (m *Model) Init() tea.Cmd {
	if m.neovimEditor != nil {
		m.neovimEditor.activation.running = true
	}
	m.pointerShape = "default"
	// Basic mouse reporting starts immediately. Hover is an optional upgrade;
	// a terminal that ignores this query keeps the basic mode.
	cmd := tea.Batch(tea.Raw(ansi.SetPointerShape("default")+ansi.RequestModeMouseAnyEvent), m.updateSessionPersistence(nil))
	if m.neovimEditor != nil {
		return tea.Batch(cmd, m.waitEditorStart(), m.environmentFreshnessCmd(), m.neovimEditor.waitFrame(), m.neovimEditor.waitState(), m.neovimEditor.waitFailure(), m.neovimEditor.waitSettled(), m.neovimEditor.waitReply())
	}
	return cmd
}

// quitAgainWindow: a second quit this soon after one refused for a pending
// key quits without the final save.
const quitAgainWindow = 3 * time.Second

// quitKeyName names the quit key as the pending-key status does (Ctrl-Q).
func (m *Model) quitKeyName() string {
	for _, c := range editorCommands(m.State.VimMode) {
		if c.ID != "quit" {
			continue
		}
		var overrides map[string]string
		if m.neovimEditor != nil {
			overrides = m.neovimEditor.bindings.forMode(m.State.VimMode)
		}
		if key := effectiveKey(c, overrides); key != "" {
			return keyLabel(key)
		}
	}
	return "quit"
}

func (m *Model) quit() tea.Cmd {
	// Closing Neovim while Insert Ctrl-V, Ctrl-K or Ctrl-R waits for its next
	// key would lose the final save: it is deferred behind that key, and the
	// host never sends one for the user. The first quit waits for the user's
	// key and says so; a second quit within quitAgainWindow quits anyway,
	// without the final save, so quitting always has a way out.
	if p := m.neovimEditor; p != nil && !p.closed {
		literal := p.pendingLiteral()
		if c, ok := p.client.(interface{ FinalSaveDeferred(bool) bool }); ok && c.FinalSaveDeferred(literal != "") {
			if m.quitArmed.IsZero() || time.Since(m.quitArmed) > quitAgainWindow {
				m.quitArmed = time.Now()
				pending := "The editor"
				if literal != "" {
					pending = editorKeyName(literal)
				} else if p.lastKey != "" {
					pending = editorKeyName(p.lastKey)
				}
				m.status = pending + " is waiting for a key; press a key, or " + m.quitKeyName() + " again to quit without saving the last edit"
				return nil
			}
		}
	}
	m.quitArmed = time.Time{}
	m.quitting = true
	m.pointerKnown = false
	m.pointerShape = "default"
	return tea.Sequence(tea.Raw(ansi.SetPointerShape("")), tea.Quit)
}

// Update advances the hit-list generation for every message that may change
// layout. A motion with no drag or divider capture cannot, so consecutive
// motions share one retained hit list (see retainedHits).
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(switchHoldExpired); ok {
		// Not input: it must not wait in the activation queue.
		return m, m.updateSwitchHold(msg)
	}
	if m.deferUntilStarted {
		return m, m.deferUntilEditorStarted(msg)
	}
	_, motion := msg.(tea.MouseMotionMsg)
	stateless := motion && m.drag == nil && m.resizingRequest == actNone && !m.resizingSidebar && m.variablesHeaderPress == nil
	if !stateless {
		m.hitGeneration++
	}
	m.pointerStateless = stateless
	model, cmd := m.update(msg)
	m.pointerStateless = false
	return model, tea.Batch(cmd, m.pollEditorFrames(), m.updateSwitchHold(msg))
}

// pollEditorFrames delivers the frames a redraw has made ready, as editorFrame
// messages through update, when the host has no Program to run waitFrame.
func (m *Model) pollEditorFrames() tea.Cmd {
	p := m.neovimEditor
	if p == nil || !p.pollFrames {
		return nil
	}
	// Native work runs on its own goroutine and its redraws arrive when it is
	// done. Join it so a test sees them at the same Update every time.
	if work := p.activation.work; work != nil {
		<-work.done
	}
	var cmds []tea.Cmd
	for {
		select {
		case <-p.redrawReady:
			_, cmd := m.update(p.snapshotFrame())
			cmds = append(cmds, cmd)
		default:
			return tea.Batch(cmds...)
		}
	}
}

func (m *Model) update(msg tea.Msg) (model tea.Model, cmd tea.Cmd) {
	defer func() {
		cmd = tea.Batch(cmd, m.replayEditorActions())
	}()
	replay := false
	if event, ok := msg.(editorReplay); ok {
		m.neovimEditor.activation.replaying = false
		msg = event.msg
		replay = true
	}
	switch event := msg.(type) {
	case editorDocumentsReady:
		m.receiveEditorDocuments(event)
	case editorActivation:
		m.receiveEditorActivation(event)
	default:
		if !replay && m.queueDuringEditorActivation(msg) {
			if activationNavigationInput(msg) && !m.neovimEditor.activation.barrier {
				return m, m.updateSessionPersistence(msg)
			}
			return m, nil
		}
	}
	if size, ok := msg.(tea.WindowSizeMsg); ok && m.width == size.Width && m.height == size.Height {
		// Repeated size reports are not a resize and must not cancel a captured
		// divider drag (including the program's delayed initial size report).
		if m.neovimEditor != nil {
			return m, m.syncNeovimEditor()
		}
		return m, nil
	}
	if _, quit := msg.(editorQuitRequested); quit {
		return m, m.quit()
	}
	switch msg.(type) {
	case editorState, editorFrame, sessionAck:
	default:
		// Host actions can change operation, focus or schema context even if
		// the next native notification contains the same source and cursor.
		m.queryStateCurrent = false
	}
	switch msg.(type) {
	case tea.BlurMsg, tea.WindowSizeMsg, tea.KeyPressMsg, tea.PasteMsg:
		m.variablesHeaderPress = nil
	}
	defer func() {
		cmd = tea.Batch(cmd, m.updateSessionPersistence(msg))
	}()
	if ack, ok := msg.(sessionAck); ok && ack.Err == nil && !strings.HasPrefix(m.status, "Save session:") {
		return m, nil
	}
	if state, ok := msg.(editorState); ok && m.neovimEditor != nil {
		p := m.neovimEditor
		// Query notifications contain their complete source. The other native
		// documents still need live validation even when their metadata repeats.
		if m.queryStateCurrent && state == p.state && m.ownsActiveQuery(state) &&
			!p.lifecycle.needsTrim && m.environmentEditorOpen() == nil && m.environmentPickerOpen() == nil {
			return m, p.waitState()
		}
	}
	defer func() { cmd = tea.Batch(cmd, m.updatePointer()) }()
	if handled, command := m.updateEnvironmentFreshness(msg); handled {
		return m, command
	} else if command != nil {
		defer func() { cmd = tea.Batch(cmd, command) }()
	}
	if m.neovimEditor != nil {
		if _, ok := msg.(tea.MouseMsg); ok {
			m.neovimEditor.pendingBinding = ""
		}
		if _, ok := msg.(tea.PasteMsg); ok {
			m.neovimEditor.pendingBinding = ""
		}
		wasEditing := m.focusedEditorPane() != "" && !m.editorBlurred()
		paneName := m.focusedEditorPane()
		path := m.neovimEditor.active
		if pane, ok := m.editorPane(paneName); ok {
			path = pane.path
		}
		defer func() {
			_, terminalBlur := msg.(tea.BlurMsg)
			g := m.requestGeometry()
			currentPane, _ := m.editorPane(paneName)
			if wasEditing && (terminalBlur || m.focusedEditorPane() != paneName || m.editorBlurred() || !m.editorPaneVisible(paneName) || currentPane.path != path || g.width < 28 || g.height < 3) {
				m.neovimEditor.client.Post(ed.FnBlur, path)
				m.neovimEditor.pendingBinding = ""
			}
			// Every way back into an editor pane ends the remembered blur: the
			// terminal regaining focus (or, when it reports none, the next key,
			// paste or click), and a dialog closing over the pane.
			returned := false
			if terminalBlur {
				m.neovimEditor.terminalBlurred = true
			} else if m.neovimEditor.terminalBlurred {
				switch msg.(type) {
				case tea.FocusMsg, tea.KeyPressMsg, tea.PasteMsg, tea.MouseClickMsg:
					m.neovimEditor.terminalBlurred = false
					returned = true
				}
			}
			if focused := m.focusedEditorPane(); focused != "" && !m.editorBlurred() && !m.neovimEditor.terminalBlurred && (returned || !wasEditing) {
				if pane, ok := m.editorPane(focused); ok {
					m.neovimEditor.client.Post(ed.FnRefocus, pane.path)
				}
			}
			cmd = tea.Batch(cmd, m.syncNeovimEditor())
			if m.composerEnabled && paneName == "headers" && m.focusedEditorPane() != "headers" {
				m.composer().headersDirty = true
			}
			cmd = tea.Batch(cmd, m.syncComposerSchema(false))
		}()
		if handled, command := m.updateOverlays(msg); handled {
			return m, command
		}
		if handled, command := m.updateTour(msg); handled {
			return m, command
		}
		if !m.overlayOpen() {
			if handled, command := m.updateEnvironments(msg); handled {
				return m, command
			}
		}
		if wheel, ok := msg.(tea.MouseWheelMsg); ok && !m.overlayOpen() && m.requestChoiceWheel(wheel.Mouse()) {
			m.neovimEditor.mousePane = ""
			return m, nil
		}
		if event, ok := msg.(tea.KeyPressMsg); ok && !m.overlayOpen() {
			if handled, command := m.routeKey(event); handled {
				return m, command
			}
		}
		if handled, command := m.updateComposer(msg); handled {
			return m, command
		}
		if handled, command := m.updateNeovimEditor(msg); handled {
			return m, command
		}
	}

	if m.neovimEditor == nil {
		if handled, command := m.updateOverlays(msg); handled {
			return m, command
		}
		if handled, command := m.updateTour(msg); handled {
			return m, command
		}
	}
	switch msg := msg.(type) {
	case tea.ModeReportMsg:
		if msg.Mode == ansi.ModeMouseAnyEvent {
			m.supportsHover = msg.Value == ansi.ModeReset || msg.Value == ansi.ModeSet || msg.Value == ansi.ModePermanentlySet
		}
	case tea.ColorProfileMsg:
		m.monochrome = msg.Profile <= colorprofile.ASCII
		if ramp := msg.Profile == colorprofile.ANSI256; ramp != useANSI256Ramp.Load() {
			useANSI256Ramp.Store(ramp)
		}
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if d := m.environmentEditorOpen(); d != nil {
			m.withoutOverlay(d, func() {
				focus := m.contentFocus
				m.contentFocus = d.focus
				d.backdrop = m.backdropCells()
				m.contentFocus = focus
			})
		}
		if d := m.bindingsDialog(); d != nil {
			if d.prompt == "" {
				d.configure(m.width, m.height)
			}
			m.captureBindingBackdrop(d)
		}
		m.resizingSidebar = false
		m.resizingRequest = actNone
		if p := m.namePrompt(); p != nil {
			p.input.SetWidth(nameInputWidth(msg.Width))
		}
		m.drag = nil
		m.closeOverlay(m.contextMenuOpen())
		m.reveal()
	case tea.KeyPressMsg:
		if m.overlayOpen() {
			return m, nil
		}
		_, command := m.routeKey(msg)
		return m, command
	case tea.BlurMsg:
		m.resizingRequest = actNone
		m.resizingSidebar = false
		m.pointerKnown = false
		return m, nil
	case tea.MouseMsg:
		m.pointer, m.pointerKnown = msg.Mouse(), true
		if _, wheel := msg.(tea.MouseWheelMsg); !wheel {
			m.hoverSuppressed = false
		}
		cmd := m.mouse(msg)
		return m, cmd
	default:
		if p := m.namePrompt(); p != nil {
			var cmd tea.Cmd
			p.input, cmd = p.input.Update(msg)
			return m, cmd
		}
		if m.contentFocus == actRequestUrl && !m.overlayOpen() {
			var cmd tea.Cmd
			r := m.request()
			r.url, cmd = r.url.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

func (m *Model) current() *Workspace { return &m.State.Workspaces[m.State.Active] }

func (m *Model) selectIndex(index int) {
	if m.State.Apply(core.Action{Kind: core.Select, Region: m.focus, Index: index}).WorkspaceChanged {
		m.tabOffset = 0
	}
	m.reveal()
}

func (m *Model) selectRelative(delta int) {
	if m.State.Apply(core.Action{Kind: core.SelectRelative, Region: m.focus, Delta: delta}).WorkspaceChanged {
		m.tabOffset = 0
	}
	m.reveal()
}

// Both pointer and keyboard reorder actions preserve the selected object.
func (m *Model) move(delta int) {
	target := contextMenu{kind: m.focus, index: m.State.Active, workspace: m.State.Active}
	if m.focus == tabs {
		target.index = m.current().Active
	}
	m.moveTarget(target, delta)
	m.reveal()
}

func (m *Model) moveTarget(target contextMenu, delta int) {
	if !m.State.Apply(core.Action{Kind: core.Move, Region: target.kind, Index: target.index, Delta: delta, Workspace: target.workspace}).Changed {
		return
	}
	m.MarkSessionDirty()
	m.status = "Order updated"
}

func (m *Model) startName(action uiAction) tea.Cmd {
	target := contextMenu{kind: m.focus, index: m.State.Active, workspace: m.State.Active}
	if m.focus == tabs {
		target.index = m.current().Active
	}
	return m.startNameTarget(action.String(), target)
}

func (m *Model) startNameTarget(action string, target contextMenu) tea.Cmd {
	m.request().url.Blur()
	m.contentFocus = actNone
	m.drag = nil
	m.closeOverlay(m.contextMenuOpen())
	m.closeOverlay(m.helpDialogOpen())
	name := ""
	if action == "rename" {
		if target.kind == workspaces {
			name = m.State.Workspaces[target.index].Name
		} else {
			name = m.State.Workspaces[target.workspace].Tabs[target.index].Name
		}
	}
	p := &namePrompt{m: m, kind: action, target: target, input: newNameInput(m.width)}
	p.input.SetValue(name)
	m.pushOverlay(p)
	return p.input.Focus()
}

func (m *Model) cancelName() {
	m.closeOverlay(m.namePrompt())
	m.status = "Ready"
}

func (m *Model) menuAction(index int) tea.Cmd {
	if m.contextMenuOpen() == nil {
		return nil
	}
	target := *m.contextMenuOpen()
	m.closeOverlay(m.contextMenuOpen())
	if index < 0 || index >= len(contextMenuItems) {
		return nil
	}
	switch contextMenuItems[index].command {
	case menuClose:
		m.removeTarget(target)
	case menuRename:
		return m.startNameTarget("rename", target)
	case menuDuplicate:
		if err := m.duplicateTarget(target); err != nil {
			m.status = "Duplicate: " + err.Error()
		}
	case menuMovePrevious:
		m.moveTarget(target, -1)
	case menuMoveNext:
		m.moveTarget(target, 1)
	}
	return nil
}

func (m *Model) openMenu(h hit) {
	kind := tabs
	if h.action.isWorkspaceItem() {
		kind = workspaces
	}
	m.drag = nil
	m.pushOverlay(&contextMenu{m: m, kind: kind, index: h.index, workspace: m.State.Active, x: h.x, y: h.y + 1})
	if kind == tabs {
		m.contextMenuOpen().y = tabTop + tabHeight
	}
}

func cleanName(s string) string { return core.CleanName(s) }

func (m *Model) commitName() {
	p := m.namePrompt()
	if p == nil {
		return
	}
	if p.kind == "import-curl" {
		m.commitImportCurl(p)
		return
	}
	name := cleanName(p.input.Value())
	if name == "" {
		p.err = "Enter a name to continue."
		p.focus = 0
		p.input.Focus()
		return
	}
	m.MarkSessionDirty()
	switch p.kind {
	case "new-workspace":
		m.State.Apply(core.Action{Kind: core.Create, Region: workspaces, Name: name})
		m.focus = workspaces
		m.tabOffset = 0
	case "new-tab":
		m.State.Apply(core.Action{Kind: core.Create, Region: tabs, Name: name})
		m.focus = tabs
	case "rename":
		m.State.Apply(core.Action{Kind: core.Rename, Region: p.target.kind, Index: p.target.index, Workspace: p.target.workspace, Name: name})
	}
	m.closeOverlay(p)
	m.status = "Updated"
	if p.kind != "rename" {
		m.reveal()
	}
}

func (m *Model) listHeight() int { return max(1, m.height-5) }
func (m *Model) stripWidth() int { return max(1, m.width-m.sidebarWidth()-13) }

// tabGeometry caches measured tab widths and their prefix sums. It is checked
// against the live names on every use, so a rename, reorder, resize or workspace
// switch rebuilds it without any invalidation hook. Rebuilds allocate fresh
// slices, so a Model copy taken for a background frame never sees them change.
type tabGeometry struct {
	workspace, strip int
	names            []string
	widths, prefix   []int
}

func (m *Model) tabGeometry() *tabGeometry {
	tabs := m.current().Tabs
	g, strip := &m.tabGeo, m.stripWidth()
	if g.workspace == m.State.Active && g.strip == strip && g.widths != nil && len(g.names) == len(tabs) {
		valid := true
		for i := range tabs {
			// Equal strings share a pointer, so this stays a cheap scan.
			if g.names[i] != tabs[i].Name {
				valid = false
				break
			}
		}
		if valid {
			return g
		}
	}
	names := make([]string, len(tabs))
	widths := make([]int, len(tabs))
	prefix := make([]int, len(tabs)+1)
	for i, tab := range tabs {
		names[i] = tab.Name
		widths[i] = min(28, min(strip, lipgloss.Width(cleanName(tab.Name))+6+tabGap))
		prefix[i+1] = prefix[i] + widths[i]
	}
	*g = tabGeometry{workspace: m.State.Active, strip: strip, names: names, widths: widths, prefix: prefix}
	return g
}

func (m *Model) tabWidth(index int) int { return m.tabGeometry().widths[index] }

// tabOffset is the first visible tab index. Column positions are only layout.
func (m *Model) tabStart(index int) int { return m.tabGeometry().prefix[index] }

func (m *Model) maxTabOffset() int {
	// Keep the longest fully visible suffix, as in current Herdr. The final
	// tab must be readable at the end, rather than stopping at a sliver.
	g := m.tabGeometry()
	first := len(g.widths) - 1
	width := g.widths[first] - tabGap
	for first > 0 && width+g.widths[first-1] <= g.strip {
		first--
		width += g.widths[first]
	}
	return first
}

// visibleTabEnd is exclusive and includes a partially visible rightmost tab.
func (m *Model) visibleTabEnd() int {
	g := m.tabGeometry()
	width := 0
	for i := m.tabOffset; i < len(g.widths); i++ {
		if width >= g.strip {
			return i
		}
		width += g.widths[i]
	}
	return len(g.widths)
}

func (m *Model) reveal() {
	m.workspaceOffset = min(m.workspaceOffset, max(0, len(m.State.Workspaces)*m.workspaceRowHeight()-m.listHeight()))
	selectedRow := m.State.Active * m.workspaceRowHeight()
	if selectedRow < m.workspaceOffset {
		m.workspaceOffset = selectedRow
	}
	if selectedRow+m.workspaceRowHeight() > m.workspaceOffset+m.listHeight() {
		m.workspaceOffset = selectedRow + m.workspaceRowHeight() - m.listHeight()
	}
	m.tabOffset = min(m.tabOffset, m.maxTabOffset())
	active := m.current().Active
	if active < m.tabOffset {
		m.tabOffset = active
	}
	// Explicit selection reveals the complete label when it fits. Wheel input
	// never calls reveal, so manual scrolling does not snap to the active tab.
	g := m.tabGeometry()
	for m.tabOffset < active && g.prefix[active]-g.prefix[m.tabOffset]+g.widths[active]-tabGap > g.strip {
		m.tabOffset++
	}
}

func (m *Model) scroll(delta int) { m.scrollRegion(m.focus, delta) }

func (m *Model) mouse(msg tea.MouseMsg) tea.Cmd {
	point := msg.Mouse()
	if press := m.variablesHeaderPress; press != nil {
		switch msg.(type) {
		case tea.MouseMotionMsg:
			if point.Button != tea.MouseLeft {
				m.variablesHeaderPress = nil
				return nil
			}
			if point.Y != press.Y || m.resizingRequest == actRequestVertical {
				m.resizingRequest = actRequestVertical
				m.resizeRequest(point.X, point.Y-1)
			}
			return nil
		case tea.MouseReleaseMsg:
			m.variablesHeaderPress = nil
			if point.Y != press.Y || m.resizingRequest == actRequestVertical {
				m.resizingRequest = actRequestVertical
				m.resizeRequest(point.X, point.Y-1)
				m.resizingRequest = actNone
				return nil
			}
			return m.requestAction(actRequestVariables, 0)
		case tea.MouseClickMsg:
			m.variablesHeaderPress = nil
		}
	}
	// A captured divider drag has no need to hit-test the whole app again.
	if m.resizingRequest != actNone {
		switch msg.(type) {
		case tea.MouseMotionMsg:
			m.resizeRequest(point.X, point.Y)
			return nil
		case tea.MouseReleaseMsg:
			m.resizeRequest(point.X, point.Y)
			m.resizingRequest = actNone
			return nil
		}
	}
	if m.resizingSidebar && !m.overlayOpen() {
		switch msg.(type) {
		case tea.MouseMotionMsg, tea.MouseReleaseMsg:
			m.setSidebarWidth(point.X + 1)
			if m.sidebarCollapsed() && m.sidebarDragStart > sidebarCollapseThreshold {
				m.sidebarRestore = m.sidebarDragStart // dragged shut: reopen as it was
			}
			if _, released := msg.(tea.MouseReleaseMsg); released {
				m.resizingSidebar = false
			}
			return nil
		}
	}
	if _, ok := msg.(tea.MouseWheelMsg); ok {
		if m.requestChoiceWheel(point) {
			return nil
		}
		return m.wheel(point)
	}
	target := hitAt(m.retainedHits(), point)
	switch msg.(type) {
	case tea.MouseClickMsg:
		m.resizingRequest = actNone
		m.resizingSidebar = false
		m.drag = nil
		if point.Button == tea.MouseRight && target != nil && itemHit(*target) {
			m.openMenu(*target)
			m.contextMenuOpen().x, m.contextMenuOpen().y = point.X, point.Y+1
			return nil
		}
		if point.Button != tea.MouseLeft {
			return nil
		}
		if target != nil && target.action == actFooterItem {
			// Before the focus changes below: the item acts on the current pane.
			return m.clickFooterItem(target.index)
		}
		if target != nil && target.action.isRequestControl() {
			if target.action == actRequestVariablesHeader {
				pressed := point // copy: taking point's address would heap-allocate it on every mouse event
				m.variablesHeaderPress = &pressed
				return nil
			}
			if target.action == actRequestHorizontal || target.action == actRequestVertical || target.action == actRequestComposerInfoDivider || target.action == actRequestComposerDivider {
				m.resizingRequest = target.action
				m.queryDragStart = m.request().queryWidth
				return nil
			}
			return m.requestAction(target.action, target.index)
		}
		if target != nil && target.action == actResponseDetails {
			m.openResponseDetails()
			return nil
		}
		m.request().dropdown = false
		m.request().methodDropdown = false
		m.request().url.Blur()
		m.contentFocus = actNone
		// Focus belongs to the whole pane, including padding and item gaps.
		// Wheel input and modal clicks are handled separately above.
		if point.X >= 0 && point.X < m.width && point.Y >= 0 && point.Y < m.height {
			m.focus = tabs
			if point.X < m.sidebarWidth() {
				m.focus = workspaces
			}
		}
		if target == nil {
			return nil
		}
		switch target.action {
		case actSidebarToggle:
			m.toggleSidebar()
		case actSidebarResize:
			m.resizingSidebar = true
			m.sidebarDragStart = m.sidebarWidth()
		case actWorkspaceMenu, actTabMenu:
			m.openMenu(*target)
		case actWorkspace, actTab:
			m.focus = workspaces
			if target.action == actTab {
				m.focus = tabs
			}
			m.selectIndex(target.index)
			m.drag = &drag{m.focus, target.index, m.State.Active, -1}
		case actNewWorkspace, actNewTab:
			return m.startName(target.action)
		case actRenameWorkspace, actRenameTab:
			m.focus = workspaces
			if target.action == actRenameTab {
				m.focus = tabs
			}
			return m.startName(actRename)
		case actWorkspacePrev, actWorkspaceNext, actTabPrev, actTabNext:
			m.focus = workspaces
			if !target.action.isWorkspaceItem() {
				m.focus = tabs
			}
			delta := -1
			if target.action == actWorkspaceNext || target.action == actTabNext {
				delta = 1
			}
			m.move(delta)
		case actScrollLeft, actScrollRight:
			m.focus = tabs
			delta := -1
			if target.action == actScrollRight {
				delta = 1
			}
			m.scrollRegion(tabs, delta)
		case actScrollUp, actScrollDown:
			m.focus = workspaces
			delta := -1
			if target.action == actScrollDown {
				delta = 1
			}
			m.scrollRegion(workspaces, delta)
		case actHelp:
			if m.helpDialogOpen() != nil {
				m.closeOverlay(m.helpDialogOpen())
			} else {
				m.openHelp()
			}
		}
	case tea.MouseMotionMsg:
		if m.drag != nil {
			m.drag.target = m.dropBoundary(point)
			if m.drag.target >= 0 {
				m.status = "Release to reorder"
			}
		}
	case tea.MouseReleaseMsg:
		if m.drag != nil && (point.Button == tea.MouseLeft || point.Button == tea.MouseNone) {
			m.status = "Ready"
			d := m.drag
			boundary := m.dropBoundary(point)
			if boundary >= 0 {
				destination := boundary
				if boundary > d.index {
					destination--
				}
				m.focus = d.kind
				for d.index != destination {
					delta := 1
					if destination < d.index {
						delta = -1
					}
					m.move(delta)
					d.index += delta
				}
			}
		}
		m.drag = nil
	}
	return nil
}

func hitAt(hits []hit, point tea.Mouse) *hit {
	for i := len(hits) - 1; i >= 0; i-- {
		h := &hits[i]
		if point.Y >= h.y && point.Y < h.y+max(1, h.height) && point.X >= h.x && point.X < h.x+h.width {
			return h
		}
	}
	return nil
}

func itemHit(h hit) bool {
	return h.action == actWorkspace || h.action == actWorkspaceMenu || h.action == actTab || h.action == actTabMenu
}

// Pointer halves choose an insertion boundary, rather than a destination item.
// The preview and release use this same geometry, including padding and gaps.
func (m *Model) dropBoundary(point tea.Mouse) int {
	if m.drag == nil {
		return -1
	}
	if m.drag.kind == workspaces {
		if point.X < 0 || point.X >= m.sidebarWidth()-1 || point.Y < 2 || point.Y >= m.height-3 {
			return -1
		}
		row := m.workspaceOffset + point.Y - 2
		index := row / m.workspaceRowHeight()
		if index >= len(m.State.Workspaces) {
			return len(m.State.Workspaces)
		}
		if m.workspaceRowHeight() == 1 {
			// A one-row entry has no halves: the dragged entry takes the
			// hovered row's place, after it moving down, before it moving up.
			if index > m.drag.index {
				index++
			}
			return index
		}
		if row%m.workspaceRowHeight() >= m.workspaceRowHeight()/2 {
			index++
		}
		return index
	}
	if point.Y < 0 || point.Y >= tabBarHeight || m.drag.workspace != m.State.Active {
		return -1
	}
	start := m.sidebarWidth() + 4
	if point.X < start || point.X >= start+m.stripWidth() {
		return -1
	}
	cell := point.X - start
	left := 0
	for i := m.tabOffset; i < len(m.current().Tabs); i++ {
		width := m.tabWidth(i)
		if cell >= left && cell < left+width {
			if cell < left+(width-tabGap)/2 {
				return i
			}
			return i + 1
		}
		left += width
	}

	return -1
}

// Removal preserves the selected object when an earlier inactive neighbor goes.
// Keep a usable shell when the last workspace or tab is removed.
func (m *Model) removeTarget(target contextMenu) {
	var owners []*requestLayout
	if target.kind == workspaces {
		for _, tab := range m.State.Workspaces[target.index].Tabs {
			if layoutOf(tab.Host) != nil {
				owners = append(owners, layoutOf(tab.Host))
			}
		}
	} else if r := layoutOf(m.State.Workspaces[target.workspace].Tabs[target.index].Host); r != nil {
		owners = append(owners, r)
	}
	if m.deferClose(target, owners) {
		return
	}
	if err := m.flushEditorRequests(owners); err != nil {
		for _, r := range owners {
			r.closing = false
		}
		m.status = err.Error()
		return
	}
	cancelled := false
	for _, r := range owners {
		if r.responsePending {
			m.cancelRequest(r)
			cancelled = true
		}
	}
	for _, r := range owners {
		if err := m.releaseEditorRequest(r); err != nil {
			// Native release can fail after an earlier workspace owner already
			// unloaded. Keep every host identity available; checkpointed owners
			// can reload lazily and Close can retry without losing documents.
			for _, owner := range owners {
				owner.closing = false
				owner.responsePreparedID = ""
			}
			if p := m.neovimEditor; p != nil {
				p.paneConfig, p.paneIdentity = paneSignature{}, paneSignature{}
				if editorHandedBack(err) {
					// Neovim is finishing a command (or not answering) and the
					// release will run after it: keep the installed document
					// shown and taking keys, held as for a deferred activation,
					// so the key that ends the command reaches it. The release
					// checkpoints a document edited since its last checkpoint
					// before it wipes it, and the close finishes when the
					// editor settles.
					m.holdEditorDocument(m.editorTarget())
					if pending := m.pendingCloseFor(target); !slices.Contains(m.closesAfterSettle, pending) {
						m.closesAfterSettle = append(m.closesAfterSettle, pending)
					}
					if cancelled {
						m.MarkSessionDirty()
					}
					m.status = editorCloseAfterCommandStatus
					return
				}
				p.active = ""
			}
			if cancelled {
				m.MarkSessionDirty()
			}
			m.status = "Close request: " + err.Error()
			return
		}
	}
	m.lastClosed = m.closedEntry(target)
	m.recordClosedFiles(target)
	for _, r := range owners {
		m.disposeRequest(r)
		m.forgetEditorRequest(r)
	}
	if p := m.neovimEditor; p != nil {
		p.paneConfig = paneSignature{}
		p.paneIdentity = paneSignature{}
	}

	m.MarkSessionDirty()
	if target.kind == workspaces {
		i := target.index
		m.State.Workspaces = append(m.State.Workspaces[:i], m.State.Workspaces[i+1:]...)
		if len(m.State.Workspaces) == 0 {
			shell := DefaultState()
			m.State.Workspaces = shell.Workspaces
			m.State.Active = shell.Active
		} else {
			if i < m.State.Active {
				m.State.Active--
			}
			m.State.Active = min(m.State.Active, len(m.State.Workspaces)-1)
		}
		if i == target.workspace {
			m.tabOffset = 0
		}
	} else {
		w := &m.State.Workspaces[target.workspace]
		i := target.index
		w.Tabs = append(w.Tabs[:i], w.Tabs[i+1:]...)
		if len(w.Tabs) == 0 {
			w.Tabs = []Tab{{Name: "Query 1"}}
			w.Active = 0
		} else {
			if i < w.Active {
				w.Active--
			}
			w.Active = min(w.Active, len(w.Tabs)-1)
		}
	}
	m.drag = nil
	m.status = "Closed"
	if key := m.commandBinding("reopen_item"); key != "" {
		m.status = "Closed · " + keyLabel(key) + " reopens"
	}
	m.reveal()
}

func (m *Model) hovered(h hit) bool {
	return m.supportsHover && m.pointerKnown && !m.hoverSuppressed && hitAt([]hit{h}, m.pointer) != nil
}

// OSC 22 is supplied by Charm's ANSI package; terminals without support ignore it.
func (m *Model) updatePointer() tea.Cmd {
	if !m.supportsHover {
		return nil
	}
	shape := "default"
	if m.resizingSidebar || m.resizingRequest == actRequestHorizontal || m.resizingRequest == actRequestComposerDivider {
		shape = "ew-resize"
	} else if m.resizingRequest == actRequestVertical || m.resizingRequest == actRequestComposerInfoDivider {
		shape = "ns-resize"
	} else if m.pointerKnown {
		if h := hitAt(m.retainedHits(), m.pointer); h != nil {
			shape = "pointer"
			if h.action == actSidebarResize || h.action == actRequestHorizontal || h.action == actRequestComposerDivider {
				shape = "ew-resize"
			}
			if h.action == actRequestVertical || h.action == actRequestComposerInfoDivider {
				shape = "ns-resize"
			}
			if h.action == actNameInput || h.action == actRequestUrl {
				shape = "text"
			}
		}
	}
	if m.drag != nil && m.pointer.Button == tea.MouseLeft && !m.resizingSidebar {
		shape = "grabbing"
	}
	if shape == m.pointerShape {
		return nil
	}
	m.pointerShape = shape
	return tea.Raw(ansi.SetPointerShape(shape))
}
