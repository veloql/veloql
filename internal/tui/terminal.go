package tui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// Program runs a model on Bubble Tea's event loop and input reader with Bubble
// Tea's renderer turned off (tea.WithoutRenderer). Frames are cells drawn to an
// Ultraviolet TerminalScreen (terminalScreen) after Update, never an ANSI
// string that is encoded and parsed back.
//
// A Program from NewProgram is headless: it paints the same frames and
// presents them nowhere, for tests and drivers that feed input through a pipe.
// NewTerminalProgram owns a terminal: raw mode, the alternate screen, the
// mouse, focus and paste modes, the keyboard protocol and the cursor, and puts
// all of it back on exit, on a panic and around a suspend.
type Program struct {
	*tea.Program
	frames   *frameModel
	terminal *terminalScreen
}

// NewProgram keeps launcher, demo and integration programs on one event loop
// and frame policy. It is headless; see NewTerminalProgram.
func NewProgram(model tea.Model, options ...tea.ProgramOption) *Program {
	return newProgram(model, nil, options...)
}

// NewTerminalProgram runs model on the terminal behind in and out.
func NewTerminalProgram(model tea.Model, in, out *os.File) (*Program, error) {
	if !term.IsTerminal(in.Fd()) || !term.IsTerminal(out.Fd()) {
		return nil, errors.New("veloql needs a terminal on standard input and output")
	}
	t := newTerminalScreen(in, out, os.Environ())
	width, height, err := term.GetSize(out.Fd())
	if err != nil {
		return nil, fmt.Errorf("terminal size: %w", err)
	}
	if width <= 0 || height <= 0 {
		width, height = 80, 24
	}
	t.width, t.height = width, height
	profile := terminalColorProfile(colorprofile.Detect(out, os.Environ()), os.Environ())
	t.screen.SetColorProfile(profile)
	return newProgram(model, t, tea.WithInput(in), tea.WithOutput(out), tea.WithWindowSize(width, height), tea.WithColorProfile(profile)), nil
}

func newProgram(model tea.Model, t *terminalScreen, options ...tea.ProgramOption) *Program {
	frames := &frameModel{model: model, terminal: t}
	// Bubble Tea handles QuitMsg before Update. Preserve the arrival order of
	// queued input when a caller requests programmatic exit during async work.
	filter := tea.WithFilter(func(current tea.Model, msg tea.Msg) tea.Msg {
		if f, ok := current.(*frameModel); ok {
			current = f.model
		}
		switch msg.(type) {
		case tea.QuitMsg:
			if pending, ok := current.(interface{ editorInputPending() bool }); ok && pending.editorInputPending() {
				return editorQuitRequested{}
			}
		case tea.SuspendMsg:
			// Bubble Tea stops the process right after this filter. Without its
			// renderer it does not know the terminal's modes: hand the terminal
			// back first. ResumeMsg takes it again.
			if t != nil {
				t.release()
			}
		case tea.RawMsg:
			// Bubble Tea would queue raw output for its frame ticker. Write it
			// now, in order with the frames (the optional pointer shape and the
			// hover query).
			if t != nil {
				t.write(fmt.Sprint(msg.(tea.RawMsg).Msg))
				return nil
			}
		}
		return msg
	})
	// Without a renderer, the patched Bubble Tea (third_party/bubbletea) runs
	// no frame ticker: terminalScreen writes the terminal after Update.
	all := append([]tea.ProgramOption{tea.WithoutRenderer(), filter}, options...)
	return &Program{Program: tea.NewProgram(frames, all...), frames: frames, terminal: t}
}

// Run starts the terminal, runs the program and always restores the terminal.
func (p *Program) Run() (tea.Model, error) {
	if t := p.terminal; t != nil {
		if err := t.start(); err != nil {
			return p.frames.model, err
		}
		stop := t.watchSize(p.Program)
		defer stop()
		defer t.close()
	}
	_, err := p.Program.Run()
	return p.frames.model, err
}

// frameModel is the model Bubble Tea runs. It forwards every message to the
// application model, each exactly once and in order, and presents the frame
// when the terminal input already read has been applied: a burst of keys or
// wheel events is painted once, after its last event. The patched Bubble
// Tea (third_party/bubbletea) marks where each read ends with
// InputBatchEndMsg and runs no frame ticker, so an idle program is not woken.
type frameModel struct {
	model    tea.Model
	terminal *terminalScreen
	// reading is set by an input event and cleared by the InputBatchEndMsg
	// that follows the events of the same read. batches records that the
	// program has an input reader, which announces itself with a batch end
	// before any input: a program fed only through Send (tests) has none and
	// paints after every message.
	reading, batches bool
	// input is set by terminal input and cleared by the paint: a paint after
	// input first writes the regions the input changed (regionPatches).
	input bool
}

