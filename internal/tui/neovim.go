package tui

// Shared controlled Neovim engine for the normal and demo launchers.
import (
	"encoding/json"
	"fmt"
	"github.com/veloql/veloql/internal/composer"
	"github.com/veloql/veloql/internal/core"
	ed "github.com/veloql/veloql/internal/editor"
	"github.com/veloql/veloql/internal/gql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type editorGridFrame struct {
	corner                               string
	z                                    int
	text                                 string
	cells                                *uv.ScreenBuffer
	width, height, win, anchor, row, col int
}

func (f editorGridFrame) render() string {
	if f.cells != nil {
		return f.cells.Render()
	}
	return f.text
}

func (f editorGridFrame) draw(screen uv.Screen, area uv.Rectangle) {
	if f.cells != nil {
		if f.width == area.Dx() && f.height == area.Dy() {
			f.cells.Draw(screen, area)
			return
		}
		// Clip old-size grids during a resize without letting a wide glyph
		// straddle the divider or another pane's cells.
		width, height := min(f.width, area.Dx()), min(f.height, area.Dy())
		for y := 0; y < height; y++ {
			for x := 0; x < width; {
				cell := f.cells.CellAt(x, y)
				if cell == nil {
					x++
					continue
				}
				if cell.Width > width-x {
					blank := *cell
					blank.Content = " "
					blank.Width = 1
					screen.SetCell(area.Min.X+x, area.Min.Y+y, &blank)
					x++
					continue
				}
				screen.SetCell(area.Min.X+x, area.Min.Y+y, cell)
				x += max(1, cell.Width)
			}
		}
	} else {
		uv.NewStyledString(f.text).Draw(screen, area)
	}
}

type editorFrame struct {
	// gen orders the snapshots; a frame built by hand (tests) has none.
	gen         uint64
	flush       uint64 // Neovim's redraws completed when it was taken
	commandGrid int
	// command is the command line of a frame built without cells (tests).
	command          string
	grids            map[int]editorGridFrame
	cursorGrid       int
	cursorX, cursorY int
	width, height    int
}

// commandRow is Neovim's command line: the message grid's first row, or the
// last row of grid 1 when there is no message grid.
func (f editorFrame) commandRow() string {
	if g, ok := f.grids[f.commandGrid]; ok && f.commandGrid != 0 && g.cells != nil && g.cells.Height() > 0 {
		return g.cells.Lines[0].Render()
	}
	if f.command != "" {
		return strings.SplitN(f.command, "\n", 2)[0]
	}
	if g, ok := f.grids[1]; ok && g.cells != nil && g.cells.Height() > 0 {
		return g.cells.Lines[g.cells.Height()-1].Render()
	}
	return ""
}

// gridBuffer is a copy of a grid that frames share. versions records the row
// versions it holds; gen is the newest frame that uses it.
type gridBuffer struct {
	cells    uv.ScreenBuffer
	versions []uint64
	gen      uint64
}

// gridStore holds a grid's row versions and its buffers. A buffer is free
// once the host has taken a frame newer than every frame that uses it.
type gridStore struct {
	rows    []uint64
	buffers []*gridBuffer
	current *gridBuffer
}

// frameMap is a grids map that frames up to gen use.
type frameMap struct {
	gen   uint64
	grids map[int]editorGridFrame
}
type editorState struct {
	Path, Text, Mode       string
	QueryPath, QueryText   string
	QueryLine, QueryColumn int
	LSP                    bool
	Errors                 int
	// Syntax is QueryText parsed off the Update loop, or nil.
	Syntax *composer.Syntax
	// queryDoc at queryVersion is where the parser takes QueryText from;
	// nil once QueryText is set.
	queryDoc     *queryDocument
	queryVersion int
}
type editorComposerReady int

type editorError string

// editorReply is the late answer of a request handed back unfinished: it runs
// on the Update goroutine when the request has run.
type editorReply func(*Model)

// editor is the host's handle on the embedded editor. The Neovim client
// implements it; tests substitute a fake so no process is needed.
type editor interface {
	// Call runs an editor function and waits for its answer.
	Call(fn ed.Fn, result interface{}, args ...interface{}) error
	// CallOrLater is Call; when the call is handed back unfinished, later
	// receives its answer once it has run, on another goroutine.
	CallOrLater(fn ed.Fn, result interface{}, later func(error), args ...interface{}) error
	// Post queues an editor function nobody waits for; a failure or a
	// returned refusal reaches the status line.
	Post(fn ed.Fn, args ...interface{})
	// Input and InputMouse queue input in order with the calls before them.
	Input(keys string) (int, error)
	InputMouse(button, action, modifier string, grid, row, col int) error
	NewBatch() editorBatch
	Close() error
}

// editorBatch queues calls that run together in one round trip.
type editorBatch = ed.Batcher

