//go:build darwin || linux

package tui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/veloql/veloql/internal/ptytest"
)

// ptyProbe is the model the helper process runs on a pseudo-terminal. It logs
// every input message it gets, one line each, to the file in VELOQL_PTY_LOG.
type ptyProbe struct {
	log           io.Writer
	width, height int
	mouseOff      bool
	inputs        int
}

func (p *ptyProbe) Init() tea.Cmd { return nil }

func (p *ptyProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	line := ""
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
		line = fmt.Sprintf("size %d %d", msg.Width, msg.Height)
	case tea.KeyPressMsg:
		p.inputs++
		line = "key " + msg.String()
		switch msg.String() {
		case "m":
			p.mouseOff = !p.mouseOff
		case "p":
			panic("probe panic")
		case "z":
			fmt.Fprintln(p.log, line)
			return p, tea.Suspend
		case "q":
			fmt.Fprintln(p.log, line)
			return p, tea.Quit
		}
	case tea.MouseClickMsg:
		p.inputs++
		m := msg.Mouse()
		line = fmt.Sprintf("click %d %d %d", m.Button, m.X, m.Y)
	case tea.MouseWheelMsg:
		p.inputs++
		m := msg.Mouse()
		line = fmt.Sprintf("wheel %d %d %d", m.Button, m.X, m.Y)
	case tea.FocusMsg:
		line = "focus"
	case tea.BlurMsg:
		line = "blur"
	case tea.PasteMsg:
		p.inputs++
		line = "paste " + msg.Content
	case tea.ResumeMsg:
		line = "resume"
	}
	if line != "" {
		fmt.Fprintln(p.log, line)
	}
	return p, nil
}

func (p *ptyProbe) View() tea.View {
	fmt.Fprintln(p.log, "paint")
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("#d0d0d0")).Background(lipgloss.Color("#101010"))
	mouse := "mouse on"
	if p.mouseOff {
		mouse = "mouse off"
	}
	rows := []string{style.Render(fmt.Sprintf("probe %dx%d", p.width, p.height)), style.Render(mouse), style.Render(fmt.Sprintf("inputs %d", p.inputs))}
	v := tea.NewView(strings.Join(rows, "\n"))
	v.AltScreen = true
	if !p.mouseOff {
		v.MouseMode = tea.MouseModeCellMotion
	}
	v.ReportFocus = true
	c := tea.NewCursor(5, 2)
	c.Shape, c.Blink = tea.CursorBar, false
	v.Cursor = c
	return v
}

// TestTerminalProgramPTYHelper is the helper process: it runs only when the
// parent test starts it on a pseudo-terminal.
func TestTerminalProgramPTYHelper(t *testing.T) {
	path := os.Getenv("VELOQL_PTY_LOG")
	if path == "" {
		t.Skip("helper process for TestTerminalProgramOnAPseudoTerminal")
	}
	log, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	program, err := NewTerminalProgram(&ptyProbe{log: log}, os.Stdin, os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := program.Run(); err != nil {
		t.Fatal(err)
	}
}

// ptyRun is the helper process on a pseudo-terminal.
type ptyRun struct {
	t       *testing.T
	master  *os.File
	cmd     *exec.Cmd
	logPath string
	screen  *ptytest.Screen
	mu      sync.Mutex
	out     []byte
	done    chan struct{}
	cooked  *term.State
}

func startPTYProbe(t *testing.T, cols, rows int) *ptyRun {
	t.Helper()
	master, name, err := ptytest.OpenPTY()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	slave, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		master.Close()
		t.Skipf("no pseudo-terminal: %v", err)
	}
	if err := ptytest.SetWinsize(slave, cols, rows); err != nil {
		t.Fatal(err)
	}
	cooked, err := term.GetState(master.Fd())
	if err != nil {
		t.Fatal(err)
	}
	r := &ptyRun{t: t, master: master, logPath: t.TempDir() + "/inputs.log", screen: ptytest.NewScreen(80, 30), done: make(chan struct{}), cooked: cooked}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTerminalProgramPTYHelper$", "-test.count=1")
	// No TERM_PROGRAM: the start queries are sent and never answered, like a
	// terminal without the capability replies.
	env := []string{"VELOQL_PTY_LOG=" + r.logPath, "TERM=xterm-256color"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TERM=") && !strings.HasPrefix(kv, "TERM_PROGRAM=") && !strings.HasPrefix(kv, "VELOQL_") {
			env = append(env, kv)
		}
	}
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The child has its own copy now. Close ours: Linux reports the end of
	// the master's output only once every slave descriptor is closed, so an
	// open copy here would keep the reader below, and exit, waiting forever.
	slave.Close()
	r.cmd = cmd
	go func() {
		defer close(r.done)
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				r.mu.Lock()
				r.out = append(r.out, buf[:n]...)
				r.mu.Unlock()
				r.screen.Feed(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		if r.cmd.ProcessState == nil {
			r.cmd.Process.Kill()
			r.cmd.Wait()
		}
		master.Close()
	})
	return r
}