// terminalInput reports whether msg was decoded from the terminal, so an
// InputBatchEndMsg follows it. A message only a terminal reply can carry is
// left out: painting once too often is harmless, waiting for a batch end that
// never comes is not.
func terminalInput(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.KeyReleaseMsg, tea.MouseClickMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg, tea.MouseMotionMsg,
		tea.PasteMsg, tea.PasteStartMsg, tea.PasteEndMsg, tea.FocusMsg, tea.BlurMsg:
		return true
	}
	return false
}

// restore gives the terminal back before a panic leaves the event loop, so
// Bubble Tea prints the panic on the main screen in cooked mode.
func (f *frameModel) restore() {
	if r := recover(); r != nil {
		if f.terminal != nil {
			f.terminal.close()
		}
		panic(r)
	}
}

func (f *frameModel) Init() tea.Cmd {
	defer f.restore()
	return f.model.Init()
}

func (f *frameModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer f.restore()
	if _, ok := msg.(tea.InputBatchEndMsg); ok {
		f.reading, f.batches = false, true
		return f, nil
	}
	if terminalInput(msg) {
		f.input = true
		if f.batches {
			f.reading = true
		}
	}
	if t := f.terminal; t != nil {
		switch msg := msg.(type) {
		case tea.ColorProfileMsg:
			t.setColorProfile(msg.Profile)
		case tea.ModeReportMsg:
			t.modeReport(msg)
		case tea.WindowSizeMsg:
			t.resize(msg.Width, msg.Height)
		case tea.ResumeMsg:
			t.resume()
		}
	}
	if latencyLog != nil {
		switch msg.(type) {
		case tea.KeyPressMsg, tea.MouseWheelMsg, tea.MouseClickMsg, tea.PasteMsg:
			markLatency(fmt.Sprintf("input %T", msg))
		default:
			markLatency(fmt.Sprintf("msg %T", msg))
		}
	}
	model, cmd := f.model.Update(msg)
	f.model = model
	if latencyLog != nil && terminalInput(msg) {
		markLatency("updated")
	}
	// A key or click writes the regions it changed now, not when the read
	// ends: messages queued ahead of the read's end would delay it. Wheel and
	// motion bursts keep painting once per read.
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseClickMsg:
		if t := f.terminal; t != nil {
			if p, ok := model.(interface{ regionPatches() []regionPatch }); ok {
				t.patchRegions(p.regionPatches())
			}
		}
	}
	if _, key := msg.(tea.KeyPressMsg); key && f.terminal != nil {
		if echo, ok := model.(interface {
			echoPatch() (x, y int, before, after []uv.Cell, cursor *tea.Cursor, ok bool)
		}); ok {
			f.terminal.patch(echo.echoPatch())
		}
	}
	return f, cmd
}

// View is called by Bubble Tea after every Update. It returns an empty view:
// with the renderer off, Bubble Tea only discards it. Within an input batch it
// paints nothing; the batch's end paints. A headless program paints the same
// frames and presents them nowhere.
func (f *frameModel) View() tea.View {
	defer f.restore()
	if f.reading {
		return tea.View{}
	}
	if t := f.terminal; t != nil {
		if f.input {
			if p, ok := f.model.(interface{ regionPatches() []regionPatch }); ok {
				t.patchRegions(p.regionPatches())
			}
		}
		f.input = false
		if h, ok := f.model.(interface{ presentHeld() bool }); ok && h.presentHeld() && t.mayHold() {
			markLatency("held")
			return tea.View{}
		}
		t.present(f.model)
	} else {
		f.model.View()
	}
	return tea.View{}
}

// terminalScreen owns the terminal while a Program runs.
type terminalScreen struct {
	in, out       *os.File
	env           uv.Environ
	screen        *uv.TerminalScreen
	width, height int
	cooked        *term.State
	once          sync.Once
	mu            sync.Mutex // close may run on another goroutine than present
	started       bool
	released      bool
	closed        bool

	// What the terminal was last told, so present writes only changes.
	shown       bool
	mouse       tea.MouseMode
	focus       bool
	cursor      *tea.Cursor
	cursorStyle int
	raw         bool // raw output was written: the pointer shape may be set
	// synchronized: the terminal reported synchronized output. Only then does
	// a request switch hold the screen (switchHold): Terminal.app, which has
	// none, showed the one held frame later than the frames it replaced.
	synchronized bool
	grapheme     bool
}

