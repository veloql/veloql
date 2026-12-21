package tui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/veloql/veloql/internal/gql"
)

// make e2e runs the journeys in e2e_journeys_test.go. Each journey drives a
// real tea.Program with raw terminal bytes (so Bubble Tea's own decoder turns
// SGR and X10 sequences into events), on one Neovim shared by every journey,
// and reads the virtual terminal's cells. The Neovim is started once; a
// journey starts from a wiped editor: no buffers, no documents, fresh state.
//
// The terminal is virtual, not emulated: the screen is the cell frame the
// model paints (View), not a parse of the ANSI byte stream. It does not
// establish how any physical terminal draws that frame.

func e2eEnabled(t *testing.T) {
	t.Helper()
	if os.Getenv("VELOQL_E2E") != "1" {
		t.Skip("journeys run under make e2e")
	}
}

// sharedEditor is the one Neovim every journey uses.
type sharedEditor struct {
	once   sync.Once
	err    error
	c      *nvimConn
	root   string
	launch editorLaunch
	cur    atomic.Pointer[neovimEditor]
	// lsp lives as long as the shared Neovim, whose language clients outlive
	// each journey's host.
	lsp *gql.Server
}

var e2eShared sharedEditor

// TestMain stops the shared Neovim after the last test. Nothing else here.
func TestMain(m *testing.M) {
	code := m.Run()
	releaseHeldEditors()
	stopSharedNeovims()
	e2eShared.stop()
	os.Exit(code)
}

// discard stops the shared Neovim; the next journey starts a new one.
func (s *sharedEditor) discard() {
	s.stop()
	s.c, s.root = nil, ""
	s.once = sync.Once{}
	s.err = nil
}

func (s *sharedEditor) stop() {
	if s.c != nil {
		s.c.Close()
	}
	if s.root != "" {
		os.RemoveAll(s.root)
	}
}

// sharedClient hands the host the shared Neovim but keeps Shutdown from
// closing it.
type sharedClient struct{ nvimClient }

func (s sharedClient) Close() error { s.CloseQueue(); return nil }

func (s *sharedEditor) start() error {
	repo, err := filepath.Abs("../..")
	if err != nil {
		return err
	}
	if os.Getenv("VELOQL_EDITOR_RUNTIME") == "" { // a cold-start check points this at a fresh copy
		os.Setenv("VELOQL_EDITOR_RUNTIME", filepath.Join(repo, ".cache/neovim"))
	}
	root, err := os.MkdirTemp("", "veloql-e2e-")
	if err != nil {
		return err
	}
	s.root = root
	schema, err := os.ReadFile(filepath.Join(repo, "internal/tui/testdata/schema/completion.graphql"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "schema.graphql"), schema, 0o600); err != nil {
		return err
	}
	if s.launch, err = prepareEditorRuntime(root, false); err != nil {
		return err
	}
	if s.c, err = startNeovimProcess(s.launch.binary, s.launch.profile, s.launch.root, s.launch.env); err != nil {
		return err
	}
	// The journeys check what the files hold, not what the disk has flushed:
	// libuv's fsync is F_FULLFSYNC on macOS (about 20 ms each, a dozen per
	// journey). The profile still opens, syncs and closes every checkpoint path
	// and checks each result; only the physical flush is skipped.
	if err = s.c.ExecLua(`vim.uv.fs_fsync = function() return true end`, nil); err != nil {
		return err
	}
	route := func(name string, f interface{}) {
		if err == nil {
			err = s.c.RegisterHandler(name, f)
		}
	}
	route("redraw", func(events ...redrawEvent) {
		if p := s.cur.Load(); p != nil {
			p.redraw(events)
		}
	})
	route("veloql_error", func(message string) {
		if p := s.cur.Load(); p != nil {
			p.receiveFailure(message)
		}
	})
	route("veloql_format", func(id int, path, text string) {
		if p := s.cur.Load(); p != nil {
			p.receiveFormat(id, path, text)
		}
	})
	s.lsp = gql.NewServer(func(key int, method string, params []byte) {
		if p := s.cur.Load(); p != nil {
			p.notifyLSP(key, method, params)
		}
	})
	route("veloql_lsp", func(key, id int, method, params string) {
		if p := s.cur.Load(); p != nil {
			serveLSP(s.lsp, p.client, key, id, method, params)
		}
	})
	route("veloql_capture", func(kind, key string) {
		if p := s.cur.Load(); p != nil {
			p.receiveCapture(kind, key)
		}
	})
	route("veloql_composer_ready", func(id int) {
		if p := s.cur.Load(); p != nil {
			p.receiveComposerReady(id)
		}
	})
	route("veloql_state", func(path, text, mode string, lsp bool, errors int, queryPath, queryText string, queryLine, queryColumn int, queryChanged bool, queryRevision int, full bool, base, version int, edits []queryEdit) {
		if p := s.cur.Load(); p != nil {
			p.receiveState(path, text, mode, lsp, errors, queryPath, queryText, queryLine, queryColumn, queryChanged, queryRevision, full, base, version, edits)
		}
	})
	return err
}

