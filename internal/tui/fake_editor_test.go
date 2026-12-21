package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	ed "github.com/veloql/veloql/internal/editor"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// fakeEditor implements editor with no Neovim process. It records every call
// the host makes and answers the Lua entry points the host depends on from
// plain Go state. It also plays the part of Neovim's UI side: configuring panes
// emits the same redraw events a real multigrid UI would, so frames, hit
// targets and cell assertions run through the production decoder.
type fakeEditor struct {
	mu       sync.Mutex
	holding  bool // keys.lua's capture hold: input bounces back
	p        *neovimEditor
	host     *Model // delivers the frames this editor makes ready
	calls    []fakeCall
	keys     []string
	mouse    []fakeMouse
	pastes   []string
	scrolls  []fakeScroll
	closed   bool
	configs  []map[string]interface{}
	focus    string
	top      map[string]int      // first visible row per pane name
	left     map[string]int      // first visible column per pane name
	text     map[string][]string // rows a pane shows instead of the numbered rows
	docs     map[string]string
	handlers map[string]func(args []interface{}) (interface{}, error)
	failNext error
	vim      bool   // last veloql_set_vim_mode argument
	root     [2]int // last nvim_ui_try_resize size, the shared root grid
	// async defers every redraw until release; pending holds them in order.
	async   bool
	quiet   bool // record calls only: the host runs in a Program, so the fake must not write frames from its loop
	pending []func()
}

type fakeCall struct {
	Name string
	Args []interface{}
}
type fakeMouse struct {
	Button, Action, Modifier string
	Grid, Row, Col           int
}
type fakeScroll struct {
	Pane, Direction string
	Window          int
}

func (f *fakeEditor) record(name string, args []interface{}) {
	f.calls = append(f.calls, fakeCall{Name: name, Args: args})
}

// lastCall returns the most recent call to a Lua entry point, or false.
func (f *fakeEditor) callsTo(name string) []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeCall
	for _, c := range f.calls {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// storeResult copies a handler's value into the caller's result pointer the
// way msgpack decoding would, by round-tripping through JSON.
func storeResult(result interface{}, v interface{}) error {
	if result == nil || v == nil {
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, result)
}

func (f *fakeEditor) Call(fn ed.Fn, result interface{}, args ...interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.execLocked(fn, result, args)
}

func (f *fakeEditor) execLocked(fn ed.Fn, result interface{}, args []interface{}) error {
	name := string(fn)
	f.record(name, args)
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return err
	}
	if h, ok := f.handlers[name]; ok {
		v, err := h(args)
		if err != nil {
			return err
		}
		return storeResult(result, v)
	}
	switch name {
	case "veloql_configure_panes":
		windows := f.configurePanes(args)
		return storeResult(result, windows)
	case "veloql_resize_panes":
		f.resizePanes(args)
	case "veloql_scroll":
		f.scroll(args)
	case "veloql_set_vim_mode":
		f.vim, _ = args[0].(bool)
	case "veloql_release_capture":
		f.holding = false
		if f.p != nil {
			f.p.receiveCapture("end", "")
		}
	case "veloql_paste":
		f.pastes = append(f.pastes, args[0].(string))
	case "veloql_request_documents", "veloql_send_documents": // the fake has no formatter to wait for
		return storeResult(result, f.requestDocuments(args))
	}
	return nil
}

// ExecLuaOrLater: the fake answers at once, so nothing is handed back.
func (f *fakeEditor) CallOrLater(fn ed.Fn, result interface{}, later func(error), args ...interface{}) error {
	return f.Call(fn, result, args...)
}

// Post runs the call at once, as the writer would when nothing is pending; a
// failure or a returned refusal goes where production sends it.
func (f *fakeEditor) Post(fn ed.Fn, args ...interface{}) {
	f.mu.Lock()
	var answer interface{}
	err := f.execLocked(fn, &answer, args)
	p := f.p
	f.mu.Unlock()
	if s, ok := answer.(string); ok && s != "" && err == nil {
		err = errors.New(s)
	}
	if err != nil && p != nil {
		p.receiveFailure(err.Error())
	}
}

func (f *fakeEditor) Input(keys string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return 0, err
	}
	// While a hold is on, keys.lua's on_key bounces every key back, one at a
	// time, instead of typing it.
	if f.holding && f.p != nil {
		for _, key := range splitNotation(keys) {
			f.p.receiveCapture("key", key)
		}
		return len(keys), nil
	}
	f.keys = append(f.keys, keys)
	// Default-mode Esc with nothing to dismiss closes the environment
	// editor; in any other pane it does nothing (keys.lua).
	if keys == "<Esc>" && !f.vim && f.p != nil && f.focus == "environments" {
		f.holding = true
		f.p.receiveCapture("leave", "")
	}
	return len(keys), nil
}

// startHold is the Space or Ctrl+W mapping in keys.lua: it notifies kind and
// holds every key after it.
func (f *fakeEditor) startHold(kind string) {
	f.mu.Lock()
	f.holding = true
	p := f.p
	f.mu.Unlock()
	p.receiveCapture(kind, "")
}

