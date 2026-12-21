package ptytest

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Screen is a small terminal model: enough of the sequences VeloQL's renderer
// emits to know what is on the screen. A latency sample ends when the screen
// shows the expected change, not when the first byte arrives. Anything it does
// not understand is counted in unknown, and the run reports it.
type Screen struct {
	mu             sync.Mutex
	w, h           int
	cells          [][]string // "" is empty or the second half of a wide glyph
	x, y           int
	top, bottom    int // scroll region, inclusive
	savedX, savedY int
	tabs           []bool // tab stops; every 8 columns until CSI ? 5 W resets them
	noWrap         bool   // DECAWM off (CSI ? 7 l); on is the terminal default
	wrapNext       bool   // the last glyph filled the last column: the next one wraps (DECAWM pending wrap)
	unknown        map[string]int
	zeroWidth      int // zero-width glyphs seen, kept with the glyph before them
	state          byte
	parser         *ansi.Parser
	pending        []byte
	version        int
}

func NewScreen(w, h int) *Screen {
	s := &Screen{w: w, h: h, top: 0, bottom: h - 1, unknown: map[string]int{}, parser: ansi.NewParser()}
	s.cells = make([][]string, h)
	for y := range s.cells {
		s.cells[y] = make([]string, w)
	}
	s.resetTabs()
	return s
}

// resetTabs puts a tab stop every 8 columns (DECST8C, CSI ? 5 W).
func (s *Screen) resetTabs() {
	s.tabs = make([]bool, s.w)
	for x := 8; x < s.w; x += 8 {
		s.tabs[x] = true
	}
}

// move is every operation that positions the cursor: it ends a pending wrap.
func (s *Screen) move(x, y int) {
	s.x, s.y, s.wrapNext = x, y, false
}

// feed applies terminal output.
func (s *Screen) Feed(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data = append(s.pending, data...)
	s.pending = nil
	var tail []byte
	// A glyph cut in two by a read waits for the rest of its bytes. It is held
	// back before decoding: the decoder joins a cut glyph to the one before it.
	for i := 1; i < utf8.UTFMax && i <= len(data); i++ {
		if utf8.RuneStart(data[len(data)-i]) {
			if !utf8.FullRune(data[len(data)-i:]) {
				tail = append([]byte(nil), data[len(data)-i:]...)
				data = data[:len(data)-i]
			}
			break
		}
	}
	for len(data) > 0 {
		seq, width, n, state := ansi.DecodeSequence(data, s.state, s.parser)
		if n == 0 {
			break
		}
		// An incomplete sequence at the end waits for the next read.
		if state != ansi.NormalState && n == len(data) && !complete(seq) {
			s.pending = append(append([]byte(nil), data...), tail...)
			return
		}
		s.state = state
		s.apply(string(seq), width)
		data = data[n:]
	}
	s.pending = tail
	s.version++
}

// acceptedOSC names the operating-system commands that change no cell and that
// the renderer sends. Any other OSC, and every DCS and APC, is counted unknown.
var acceptedOSC = map[string]string{
	"0":  "icon name and window title",
	"1":  "icon name",
	"2":  "window title",
	"8":  "hyperlink",
	"22": "mouse pointer shape",
	"52": "clipboard",
}

func complete(seq []byte) bool {
	if len(seq) == 0 {
		return true
	}
	if seq[0] != 0x1b {
		return true
	}
	if len(seq) < 2 {
		return false
	}
	switch seq[1] {
	case '[':
		last := seq[len(seq)-1]
		return len(seq) > 2 && last >= 0x40 && last <= 0x7e
	case ']', 'P', '_', '^', 'X':
		return len(seq) > 2 && (seq[len(seq)-1] == 0x07 || strings.HasSuffix(string(seq), "\x1b\\"))
	}
	return true
}