// journeyHost is one journey's model running in a real tea.Program.
type journeyHost struct {
	t      *testing.T
	m      *Model
	prog   *Program
	in     *io.PipeWriter
	done   chan struct{}
	root   string // the shared editor root
	state  string // session file
	width  int
	height int
	// runErr and shutdownErr are what the program and the shutdown path
	// returned, for the clean-exit check.
	runErr, shutdownErr error
}

// e2eProgram wraps the model so the test can read it on the program goroutine.
type e2eProgram struct{ m *Model }

type e2eInspect struct {
	fn   func(*Model)
	done chan struct{}
}

func (w *e2eProgram) Init() tea.Cmd { return w.m.Init() }
func (w *e2eProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if inspect, ok := msg.(e2eInspect); ok {
		inspect.fn(w.m)
		close(inspect.done)
		return w, nil
	}
	_, cmd := w.m.Update(msg)
	return w, cmd
}
func (w *e2eProgram) View() tea.View           { return w.m.View() }
func (w *e2eProgram) editorInputPending() bool { return w.m.editorInputPending() }

// startJourney launches the app on a wiped shared editor. Pass the state the
// session file should hold; the zero State means a first launch.
func startJourney(t *testing.T, initial *State, width, height int) *journeyHost {
	t.Helper()
	e2eEnabled(t)
	s := &e2eShared
	s.once.Do(func() { s.err = s.start() })
	if s.err != nil {
		t.Fatalf("shared Neovim did not start: %v", s.err)
	}
	h := &journeyHost{t: t, root: s.root, state: filepath.Join(t.TempDir(), "session.json"), width: width, height: height}
	if initial != nil {
		if err := Save(h.state, *initial); err != nil {
			t.Fatal(err)
		}
	}
	h.launch()
	return h
}

// launch starts the app as cmd/veloql does, on a wiped editor.
func (h *journeyHost) launch() {
	t, s := h.t, &e2eShared
	t.Helper()
	// A restart keeps the files on disk, but nothing in the editor.
	if err := s.c.ExecLua(`for _,b in ipairs(vim.api.nvim_list_bufs()) do pcall(vim.api.nvim_buf_delete,b,{force=true}) end`, nil); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(s.root, "editor-settings.json"))
	state, err := Load(h.state)
	if err != nil {
		t.Fatal(err)
	}
	m := New(state)
	m.composerEnabled = true
	m.Update(tea.WindowSizeMsg{Width: h.width, Height: h.height})
	p := newNeovimEditor(s.root)
	p.client = sharedClient{newNvimClient(s.c)}
	s.cur.Store(p)
	if err := s.c.ExecLua("local channel,composer=...;vim.g.veloql_channel=channel;_G.veloql_composer_enabled=composer", nil, s.c.ChannelID(), true); err != nil {
		t.Fatal(err)
	}
	s.c.DetachUI()
	if err := s.c.AttachUI(40, 12, map[string]interface{}{"rgb": true, "ext_linegrid": true, "ext_multigrid": true}); err != nil {
		t.Fatal(err)
	}
	if err := m.attachEditor(p); err != nil {
		t.Fatal(err)
	}
	if err := m.EnableSessionPersistence(h.state); err != nil {
		t.Fatal(err)
	}
	h.m = m
	reader, writer := io.Pipe()
	h.in = writer
	h.prog = NewProgram(&e2eProgram{m}, tea.WithInput(reader), tea.WithOutput(io.Discard), tea.WithWindowSize(h.width, h.height))
	h.done = make(chan struct{})
	go func() {
		defer close(h.done)
		_, h.runErr = h.prog.Run()
		// cmd/veloql ends the same way: one shutdown path.
		h.shutdownErr = m.Shutdown()
	}()
	t.Cleanup(h.stop)
}

