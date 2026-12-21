package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/veloql/veloql/internal/ptytest"
	"github.com/veloql/veloql/internal/tui"
)

type stats struct{ p50, p95, p99, max float64 }

type ptyResult struct {
	launch                            float64
	typing, wheelQuery, wheelResponse stats
	burst                             float64
}

const (
	cols, rows = 100, 30
	tabCount   = 200
	respBytes  = 1 << 20
)

type chunk struct {
	at   time.Time
	data []byte
}

// term is the app on a pseudo-terminal, with timestamped output.
type term struct {
	master *os.File
	cmd    *exec.Cmd
	mu     sync.Mutex
	chunks []chunk
	all    []byte
	wake   chan struct{}
	screen *ptytest.Screen
	lastAt time.Time
	watch  *watcher // the predicate until is waiting on
}

// watcher is a predicate checked after every chunk of output, so the time it
// reports is the arrival of the chunk that made it true.
type watcher struct {
	pred func(*ptytest.Screen) bool
	once sync.Once
	at   chan time.Time
}

func (w *watcher) fire(at time.Time) { w.once.Do(func() { w.at <- at }) }

func startTerm(root, binary, state string) (*term, time.Time, error) {
	master, name, err := ptytest.OpenPTY()
	if err != nil {
		return nil, time.Time{}, err
	}
	slave, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer slave.Close()
	if err := ptytest.SetWinsize(slave, cols, rows); err != nil {
		return nil, time.Time{}, err
	}
	cmd := exec.Command(binary, "--state", state)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "VELOQL_EDITOR_RUNTIME="+filepath.Join(root, ".cache/neovim"))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	t := &term{master: master, cmd: cmd, wake: make(chan struct{}, 1), screen: ptytest.NewScreen(cols, rows)}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, start, err
	}
	go t.read()
	return t, start, nil
}

func (t *term) read() {
	buf := make([]byte, 64<<10)
	for {
		n, err := t.master.Read(buf)
		if n > 0 {
			t.mu.Lock()
			d := append([]byte(nil), buf[:n]...)
			now := time.Now()
			t.chunks = append(t.chunks, chunk{now, d})
			t.all = append(t.all, d...)
			t.lastAt = now
			t.mu.Unlock()
			t.screen.Feed(d)
			t.mu.Lock()
			w := t.watch
			t.mu.Unlock()
			if w != nil && w.pred(t.screen) {
				w.fire(now)
			}
			select {
			case t.wake <- struct{}{}:
			default:
			}
		}
		if err != nil {
			return
		}
	}
}

func (t *term) write(s string) { io.WriteString(t.master, s) }

// waitFor waits until the output so far contains text.
func (t *term) waitFor(text string, timeout time.Duration) (time.Time, error) {
	deadline := time.Now().Add(timeout)
	for {
		t.mu.Lock()
		for _, c := range t.chunks {
			if strings.Contains(string(c.data), text) {
				at := c.at
				t.mu.Unlock()
				return at, nil
			}
		}
		t.mu.Unlock()
		if time.Now().After(deadline) {
			t.mu.Lock()
			tail := t.all
			if len(tail) > 700 {
				tail = tail[len(tail)-700:]
			}
			t.mu.Unlock()
			return time.Time{}, fmt.Errorf("output never contained %q; last output %q", text, tail)
		}
		select {
		case <-t.wake:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// quiet waits until no output has arrived for d, and returns the time of the
// last byte.
func (t *term) quiet(d time.Duration) time.Time {
	for {
		t.mu.Lock()
		var last time.Time
		if n := len(t.chunks); n > 0 {
			last = t.chunks[n-1].at
		}
		t.mu.Unlock()
		if !last.IsZero() && time.Since(last) >= d {
			return last
		}
		if last.IsZero() && time.Since(time.Time{}) > 0 {
			time.Sleep(d)
			return last
		}
		time.Sleep(d / 4)
	}
}

// until waits for the screen to satisfy pred and returns when the output that
// made it true arrived: the reader checks pred after each chunk, so a chunk
// that follows closely does not move the time. A screen that already satisfies
// pred when until starts was made so by the latest chunk.
func (t *term) until(pred func(*ptytest.Screen) bool, timeout time.Duration) (time.Time, error) {
	w := &watcher{pred: pred, at: make(chan time.Time, 1)}
	t.mu.Lock()
	t.watch = w
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.watch = nil
		t.mu.Unlock()
	}()
	if pred(t.screen) {
		t.mu.Lock()
		at := t.lastAt
		t.mu.Unlock()
		w.fire(at)
	}
	select {
	case at := <-w.at:
		return at, nil
	case <-time.After(timeout):
		return time.Time{}, fmt.Errorf("the screen never showed the expected change; last screen:\n%s", t.screen.Text(0, 0, cols, rows))
	}
}

// latency writes input and returns the milliseconds until the screen shows the
// change it should cause. The first output byte does not count: the renderer
// can echo a cursor move long before the cell changes.
func (t *term) latency(input string, pred func(*ptytest.Screen) bool) (float64, error) {
	start := time.Now()
	t.write(input)
	at, err := t.until(pred, 5*time.Second)
	if err != nil {
		return 0, fmt.Errorf("after %q: %w", input, err)
	}
	return float64(at.Sub(start).Microseconds()) / 1000, nil
}

func (t *term) stop() {
	// Two Escs close a popup or overlay, each past the reader's escape
	// timeout so it is not read as an Alt key; Ctrl+Q then quits from any
	// pane, a default-mode editor included.
	for range 2 {
		t.write("\x1b")
		time.Sleep(150 * time.Millisecond)
	}
	t.write("\x11")
	done := make(chan struct{})
	go func() { t.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.cmd.Process.Kill()
		<-done
	}
	t.master.Close()
}

func sgrWheel(button, x, y int) string { return fmt.Sprintf("\x1b[<%d;%d;%dM", button, x+1, y+1) }

// responder serves a JSON body of about size bytes made of short rows.
func responder(size int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":{"rows":[`)
		row := `"0123456789abcdef0123456789abcdef0123456789abcdef01234567",`
		for written := 0; written < size; written += len(row) {
			io.WriteString(w, row)
		}
		io.WriteString(w, `"end"]}}`)
	}))
}