func newTerminalScreen(in, out *os.File, env []string) *terminalScreen {
	t := &terminalScreen{in: in, out: out, env: uv.Environ(env)}
	// Before raw mode: the screen reads the cooked settings to decide whether
	// hard tabs and backspace may optimize cursor movement, as Bubble Tea did.
	var w io.Writer = out
	if latencyLog != nil {
		w = latencyWriter{out}
	}
	t.screen = uv.NewTerminalScreen(w, env)
	return t
}

// start enters raw mode and the alternate screen and turns on the input modes
// Bubble Tea's renderer turned on: bracketed paste, modifyOtherKeys and the
// Kitty keyboard protocol (disambiguation only). Mouse and focus reporting
// follow the model's view.
func (t *terminalScreen) start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	state, err := term.MakeRaw(t.in.Fd())
	if err != nil {
		return fmt.Errorf("terminal raw mode: %w", err)
	}
	t.cooked = state
	t.started = true
	t.enter()
	if shouldQuerySynchronizedOutput(t.env) {
		// Bubble Tea's renderer asked for these; an absent reply changes nothing.
		t.screen.WriteString(ansi.RequestModeSynchronizedOutput + ansi.RequestModeUnicodeCore)
	}
	return t.screen.Flush()
}

func (t *terminalScreen) enter() {
	t.screen.EnterAltScreen()
	t.screen.WriteString(ansi.SetModeBracketedPaste + ansi.SetModifyOtherKeys2 + ansi.PushKittyKeyboard(1) + ansi.RequestKittyKeyboard)
	if t.grapheme {
		t.screen.WriteString(ansi.SetModeUnicodeCore)
	}
	// Every mode is written again by the next present, and every cell.
	t.shown, t.mouse, t.focus, t.cursor, t.cursorStyle = false, tea.MouseModeNone, false, nil, 0
	t.screen.Resize(t.width, t.height)
}

// write sends raw output at once.
func (t *terminalScreen) write(seq string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.started || t.released || t.closed {
		return
	}
	t.screen.WriteString(seq)
	t.screen.Flush()
	t.raw = true
}

// leave writes what Bubble Tea's renderer wrote on close, in its order: the
// keyboard protocol popped, the cursor at the bottom of the alternate screen,
// then the main screen, the cursor shown and every mode turned off.
func (t *terminalScreen) leave() {
	var b strings.Builder
	b.WriteString(ansi.ResetModifyOtherKeys + ansi.PopKittyKeyboard(1))
	b.WriteString(ansi.CursorPosition(1, max(1, t.height)))
	b.WriteString(ansi.ResetModeAltScreenSaveCursor)
	if t.cursor == nil {
		b.WriteString(ansi.SetModeTextCursorEnable)
	}
	b.WriteString(ansi.ResetModeBracketedPaste)
	if t.focus {
		b.WriteString(ansi.ResetModeFocusEvent)
	}
	if t.mouse != tea.MouseModeNone {
		b.WriteString(ansi.ResetModeMouseButtonEvent + ansi.ResetModeMouseAnyEvent + ansi.ResetModeMouseExtSgr)
	}
	if t.cursorStyle != 0 && t.cursorStyle != 1 {
		b.WriteString(ansi.SetCursorStyle(0))
	}
	if t.raw {
		// Reset the optional pointer shape on every exit, a panic included.
		b.WriteString(ansi.SetPointerShape(""))
	}
	if t.grapheme {
		b.WriteString(ansi.ResetModeUnicodeCore)
	}
	io.WriteString(t.out, b.String())
}

// release hands the terminal back for a suspend.
func (t *terminalScreen) release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.started || t.closed || t.released {
		return
	}
	t.screen.Flush()
	t.leave()
	term.Restore(t.in.Fd(), t.cooked)
	t.released = true
}

// resume takes the terminal again after a suspend and repaints all of it.
func (t *terminalScreen) resume() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.released || t.closed {
		return
	}
	if state, err := term.MakeRaw(t.in.Fd()); err == nil {
		t.cooked = state
	}
	t.released = false
	t.enter()
	t.screen.Flush()
}

// close restores the terminal. It runs once, on exit or on a panic.
func (t *terminalScreen) close() {
	t.once.Do(func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if !t.started || t.released {
			t.closed = true
			return
		}
		t.screen.Flush()
		t.leave()
		term.Restore(t.in.Fd(), t.cooked)
		t.closed = true
	})
}

func (t *terminalScreen) setColorProfile(p colorprofile.Profile) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.screen.SetColorProfile(p)
}