// stop ends the program if it is still running. A failed journey may leave the
// shared editor in any state, so the next journey gets a fresh Neovim.
func (h *journeyHost) stop() {
	if h.t.Failed() {
		defer e2eShared.discard()
	}
	h.prog.Quit()
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		h.prog.Kill()
		<-h.done
	}
	h.in.Close()
}

// paneLevel leaves text level with F6, the Anywhere pane step. In Vim mode
// Neovim keeps panes 5 to 7 at text level, so it steps until one is not.
func (h *journeyHost) paneLevel() {
	h.t.Helper()
	for i := 0; i < 4; i++ {
		var text bool
		h.with(func(m *Model) { text = m.textLevel() })
		if !text {
			return
		}
		var pane paneID
		h.with(func(m *Model) { pane = m.currentPane() })
		h.send(f6)
		h.waitModel("F6 to step from pane "+fmt.Sprint(pane), func(m *Model) bool { return m.currentPane() != pane })
	}
	h.with(func(m *Model) {
		if m.textLevel() {
			h.t.Fatal("F6 never reached pane level\n" + h.dump())
		}
	})
}

// pane jumps to pane n with its number key, from pane level.
func (h *journeyHost) pane(n paneID) {
	h.t.Helper()
	h.paneLevel()
	h.send(fmt.Sprint(int(n)))
	h.waitModel("pane "+fmt.Sprint(int(n)), func(m *Model) bool { return m.currentPane() == n })
}

// quitKeys quits with q at pane level.
func (h *journeyHost) quitKeys() {
	h.t.Helper()
	h.paneLevel()
	h.send("q")
}

// restart quits the app cleanly, then launches it again from the saved session.
func (h *journeyHost) restart() {
	h.t.Helper()
	h.quitKeys()
	select {
	case <-h.done:
	case <-time.After(10 * time.Second):
		h.t.Fatal("app did not exit on Ctrl+Q\n" + h.dump())
	}
	h.in.Close()
	h.launch()
}

// send writes raw bytes to the terminal input.
func (h *journeyHost) send(b string) {
	h.t.Helper()
	if _, err := h.in.Write([]byte(b)); err != nil {
		h.t.Fatalf("terminal input closed: %v", err)
	}
}

// with runs fn on the program goroutine, where the model may be read.
func (h *journeyHost) with(fn func(*Model)) bool {
	done := make(chan struct{})
	go h.prog.Send(e2eInspect{fn: fn, done: done})
	select {
	case <-done:
		return true
	case <-h.done:
		return false
	case <-time.After(5 * time.Second):
		h.t.Fatal("the app stopped answering")
		return false
	}
}

// screen is the virtual terminal's cells.
type screen struct {
	buf           *uv.ScreenBuffer
	width, height int
}

func (h *journeyHost) screen() *screen {
	var s *screen
	h.with(func(m *Model) {
		buf := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(m.View().Content).Draw(&buf, buf.Bounds())
		s = &screen{buf: &buf, width: m.width, height: m.height}
	})
	return s
}