type neovimEditor struct {
	// flushes counts Neovim's completed redraws; a frame and an installation
	// record it, so a frame can be told to follow an installation.
	flushes         atomic.Uint64
	activation      editorActivationQueue
	lifecycle       editorResidency
	preferencesPath string
	mouse           *bool // editor-settings.json "mouse", kept as read
	bindings        editorBindingProfiles
	pendingBinding  string
	capture         editorKeyCapture
	captures        chan editorCapture
	// pollFrames: a host with no Program (tests on the fake editor) takes
	// frames from redrawReady after each Update, where a Program runs waitFrame.
	pollFrames      bool
	terminalBlurred bool // the terminal reported focus lost; ends with focus or the next input
	// holding: installing another request's panes was handed back unfinished
	// while Neovim finishes a command in active's document. That document
	// stays displayed and takes keys, paste and clicks, so the key that ends
	// the command reaches the document the user sees, until the resync
	// installs the selected request (see resyncEditor).
	holding bool
	// lastKey is the last key forwarded to Neovim, to name a pending key.
	lastKey string
	// recentKeys are the last keys forwarded to Neovim, newest last, to tell
	// a literal replace from a count (see literalReplacePending).
	recentKeys []string
	client     editor
	// formatter formats a document for Neovim's veloql_format (gql.Format;
	// tests install fakes). It runs on its own goroutine.
	formatter atomic.Pointer[formatFunc]
	// lsp is the GraphQL language service Neovim's LSP client reaches through
	// veloql_lsp notifications; it answers with veloql_lsp_reply and pushes
	// diagnostics with veloql_lsp_notify.
	lsp                   *gql.Server
	root, active          string
	width, height, nextID int
	redrawReady           chan struct{}
	pendingRedraw         []redrawEvent
	composerReady         chan editorComposerReady
	composerCallbacks     map[int]func()
	composerOwners        map[int]string
	states                chan editorState
	failures              chan string
	replies               chan editorReply
	closed                bool
	frame                 editorFrame
	state                 editorState
	echo                  editorEcho
	mu                    sync.Mutex
	queryMu               sync.Mutex
	queryTexts            map[string]*queryDocument
	parseMu               sync.Mutex
	parsePending          *editorState
	parsing               bool
	grids                 map[int]*uv.ScreenBuffer
	gridStores            map[int]*gridStore
	rowClock              uint64 // last row version handed out
	frameGen              uint64 // last snapshot's gen
	heldGen               atomic.Uint64
	frameMaps             []frameMap
	hiddenGrids           map[int]bool // win_hide: kept, not drawn, until shown again
	gridWindows           map[int]int
	gridAnchors           map[int]editorGridFrame
	windows               map[string]int
	paneConfig            paneSignature
	paneIdentity          paneSignature
	mousePane             string
	commandGrid           int
	cursorGrid            int
	attrs                 map[int]redrawAttrs // hl_attr_define, by id
	styles                map[int]uv.Style
	base                  uv.Style
	cursorX, cursorY      int
}

// EnableNeovimEditor starts a sandboxed editor; it never loads the user's init.
func (m *Model) EnableNeovimEditor(binary, profile, root string) error {
	return m.enableNeovim(binary, profile, root, nil)
}

// newNeovimEditor returns the host side of an editor with no client yet.
func newNeovimEditor(root string) *neovimEditor {
	p := &neovimEditor{root: root, width: 40, height: 12,
		redrawReady: make(chan struct{}, 1), states: make(chan editorState, 1), failures: make(chan string, 1), replies: make(chan editorReply, 16),
		composerReady: make(chan editorComposerReady, 64), captures: make(chan editorCapture, 256), composerCallbacks: map[int]func(){},
		styles: map[int]uv.Style{}, grids: map[int]*uv.ScreenBuffer{}, gridWindows: map[int]int{}, gridAnchors: map[int]editorGridFrame{}}
	p.preferencesPath = filepath.Join(root, "editor-settings.json")
	format := formatFunc(gql.Format)
	p.formatter.Store(&format)
	p.lsp = gql.NewServer(p.notifyLSP)
	return p
}

// formatFunc formats a document: the text to show and whether it formatted.
type formatFunc func(path, text string) (string, error)

// receiveFormat serves Neovim's veloql_format notification. Formatting runs
// on its own goroutine, never on the RPC reader, and the result goes back in
// order with the host's other calls; a failed format returns the text as it
// was. Neovim drops a result whose job it has cancelled.
func (p *neovimEditor) receiveFormat(id int, path, text string) {
	format, client := *p.formatter.Load(), p.client
	go func() {
		out, err := format(path, text)
		client.Post(ed.FnFormatDone, id, out, err == nil)
	}()
}

// notifyLSP queues a language-service notification for Neovim's client.
func (p *neovimEditor) notifyLSP(key int, method string, params []byte) {
	p.client.Post(ed.FnLSPNotify, key, method, string(params))
}

// receiveLSP serves one message from Neovim's LSP client, a notification so
// Neovim never waits on the host (lsp.lua). Notifications are handled one at
// a time, in order; a request (id above 0) is answered with veloql_lsp_reply,
// queued like any other call.
func (p *neovimEditor) receiveLSP(key, id int, method, params string) {
	serveLSP(p.lsp, p.client, key, id, method, params)
}

// serveLSP has server handle one message and answers a request through
// client's writer.
func serveLSP(server *gql.Server, client editor, key, id int, method, params string) {
	answer, err := server.Handle(key, method, params)
	if id == 0 {
		return
	}
	if err != nil {
		answer = fmt.Sprintf(`{"result":null,"error":{"code":-32603,"message":%q}}`, err.Error())
	}
	client.Post(ed.FnLSPReply, key, id, answer)
}

// neovimArgs start the controlled profile. Neovim turns on each of filetype
// detection, filetype plugins and indent scripts before the profile unless a
// --cmd has set it; VeloQL sets each document's filetype.
func neovimArgs(profile string) []string {
	return []string{"--embed", "--cmd", "filetype off", "--cmd", "filetype plugin indent off", "--cmd", "syntax off", "-u", profile, "-i", "NONE", "-n", "--noplugin"}
}