func writeState(path string, tabs int) error {
	w := tui.Workspace{Name: "Perf"}
	for i := 0; i < tabs; i++ {
		w.Tabs = append(w.Tabs, tui.Tab{Name: fmt.Sprintf("Request %04d", i)})
	}
	return tui.Save(path, tui.State{Workspaces: []tui.Workspace{w}})
}

// populate points the app at the server and sends one query.
func populate(t *term, url string) error {
	// Keys of the input model (docs/spec.md, Input): u focuses the request
	// bar's URL, which takes typing at once; Ctrl+E Ctrl+U clears it. Text
	// panes keep pane numbers as text, so the palette's Go to Query moves on.
	t.write("u")
	t.quiet(150 * time.Millisecond)
	t.write("\x05\x15" + url)
	t.quiet(150 * time.Millisecond)
	t.write("\x0b") // Ctrl+K
	t.quiet(150 * time.Millisecond)
	t.write("Go to Query")
	t.quiet(150 * time.Millisecond)
	t.write("\r")
	t.quiet(150 * time.Millisecond)
	t.write("\x1b[200~query Q { rows }\x1b[201~")
	t.quiet(150 * time.Millisecond)
	t.write("\n") // Ctrl+J
	if _, err := t.waitFor("rows", 20*time.Second); err != nil {
		return err
	}
	t.quiet(400 * time.Millisecond)
	return nil
}

func contains(v []int, x int) bool {
	for _, e := range v {
		if e == x {
			return true
		}
	}
	return false
}

type rect struct{ x0, y0, x1, y1 int } // half-open

func (r rect) has(x, y int) bool { return x >= r.x0 && x < r.x1 && y >= r.y0 && y < r.y1 }

// panes finds the Query and Response panes from the vertical dividers on a row
// that crosses both, so the wheel coordinates below are checked against the
// layout the app actually drew.
func (t *term) panes() (query, response rect, err error) {
	d := t.screen.ColumnsOf(8, "▏")
	if len(d) < 3 {
		return query, response, fmt.Errorf("expected 3 vertical dividers on row 8, found %v; screen:\n%s", d, t.screen.Text(0, 0, cols, rows))
	}
	// Response runs down the right edge; Query stops where Variables begins.
	bottom := 6
	for bottom < rows && len(t.screen.ColumnsOf(bottom, "▏")) > 0 && contains(t.screen.ColumnsOf(bottom, "▏"), d[2]) {
		bottom++
	}
	return rect{d[1] + 1, 5, d[2], 18}, rect{d[2] + 1, 6, cols, bottom}, nil
}