// row reads one row of cells, trailing blanks dropped.
func (s *screen) row(y int) string {
	var b strings.Builder
	for x := 0; x < s.width; x++ {
		if c := s.buf.CellAt(x, y); c != nil {
			b.WriteString(c.Content)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// find returns the cell position where the run of cells spelling text starts,
// searching left to right, top to bottom.
func (s *screen) find(text string) (x, y int, ok bool) {
	runes := []rune(text)
	for y := 0; y < s.height; y++ {
		for x := 0; x+len(runes) <= s.width; x++ {
			match := true
			for i, r := range runes {
				c := s.buf.CellAt(x+i, y)
				if c == nil || c.Content != string(r) {
					match = false
					break
				}
			}
			if match {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

// findIn is find limited to the cells x0 <= x < x1, y0 <= y < y1.
func (s *screen) findIn(text string, x0, y0, x1, y1 int) (x, y int, ok bool) {
	runes := []rune(text)
	for y := y0; y < y1 && y < s.height; y++ {
		for x := x0; x+len(runes) <= x1 && x+len(runes) <= s.width; x++ {
			match := true
			for i, r := range runes {
				c := s.buf.CellAt(x+i, y)
				if c == nil || c.Content != string(r) {
					match = false
					break
				}
			}
			if match {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

func (s *screen) has(text string) bool { _, _, ok := s.find(text); return ok }

func (s *screen) dump() string {
	var b strings.Builder
	for y := 0; y < s.height; y++ {
		fmt.Fprintf(&b, "%2d|%s\n", y, s.row(y))
	}
	return b.String()
}

func (h *journeyHost) dump() string {
	if s := h.screen(); s != nil {
		return s.dump()
	}
	return "(app has exited)"
}

// waitScreen polls the screen until the condition holds.
func (h *journeyHost) waitScreen(what string, cond func(*screen) bool) *screen {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		s := h.screen()
		if s != nil && cond(s) {
			return s
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s\n%s", what, h.dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitModel polls model state, read on the program goroutine.
func (h *journeyHost) waitModel(what string, cond func(*Model) bool) {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		ok := false
		h.with(func(m *Model) { ok = cond(m) })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s\n%s", what, h.dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// raw runs Lua on the raw connection from the test goroutine (rawEditorLua):
// test reads and test setup never go through the host's request guard, and
// never hold the program goroutine.
func (h *journeyHost) raw(code string, out interface{}, args ...interface{}) error {
	return rawEditorLua(e2eShared.c, code, out, args...)
}

func (h *journeyHost) mustRaw(code string, out interface{}, args ...interface{}) {
	h.t.Helper()
	if err := h.raw(code, out, args...); err != nil {
		h.t.Fatal(err)
	}
}

// waitMode polls cond with Neovim's mode, read with nvim_get_mode on the raw
// connection (a fast call: it answers even while a command is pending).
func (h *journeyHost) waitMode(what string, cond func(mode string) bool) {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		if mode, err := e2eShared.c.Mode(); err == nil && cond(mode.Mode) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s\n%s", what, h.dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// window is a pane's native window, read on the program goroutine.
func (h *journeyHost) window(pane string) (win int) {
	h.with(func(m *Model) { win = m.neovimEditor.windows[pane] })
	return win
}

// queryPath is the selected request's Query path, read on the program goroutine.
func (h *journeyHost) queryPath() (path string) {
	h.with(func(m *Model) { path = m.request().queryPath })
	return path
}

// documents reads the selected request's Query, Variables and Headers buffers
// on the raw connection.
func (h *journeyHost) documents() (map[string]string, error) {
	path := h.queryPath()
	var documents map[string]string
	err := h.raw(`return _G.veloql_request_documents(...)`, &documents, path,
		requestDocumentPath(path, "variables.json"), requestDocumentPath(path, "headers.json"))
	return documents, err
}

// waitDocuments polls the selected request's documents on the raw connection.
func (h *journeyHost) waitDocuments(what string, cond func(map[string]string) bool) {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		if r, err := h.documents(); err == nil && cond(r) {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s\n%s", what, h.dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// queryClientLua finds the veloql-graphql client attached to the Query buffer:
// `local c = queryClient(window)` for the Query window passed as the argument.
const queryClientLua = `
	local function queryClient(window)
		if type(window) ~= 'number' or window == 0 or not vim.api.nvim_win_is_valid(window) then return nil end
		local buffer = vim.api.nvim_win_get_buf(window)
		for _, c in ipairs(vim.lsp.get_clients({ name = 'veloql-graphql', bufnr = buffer })) do return c end
		return nil
	end
`

// waitLanguageService waits until the language client attached to the Query
// buffer has finished initializing. A cold machine (nothing of node, the adapter
// or the schema in the file cache) can take far longer than any fixed run of
// completion attempts, and an attempt before initialization can only fail;
// waiting for the real readiness signal makes the later bounded wait mean "the
// service answers", not "the machine is warm". Another buffer's client does not
// count. The limit is generous and fails loudly with a dump.
func (h *journeyHost) waitLanguageService() time.Duration {
	h.t.Helper()
	started := time.Now()
	for deadline := started.Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		ready := false
		h.raw(queryClientLua+`local c = queryClient(...) return c ~= nil and c.initialized == true`, &ready, h.window("query"))
		if ready {
			return time.Since(started)
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("the language service did not finish initializing in 60 s\n%s", h.dump())
		}
	}
}

// holdCompletions installs, once, a hook on the Query client's transport that
// hands a completion reply to a queue while _G.veloql_test_hold is true, and
// turns the hold on. The hook is idempotent (a client already hooked is left
// alone) and the cleanup undoes everything: the hold is off, replies still held
// are delivered and the client's original request function is back, so a
// journey that fails with a reply held cannot hold the completions of the
// journeys after it on the shared Neovim.
func (h *journeyHost) holdCompletions() {
	h.t.Helper()
	var hooked bool
	h.mustRaw(queryClientLua+`
			local c = queryClient(...)
			if c == nil then return false end
			_G.veloql_test_hold, _G.veloql_test_held = true, _G.veloql_test_held or {}
			if c.rpc._veloql_test_request == nil then
				local request = c.rpc.request
				c.rpc._veloql_test_request = request
				c.rpc.request = function(method, params, callback, notify_reply_callback)
					if _G.veloql_test_hold and method == 'textDocument/completion' then
						local deliver, acknowledge = callback, notify_reply_callback
						callback = function(...)
							local args = { n = select('#', ...), ... }
							table.insert(_G.veloql_test_held, function() deliver(unpack(args, 1, args.n)) end)
						end
						notify_reply_callback = function(...)
							local args = { n = select('#', ...), ... }
							table.insert(_G.veloql_test_held, function() acknowledge(unpack(args, 1, args.n)) end)
						end
					end
					return request(method, params, callback, notify_reply_callback)
				end
			end
			return true`, &hooked, h.window("query"))
	if !hooked {
		h.t.Fatal("no language client attached to Query to hold the completion reply")
	}
	h.t.Cleanup(h.releaseCompletions)
}

// releaseCompletions turns the hold off, delivers what was held and restores the
// original request function of every veloql-graphql client.
func (h *journeyHost) releaseCompletions() {
	// The raw connection, not the program: the cleanup must work after a failure
	// that stopped the program too.
	if e2eShared.c == nil {
		return
	}
	e2eShared.c.ExecLua(`
			_G.veloql_test_hold = false
			local held = _G.veloql_test_held or {}
			_G.veloql_test_held = {}
			for _, c in ipairs(vim.lsp.get_clients({ name = 'veloql-graphql' })) do
				if c.rpc._veloql_test_request ~= nil then
					c.rpc.request, c.rpc._veloql_test_request = c.rpc._veloql_test_request, nil
				end
			end
			for _, deliver in ipairs(held) do pcall(deliver) end`, nil)
}

// waitText waits until text is drawn on screen and returns where.
func (h *journeyHost) waitText(text string) (x, y int) {
	h.t.Helper()
	s := h.waitScreen("text "+text, func(s *screen) bool { return s.has(text) })
	x, y, _ = s.find(text)
	return x, y
}

func (h *journeyHost) waitNoText(text string) {
	h.t.Helper()
	h.waitScreen("text "+text+" to disappear", func(s *screen) bool { return !s.has(text) })
}

// Terminal byte sequences, as xterm sends them without Kitty reporting.
const (
	esc       = "\x1b"
	enter     = "\r"
	tab       = "\t"
	ctrlJ     = "\n"
	ctrlQ     = "\x11"
	ctrlP     = "\x10"
	ctrlSlash = "\x1f" // Ctrl+/ as a basic terminal sends it
	ctrlHome  = "\x1b[1;5H"
	ctrlB     = "\x02"
	ctrlN     = "\x0e"
	ctrlT     = "\x14"
	ctrlA     = "\x01"
	ctrlE     = "\x05"
	ctrlC     = "\x03"
	ctrlF     = "\x06"
	ctrlZ     = "\x1a"
	ctrlW     = "\x17"
	up        = "\x1b[A"
	down      = "\x1b[B"
	right     = "\x1b[C"
	left      = "\x1b[D"
	pgUp      = "\x1b[5~"
	pgDown    = "\x1b[6~"
	f1        = "\x1bOP"
	f2        = "\x1bOQ"
	f4        = "\x1bOS"
	f5        = "\x1b[15~"
	f6        = "\x1b[17~"
	f7        = "\x1b[18~"
	f10       = "\x1b[21~"
	f12       = "\x1b[24~"
)

// sgr and x10 build mouse reports for 0-based cell coordinates.
func sgr(button, x, y int, press bool) string {
	final := 'm'
	if press {
		final = 'M'
	}
	return fmt.Sprintf("\x1b[<%d;%d;%d%c", button, x+1, y+1, final)
}

// x10 is the legacy report: raw bytes, one each for button, column and row.
func x10(button, x, y int) string {
	return "\x1b[M" + string([]byte{byte(32 + button), byte(32 + x + 1), byte(32 + y + 1)})
}

const (
	wheelUp   = 64
	wheelDown = 65
	left0     = 0
)

// click presses and releases the left button with SGR reporting.
func (h *journeyHost) click(x, y int) {
	h.send(sgr(left0, x, y, true) + sgr(left0, x, y, false))
}

// typeText sends printable text as the terminal would.
func (h *journeyHost) typeText(text string) { h.send(text) }

// e2eServer is a local GraphQL endpoint that records what it receives. The
// path picks the behavior: /ok answers data, /errors answers GraphQL errors
// with status 200, /fail answers HTTP 500 with a body, /slow waits for the
// client to give up, and /schema answers introspection.
type e2eServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []e2eRequest
	arrived  chan struct{}
	canceled chan struct{} // closed-over signal: a /slow request lost its client
}

type e2eRequest struct {
	Path      string
	Header    http.Header
	Body      string
	Operation string
	Query     string
	Variables string
}

func newE2EServer(t *testing.T) *e2eServer {
	t.Helper()
	rich, err := os.ReadFile("../../schema/testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	s := &e2eServer{arrived: make(chan struct{}, 64), canceled: make(chan struct{}, 8)}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var parsed struct {
			Query         string          `json:"query"`
			Variables     json.RawMessage `json:"variables"`
			OperationName string          `json:"operationName"`
		}
		_ = json.Unmarshal(body, &parsed)
		s.mu.Lock()
		s.requests = append(s.requests, e2eRequest{Path: r.URL.Path, Header: r.Header.Clone(), Body: string(body), Operation: parsed.OperationName, Query: parsed.Query, Variables: string(parsed.Variables)})
		s.mu.Unlock()
		select {
		case s.arrived <- struct{}{}:
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/schema":
			if parsed.OperationName == "VeloqlCapabilities" {
				w.Write([]byte(`{"data":{"type":{"fields":[]},"input":{"fields":[]},"field":{"fields":[]},"directive":{"fields":[]},"schema":{"fields":[]}}}`))
				return
			}
			w.Write(rich)
		case "/errors":
			w.Write([]byte(`{"errors":[{"message":"first failure"},{"message":"second failure"}],"data":null}`))
		case "/fail":
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"detail":"database exploded: connection refused after 3 retries"}`))
		case "/slow":
			select {
			case <-r.Context().Done():
				s.canceled <- struct{}{}
			case <-time.After(20 * time.Second):
			}
		case "/lines":
			var rows []string
			for i := 1; i <= 300; i++ {
				rows = append(rows, fmt.Sprintf("%q", fmt.Sprintf("item-%03d", i)))
			}
			fmt.Fprintf(w, `{"data":{"items":[%s]}}`, strings.Join(rows, ","))
		case "/big":
			// Just under the 16 MiB response limit, as short rows so that the
			// pretty-printed response has many lines.
			io.WriteString(w, `{"data":{"rows":[`)
			row := `"0123456789abcdef0123456789abcdef0123456789abcdef01234567",`
			for written := 0; written < 16<<20-256<<10; written += len(row) {
				io.WriteString(w, row)
			}
			io.WriteString(w, `"end"]}}`)
		default:
			w.Write([]byte(`{"data":{"country":{"name":"India"}}}`))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// received returns a copy of the requests the server has seen.
func (s *e2eServer) received() []e2eRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]e2eRequest(nil), s.requests...)
}

// waitRequest waits for the n-th request to arrive.
func (s *e2eServer) waitRequest(t *testing.T, n int) e2eRequest {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if r := s.received(); len(r) >= n {
			return r[n-1]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server saw %d requests, want %d", len(s.received()), n)
	return e2eRequest{}
}

// paste sends text as one bracketed paste, which the editor inserts verbatim:
// no auto-closing brackets or quotes.
func (h *journeyHost) paste(text string) {
	h.send("\x1b[200~" + text + "\x1b[201~")
}

// endpoint types the request URL from the keyboard.
func (h *journeyHost) endpoint(url string) {
	h.t.Helper()
	h.pane(paneRequest) // the URL takes typing as soon as the bar has focus
	var urlX int
	h.waitModel("the request bar", func(m *Model) bool { urlX = m.sidebarWidth() + 10; return m.currentPane() == paneRequest })
	h.click(urlX, tabBarHeight+1) // another stop of the bar, such as the environment chip, may have focus
	h.waitModel("URL focus", func(m *Model) bool { return m.contentFocus == actRequestUrl && m.request().url.Focused() })
	h.send(ctrlE + "\x15" + url) // end, then Ctrl+U clears; Ctrl+K is the palette
	h.send(enter)
	h.waitModel("URL applied", func(m *Model) bool { return m.request().url.Value() == url })
}

// replaceAll selects everything in the focused editor and pastes text over it.
func (h *journeyHost) replaceAll(text string) {
	h.send(ctrlA)
	h.paste(text)
}

// waitExit presses Ctrl+Q and checks the app ends cleanly: the program and the
// shutdown path both return no error.
func (h *journeyHost) waitExit() {
	h.t.Helper()
	h.quitKeys()
	select {
	case <-h.done:
	case <-time.After(10 * time.Second):
		h.t.Fatal("app did not exit on Ctrl+Q\n" + h.dump())
	}
	if h.runErr != nil || h.shutdownErr != nil {
		h.t.Errorf("unclean exit: program %v, shutdown %v", h.runErr, h.shutdownErr)
	}
}

// assertModalBorder checks the dialog's border strokes in the drawn cells: the
// four corners and every edge cell, which native content must never erase.
func (h *journeyHost) assertModalBorder() {
	h.t.Helper()
	var x, y, w, ht int
	h.with(func(m *Model) { x, y, w, ht = m.environmentEditorGeometry() })
	s := h.screen()
	cell := func(cx, cy int) string {
		if c := s.buf.CellAt(cx, cy); c != nil {
			return c.Content
		}
		return ""
	}
	for _, corner := range []struct {
		x, y int
		want string
	}{{x, y, "╭"}, {x + w - 1, y, "╮"}, {x, y + ht - 1, "╰"}, {x + w - 1, y + ht - 1, "╯"}} {
		if got := cell(corner.x, corner.y); got != corner.want {
			h.t.Errorf("modal corner at %d,%d is %q, want %q", corner.x, corner.y, got, corner.want)
		}
	}
	for row := y + 1; row < y+ht-1; row++ {
		if cell(x, row) != "│" || cell(x+w-1, row) != "│" {
			h.t.Errorf("modal side stroke missing on row %d", row)
		}
	}
	for col := x + 1; col < x+w-1; col++ {
		if cell(col, y) != "─" || cell(col, y+ht-1) != "─" {
			h.t.Errorf("modal top or bottom stroke missing in column %d", col)
		}
	}
}

// urlValue is the current request's URL text.
func (h *journeyHost) urlValue() (value string) {
	h.with(func(m *Model) { value = m.request().url.Value() })
	return value
}