// neovimRuntimeEnv points Neovim at the trimmed copy of its runtime (review
// N1), kept in the user cache. A Neovim without a runtime beside it keeps its
// own.
func neovimRuntimeEnv(binary string) ([]string, error) {
	src := ed.SourceRuntime(binary)
	if src == "" {
		return nil, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir, err := ed.TrimmedRuntime(src, filepath.Join(cache, "veloql"))
	if err != nil {
		return nil, err
	}
	return []string{"VIMRUNTIME=" + dir}, nil
}

// startNeovimProcess runs the controlled Neovim profile as an embedded child.
func startNeovimProcess(binary, profile, root string, editorEnv []string) (*nvimConn, error) {
	runtimeEnv, err := neovimRuntimeEnv(binary)
	if err != nil {
		return nil, fmt.Errorf("prepare the Neovim runtime: %w", err)
	}
	return startNvimConn(binary, neovimArgs(profile),
		root, append(append(append(os.Environ(), runtimeEnv...), editorEnv...),
			"XDG_CONFIG_HOME="+filepath.Join(root, "xdg/config"),
			"XDG_DATA_HOME="+filepath.Join(root, "xdg/data"),
			"XDG_STATE_HOME="+filepath.Join(root, "xdg/state"),
			"XDG_CACHE_HOME="+filepath.Join(root, "xdg/cache")))
}

func (p *neovimEditor) receiveFailure(message string) {
	select {
	case p.failures <- message:
	default:
	}
}

func (p *neovimEditor) receiveComposerReady(id int) { p.composerReady <- editorComposerReady(id) }

func (m *Model) enableNeovim(binary, profile, root string, editorEnv []string) error {
	if err := m.startNeovim(binary, profile, root, editorEnv); err != nil {
		return err
	}
	return m.waitEditorStarted()
}

// waitEditorStarted waits for the start of the editor's Neovim and, once it
// has started, installs its client in place of the waiting one: nothing else
// reads the client before this returns.
func (m *Model) waitEditorStarted() error {
	p := m.neovimEditor
	client, err := p.client.(*startingEditor).get()
	if err != nil {
		return err
	}
	p.client = client
	return nil
}

// startNeovim attaches the host side of the editor now and starts Neovim on
// another goroutine: the editor's client waits for it (startingEditor), so a
// first frame can be drawn before Neovim is ready.
func (m *Model) startNeovim(binary, profile, root string, editorEnv []string) error {
	p := newNeovimEditor(root)
	starting := newStartingEditor()
	p.client = starting
	if err := m.attachEditorHost(p); err != nil {
		starting.finish(nil, err)
		return err
	}
	vimMode, bindings := m.State.VimMode, m.editorBindingEntries()
	composer := m.composerEnabled
	go func() {
		if editorStartGate != nil {
			editorStartGate()
		}
		client, err := connectNeovim(p, binary, profile, root, editorEnv, composer)
		if err == nil {
			if err = client.Call(ed.FnSetVimMode, nil, vimMode); err == nil {
				err = client.Call(ed.FnApplyNativeBindings, nil, bindings)
			}
			if err != nil {
				client.Close()
				client = nil
			}
		}
		starting.finish(client, err)
	}()
	return nil
}

// connectNeovim starts the controlled Neovim and its session for p.
func connectNeovim(p *neovimEditor, binary, profile, root string, editorEnv []string, composer bool) (editor, error) {
	c, err := startNeovimProcess(binary, profile, root, editorEnv)
	if err != nil {
		return nil, err
	}
	client := newNvimClient(c)
	for _, h := range []struct {
		name string
		fn   interface{}
	}{
		{"redraw", func(events ...redrawEvent) { p.redraw(events) }},
		{"veloql_error", p.receiveFailure},
		{"veloql_composer_ready", p.receiveComposerReady},
		{"veloql_state", p.receiveState},
		{"veloql_format", p.receiveFormat},
		{"veloql_lsp", p.receiveLSP},
		{"veloql_capture", p.receiveCapture},
	} {
		if err := c.RegisterHandler(h.name, h.fn); err != nil {
			client.Close()
			return nil, err
		}
	}
	if err := client.StartSession(composer); err != nil {
		client.Close()
		return nil, err
	}
	client.ReportFailures(p.receiveFailure)
	return client, nil
}

// attachEditor installs p, whose client is ready, as the model's editor.
func (m *Model) attachEditor(p *neovimEditor) error {
	if r, ok := p.client.(interface{ ReportFailures(func(string)) }); ok {
		r.ReportFailures(p.receiveFailure)
	}
	if err := m.attachEditorHost(p); err != nil {
		p.client.Close()
		return err
	}
	if err := p.client.Call(ed.FnSetVimMode, nil, m.State.VimMode); err != nil {
		p.client.Close()
		return err
	}
	return m.applyEditorBindings()
}

// attachEditorHost is the host side of attaching p: the model's editor, the
// current tab's documents and the saved editing preferences. It makes no
// editor call.
func (m *Model) attachEditorHost(p *neovimEditor) error {
	m.neovimEditor = p
	if err := m.ensureEditorFile(); err != nil {
		return err
	}
	data, err := os.ReadFile(p.preferencesPath)
	if err == nil {
		var preferences editorPreferences
		if err = json.Unmarshal(data, &preferences); err != nil {
			return err
		}
		preferences.Bindings.normalizeShared()
		if preferences.PaneNumbers < int(lastPane) {
			preferences.Bindings.renumberPanes()
		}
		preferences.Bindings.dropUnknown()
		for _, vim := range []bool{false, true} {
			if err := validateEditorBindings(vim, preferences.Bindings.forMode(vim)); err != nil {
				return err
			}
		}
		p.bindings = preferences.Bindings
		p.mouse = preferences.Mouse
		if preferences.VimMode != nil {
			m.State.VimMode = *preferences.VimMode
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (m *Model) CloseNeovimEditor() {
	if p := m.neovimEditor; p != nil && !p.closed {
		if err := m.Shutdown(); err != nil {
			m.status = err.Error()
		}
	}
}

// Shutdown is the one exit path: it stops work, saves the session once and
// closes the editor. Closing again afterwards is a no-op.
func (m *Model) Shutdown() error {
	p := m.neovimEditor
	if p != nil && !p.closed {
		m.finishEditorWork()
		// Quitting leaves the current mode: a pending Normal-mode count or
		// prefix must not hold the final save (see settle).
		literal := p.pendingLiteral() != ""
		answered := true
		if settler, ok := p.client.(interface{ Settle(bool) bool }); ok {
			answered = settler.Settle(literal)
		}
		// The requests handed back earlier (a wheel, a tab activation) run
		// once the Escape ends the pending command. The final save queues
		// behind them, so wait for them first: otherwise it is handed back at
		// once and Neovim closes before it runs. Not when
		// Neovim still waits for a key settle cannot end, and not when it did
		// not answer settle's bounded probe (busy or stopped): nothing would
		// run, and the wait was the full request deadline.
		if c, ok := p.client.(interface {
			FinalSaveDeferred(bool) bool
			WaitDeferredRequests() bool
		}); ok && answered && !c.FinalSaveDeferred(literal) {
			c.WaitDeferredRequests()
		}
	}
	err := m.FlushSession()
	if p != nil && !p.closed {
		_ = p.client.Close()
		p.closed = true
		if err == nil {
			m.deleteClosedFiles(p.root)
		}
	}
	return err
}

func (m *Model) FlushSession() error {
	m.stopRequestWork()
	if p := m.neovimEditor; p != nil && !p.closed {
		_ = p.client.Call(ed.FnCancelFormatting, nil)
	}
	return m.checkpointSession(false)
}

// Save shares the durable flush with shutdown, without cancelling live work.
func (m *Model) checkpointSession(forceCurrent bool) error {
	var documentErr error
	if p := m.neovimEditor; p != nil && !p.closed {
		var failure string
		if err := p.client.Call(ed.FnSaveSession, &failure, true, forceCurrent); err != nil {
			documentErr = err
		} else if failure != "" {
			documentErr = fmt.Errorf("save editor session: %s", failure)
		}
	}
	if forceCurrent && m.sessionWriter != nil {
		// Explicit Save also recreates metadata removed externally. It may
		// rewrite an unchanged snapshot; ordinary input never forces a revision.
		m.captureSession(true)
		m.sessionDirty++
	}
	metadataErr := m.flushSessionMetadata()
	if documentErr != nil {
		if metadataErr != nil {
			return fmt.Errorf("%w; save session metadata: %w", documentErr, metadataErr)
		}
		return documentErr
	}
	return metadataErr
}

// receiveState is the veloql_state notification handler. The Query arrives
// as its full text (full) or as the line edits from version base to version.
func (p *neovimEditor) receiveState(path, text, mode string, lsp bool, errors int, queryPath, queryText string, queryLine, queryColumn int, queryChanged bool, queryRevision int, full bool, base, version int, edits []queryEdit) {
	p.queryMu.Lock()
	if p.queryTexts == nil {
		p.queryTexts = map[string]*queryDocument{}
	}
	doc, known := p.queryTexts[queryPath]
	resync := false
	if queryChanged && known && !doc.update(full, queryText, base, version, edits) {
		resync = true
	}
	state := editorState{Path: path, Text: text, Mode: mode, LSP: lsp, Errors: errors, QueryPath: queryPath, QueryLine: queryLine, QueryColumn: queryColumn}
	if known {
		// The parser builds QueryText from the document (parseStates).
		state.queryDoc, state.queryVersion = doc, doc.version
	}
	p.queryMu.Unlock()
	if resync {
		p.republishQuery(queryPath)
	}
	p.offerState(state)
}

func (p *neovimEditor) waitFrame() tea.Cmd {
	if p.pollFrames {
		return nil // the host polls redrawReady itself
	}
	return func() tea.Msg {
		<-p.redrawReady
		return p.snapshotFrame()
	}
}
func (p *neovimEditor) waitState() tea.Cmd {
	return func() tea.Msg {
		select {
		case state := <-p.states:
			return state
		case ready := <-p.composerReady:
			return ready
		case capture := <-p.captures:
			return capture
		}
	}
}

// reply delivers apply to the Update goroutine as an editorReply.
func (p *neovimEditor) reply(apply func(*Model)) {
	go func() { p.replies <- editorReply(apply) }()
}

func (p *neovimEditor) waitReply() tea.Cmd {
	return func() tea.Msg { return <-p.replies }
}

func (p *neovimEditor) waitFailure() tea.Cmd {
	return func() tea.Msg { return editorError(<-p.failures) }
}

func (m *Model) ensureEditorFile() error {
	return m.ensureQueryEditorFile(m.neovimEditor.root, &m.neovimEditor.nextID)
}

func (m *Model) ensureQueryEditorFile(root string, nextID *int) error {
	r := m.request()
	if r.queryPath != "" {
		if m.findRequestByPath(r.queryPath) != r {
			m.registerEditorRequest(r)
		}
		return nil
	}
	(*nextID)++
	tab := &m.current().Tabs[m.current().Active]
	for _, id := range []*string{&m.current().ID, &tab.ID} {
		if *id == "" {
			generated, err := duplicateID()
			if err != nil {
				return err
			}
			*id = generated
		}
		if strings.ContainsAny(*id, "/\\") || *id == "." || *id == ".." {
			return fmt.Errorf("invalid document identity %q", *id)
		}
	}
	r.queryPath = filepath.Join(root, "workspaces", m.current().ID, tab.ID, "query.graphql")
	ready := false
	defer func() {
		if !ready {
			r.queryPath = ""
		}
	}()
	if err := os.MkdirAll(filepath.Dir(r.queryPath), 0700); err != nil {
		return err
	}
	if err := createEditorDocument(r.queryPath, "\n"); err != nil {
		return err
	}
	for name, text := range map[string]string{"variables.json": "{}\n", "headers.json": "{}\n"} {
		if err := createEditorDocument(filepath.Join(filepath.Dir(r.queryPath), name), text); err != nil {
			return err
		}
	}
	if err := ensureRequestHeaderDefaults(filepath.Join(filepath.Dir(r.queryPath), "headers.json"), requestMethods[r.method]); err != nil {
		return err
	}
	snapshot, err := loadResponse(filepath.Dir(r.queryPath))
	if err != nil {
		return err
	}
	r.responseSnapshot = snapshot
	cleanupOrphanResponses(filepath.Dir(r.queryPath))
	if snapshot != nil {
		r.responseAvailable = true
		r.responseStatus = snapshot.Status
		if snapshot.Generation >= r.responseGeneration && r.responseErr == core.InterruptedMessage {
			r.responsePhase = attemptSucceeded
			r.responseErr = ""
		}
		r.responseGeneration = max(r.responseGeneration, snapshot.Generation)
	}
	ready = true
	m.registerEditorRequest(r)
	return nil
}

func createEditorDocument(path, text string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (m *Model) syncNeovimEditor() tea.Cmd { return m.syncEditorPanes() }

func (m *Model) ownsActiveQuery(state editorState) bool {
	return state.Path != "" && state.Path == state.QueryPath && m.findRequestByPath(state.QueryPath) == m.request()
}

// Native wheels use their own coordinates and a stable window identity. They
// never share InputMouse's mutable pointer or a captured selection-drag target.
func (m *Model) scrollEditorViewport(point tea.Mouse) bool {
	p := m.neovimEditor
	if p == nil || m.resizingRequest != actNone || m.resizingSidebar || m.variablesHeaderPress != nil || m.request().dropdown || m.request().methodDropdown {
		return false
	}
	var paneBuffer [maxEditorPanes]editorPane
	for _, pane := range m.appendEditorPanes(paneBuffer[:0]) {
		if point.X < pane.x || point.X >= pane.x+pane.width || point.Y < pane.y || point.Y >= pane.y+pane.height || pane.height < 2 {
			continue
		}
		direction := "down"
		switch point.Button {
		case tea.MouseWheelUp:
			direction = "up"
		case tea.MouseWheelLeft:
			direction = "left"
		case tea.MouseWheelRight:
			direction = "right"
		}
		if win := p.windows[pane.name]; win != 0 {
			p.client.Post(ed.FnScroll, win, direction)
		}
		return true
	}
	return false
}

func (m *Model) updateNeovimEditor(msg tea.Msg) (bool, tea.Cmd) {
	p := m.neovimEditor
	switch v := msg.(type) {
	case editorComposerReady:
		if complete := p.composerCallbacks[int(v)]; complete != nil {
			delete(p.composerCallbacks, int(v))
			delete(p.composerOwners, int(v))
			complete()
		} else if err := p.client.Call(ed.FnComposerCommit, nil, int(v), false); err != nil {
			// A transaction the host never learned of: its apply was handed
			// back unfinished and ran later. Roll it back; the resync does too.
			m.status = err.Error()
		}
		m.trimEditorRequestsIfNeeded()
		return true, p.waitState()
	case editorSettled:
		if c, ok := p.client.(interface{ TakeResync() bool }); ok && c.TakeResync() {
			m.resyncEditor()
		}
		// A close whose release was handed back finishes now that it ran.
		if closes := m.closesAfterSettle; len(closes) > 0 && !editorRequestsPending(p.client) {
			m.closesAfterSettle = nil
			m.resumeCloses(closes)
		}
		return true, p.waitSettled()
	case editorReply:
		v(m)
		return true, p.waitReply()
	case editorError:
		m.status = string(v)
		m.trimEditorRequestsIfNeeded()
		return true, p.waitFailure()
	case editorHTTPResult:
		cmd := m.receiveEditorResponse(v)
		m.trimEditorRequestsIfNeeded()
		return true, cmd
	case editorHTTPCommitted:
		cmd := m.receiveCommittedResponse(v)
		m.trimEditorRequestsIfNeeded()
		return true, cmd
	case editorFrame:
		p.takeEchoFrame(v)
		p.takeFrame(v)
		m.switchFrame(v)
		return true, p.waitFrame()
	case editorCapture:
		return true, tea.Batch(m.receiveEditorCapture(v), p.waitState())
	case editorState:
		m.trimEditorRequestsIfNeeded()
		p.state = v
		p.echo.blocked = false
		if filepath.Base(v.Path) == "headers.json" {
			if err := m.validateEditorHeaderDiagnostics(v.Path); err != nil {
				m.status = err.Error()
			}
		}
		if r := m.findRequestByPath(v.QueryPath); r != nil && v.Syntax != nil && v.Syntax.Text == v.QueryText {
			r.syntax = v.Syntax
		}
		m.receiveEditorOperations(v.QueryPath, v.QueryText)
		if m.composerEnabled {
			if m.findRequestByPath(v.QueryPath) == m.request() {
				m.composerDocument(v.QueryText, v.QueryLine, v.QueryColumn, m.focusedEditorPane() == "query")
			}
		}
		m.queryStateCurrent = m.ownsActiveQuery(v)
		return true, p.waitState()
	}
	if m.dialogOpen() {
		p.mousePane = ""
		return false, nil
	}
	switch msg.(type) {
	case tea.MouseClickMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg, tea.PasteMsg, tea.WindowSizeMsg, tea.BlurMsg:
		// The cursor or the view may move: the next frame decides.
		p.blockEcho()
	}
	switch v := msg.(type) {
	case tea.WindowSizeMsg, tea.BlurMsg:
		p.mousePane = ""
	case tea.KeyPressMsg:
		p.mousePane = ""
		if handled, cmd := m.routeEditorBinding(v); handled {
			p.blockEcho()
			return true, cmd
		}
		if m.focusedEditorPane() == "" {
			return false, nil
		}
		if m.request().closing {
			m.status = "Request is closing"
			return true, nil
		}
		if !m.editorShowsDocument() {
			m.status = "Request editor unavailable"
			return true, nil
		}
		if m.focusedEditorPane() == "response" && p.windows["response"] == 0 {
			m.status = responseUnavailableMessage
			return true, nil
		}
		if m.focusedEditorPane() == "response" && !m.State.VimMode {
			// Default mode has no native keys here, but search must not need Ctrl+F.
			if v.String() == "/" {
				cmd, err := m.executeEditorBinding(editorCommand{ID: "find", Context: "editor"})
				if err != nil {
					m.status = err.Error()
				}
				return true, cmd
			}
			return true, nil
		}
		m.echoKey(v)
		if _, err := p.client.Input(editorKey(v)); err != nil {
			p.blockEcho()
			m.status = err.Error()
		} else {
			p.lastKey = v.String()
			p.rememberKey(p.lastKey)
		}
		return true, nil
	case tea.PasteMsg:
		p.mousePane = ""
		if m.request().closing {
			m.status = "Request is closing"
			return true, nil
		}
		if m.focusedEditorPane() != "" && !m.editorShowsDocument() {
			m.status = "Request editor unavailable"
			return true, nil
		}
		if m.focusedEditorPane() != "" {
			if m.focusedEditorPane() == "response" {
				m.status = "Response is read-only"
				return true, nil
			}
			if m.refuseEditorEdit("Paste") {
				return true, nil
			}
			p.forgetKeys() // a paste ends a pending replace too
			p.client.Post(ed.FnPaste, v.Content, m.focusedEditorDocument())
			return true, nil
		}
	case tea.MouseMsg:
		point := v.Mouse()
		// Host dropdowns overlay native panes and own their pointer input.
		if m.request().dropdown || m.request().methodDropdown {
			p.mousePane = ""
			return false, nil
		}
		if m.resizingRequest != actNone || m.resizingSidebar || m.variablesHeaderPress != nil {
			p.mousePane = ""
			return false, nil
		}
		if _, wheel := v.(tea.MouseWheelMsg); wheel {
			return m.scrollEditorViewport(point), nil
		}
		var pane editorPane
		found := false
		var paneBuffer [maxEditorPanes]editorPane
		for _, candidate := range m.appendEditorPanes(paneBuffer[:0]) {
			if point.X >= candidate.x && point.X < candidate.x+candidate.width && point.Y >= candidate.y && point.Y < candidate.y+candidate.height {
				pane = candidate
				found = true
				break
			}
		}
		// A selection drag belongs to the pane where the press started, even
		// over the sidebar, a divider, or another editor. Keep the release
		// in that pane too so the native editor cannot retain a stuck press.
		if p.mousePane != "" {
			switch v.(type) {
			case tea.MouseMotionMsg, tea.MouseReleaseMsg:
				pane, found = m.editorPane(p.mousePane)
				if !found {
					p.mousePane = ""
				}
			}
		}
		if !found || pane.height < 2 {
			return false, nil
		}
		gridID := 0
		for id, grid := range p.frame.grids {
			if grid.win == p.windows[pane.name] && grid.win != 0 {
				gridID = id
				break
			}
		}
		if gridID == 0 {
			if _, click := v.(tea.MouseClickMsg); click && point.Button == tea.MouseLeft {
				// Host placeholders and a not-yet-painted native grid still own
				// their pane's focus. Selecting native text can wait for a grid.
				return true, m.focusEditorPane(pane.name)
			}
			return true, nil
		}

		button, action := "left", "press"
		switch v.(type) {
		case tea.MouseReleaseMsg:
			action = "release"
			p.mousePane = ""
		case tea.MouseMotionMsg:
			if point.Button == tea.MouseNone {
				return true, nil
			}
			action = "drag"
		case tea.MouseClickMsg:
			p.mousePane = ""
			_ = m.focusEditorPane(pane.name)
			// The final row belongs to the host command/status area. Focusing
			// its padding must not turn into a click on the last buffer line.
			if point.Y == pane.y+pane.height-1 {
				return true, nil
			}
			p.mousePane = pane.name
		}
		if point.Button == tea.MouseRight {
			button = "right"
		} else if point.Button == tea.MouseMiddle {
			button = "middle"
		}
		modifiers := ""
		if point.Mod.Contains(uv.ModShift) {
			modifiers += "S"
		}
		if point.Mod.Contains(uv.ModCtrl) {
			modifiers += "C"
		}
		if point.Mod.Contains(uv.ModAlt) {
			modifiers += "A"
		}
		// Mouse input reaches Neovim outside the key history: it can end a
		// pending replace, so the history no longer describes what is pending.
		p.forgetKeys()
		if err := p.client.InputMouse(button, action, modifiers, gridID, max(0, min(point.Y-pane.y, pane.height-2)), max(0, min(point.X-pane.x, pane.width-1))); err != nil {
			m.status = err.Error()
		}
		return true, nil
	}
	return false, nil
}

func editorKey(v tea.KeyPressMsg) string {
	k := v.Key()
	if k.Text != "" && k.Mod&(uv.ModCtrl|uv.ModAlt|uv.ModSuper) == 0 {
		return strings.ReplaceAll(k.Text, "<", "<LT>")
	}
	names := map[string]string{"enter": "CR", "esc": "Esc", "backspace": "BS", "delete": "Del", "pgup": "PageUp", "pgdown": "PageDown", "space": "Space", "@": "Space"}
	s := strings.Split(v.String(), "+")
	name := s[len(s)-1]
	if n, ok := names[name]; ok {
		name = n
	}
	mods := ""
	if k.Mod.Contains(uv.ModCtrl) {
		mods += "C-"
	}
	if k.Mod.Contains(uv.ModAlt) {
		mods += "A-"
	}
	if k.Mod.Contains(uv.ModShift) {
		mods += "S-"
	}
	if k.Mod.Contains(uv.ModSuper) {
		mods += "D-"
	}
	return "<" + mods + name + ">"
}

func (m *Model) paintNeovimEditor(s *scene) { m.paintEditorPanes(s) }

// redraw buffers events until a flush and applies them together. A decoded
// event that does not match this Neovim's schema is reported, not drawn.
func (p *neovimEditor) redraw(events []redrawEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	start := 0
	for i := range events {
		if err := events[i].err; err != nil {
			p.receiveFailure("Neovim's screen updates do not match the editor VeloQL pins: " + err.Error())
		}
		if events[i].kind != redrawFlush {
			continue
		}
		if len(p.pendingRedraw) == 0 {
			p.applyRedraw(events[start : i+1])
		} else {
			p.pendingRedraw = append(p.pendingRedraw, events[start:i+1]...)
			p.applyRedraw(p.pendingRedraw)
			clear(p.pendingRedraw)
			p.pendingRedraw = p.pendingRedraw[:0]
		}
		start = i + 1
	}
	p.pendingRedraw = append(p.pendingRedraw, events[start:]...)
}

// A snapshot must never observe half of a native UI redraw, even if its
// events arrive in multiple RPC notifications. Caller holds mu.
func (p *neovimEditor) applyRedraw(events []redrawEvent) {
	for ei := range events {
		event := &events[ei]
		if event.err != nil {
			continue
		}
		for ci := range event.calls {
			c := &event.calls[ci]
			id := c.ints[0]
			grid := p.grids[id]
			if grid != nil {
				switch event.kind {
				case redrawGridClear:
					p.touchRows(id, grid.Height(), 0, grid.Height())
				case redrawGridLine:
					p.touchRows(id, grid.Height(), c.ints[1], c.ints[1]+1)
				case redrawGridScroll:
					p.touchRows(id, grid.Height(), c.ints[1], c.ints[2])
				}
			}
			switch event.kind {
			case redrawDefaultColors:
				p.base = uv.Style{Fg: rgbColor(c.ints[0]), Bg: rgbColor(c.ints[1])}
				p.styles[0] = p.base
				// A highlight without a foreground or background uses the
				// default one, including a highlight defined before these.
				for hl, attrs := range p.attrs {
					p.styles[hl] = highlightStyle(p.base, attrs)
				}
			case redrawHighlight:
				if p.attrs == nil {
					p.attrs = map[int]redrawAttrs{}
				}
				p.attrs[id] = c.attrs
				p.styles[id] = highlightStyle(p.base, c.attrs)
			case redrawGridResize:
				width, height := c.ints[1], c.ints[2]
				oldWidth, oldHeight := 0, 0
				if grid == nil {
					resized := uv.NewScreenBuffer(width, height)
					grid = &resized
					p.grids[id] = grid
				} else {
					oldWidth, oldHeight = grid.Width(), grid.Height()
					grid.Resize(width, height)
				}
				for y := 0; y < grid.Height(); y++ {
					for x := 0; x < grid.Width(); x++ {
						if x >= oldWidth || y >= oldHeight {
							grid.SetCell(x, y, &uv.Cell{Content: " ", Width: 1, Style: p.base})
						}
					}
				}
				p.touchRows(id, grid.Height(), 0, grid.Height())
			case redrawGridClear:
				if grid == nil {
					continue
				}
				for y := 0; y < grid.Height(); y++ {
					for x := 0; x < grid.Width(); x++ {
						grid.SetCell(x, y, &uv.Cell{Content: " ", Width: 1, Style: p.base})
					}
				}
			case redrawCursorGoto:
				p.cursorGrid = id
				p.cursorY, p.cursorX = c.ints[1], c.ints[2]
			case redrawGridLine:
				if grid == nil {
					continue
				}
				y, x, hl := c.ints[1], c.ints[2], 0
				for _, cell := range c.cells {
					if cell.hl >= 0 {
						hl = cell.hl
					}
					style, ok := p.styles[hl]
					if !ok {
						style = p.base
					}
					for i := 0; i < cell.repeat; i++ {
						// Neovim sends an empty string for a wide glyph's right
						// cell. UV already created that continuation from the leading
						// cell; writing it again would erase the entire glyph.
						if cell.text != "" {
							grid.SetCell(x, y, &uv.Cell{Content: cell.text, Width: ansi.StringWidth(cell.text), Style: style})
						}
						x++
					}
				}
			case redrawGridScroll:
				if grid == nil {
					continue
				}
				top, bottom, left, right, rows, cols := c.ints[1], c.ints[2], c.ints[3], c.ints[4], c.ints[5], c.ints[6]
				if cols == 0 {
					area := uv.Rect(left, top, right-left, bottom-top)
					empty := uv.Cell{Content: " ", Width: 1, Style: p.base}
					if rows > 0 {
						grid.DeleteLineArea(top, rows, &empty, area)
					} else if rows < 0 {
						grid.InsertLineArea(top, -rows, &empty, area)
					}
					continue
				}
				copyGrid := uv.NewScreenBuffer(grid.Width(), grid.Height())
				for y := top; y < bottom; y++ {
					for x := left; x < right; x++ {
						if cell := grid.CellAt(x, y); cell != nil {
							copyGrid.SetCell(x, y, cell.Clone())
						}
					}
				}
				for y := top; y < bottom; y++ {
					for x := left; x < right; x++ {
						cell := &uv.Cell{Content: " ", Width: 1, Style: p.base}
						if y+rows >= top && y+rows < bottom && x+cols >= left && x+cols < right {
							if old := copyGrid.CellAt(x+cols, y+rows); old != nil {
								cell = old.Clone()
							}
						}
						grid.SetCell(x, y, cell)
					}
				}
			case redrawMsgSetPos:
				p.commandGrid = id
			case redrawWinPos:
				delete(p.hiddenGrids, id)
			case redrawWinExternalPos:
				delete(p.hiddenGrids, id)
				p.gridWindows[id] = c.win
			case redrawWinFloatPos:
				// ints: grid, anchor_grid, zindex, compindex, screen_row, screen_col.
				delete(p.hiddenGrids, id)
				p.gridAnchors[id] = editorGridFrame{corner: c.text, anchor: c.ints[1], row: int(c.floats[0]), col: int(c.floats[1]), z: c.ints[2]}
			case redrawWinHide:
				// Neovim documents that a hidden window can be shown again later and
				// does not resend its contents. Stop drawing it; keep its state.
				if p.hiddenGrids == nil {
					p.hiddenGrids = map[int]bool{}
				}
				p.hiddenGrids[id] = true
			case redrawGridDestroy, redrawWinClose:
				delete(p.hiddenGrids, id)
				delete(p.grids, id)
				delete(p.gridWindows, id)
				delete(p.gridAnchors, id)
				delete(p.gridStores, id)
			}
		}
		if event.kind == redrawFlush {
			markLatency("neovim flush")
			p.flushes.Add(1)
			// Apply every grid delta, but encode only the latest complete frame
			// when the host asks for one. Encoding every intermediate flush
			// makes the notification handler replay stale scrolling for seconds.
			select {
			case p.redrawReady <- struct{}{}:
			default:
			}
		}
	}
}

// takeFrame makes f the frame the host paints. The buffers that only older
// frames use become free for the next snapshot.
func (p *neovimEditor) takeFrame(f editorFrame) {
	p.frame = f
	if f.gen > p.heldGen.Load() {
		p.heldGen.Store(f.gen)
	}
}

// touchRows gives rows [from, to) of a grid that is height rows tall a new
// version, so the next snapshot copies them.
func (p *neovimEditor) touchRows(id, height, from, to int) {
	if p.gridStores == nil {
		p.gridStores = map[int]*gridStore{}
	}
	st := p.gridStores[id]
	if st == nil {
		st = &gridStore{}
		p.gridStores[id] = st
	}
	if len(st.rows) != height {
		st.rows = make([]uint64, height)
		from, to = 0, height
	}
	p.rowClock++
	for y := max(0, from); y < min(to, height); y++ {
		st.rows[y] = p.rowClock
	}
}

// gridCells is grid id's cells for frame gen. An unchanged grid shares its
// current buffer; a changed one copies its changed rows into a buffer no
// frame from held on uses, or into a new one.
func (p *neovimEditor) gridCells(id int, grid *uv.ScreenBuffer, gen, held uint64) *uv.ScreenBuffer {
	width, height := grid.Width(), grid.Height()
	st := p.gridStores[id]
	if st == nil || len(st.rows) != height {
		p.touchRows(id, height, 0, height)
		st = p.gridStores[id]
	}
	fits := func(b *gridBuffer) bool { return b.cells.Width() == width && b.cells.Height() == height }
	if b := st.current; b != nil && fits(b) && slices.Equal(b.versions, st.rows) {
		b.gen = gen
		return &b.cells
	}
	var target *gridBuffer
	if b := st.current; b != nil && b.gen < held {
		target = b // fewest rows to copy
	} else {
		for _, b := range st.buffers {
			if b.gen < held {
				target = b
				break
			}
		}
	}
	if target == nil {
		target = &gridBuffer{}
		st.buffers = append(st.buffers, target)
	}
	if target.cells.RenderBuffer == nil || !fits(target) {
		target.cells = uv.NewScreenBuffer(width, height)
		target.versions = make([]uint64, height)
	}
	for y, version := range st.rows {
		if target.versions[y] != version {
			copy(target.cells.Lines[y], grid.Lines[y])
			target.versions[y] = version
		}
	}
	target.cells.Method = grid.Method
	target.gen = gen
	st.current = target
	return &target.cells
}

// gridsMap is an empty grids map for frame gen, reusing one that only frames
// older than held used.
func (p *neovimEditor) gridsMap(gen, held uint64) map[int]editorGridFrame {
	for i := range p.frameMaps {
		if p.frameMaps[i].gen < held {
			p.frameMaps[i].gen = gen
			clear(p.frameMaps[i].grids)
			return p.frameMaps[i].grids
		}
	}
	grids := make(map[int]editorGridFrame, len(p.grids))
	p.frameMaps = append(p.frameMaps, frameMap{gen: gen, grids: grids})
	return grids
}

// snapshotFrame copies the latest complete redraw for the host. The host
// paints the frame it took last while the next one is built, so a snapshot
// never writes a buffer that frame or a frame still on its way uses.
func (p *neovimEditor) snapshotFrame() editorFrame {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frameGen++
	gen, held := p.frameGen, p.heldGen.Load()
	frame := editorFrame{gen: gen, flush: p.flushes.Load(), commandGrid: p.commandGrid, cursorX: p.cursorX, cursorY: p.cursorY, cursorGrid: p.cursorGrid, grids: p.gridsMap(gen, held)}
	for id, grid := range p.grids {
		if p.hiddenGrids[id] {
			continue
		}
		f := p.gridAnchors[id]
		f.cells = p.gridCells(id, grid, gen, held)
		f.width, f.height = grid.Width(), grid.Height()
		if strings.Contains(f.corner, "S") {
			f.row -= f.height
		}
		if strings.Contains(f.corner, "E") {
			f.col -= f.width
		}
		f.win = p.gridWindows[id]
		frame.grids[id] = f
		if id == 1 {
			frame.width, frame.height = f.width, f.height
		}
	}
	return frame
}
