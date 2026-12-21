package uv

import (
	"bytes"
	"strings"
	"testing"
)

// VeloQL patch: Flush moves the cursor to the position set for this frame and
// writes that move now, not at the start of the next frame's output.
func TestTerminalScreenFlushWritesTheCursorMove(t *testing.T) {
	var out bytes.Buffer
	s := NewTerminalScreen(&out, []string{"TERM=xterm-256color"})
	s.Resize(20, 4)
	s.EnterAltScreen()
	NewStyledString("probe").Draw(s, s.Bounds())
	s.Render()
	s.SetCursorPosition(5, 2)
	s.ShowCursor()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "\x1b[3;6H") {
		t.Fatalf("first flush did not move the cursor to row 3, column 6: %q", got)
	}
	out.Reset()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("a flush with nothing new wrote %q", out.String())
	}
}

type writeCounter struct{ calls int }

func (w *writeCounter) Write(p []byte) (int, error) { w.calls++; return len(p), nil }

// VeloQL patch: a frame with nothing to write makes no write call. An empty
// write is still a system call to the terminal for every unchanged frame.
func TestTerminalScreenFlushOfNothingMakesNoWrite(t *testing.T) {
	var out writeCounter
	s := NewTerminalScreen(&out, []string{"TERM=xterm-256color"})
	s.Resize(20, 4)
	s.EnterAltScreen()
	NewStyledString("probe").Draw(s, s.Bounds())
	s.Render()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	out.calls = 0
	s.Render()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.calls != 0 {
		t.Fatalf("an unchanged frame made %d write calls, want 0", out.calls)
	}
}

// VeloQL patch: Render copies only the rows SetCell changed into the render
// buffer, so a one-character change costs one row, not the whole screen.
func TestTerminalScreenRenderCopiesOnlyChangedRows(t *testing.T) {
	var out bytes.Buffer
	s := NewTerminalScreen(&out, []string{"TERM=xterm-256color"})
	s.Resize(20, 4)
	s.EnterAltScreen()
	NewStyledString("probe\nsecond\nthird").Draw(s, s.Bounds())
	s.Render()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	s.SetCell(1, 1, &Cell{Content: "X", Width: 1})
	s.Render()
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if s.copied > 20 {
		t.Fatalf("a one-cell change copied %d cells, want at most one row (20)", s.copied)
	}
	if !strings.Contains(out.String(), "X") {
		t.Fatalf("the change was not written: %q", out.String())
	}
	if got := s.rbuf.CellAt(1, 1); got == nil || got.Content != "X" {
		t.Fatalf("render buffer cell 1,1 = %+v, want X", got)
	}
	if got := s.rbuf.CellAt(0, 2); got == nil || got.Content != "t" {
		t.Fatalf("render buffer kept row 2 as %+v, want its t", got)
	}
}