func (s *Screen) apply(seq string, width int) {
	if seq == "" {
		return
	}
	switch {
	case ansi.HasCsiPrefix(seq):
		s.csi(seq)
	case seq[0] == 0x1b:
		switch {
		case len(seq) == 2 && seq[1] == '7':
			s.savedX, s.savedY = s.x, s.y
		case len(seq) == 2 && seq[1] == '8':
			s.move(s.savedX, s.savedY)
		case len(seq) == 2 && seq[1] == 'H': // HTS: a tab stop here
			if s.x < len(s.tabs) {
				s.tabs[s.x] = true
			}
		case len(seq) == 2 && seq[1] == 'M':
			// Reverse index: up one row, and the region scrolls down only when
			// the cursor is already on its top margin.
			if s.y == s.top {
				s.scrollDown(1)
				s.wrapNext = false
			} else if s.y > 0 {
				s.move(s.x, s.y-1)
			}
		case ansi.HasOscPrefix(seq):
			// An operating-system command changes no cell, but only the ones
			// VeloQL's renderer is known to send are waved through.
			number, _, _ := strings.Cut(strings.TrimPrefix(seq, "\x1b]"), ";")
			if _, named := acceptedOSC[number]; !named {
				s.unknown["OSC "+number]++
			}
		case ansi.HasDcsPrefix(seq):
			s.unknown["DCS"]++
		case ansi.HasApcPrefix(seq):
			s.unknown["APC"]++
		case len(seq) == 2 && (seq[1] == '=' || seq[1] == '>'):
		default:
			s.unknown["ESC "+strings.TrimPrefix(strings.Trim(seq, "\x1b"), "")]++
		}
	case seq[0] < 0x20 || seq[0] == 0x7f:
		switch seq[0] {
		case '\r':
			s.move(0, s.y)
		case '\n':
			s.wrapNext = false
			s.lineFeed()
		case '\b':
			s.move(max(0, s.x-1), s.y)
		case '\t':
			x := s.x + 1
			for x < s.w-1 && !s.tabs[x] {
				x++
			}
			s.move(min(x, s.w-1), s.y)
		case 0x07: // the bell changes no cell
		default:
			s.unknown["C0"]++
		}
	default:
		s.print(seq, width)
	}
}

func (s *Screen) lineFeed() {
	if s.y == s.bottom {
		s.scrollUp(1)
	} else if s.y < s.h-1 {
		s.y++
	}
}

func (s *Screen) print(g string, width int) {
	if width <= 0 {
		// A zero-width glyph (joiner, variation selector, a mark with no base)
		// occupies no cell. It is counted and kept with the glyph before it, so a
		// screen that shows one is not mistaken for one that does not. With
		// autowrap pending the cursor still stands on that glyph's last column;
		// otherwise the glyph is one column to the left. A wide glyph's trailing
		// cell is empty, so the mark joins its leading cell, at the last column
		// and mid-line alike.
		s.zeroWidth++
		x := s.x - 1
		if s.wrapNext {
			x = s.x
		}
		// The glyph's trailing cell, with autowrap pending or mid-line.
		if x > 0 && s.cells[s.y][x] == "" && ansi.StringWidth(s.cells[s.y][x-1]) == 2 {
			x--
		}
		if x >= 0 && s.cells[s.y][x] != "" {
			s.cells[s.y][x] += g
		} else {
			// A mark with no base is a cell of its own at the cursor, which does
			// not move, as x/vt keeps it: it is not dropped.
			s.cells[s.y][s.x] = g
		}
		return
	}
	if s.wrapNext {
		// The previous glyph filled the last column with autowrap on.
		s.wrapNext = false
		s.x = 0
		s.lineFeed()
	}
	if s.x+width > s.w {
		if s.noWrap {
			s.x = s.w - width
		} else {
			s.x = 0
			s.lineFeed()
		}
	}
	s.cells[s.y][s.x] = g
	for i := 1; i < width && s.x+i < s.w; i++ {
		s.cells[s.y][s.x+i] = ""
	}
	s.x += width
	if s.x >= s.w {
		s.x = s.w - 1
		// With autowrap off the next glyph overwrites the last cell; with it on
		// the cursor waits at the margin and the next glyph starts a new row.
		s.wrapNext = !s.noWrap
	}
}

func (s *Screen) scrollUp(n int) {
	for i := 0; i < n; i++ {
		copy(s.cells[s.top:s.bottom], s.cells[s.top+1:s.bottom+1])
		s.cells[s.bottom] = make([]string, s.w)
	}
}

func (s *Screen) scrollDown(n int) {
	for i := 0; i < n; i++ {
		copy(s.cells[s.top+1:s.bottom+1], s.cells[s.top:s.bottom])
		s.cells[s.top] = make([]string, s.w)
	}
}