func (r *ptyRun) write(s string) {
	r.t.Helper()
	if _, err := io.WriteString(r.master, s); err != nil {
		r.t.Fatal(err)
	}
}

// output is everything the program wrote, from offset on.
func (r *ptyRun) output(offset int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.out[min(offset, len(r.out)):])
}

func (r *ptyRun) mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.out)
}

func (r *ptyRun) eventually(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out waiting for %s\nlog:\n%s\noutput tail: %q", what, r.logLines(), tail(r.output(0), 600))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *ptyRun) logLines() string {
	data, _ := os.ReadFile(r.logPath)
	return string(data)
}

func (r *ptyRun) waitLog(line string) {
	r.t.Helper()
	r.eventually("log line "+quoted(line), func() bool {
		f, err := os.Open(r.logPath)
		if err != nil {
			return false
		}
		defer f.Close()
		s := bufio.NewScanner(f)
		for s.Scan() {
			if s.Text() == line {
				return true
			}
		}
		return false
	})
}

func (r *ptyRun) waitScreen(text string) {
	r.t.Helper()
	r.eventually("screen text "+quoted(text), func() bool { return r.screen.Contains(text) })
}

// exit waits for the helper process to end and reports whether it succeeded.
func (r *ptyRun) exit() error {
	r.t.Helper()
	errc := make(chan error, 1)
	go func() { errc <- r.cmd.Wait() }()
	select {
	case err := <-errc:
		<-r.done
		return err
	case <-time.After(10 * time.Second):
		r.t.Fatalf("helper did not exit\noutput tail: %q", tail(r.output(0), 600))
		return nil
	}
}

// assertCooked checks the terminal's settings are back to what they were
// before the program started.
func (r *ptyRun) assertCooked() {
	r.t.Helper()
	now, err := term.GetState(r.master.Fd())
	if err != nil {
		r.t.Fatal(err)
	}
	if fmt.Sprint(*now) != fmt.Sprint(*r.cooked) {
		r.t.Fatalf("terminal settings not restored:\n got %+v\nwant %+v", *now, *r.cooked)
	}
}

func quoted(s string) string { return fmt.Sprintf("%q", s) }

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// ptyModes is the terminal state a byte stream leaves: the private modes set
// and reset in order, the cursor shape and the Kitty keyboard stack depth.
type ptyModes struct {
	on          map[int]bool
	cursorStyle int
	kitty       int
	pointer     string
	pointerSet  bool
}

func readModes(stream string) ptyModes {
	m := ptyModes{on: map[int]bool{25: true}}
	p := ansi.NewParser()
	var state byte
	for len(stream) > 0 {
		seq, _, n, newState := ansi.DecodeSequence(stream, state, p)
		state = newState
		stream = stream[n:]
		if !strings.HasPrefix(seq, "\x1b[") && !strings.HasPrefix(seq, "\x1b]") {
			continue
		}
		cmd := ansi.Cmd(p.Command())
		switch {
		case strings.HasPrefix(seq, "\x1b]22;"):
			m.pointer, m.pointerSet = strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(seq, "\x1b]22;"), "\x07"), "\x1b\\"), true
		case cmd.Prefix() == '?' && cmd.Intermediate() == 0 && (cmd.Final() == 'h' || cmd.Final() == 'l'):
			for _, param := range p.Params() {
				m.on[param.Param(0)] = cmd.Final() == 'h'
			}
		case cmd.Prefix() == 0 && cmd.Intermediate() == ' ' && cmd.Final() == 'q':
			m.cursorStyle = 0
			if params := p.Params(); len(params) > 0 {
				m.cursorStyle = params[0].Param(0)
			}
		case cmd.Prefix() == '>' && cmd.Intermediate() == 0 && cmd.Final() == 'u':
			m.kitty++
		case cmd.Prefix() == '<' && cmd.Intermediate() == 0 && cmd.Final() == 'u':
			n := 1
			if params := p.Params(); len(params) > 0 {
				n = params[0].Param(1)
			}
			m.kitty -= n
		}
	}
	return m
}