func ptyRun(root, binary, dir string, samples int) (ptyResult, error) {
	var res ptyResult
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	state := filepath.Join(dir, "session.json")
	if err := writeState(state, tabCount); err != nil {
		return res, err
	}
	srv := responder(respBytes)
	defer srv.Close()
	t, start, err := startTerm(root, binary, state)
	if err != nil {
		return res, err
	}
	defer t.stop()
	first, err := t.until(func(s *ptytest.Screen) bool { return s.Contains("Request 0000") }, 20*time.Second)
	if err != nil {
		return res, err
	}
	res.launch = float64(first.Sub(start).Microseconds()) / 1000
	t.quiet(500 * time.Millisecond)
	if err := populate(t, srv.URL); err != nil {
		return res, err
	}
	// Give Query many numbered lines to scroll, then measure typing in it.
	// Query still has focus after populate.
	t.quiet(200 * time.Millisecond)
	var lines strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&lines, "line %03d\n", i)
	}
	t.write("\x1b[200~" + lines.String() + "\x1b[201~")
	if _, err := t.until(func(s *ptytest.Screen) bool { return s.Contains("line 120") }, 20*time.Second); err != nil {
		return res, fmt.Errorf("the pasted lines never reached the screen: %w", err)
	}
	t.quiet(300 * time.Millisecond)
	queryPane, responsePane, err := t.panes()
	if err != nil {
		return res, err
	}
	const wheelQueryX, wheelQueryY, wheelResponseX, wheelResponseY = 60, 8, 80, 10
	if !queryPane.has(wheelQueryX, wheelQueryY) || !responsePane.has(wheelResponseX, wheelResponseY) {
		return res, fmt.Errorf("wheel coordinates (%d,%d) and (%d,%d) are outside the Query %v and Response %v panes", wheelQueryX, wheelQueryY, wheelResponseX, wheelResponseY, queryPane, responsePane)
	}
	if !t.screen.Contains("line 120") {
		return res, fmt.Errorf("the pasted lines are not on screen:\n%s", t.screen.Text(0, 0, cols, rows))
	}
	collect := func(name string, input func(i int) (string, func(*ptytest.Screen, [][]string) bool)) (stats, error) {
		var v []float64
		for i := 0; i < samples; i++ {
			t.quiet(25 * time.Millisecond)
			before := t.screen.Snapshot()
			in, changed := input(i)
			ms, err := t.latency(in, func(s *ptytest.Screen) bool { return changed(s, before) })
			if err != nil {
				return stats{}, fmt.Errorf("%s sample %d: %w", name, i, err)
			}
			v = append(v, ms)
		}
		return stats{percentile(v, 0.5), percentile(v, 0.95), percentile(v, 0.99), percentile(v, 1)}, nil
	}
	// Typing: each sample types a glyph that appears nowhere else on the
	// screen, and ends when that glyph is drawn inside the Query pane.
	if res.typing, err = collect("typing", func(i int) (string, func(*ptytest.Screen, [][]string) bool) {
		glyph := string(rune(0x4e00 + i))
		return glyph, func(s *ptytest.Screen, _ [][]string) bool {
			return strings.Contains(s.Text(queryPane.x0, queryPane.y0, queryPane.x1, queryPane.y1), glyph)
		}
	}); err != nil {
		return res, err
	}
	// A wheel sample ends when a cell of the intended pane changes, and a cell
	// outside it must not. Query's view starts at its end after the paste and
	// Response's at its top, so each starts toward the side that has room, then
	// reverses.
	wheel := func(pane rect, x, y, period, first int) func(int) (string, func(*ptytest.Screen, [][]string) bool) {
		return func(i int) (string, func(*ptytest.Screen, [][]string) bool) {
			button := first
			if i%period >= period/2 {
				button = 129 - first
			}
			return sgrWheel(button, x, y), func(s *ptytest.Screen, before [][]string) bool {
				return s.ChangedIn(before, pane.x0, pane.y0, pane.x1, pane.y1)
			}
		}
	}
	if res.wheelQuery, err = collect("wheel in Query", wheel(queryPane, wheelQueryX, wheelQueryY, 100, 64)); err != nil {
		return res, err
	}
	if res.wheelResponse, err = collect("wheel in Response", wheel(responsePane, wheelResponseX, wheelResponseY, 300, 65)); err != nil {
		return res, err
	}
	// The wheels must have landed in their panes and nowhere else: the sidebar,
	// the tab strip and the other pane are as they were.
	for _, c := range []struct {
		name         string
		pane         rect
		x, y, button int
	}{{"Query", queryPane, wheelQueryX, wheelQueryY, 64}, {"Response", responsePane, wheelResponseX, wheelResponseY, 65}} {
		t.quiet(300 * time.Millisecond)
		before := t.screen.Snapshot()
		t.write(sgrWheel(c.button, c.x, c.y))
		if _, err := t.until(func(s *ptytest.Screen) bool { return s.ChangedIn(before, c.pane.x0, c.pane.y0, c.pane.x1, c.pane.y1) }, 5*time.Second); err != nil {
			return res, err
		}
		t.quiet(100 * time.Millisecond)
		x0, y0, x1, y1, _ := t.screen.ChangedBox(before)
		if x0 < c.pane.x0 || x1 >= c.pane.x1 || y0 < c.pane.y0 || y1 >= c.pane.y1 {
			return res, fmt.Errorf("a wheel at (%d,%d) changed cells %d,%d to %d,%d, outside the %s pane %v", c.x, c.y, x0, y0, x1, y1, c.name, c.pane)
		}
	}
	if unknown := t.screen.UnknownSequences(); len(unknown) > 0 {
		return res, fmt.Errorf("the screen model does not understand %v, so a latency sample could end on a wrong screen", unknown)
	}
	// The burst drain is the time from the last input write to the screen
	// showing the burst's final state. The host queues input and no longer
	// holds a write until Update has run, so time to quiet output measured
	// from the first write no longer describes a drain (it went negative
	// once Update stopped waiting on Neovim). The final state is recorded first, from the top.
	// The burst changes Response's scroll position: its first visible line
	// number. Other cells (the cursor's row) may differ between visits.
	firstLine := regexp.MustCompile(`^\s*(\d+) `)
	responseText := func(s *ptytest.Screen) string {
		for _, row := range strings.Split(s.Text(responsePane.x0, responsePane.y0, responsePane.x1, responsePane.y1), "\n") {
			if m := firstLine.FindStringSubmatch(row); m != nil {
				return m[1]
			}
		}
		return ""
	}
	down, up := sgrWheel(65, wheelResponseX, wheelResponseY), sgrWheel(64, wheelResponseX, wheelResponseY)
	// The pane is settled when it reads the same across two quiet windows:
	// quiet alone measures from the last output byte, which can predate a
	// write, and a loaded machine answers a burst late.
	stable := func() string {
		previous := ""
		for i := 0; i < 40; i++ {
			time.Sleep(200 * time.Millisecond)
			t.quiet(300 * time.Millisecond)
			if current := responseText(t.screen); current == previous {
				return current
			} else {
				previous = current
			}
		}
		return previous
	}
	t.write(strings.Repeat(up, 600))
	top := stable()
	t.write(strings.Repeat(down, 300))
	if _, err := t.until(func(s *ptytest.Screen) bool { return responseText(s) != top }, 10*time.Second); err != nil {
		return res, err
	}
	final := stable()
	t.write(strings.Repeat(up, 600))
	if _, err := t.until(func(s *ptytest.Screen) bool { return responseText(s) == top }, 10*time.Second); err != nil {
		return res, fmt.Errorf("Response did not return to its top after the burst: %w", err)
	}
	stable()
	t.write(strings.Repeat(down, 300))
	written := time.Now()
	shown, err := t.until(func(s *ptytest.Screen) bool { return responseText(s) == final }, 10*time.Second)
	if err != nil {
		return res, err
	}
	res.burst = max(0, float64(shown.Sub(written).Microseconds())/1000)
	return res, nil
}

// diskUse sends a 1.3 MB response and reports the MiB the session keeps for
// it, and the resident MiB of the VeloQL process (Go, without Neovim) once
// the response is shown.
func diskUse(root, binary, dir string) (disk, rss float64, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, 0, err
	}
	state := filepath.Join(dir, "session.json")
	if err := writeState(state, 3); err != nil {
		return 0, 0, err
	}
	srv := responder(1300 * 1000)
	defer srv.Close()
	t, _, err := startTerm(root, binary, state)
	if err != nil {
		return 0, 0, err
	}
	if _, err := t.waitFor("Request", 20*time.Second); err != nil {
		return 0, 0, err
	}
	t.quiet(500 * time.Millisecond)
	if err := populate(t, srv.URL); err != nil {
		return 0, 0, err
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(t.cmd.Process.Pid)).Output()
	if err != nil {
		return 0, 0, err
	}
	kib, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, 0, err
	}
	t.stop()
	var total int64
	filepath.Walk(filepath.Join(dir, "workspaces"), func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return float64(total) / (1 << 20), float64(kib) / 1024, nil
}