// modeReport takes the replies to the start query, as Bubble Tea's renderer
// did: synchronized output when the terminal has it, grapheme widths when the
// terminal measures that way.
func (t *terminalScreen) modeReport(msg tea.ModeReportMsg) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch msg.Mode {
	case ansi.ModeSynchronizedOutput:
		if msg.Value == ansi.ModeReset {
			t.screen.SetSynchronizedUpdates(true)
			t.synchronized = true
		}
	case ansi.ModeUnicodeCore:
		if msg.Value == ansi.ModeReset || msg.Value == ansi.ModeSet || msg.Value == ansi.ModePermanentlySet {
			if !t.grapheme {
				t.screen.WriteString(ansi.SetModeUnicodeCore)
				t.screen.SetWidthMethod(ansi.GraphemeWidth)
				t.grapheme = true
			}
		}
	}
}

func (t *terminalScreen) resize(width, height int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if width == t.width && height == t.height && t.shown {
		return
	}
	t.width, t.height = width, height
	t.screen.Resize(width, height)
}

// watchSize reports terminal resizes to the program. Bubble Tea's own
// listener needs its renderer's terminal handle, which a Program without a
// renderer does not set.
func (t *terminalScreen) watchSize(p *tea.Program) func() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGWINCH)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-signals:
				if width, height, err := term.GetSize(t.out.Fd()); err == nil && width > 0 && height > 0 {
					p.Send(tea.WindowSizeMsg{Width: width, Height: height})
				}
			}
		}
	}()
	return func() { signal.Stop(signals); close(done) }
}

// copyFrame sets every screen cell once, to the frame's cell or blank: the
// result of clearing the screen and drawing the frame over it, in one pass.
// The screen compares each cell and marks only changed lines for Render.
func copyFrame(screen uv.Screen, frame uv.Drawable) {
	bounds := screen.Bounds()
	source, ok := frame.(interface{ CellAt(x, y int) *uv.Cell })
	if !ok {
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				screen.SetCell(x, y, nil)
			}
		}
		frame.Draw(screen, bounds)
		return
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; {
			c := source.CellAt(x-bounds.Min.X, y-bounds.Min.Y)
			if c == nil || c.IsZero() {
				screen.SetCell(x, y, nil)
				x++
				continue
			}
			screen.SetCell(x, y, c)
			x += max(1, c.Width)
		}
	}
}

// presentFrame is the model's painted cells and view, or its view's text for
// a model that does not paint cells.
func presentFrame(model tea.Model) (tea.View, uv.Drawable) {
	if painter, ok := model.(interface {
		presentFrame() (tea.View, *lipgloss.Canvas)
	}); ok {
		return painter.presentFrame()
	}
	v := model.View()
	return v, uv.NewStyledString(v.Content)
}

// patch writes one row's change at once, ahead of the next full paint: a
// typed character's echo (editorEcho). It writes nothing unless the screen
// still shows before there, so it never draws over anything the frame put
// on top, such as a dialog; the full paint that follows shows the same cells.
func (t *terminalScreen) patch(x, y int, before, after []uv.Cell, cursor *tea.Cursor, ok bool) {
	if !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.started || t.released || t.closed || !t.shown {
		return
	}
	for i := range before {
		if c := t.screen.CellAt(x+i, y); c == nil || !c.Equal(&before[i]) {
			return
		}
	}
	for i := range after {
		t.screen.SetCell(x+i, y, &after[i])
	}
	t.screen.Render()
	t.applyCursor(cursor)
	t.screen.Flush()
	markLatency("echo")
}

// patchRegions writes regions ahead of the frame (regionPatches) and puts
// the cursor back where the last frame left it.
func (t *terminalScreen) patchRegions(patches []regionPatch) {
	if len(patches) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.started || t.released || t.closed || !t.shown {
		return
	}
	markLatency("patch painted")
	for _, p := range patches {
		r, w := p.rect, p.rect.Dx()
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; {
				cell := p.cells[(y-r.Min.Y)*w+x-r.Min.X]
				t.screen.SetCell(x, y, &cell)
				x += max(1, cell.Width)
			}
		}
	}
	t.screen.Render()
	if t.cursor != nil {
		t.screen.SetCursorPosition(t.cursor.X, t.cursor.Y)
	}
	t.screen.Flush()
	markLatency("region patch")
}

// mayHold reports that a frame is on the terminal and the terminal has
// synchronized output, so a held frame can replace it in one update.
func (t *terminalScreen) mayHold() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shown && t.synchronized
}