func (m ptyModes) want(t *testing.T, when string, modes map[int]bool) {
	t.Helper()
	for mode, on := range modes {
		if m.on[mode] != on {
			t.Errorf("%s: mode %d on=%v, want %v", when, mode, m.on[mode], on)
		}
	}
}

// The terminal program runs on a real pseudo-terminal: it takes the terminal
// (raw mode, alternate screen, paste, mouse and focus reporting, the keyboard
// protocol), shows the view's cursor, reads SGR and X10 mouse input, focus and
// paste, follows a resize, turns the mouse off and on with the view, hands
// the terminal back around a suspend and restores it on exit.
func TestTerminalProgramOnAPseudoTerminal(t *testing.T) {
	r := startPTYProbe(t, 60, 20)
	r.waitScreen("probe 60x20")
	r.waitScreen("inputs 0")
	start := readModes(r.output(0))
	start.want(t, "start", map[int]bool{1049: true, 2004: true, 1002: true, 1006: true, 1004: true, 25: true, 1003: false})
	if start.cursorStyle != 6 {
		t.Errorf("start: cursor style %d, want 6 (steady bar)", start.cursorStyle)
	}
	if start.kitty != 1 {
		t.Errorf("start: Kitty keyboard depth %d, want 1", start.kitty)
	}
	r.eventually("cursor at the view's position", func() bool { x, y := r.screen.Cursor(); return x == 5 && y == 2 })
	raw, err := term.GetState(r.master.Fd())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(*raw) == fmt.Sprint(*r.cooked) {
		t.Fatal("the terminal is not in raw mode while the program runs")
	}

	// Input: SGR and X10 clicks, both wheel directions in both protocols,
	// focus and paste.
	r.write("\x1b[<0;11;4M")
	r.waitLog("click 1 10 3")
	r.write("\x1b[M" + string(rune(32+0)) + string(rune(32+13)) + string(rune(32+6)))
	r.waitLog("click 1 12 5")
	r.write("\x1b[<64;5;5M")
	r.waitLog("wheel 4 4 4")
	r.write("\x1b[<65;5;5M")
	r.waitLog("wheel 5 4 4")
	r.write("\x1b[M" + string(rune(32+64)) + string(rune(32+3)) + string(rune(32+2)))
	r.waitLog("wheel 4 2 1")
	r.write("\x1b[M" + string(rune(32+65)) + string(rune(32+3)) + string(rune(32+2)))
	r.waitLog("wheel 5 2 1")
	r.write("\x1b[I")
	r.waitLog("focus")
	r.write("\x1b[O")
	r.waitLog("blur")
	r.write("\x1b[200~pasted text\x1b[201~")
	r.waitLog("paste pasted text")
	r.waitScreen("inputs 7")

	// Resize: the kernel signals the program, which repaints at the new size.
	if err := ptytest.SetWinsize(r.master, 72, 24); err != nil {
		t.Fatal(err)
	}
	r.waitLog("size 72 24")
	r.waitScreen("probe 72x24")

	// The view turns mouse reporting off, then on again.
	at := r.mark()
	r.write("m")
	r.waitScreen("mouse off")
	readModes(r.output(0)).want(t, "mouse off", map[int]bool{1002: false, 1003: false, 1006: false})
	if strings.Contains(r.output(at), "\x1b[?1004") || strings.Contains(r.output(at), "\x1b[?2004") {
		t.Errorf("turning the mouse off rewrote focus or paste modes: %q", r.output(at))
	}
	r.write("m")
	r.waitScreen("mouse on")
	readModes(r.output(0)).want(t, "mouse on again", map[int]bool{1002: true, 1006: true})

	// Suspend: the terminal is handed back in cooked mode before the process
	// stops, then taken again and repainted when it continues.
	at = r.mark()
	r.write("z")
	r.eventually("the terminal handed back", func() bool { return strings.Contains(r.output(at), "\x1b[?1049l") })
	r.eventually("cooked mode while suspended", func() bool {
		now, err := term.GetState(r.master.Fd())
		return err == nil && fmt.Sprint(*now) == fmt.Sprint(*r.cooked)
	})
	if err := r.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	r.waitLog("resume")
	r.eventually("the repaint after resume", func() bool { return readModes(r.output(at)).on[1049] && strings.Contains(r.output(at), "probe 72x24") })
	around := r.output(at)
	leave := strings.Index(around, "\x1b[?1049l")
	enter := strings.LastIndex(around, "\x1b[?1049h")
	if leave < 0 || enter < leave {
		t.Fatalf("suspend did not leave and re-enter the alternate screen: %q", around)
	}
	// Entering the alternate screen again hides the cursor first; that is
	// the resume, not the release.
	released := readModes(strings.TrimSuffix(around[:enter], "\x1b[?25l"))
	released.want(t, "suspended", map[int]bool{1049: false, 2004: false, 1002: false, 1006: false, 1004: false, 25: true})
	readModes(r.output(0)).want(t, "resumed", map[int]bool{1049: true, 2004: true, 1002: true, 1006: true, 1004: true})
	r.eventually("cursor back at the view's position", func() bool { x, y := r.screen.Cursor(); return x == 5 && y == 2 })
	r.write("\x1b[<0;3;3M")
	r.waitLog("click 1 2 2")

	// Exit restores everything.
	r.write("q")
	if err := r.exit(); err != nil {
		t.Fatalf("helper failed: %v\n%s", err, tail(r.output(0), 2000))
	}
	end := readModes(r.output(0))
	end.want(t, "exit", map[int]bool{1049: false, 2004: false, 1002: false, 1003: false, 1006: false, 1004: false, 25: true})
	if end.cursorStyle != 0 {
		t.Errorf("exit: cursor style %d, want the default (0)", end.cursorStyle)
	}
	if end.kitty != 0 {
		t.Errorf("exit: Kitty keyboard depth %d, want 0", end.kitty)
	}
	r.assertCooked()
}