func (s *Screen) csi(seq string) {
	p := ansi.NewParser()
	var cmd int
	var params ansi.Params
	state := byte(0)
	rest := seq
	for len(rest) > 0 {
		_, _, n, st := ansi.DecodeSequence(rest, state, p)
		state, rest = st, rest[n:]
	}
	cmd, params = p.Command(), p.Params()
	final, prefix, intermediate := ansi.Cmd(cmd).Final(), ansi.Cmd(cmd).Prefix(), ansi.Cmd(cmd).Intermediate()
	arg := func(i, def int) int {
		if i < len(params) {
			if v := params[i].Param(def); v > 0 {
				return v
			}
		}
		return def
	}
	refuse := func() {
		s.unknown["CSI "+string(rune(prefix))+string(rune(intermediate))+string(rune(final))+" "+params2s(params)]++
	}
	if prefix != 0 || intermediate != 0 {
		s.privateCSI(prefix, intermediate, final, params, refuse)
		return
	}
	// A cursor key that moves up or down stops at a margin only when it starts
	// inside the scroll region.
	switch final {
	case 'A':
		floor := 0
		if s.y >= s.top {
			floor = s.top
		}
		s.move(s.x, max(floor, s.y-arg(0, 1)))
	case 'B':
		ceil := s.h - 1
		if s.y <= s.bottom {
			ceil = s.bottom
		}
		s.move(s.x, min(ceil, s.y+arg(0, 1)))
	case 'C':
		s.move(min(s.w-1, s.x+arg(0, 1)), s.y)
	case 'D':
		s.move(max(0, s.x-arg(0, 1)), s.y)
	case 'E':
		s.move(0, min(s.h-1, s.y+arg(0, 1)))
	case 'F':
		s.move(0, max(0, s.y-arg(0, 1)))
	case 'G', '`':
		s.move(min(s.w-1, arg(0, 1)-1), s.y)
	case 'd':
		s.move(s.x, min(s.h-1, arg(0, 1)-1))
	case 'H', 'f':
		s.move(min(s.w-1, arg(1, 1)-1), min(s.h-1, arg(0, 1)-1))
	case 'g': // TBC: clear the tab stop here (0) or all of them (3)
		switch arg(0, 0) {
		case 0:
			if s.x < len(s.tabs) {
				s.tabs[s.x] = false
			}
		case 3:
			s.tabs = make([]bool, s.w)
		default:
			refuse()
		}
	case 's':
		s.savedX, s.savedY = s.x, s.y
	case 'u':
		s.move(s.savedX, s.savedY)
	case 'J':
		switch arg(0, 0) {
		case 0:
			s.clear(s.x, s.y, s.w, s.y+1)
			s.clear(0, s.y+1, s.w, s.h)
		case 1:
			s.clear(0, s.y, s.x+1, s.y+1)
			s.clear(0, 0, s.w, s.y)
		case 2:
			s.clear(0, 0, s.w, s.h)
		case 3: // erases the scrollback, which the model does not have
		default:
			refuse()
		}
	case 'K':
		switch arg(0, 0) {
		case 0:
			s.clear(s.x, s.y, s.w, s.y+1)
		case 1:
			s.clear(0, s.y, s.x+1, s.y+1)
		case 2:
			s.clear(0, s.y, s.w, s.y+1)
		default:
			refuse()
		}
	case 'X':
		s.clear(s.x, s.y, min(s.w, s.x+arg(0, 1)), s.y+1)
	case '@':
		n := min(arg(0, 1), s.w-s.x)
		row := s.cells[s.y]
		copy(row[s.x+n:], row[s.x:s.w-n])
		s.clear(s.x, s.y, s.x+n, s.y+1)
	case 'P':
		n := min(arg(0, 1), s.w-s.x)
		row := s.cells[s.y]
		copy(row[s.x:], row[s.x+n:])
		s.clear(s.w-n, s.y, s.w, s.y+1)
	case 'L', 'M':
		if s.y < s.top || s.y > s.bottom {
			return
		}
		saved := s.top
		s.top = s.y
		if final == 'L' {
			s.scrollDown(arg(0, 1))
		} else {
			s.scrollUp(arg(0, 1))
		}
		s.top = saved
	case 'S':
		s.scrollUp(arg(0, 1))
	case 'T':
		s.scrollDown(arg(0, 1))
	case 'b':
		if s.x > 0 {
			g := s.cells[s.y][s.x-1]
			for i := 0; i < arg(0, 1); i++ {
				s.print(g, max(1, ansi.StringWidth(g)))
			}
		}
	case 'r':
		s.top, s.bottom = arg(0, 1)-1, min(s.h, arg(1, s.h))-1
		s.move(0, 0)
	case 'm': // colors and attributes: the model keeps text, not style
	case 'n': // a status report request: the terminal answers, no cell changes
	default:
		refuse()
	}
}

func params2s(params ansi.Params) string {
	var parts []string
	for _, p := range params {
		parts = append(parts, strconv.Itoa(p.Param(0)))
	}
	return strings.Join(parts, ";")
}

