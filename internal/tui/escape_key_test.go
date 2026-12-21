package tui

import (
	"context"
	"io"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

// A read that is only ESC is the Esc key: a terminal writes each escape
// sequence in one write, so the reader does not wait out the escape timeout
// (50 ms) for more bytes. Terminals without the Kitty keyboard protocol,
// Terminal.app among them, send Esc this way. Sequences in one read still
// decode whole, and ESC before any byte that cannot open a sequence is Alt.
func TestALoneEscIsTheEscKeyAtOnce(t *testing.T) {
	t.Parallel()
	r, w := io.Pipe()
	reader := uv.NewTerminalReader(r, "xterm-256color")
	reader.EscTimeout = 5 * time.Second // anything waiting for it fails below
	events := make(chan uv.Event, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reader.StreamEvents(ctx, events)
	next := func(input string) uv.Event {
		t.Helper()
		go w.Write([]byte(input))
		for {
			select {
			case ev := <-events:
				if _, end := ev.(uv.InputBatchEndEvent); end {
					continue
				}
				return ev
			case <-time.After(time.Second):
				t.Fatalf("%q: no event within a second", input)
				return nil
			}
		}
	}
	for _, c := range []struct {
		input string
		want  uv.Key
	}{
		{"\x1b", uv.Key{Code: uv.KeyEscape}},
		{"\x1b[A", uv.Key{Code: uv.KeyUp}},
		{"\x1ba", uv.Key{Code: 'a', Mod: uv.ModAlt}},
		{"\x1b", uv.Key{Code: uv.KeyEscape}},
	} {
		ev := next(c.input)
		key, ok := ev.(uv.KeyPressEvent)
		if !ok || key.Code != c.want.Code || key.Mod != c.want.Mod {
			t.Fatalf("%q: %#v, want %#v", c.input, ev, c.want)
		}
	}
	// A sequence cut after its introducer still waits for the rest: F1 as
	// SS3 P across two reads.
	w.Write([]byte("\x1bO"))
	if ev := next("P"); ev != (uv.KeyPressEvent{Code: uv.KeyF1}) {
		t.Fatalf("SS3 P across reads: %#v, want F1", ev)
	}
}
