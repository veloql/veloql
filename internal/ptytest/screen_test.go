package ptytest

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func TestScreenModel(t *testing.T) {
	s := NewScreen(10, 4)
	s.Feed([]byte("\x1b[2J\x1b[1;1Hhello\x1b[2;3Hab\x1b[0;31mc\x1b[0m"))
	if got := s.Text(0, 0, 10, 2); got != "hello     \n  abc     " {
		t.Fatalf("after prints: %q", got)
	}
	s.Feed([]byte("\x1b[1;2H\x1b[K"))
	if got := s.Text(0, 0, 10, 1); got != "h         " {
		t.Fatalf("after erase to end of line: %q", got)
	}
	// A sequence split across two reads is applied once, whole.
	s.Feed([]byte("\x1b[3;"))
	s.Feed([]byte("4Hxy"))
	if got := s.Text(0, 2, 10, 3); got != "   xy     " {
		t.Fatalf("split sequence: %q", got)
	}
	// Wide glyphs take two cells and are read back whole.
	s.Feed([]byte("\x1b[4;1H環境z"))
	if got := s.Text(0, 3, 10, 4); got != "環境z      "[:len("環境z")]+"     " {
		t.Fatalf("wide glyphs: %q", got)
	}
	if x, y, ok := s.Find("z"); !ok || x != 4 || y != 3 {
		t.Fatalf("find z = %d,%d,%v, want 4,3", x, y, ok)
	}
	// Scrolling: delete the first line, then insert one.
	s.Feed([]byte("\x1b[1;1H\x1b[M"))
	if got := s.Text(0, 0, 10, 1); got != "  abc     " {
		t.Fatalf("delete line: %q", got)
	}
	s.Feed([]byte("\x1b[1;1H\x1b[L"))
	if got := s.Text(0, 0, 10, 2); got != "          \n  abc     " {
		t.Fatalf("insert line: %q", got)
	}
	before := s.Snapshot()
	s.Feed([]byte("\x1b[2;3HX"))
	if x0, y0, x1, y1, any := s.ChangedBox(before); !any || x0 != 2 || x1 != 2 || y0 != 1 || y1 != 1 {
		t.Fatalf("changed box %d,%d-%d,%d %v", x0, y0, x1, y1, any)
	}
	s.Feed([]byte("\x1b[?9999z"))
	if len(s.UnknownSequences()) == 0 {
		t.Fatal("an unknown sequence went uncounted")
	}
}