// A panic inside the model restores the terminal before the panic is
// printed, and the process fails.
func TestTerminalProgramRestoresTheTerminalOnPanic(t *testing.T) {
	r := startPTYProbe(t, 60, 20)
	r.waitScreen("probe 60x20")
	r.write("p")
	if err := r.exit(); err == nil {
		t.Fatal("the helper succeeded after a panic")
	}
	out := r.output(0)
	restored := strings.LastIndex(out, "\x1b[?1049l")
	printed := strings.Index(out, "probe panic")
	if restored < 0 || printed < restored {
		t.Fatalf("the panic was not printed after the terminal was restored (leave at %d, message at %d): %q", restored, printed, tail(out, 1500))
	}
	end := readModes(out)
	end.want(t, "after panic", map[int]bool{1049: false, 2004: false, 1002: false, 1006: false, 1004: false, 25: true})
	if end.kitty != 0 {
		t.Errorf("after panic: Kitty keyboard depth %d, want 0", end.kitty)
	}
	r.assertCooked()
}

// A burst of input read at once is applied event by event, exactly once each,
// and painted once after the burst rather than once per event.
func TestTerminalProgramPaintsOnceAfterAnInputBurst(t *testing.T) {
	r := startPTYProbe(t, 60, 20)
	r.waitScreen("inputs 0")
	count := func(line string) int {
		n := 0
		for _, l := range strings.Split(r.logLines(), "\n") {
			if l == line {
				n++
			}
		}
		return n
	}
	r.eventually("the first paint to settle", func() bool {
		before := count("paint")
		time.Sleep(50 * time.Millisecond)
		return count("paint") == before
	})
	paints := count("paint")
	r.write(strings.Repeat("x", 60) + strings.Repeat("\x1b[<65;3;3M", 40))
	r.waitScreen("inputs 100")
	if keys, wheels := count("key x"), count("wheel 5 2 2"); keys != 60 || wheels != 40 {
		t.Fatalf("applied %d keys and %d wheels, want each of 60 and 40 exactly once", keys, wheels)
	}
	// A pseudo-terminal may split one write across reads; each read paints
	// at most once.
	if got := count("paint") - paints; got > 3 {
		t.Fatalf("%d paints for one burst of 100 events, want one per read (at most 3)", got)
	}
	r.write("q")
	if err := r.exit(); err != nil {
		t.Fatalf("helper failed: %v", err)
	}
}