// privateCSI handles the sequences with a prefix or an intermediate byte. Each
// one the renderer sends is named here with its effect on the screen, or the
// reason it has none; anything else is refused rather than assumed harmless.
func (s *Screen) privateCSI(prefix, intermediate, final byte, params ansi.Params, refuse func()) {
	param := func(i int) int {
		if i < len(params) {
			return params[i].Param(0)
		}
		return 0
	}
	switch {
	case prefix == '?' && intermediate == 0 && final == 'h' && len(params) == 1, prefix == '?' && intermediate == 0 && final == 'l' && len(params) == 1:
		on := final == 'h'
		switch param(0) {
		case 7: // DECAWM: autowrap
			s.noWrap = !on
			if !on {
				s.wrapNext = false
			}
		case 1049: // the alternate screen starts blank; leaving restores a screen the model never saw
			s.clear(0, 0, s.w, s.h)
			s.move(0, 0)
		case 25, 1002, 1003, 1004, 1006, 2004, 2026, 2027, 1000, 1005, 1015, 1016: // cursor visibility, mouse, focus, paste and sync modes: no cell
		default:
			refuse()
		}
	case prefix == '?' && intermediate == 0 && final == 'W' && len(params) == 1 && param(0) == 5:
		s.resetTabs() // DECST8C
	case prefix == '?' && intermediate == '$' && final == 'p', // DECRQM: asks the terminal about a mode
		(prefix == '>' || prefix == '<' || prefix == '?' || prefix == '=') && intermediate == 0 && final == 'u', // keyboard protocol flags
		prefix == '>' && intermediate == 0 && final == 'm',                                                      // xterm key modifier options
		prefix == '>' && intermediate == 0 && (final == 'c' || final == 'q'),                                    // device attributes and version queries
		prefix == 0 && intermediate == ' ' && final == 'q':                                                      // cursor shape
	default:
		refuse()
	}
}

func (s *Screen) clear(x0, y0, x1, y1 int) {
	for y := max(0, y0); y < min(s.h, y1); y++ {
		for x := max(0, x0); x < min(s.w, x1); x++ {
			s.cells[y][x] = ""
		}
	}
}

// row returns one row as text, wide glyphs whole, empty cells as spaces.
func (s *Screen) Row(y int, x0, x1 int) string {
	var b strings.Builder
	for x := x0; x < x1 && x < s.w; x++ {
		c := s.cells[y][x]
		if c == "" {
			if x > 0 && ansi.StringWidth(s.cells[y][x-1]) > 1 {
				continue
			}
			c = " "
		}
		b.WriteString(c)
	}
	return b.String()
}

// text returns a rectangle as lines.
func (s *Screen) Text(x0, y0, x1, y1 int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.textLocked(x0, y0, x1, y1)
}

func (s *Screen) textLocked(x0, y0, x1, y1 int) string {
	var lines []string
	for y := max(0, y0); y < min(s.h, y1); y++ {
		lines = append(lines, s.Row(y, x0, x1))
	}
	return strings.Join(lines, "\n")
}

// contains reports whether text appears on a single row of the screen.
func (s *Screen) Contains(text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for y := 0; y < s.h; y++ {
		if strings.Contains(s.Row(y, 0, s.w), text) {
			return true
		}
	}
	return false
}

// find returns the cell where text starts, or false.
func (s *Screen) Find(text string) (x, y int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for y := 0; y < s.h; y++ {
		line := s.Row(y, 0, s.w)
		if i := strings.Index(line, text); i >= 0 {
			return ansi.StringWidth(line[:i]), y, true
		}
	}
	return 0, 0, false
}

// changedBox compares with an earlier copy and returns the bounding box of the
// cells that differ.
func (s *Screen) ChangedBox(before [][]string) (x0, y0, x1, y1 int, any bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x0, y0, x1, y1 = s.w, s.h, -1, -1
	for y := range s.cells {
		for x := range s.cells[y] {
			if s.cells[y][x] != before[y][x] {
				x0, y0, x1, y1, any = min(x0, x), min(y0, y), max(x1, x), max(y1, y), true
			}
		}
	}
	return
}

func (s *Screen) Snapshot() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]string, len(s.cells))
	for y := range s.cells {
		out[y] = append([]string(nil), s.cells[y]...)
	}
	return out
}

func (s *Screen) UnknownSequences() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for k, v := range s.unknown {
		out[k] = v
	}
	return out
}

// columnsOf returns the columns on row y whose cell is glyph.
func (s *Screen) ColumnsOf(y int, glyph string) []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []int
	for x, c := range s.cells[y] {
		if c == glyph {
			out = append(out, x)
		}
	}
	return out
}

// changedIn reports whether any cell in the rectangle differs from an earlier
// snapshot, and the bounding box of every change on the screen.
func (s *Screen) ChangedIn(before [][]string, x0, y0, x1, y1 int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for y := max(0, y0); y < min(s.h, y1); y++ {
		for x := max(0, x0); x < min(s.w, x1); x++ {
			if s.cells[y][x] != before[y][x] {
				return true
			}
		}
	}
	return false
}

// Cursor is where the terminal's cursor is now.
func (s *Screen) Cursor() (x, y int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.x, s.y
}