// splitNotation splits Neovim input into its keys: "<...>" or one rune.
func splitNotation(keys string) []string {
	var out []string
	for keys != "" {
		if keys[0] == '<' {
			if end := strings.IndexByte(keys, '>'); end > 1 {
				out = append(out, keys[:end+1])
				keys = keys[end+1:]
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(keys)
		out = append(out, keys[:size])
		keys = keys[size:]
	}
	return out
}

// pumpCaptures delivers the capture notifications the fake has queued, as
// the program would, until none is left.
func pumpCaptures(m *Model) {
	for {
		select {
		case c := <-m.neovimEditor.captures:
			m.update(c)
		default:
			return
		}
	}
}

func (f *fakeEditor) InputMouse(button, action, modifier string, grid, row, col int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mouse = append(f.mouse, fakeMouse{button, action, modifier, grid, row, col})
	return nil
}

func (f *fakeEditor) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

type fakeBatch struct {
	f     *fakeEditor
	steps []func() error
}

func (f *fakeEditor) NewBatch() editorBatch { return &fakeBatch{f: f} }
func (b *fakeBatch) Call(fn ed.Fn, result interface{}, args ...interface{}) {
	b.steps = append(b.steps, func() error { return b.f.Call(fn, result, args...) })
}
func (b *fakeBatch) TryResizeUI(width, height int) {
	b.steps = append(b.steps, func() error { b.f.resizeUI(width, height); return nil })
}
func (b *fakeBatch) Execute() error {
	for _, step := range b.steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

const fakeFirstWindow = 1000

// configurePanes mirrors veloql_configure_panes: one external window per pane.
func (f *fakeEditor) configurePanes(args []interface{}) map[string]int {
	f.configs, _ = args[0].([]map[string]interface{})
	f.focus, _ = args[1].(string)
	windows := map[string]int{}
	for i, c := range f.configs {
		windows[c["name"].(string)] = fakeFirstWindow + i
	}
	f.render()
	return windows
}

func (f *fakeEditor) resizePanes(args []interface{}) {
	f.configs, _ = args[0].([]map[string]interface{})
	f.render()
}

// render sends the redraw a real Neovim would: grid sizes, window identity and
// text rows. Rows read "row 0001"... offset by the pane's scroll position.
func (f *fakeEditor) render() {
	if f.quiet {
		return
	}
	if f.async {
		// The redraw reaches the host later, as it does from a real Neovim.
		// It paints whatever the panes are configured as when it is released.
		f.pending = append(f.pending, f.renderNow)
		return
	}
	f.renderNow()
}

// resizeUI is nvim_ui_try_resize: the redraw follows the new size.
func (f *fakeEditor) resizeUI(width, height int) {
	f.root = [2]int{width, height}
	f.render()
}

// holdRedraws makes the fake deliver redraws only when releaseRedraws runs.
func (f *fakeEditor) holdRedraws() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.async = true
}

// releaseRedraws delivers every deferred redraw, oldest first.
func (f *fakeEditor) releaseRedraws() {
	f.mu.Lock()
	defer f.mu.Unlock()
	pending := f.pending
	f.pending = nil
	for _, deliver := range pending {
		deliver()
	}
	f.mu.Unlock()
	f.deliver()
	f.mu.Lock()
}

func (f *fakeEditor) renderNow() {
	if f.p == nil {
		return
	}
	events := [][]interface{}{{"default_colors_set", []interface{}{int64(0xd0d0d0), int64(0x111214), int64(0)}}}
	for i, c := range f.configs {
		grid, w, h := i+2, c["width"].(int), c["height"].(int)
		name := c["name"].(string)
		events = append(events,
			[]interface{}{"grid_resize", []interface{}{grid, w, h}},
			[]interface{}{"win_external_pos", []interface{}{grid, fakeFirstWindow + i}})
		for y := 0; y < h; y++ {
			var cells []interface{}
			if rows, ok := f.text[name]; ok {
				cells = fakeCells("")
				if y < len(rows) {
					cells = fakeCells(rows[y])
				}
			} else {
				cells = fakeCells(fmt.Sprintf("row %04d", f.top[name]+y+1))
			}
			events = append(events, []interface{}{"grid_line", []interface{}{grid, y, 0, cells}})
		}
	}
	events = append(events, []interface{}{"msg_set_pos", []interface{}{1}}, []interface{}{"flush"})
	// The frame reaches the host as it does in production: redrawReady is
	// ready, and the host's next Update (or pollEditorFrames) takes it.
	f.p.redrawGeneric(events)
}

func (f *fakeEditor) scroll(args []interface{}) {
	win, _ := args[0].(int)
	direction, _ := args[1].(string)
	name := ""
	for i, c := range f.configs {
		if fakeFirstWindow+i == win {
			name = c["name"].(string)
		}
	}
	f.scrolls = append(f.scrolls, fakeScroll{Pane: name, Direction: direction, Window: win})
	if f.top == nil {
		f.top = map[string]int{}
	}
	if f.left == nil {
		f.left = map[string]int{}
	}
	switch direction {
	case "down":
		f.top[name]++
	case "up":
		f.top[name] = max(0, f.top[name]-1)
	case "right":
		f.left[name]++
	case "left":
		f.left[name] = max(0, f.left[name]-1)
	}
	f.render()
}

// requestDocuments reads the documents the way the Lua buffers would: edits
// held in docs win over the files on disk.
func (f *fakeEditor) requestDocuments(args []interface{}) map[string]string {
	read := func(i int, fallback string) string {
		if i >= len(args) {
			return fallback
		}
		path, _ := args[i].(string)
		if text, ok := f.docs[path]; ok {
			return text
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fallback
		}
		return string(data)
	}
	return map[string]string{"query": read(0, ""), "variables": read(1, ""), "headers": read(2, "{}")}
}

// edit replaces a document as typing in the editor would.
func (f *fakeEditor) edit(path, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.docs == nil {
		f.docs = map[string]string{}
	}
	f.docs[path] = text
}

// fakeEditorModel returns a Model attached to a fakeEditor with three
// rendered panes, like editorUsabilityFixture but with no process.
func fakeEditorModel(t testing.TB) (*Model, *fakeEditor) {
	t.Helper()
	root := t.TempDir()
	f := &fakeEditor{top: map[string]int{}, left: map[string]int{}}
	m := New(State{Workspaces: []Workspace{{Name: "Editor audit", Tabs: []Tab{{Name: "One"}, {Name: "Two"}}}}})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	p := newNeovimEditor(root) // the production launch path's constructor
	p.client = f
	p.pollFrames = true
	f.p = p
	f.host = m
	if err := m.attachEditor(p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.CloseNeovimEditor) // waits for activation work before the temp directory goes
	m.syncEditorPanes()
	m.request().responseAvailable = true
	if !m.prepareDisplayedResponse() {
		t.Fatal("fixture response was not ready", m.status)
	}
	f.mu.Lock()
	f.render()
	f.mu.Unlock()
	m.pollEditorFrames()
	return m, f
}

// setVimMode switches the editing mode the way the product does: through the
// "vim" editor command, which calls veloql_set_vim_mode, re-applies bindings
// and saves the preference. It never writes State.VimMode directly.
func setVimMode(t testing.TB, m *Model, vim bool) {
	t.Helper()
	if m.State.VimMode == vim {
		return
	}
	if _, err := m.executeEditorBinding(editorCommand{ID: "vim"}); err != nil {
		t.Fatal(err)
	}
	if m.State.VimMode != vim {
		t.Fatalf("vim mode is %v after the toggle, want %v", m.State.VimMode, vim)
	}
}

// fakeCells encodes one row of text as grid_line cells the way Neovim does: a
// double-width glyph is followed by an empty cell.
func fakeCells(text string) []interface{} {
	var cells []interface{}
	for _, r := range text {
		cells = append(cells, []interface{}{string(r), 0})
		if ansi.StringWidth(string(r)) == 2 {
			cells = append(cells, []interface{}{"", 0})
		}
	}
	return cells
}

// setText makes a pane show the given rows (blank below them) and redraws.
func (f *fakeEditor) setText(name string, rows ...string) {
	f.mu.Lock()
	if f.text == nil {
		f.text = map[string][]string{}
	}
	f.text[name] = rows
	f.render()
	f.mu.Unlock()
	f.deliver()
}

// deliver hands the host the frames the editor has made ready, as the Program
// would when waitFrame returns.
func (f *fakeEditor) deliver() {
	if f.host != nil {
		f.host.pollEditorFrames()
	}
}

// view reports a pane's first visible row and column, as the host last asked
// the editor to scroll it.
func (f *fakeEditor) view(name string) (top, left int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.top[name], f.left[name]
}

// hostFixture is the editor fixture for tests that exercise the host only. In
// the fast tier (-short) it runs on the fake, in make check; otherwise it
// starts the real Neovim, as editorUsabilityFixture does. A test that reads or
// writes Neovim state must keep using editorUsabilityFixture.
// fixtureParallel records the tests that already called t.Parallel.
var fixtureParallel sync.Map

func hostFixture(t *testing.T) *Model {
	t.Helper()
	if testing.Short() {
		// The fake shares nothing between tests, so these run in parallel. A
		// test that loops over fixtures calls t.Parallel only once.
		if _, again := fixtureParallel.LoadOrStore(t, true); !again {
			t.Parallel()
		}
		m, _ := fakeEditorModel(t)
		return m
	}
	return editorUsabilityFixture(t)
}

// skipTimedUnderShort moves a wall-time assertion out of make check: the fast
// tier runs its tests in parallel on a shared machine, which is no place for a
// limit measured in seconds. make e2e runs these serially (E2E_TIMED in the
// Makefile), still on the fake.
func skipTimedUnderShort(t testing.TB) {
	t.Helper()
	if testing.Short() {
		t.Skip("timed run on the fake: make e2e runs it serially")
	}
}