func readRendererSession(t *testing.T) []byte {
	t.Helper()
	f, err := os.Open("testdata/renderer-session.bin.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The bytes the renderer sent to a real terminal (testdata/renderer-session.bin.gz,
// 100x30, a launch, a paste and some scrolling, recorded through the PTY run):
// the model understands all of them, reads them the same however the reads are
// cut, and puts the response header's arrow where the renderer meant it.
func TestScreenModelReadsTheRealRendererSession(t *testing.T) {
	data := readRendererSession(t)
	whole := NewScreen(100, 30)
	whole.Feed(data)
	if unknown := whole.UnknownSequences(); len(unknown) != 0 {
		t.Fatalf("the model does not understand %v", unknown)
	}
	if !whole.Contains("Request 0000") {
		t.Fatalf("the session did not draw the tab strip:\n%s", whole.Text(0, 0, 100, 30))
	}
	// Row 5 (index 4) reads "... Response  »" with the arrow in the last two
	// columns: it is drawn after two tabs. Without tab stops it lands in column 85.
	if x, y, ok := whole.Find("»"); !ok || y != 4 || x != 98 {
		row := whole.Text(0, 4, 100, 5)
		t.Fatalf("the response header's arrow is at %d,%d (found %v), want 98,4:\n%s", x, y, ok, row)
	}
	chunked := NewScreen(100, 30)
	for i := 0; i < len(data); i += 61 {
		chunked.Feed(data[i:min(len(data), i+61)])
	}
	if whole.Text(0, 0, 100, 30) != chunked.Text(0, 0, 100, 30) {
		t.Fatal("the same bytes cut into reads gave a different screen")
	}
}

// HT moves to the next tab stop, every 8 columns. This is the renderer's own
// fragment from the response header: erase 14 cells, two tabs, a space, an arrow.
func TestScreenModelTabStops(t *testing.T) {
	s := NewScreen(100, 30)
	s.Feed([]byte("\x1b[5;72H\x1b[38;2;132;137;155m \xc2\xab \x1b[38;2;40;42;57m\xe2\x96\x8f\x1b[38;2;212;215;223;1mResponse\x1b[39;22m\x1b[14X\t\t \x1b[38;2;132;137;155m \xc2\xbb\x1b[K\x1b[m"))
	if x, y, ok := s.Find("»"); !ok || x != 98 || y != 4 {
		t.Fatalf("arrow at %d,%d (found %v), want 98,4", x, y, ok)
	}
	// Stops every 8 columns from the left edge.
	s = NewScreen(20, 3)
	s.Feed([]byte("a\tb\tc"))
	if got := strings.TrimRight(s.Text(0, 0, 20, 1), " "); got != "a       b       c" {
		t.Fatalf("tab stops: %q", got)
	}
	// CSI ? 5 W puts the stops back to every 8 columns (DECST8C), after they
	// were cleared (CSI 3 g) or moved (ESC H).
	s = NewScreen(30, 3)
	s.Feed([]byte("\x1b[3g\x1b[Ha\t"))
	if s.x != 29 {
		t.Fatalf("with every stop cleared a tab goes to the last column, not %d", s.x)
	}
	s.Feed([]byte("\x1b[?5W\r\t"))
	if s.x != 8 {
		t.Fatalf("after CSI ? 5 W the first stop is column 8, not %d", s.x)
	}
	s.Feed([]byte("\x1b[1;4H\x1bH\r\t"))
	if s.x != 3 {
		t.Fatalf("a stop set with ESC H at column 3 was not used: %d", s.x)
	}
	s.Feed([]byte("\x1b[?5W\r\t"))
	if s.x != 8 || len(s.UnknownSequences()) != 0 {
		t.Fatalf("CSI ? 5 W did not clear the stop at 3: %d, unknown %v", s.x, s.UnknownSequences())
	}
}

// ESC M moves the cursor up one row; only on the top margin does the region
// scroll down.
func TestScreenModelReverseIndex(t *testing.T) {
	s := NewScreen(10, 6)
	for y := 1; y <= 6; y++ {
		s.Feed([]byte(fmt.Sprintf("\x1b[%d;1H%d", y, y)))
	}
	s.Feed([]byte("\x1b[2;5r\x1b[4;1H\x1bM")) // a region of rows 2 to 5; the cursor on row 4
	if s.y != 2 || strings.TrimSpace(s.Text(0, 0, 10, 6)) != "1         \n2         \n3         \n4         \n5         \n6" {
		t.Fatalf("ESC M inside the region scrolled it or missed the row: cursor row %d\n%s", s.y, s.Text(0, 0, 10, 6))
	}
	s.Feed([]byte("\x1b[2;1H\x1bM")) // on the top margin: the region scrolls down
	if got := s.Text(0, 0, 10, 6); got != "1         \n          \n2         \n3         \n4         \n6         " || s.y != 1 {
		t.Fatalf("ESC M on the top margin: cursor row %d\n%s", s.y, got)
	}
	s.Feed([]byte("\x1b[r\x1b[1;1H\x1bM")) // no region, row 1: the screen scrolls down
	if got := s.Text(0, 0, 10, 2); got != "          \n1         " {
		t.Fatalf("ESC M on the first row: %q", got)
	}
}

// Autowrap: the renderer writes the last cell of the status bar with autowrap
// off ("hel", then "p" between CSI ? 7 l and CSI ? 7 h). With autowrap on, a
// glyph in the last column leaves the cursor pending and the next glyph starts
// the next row.
func TestScreenModelAutowrap(t *testing.T) {
	s := NewScreen(100, 30)
	s.Feed([]byte("\x1b[30;75H\x1b[38;2;132;137;155mVim OFF \xc2\xb7 F6 URL \xc2\xb7 F1 hel\x1b[?7lp\x1b[?7h\x1b[m\x1b[6;50Hx"))
	if got := s.Text(74, 29, 100, 30); got != "Vim OFF · F6 URL · F1 help" || s.Contains("\nx") {
		t.Fatalf("status bar %q", got)
	}
	if x, y, ok := s.Find("x"); !ok || x != 49 || y != 5 {
		t.Fatalf("the glyph after the status bar is at %d,%d", x, y)
	}
	s = NewScreen(5, 3)
	s.Feed([]byte("abcde"))
	if s.y != 0 || s.x != 4 {
		t.Fatalf("a full row moved the cursor to %d,%d before the next glyph", s.x, s.y)
	}
	s.Feed([]byte("f"))
	if got := s.Text(0, 0, 5, 2); got != "abcde\nf    " {
		t.Fatalf("autowrap: %q", got)
	}
	// Cursor movement ends the pending wrap.
	s = NewScreen(5, 3)
	s.Feed([]byte("abcde\x1b[Dz"))
	if got := s.Text(0, 0, 5, 2); got != "abcze\n     " {
		t.Fatalf("move after a full row: %q", got)
	}
	// Autowrap off overwrites the last cell.
	s = NewScreen(5, 3)
	s.Feed([]byte("\x1b[?7labcdef"))
	if got := s.Text(0, 0, 5, 2); got != "abcdf\n     " {
		t.Fatalf("autowrap off: %q", got)
	}
}

// Nothing the model does not know is waved through: a sequence that could move
// a cell is counted, so a run that met one refuses to report.
func TestScreenModelRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, seq := range []string{
		"\x1b[4h",                // insert mode
		"\x1b[?12h",              // blinking cursor: harmless in a terminal, but not named
		"\x1b[?7;25h",            // several modes at once
		"\x1b[?6W",               // a tab sequence that is not DECST8C
		"\x1b[2g",                // a tab clear that is not known
		"\x1b[1;2t",              // window operations
		"\x1bc",                  // full reset
		"\x1b[7J",                // a clear that is not defined
		"\x1b[3K",                //
		"\x1b[?9999z",            //
		"\x0b",                   // vertical tab
		"\x1b[>5W",               // prefix on a known final
		"\x1b[5 s",               // intermediate on a known final
		"\x1b]7;file:///tmp\x07", // an OSC that is not named
		"\x1b]1337;File=x\x07",   //
		"\x1bPq\x1b\\",           // DCS
		"\x1b_Gi=1\x1b\\",        // APC (kitty graphics)
	} {
		s := NewScreen(10, 3)
		s.Feed([]byte(seq))
		if len(s.UnknownSequences()) == 0 {
			t.Errorf("%q was waved through", seq)
		}
	}
}

// A glyph cut by a read waits for its bytes: the decoder would otherwise join
// the cut bytes to the glyph before them.
func TestScreenModelSplitGlyph(t *testing.T) {
	s := NewScreen(10, 2)
	s.Feed([]byte("\u2581\u2581\xe2"))
	s.Feed([]byte("\x96\x81|"))
	if got := s.Text(0, 0, 10, 1); got != "\u2581\u2581\u2581|      " {
		t.Fatalf("a glyph cut across reads: %q", got)
	}
}

// The OSC the renderer sends changes no cell and is not an error; zero-width
// glyphs are counted and kept, not dropped.
func TestScreenModelNamedOSCAndZeroWidthGlyphs(t *testing.T) {
	s := NewScreen(10, 2)
	s.Feed([]byte("\x1b]22;default\x1b\\\x1b]2;title\x07\x1b]8;;http://x\x1b\\"))
	if len(s.UnknownSequences()) != 0 {
		t.Fatalf("named OSC refused: %v", s.UnknownSequences())
	}
	s.Feed([]byte("a\u200db"))
	if s.zeroWidth != 1 || s.cells[0][0] != "a\u200d" || s.cells[0][1] != "b" {
		t.Fatalf("zero-width joiner: count=%d cells=%q", s.zeroWidth, s.cells[0][:2])
	}
}

// A zero-width glyph after a glyph in the last column (autowrap pending, the
// cursor still on that column) belongs to that glyph, not to the one before it.
func TestScreenModelZeroWidthGlyphAfterTheLastColumn(t *testing.T) {
	s := NewScreen(4, 2)
	s.Feed([]byte("abcd\u200d"))
	if s.zeroWidth != 1 || s.cells[0][3] != "d\u200d" || s.cells[0][2] != "c" {
		t.Fatalf("zero-width after the last column: count=%d cells=%q", s.zeroWidth, s.cells[0])
	}
	// A wide glyph ending in the last column: the mark joins its leading cell.
	w := NewScreen(4, 2)
	w.Feed([]byte("ab\u4e2d"))
	w.print("\u200d", 0) // the decoder joins a mark to a wide glyph; the model must too when it is handed one
	if w.zeroWidth != 1 || w.cells[0][2] != "\u4e2d\u200d" || w.cells[0][3] != "" || w.cells[0][1] != "b" {
		t.Fatalf("zero-width after a wide glyph in the last columns: count=%d cells=%q", w.zeroWidth, w.cells[0])
	}
}

// A combining mark with no base is kept as a cell of its own at the cursor,
// which does not move (x/vt does the same); it is not dropped.
func TestScreenModelLeadingCombiningMarkIsKept(t *testing.T) {
	s := NewScreen(6, 2)
	s.Feed([]byte("\u0301"))
	if s.zeroWidth != 1 || s.cells[0][0] != "\u0301" || s.x != 0 {
		t.Fatalf("leading mark: count=%d cells=%q x=%d", s.zeroWidth, s.cells[0], s.x)
	}
	// After a blank cell it is still its own cell, at the cursor.
	s.Feed([]byte("a\x1b[3G\u0301"))
	if s.cells[0][0] != "a" || s.cells[0][2] != "\u0301" || s.cells[0][1] != "" {
		t.Fatalf("mark after a gap: cells=%q", s.cells[0])
	}
}

// A zero-width glyph after a wide glyph in the middle of a line joins the
// wide glyph's leading cell; its trailing cell is empty, as with autowrap
// pending at the last column.
func TestScreenModelZeroWidthAfterAWideGlyphMidLine(t *testing.T) {
	w := NewScreen(8, 2)
	w.Feed([]byte("a中"))
	w.print("‍", 0)
	w.Feed([]byte("b"))
	if w.cells[0][1] != "中‍" || w.cells[0][2] != "" || w.cells[0][3] != "b" {
		t.Fatalf("cells=%q, want the joiner kept with 中 and b after it", w.cells[0])
	}
}