// present draws the model's frame and the terminal state its view asks for.
func (t *terminalScreen) present(model tea.Model) {
	markLatency("paint begin")
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.started || t.released || t.closed {
		return
	}
	v, cells := presentFrame(model)
	markLatency("paint composed")
	t.applyModes(v)
	copyFrame(t.screen, cells)
	t.screen.Render()
	t.applyCursor(v.Cursor)
	t.screen.Flush()
	t.shown = true
	markLatency("present")
}

// applyModes writes the mouse and focus modes when the view changes them, with
// the sequences Bubble Tea's renderer used: cell motion is button-event
// tracking (1002), all motion is any-event tracking (1003), both with SGR
// coordinates (1006). A terminal without SGR reports X10, which the reader
// decodes the same way.
func (t *terminalScreen) applyModes(v tea.View) {
	if !t.shown || v.MouseMode != t.mouse {
		switch v.MouseMode {
		case tea.MouseModeNone:
			if t.mouse != tea.MouseModeNone {
				t.screen.WriteString(ansi.ResetModeMouseButtonEvent + ansi.ResetModeMouseAnyEvent + ansi.ResetModeMouseExtSgr)
			}
		case tea.MouseModeCellMotion:
			if t.mouse == tea.MouseModeAllMotion {
				t.screen.WriteString(ansi.ResetModeMouseAnyEvent)
			}
			t.screen.WriteString(ansi.SetModeMouseButtonEvent + ansi.SetModeMouseExtSgr)
		case tea.MouseModeAllMotion:
			if t.mouse == tea.MouseModeCellMotion {
				t.screen.WriteString(ansi.ResetModeMouseButtonEvent)
			}
			t.screen.WriteString(ansi.SetModeMouseAnyEvent + ansi.SetModeMouseExtSgr)
		}
		t.mouse = v.MouseMode
	}
	if !t.shown || v.ReportFocus != t.focus {
		if v.ReportFocus {
			t.screen.WriteString(ansi.SetModeFocusEvent)
		} else if t.focus {
			t.screen.WriteString(ansi.ResetModeFocusEvent)
		}
		t.focus = v.ReportFocus
	}
}

// applyCursor shows the cursor where the view puts it, in its shape, or hides
// it. The shape is written as Bubble Tea wrote it (DECSCUSR, 1 for a blinking
// block), only when it changes.
func (t *terminalScreen) applyCursor(c *tea.Cursor) {
	style := 0
	if c != nil {
		style = int(c.Shape)*2 + 1
		if !c.Blink {
			style++
		}
	}
	if style != t.cursorStyle {
		t.screen.WriteString(ansi.SetCursorStyle(style))
		t.cursorStyle = style
	}
	if c == nil {
		if t.cursor != nil || !t.shown {
			t.screen.HideCursor()
		}
		t.cursor = nil
		return
	}
	t.screen.SetCursorPosition(c.X, c.Y)
	if t.cursor == nil {
		t.screen.ShowCursor()
	}
	copied := *c
	t.cursor = &copied
}

// shouldQuerySynchronizedOutput is Bubble Tea's rule for sending the
// synchronized-output and Unicode-core queries: not over SSH, and not to
// Apple's Terminal, which does not answer.
func shouldQuerySynchronizedOutput(environ uv.Environ) bool {
	termType := environ.Getenv("TERM")
	termProg, okTermProg := environ.LookupEnv("TERM_PROGRAM")
	_, okSSHTTY := environ.LookupEnv("SSH_TTY")
	_, okWTSession := environ.LookupEnv("WT_SESSION")
	return (!okTermProg && !okSSHTTY) ||
		okWTSession ||
		(okTermProg && !strings.Contains(termProg, "Apple") && !okSSHTTY) ||
		strings.Contains(termType, "ghostty") ||
		strings.Contains(termType, "wezterm") ||
		strings.Contains(termType, "alacritty") ||
		strings.Contains(termType, "kitty") ||
		strings.Contains(termType, "rio")
}

// terminalColorProfile is the detected profile, capped for terminals that
// misread what they are told they support (TestTerminalAppGetsThe256ColorRamp).
func terminalColorProfile(detected colorprofile.Profile, env []string) colorprofile.Profile {
	// Terminal.app before macOS 26 reads a 24-bit color as separate SGR
	// codes, and an inherited COLORTERM=truecolor claims it anyway. Its
	// version that first draws 24-bit color is not settled, and a wrong
	// guess paints green and magenta bars, so every version gets the ramp.
	if uv.Environ(env).Getenv("TERM_PROGRAM") == "Apple_Terminal" && detected > colorprofile.ANSI256 {
		return colorprofile.ANSI256
	}
	return detected
}
