package tui

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestTerminalLongMouseBurstAcrossReadBoundary(t *testing.T) {
	t.Parallel()
	for _, protocol := range []string{"X10", "SGR"} {
		t.Run(protocol, func(t *testing.T) {
			down, up := []byte("\x1b[<65;95;10M"), []byte("\x1b[<64;95;10M")
			if protocol == "X10" {
				down = []byte{27, '[', 'M', 97, 127, 42}
				up = []byte{27, '[', 'M', 96, 127, 42}
			}
			data := append(bytes.Repeat(down, 700), up...)
			reader := uv.NewTerminalReader(bytes.NewReader(data), "xterm-256color")
			events := make(chan uv.Event, len(data))
			if err := reader.StreamEvents(context.Background(), events); err != nil {
				t.Fatal(err)
			}
			close(events)
			wheelCount, keys := 0, 0
			var last uv.MouseButton
			for event := range events {
				switch event := event.(type) {
				case uv.MouseWheelEvent:
					wheelCount++
					last = event.Mouse().Button
				case uv.KeyPressEvent:
					keys++
				default:
					t.Logf("unexpected input event: %T %v", event, event)
				}
			}
			if wheelCount != 701 || keys != 0 || last != uv.MouseWheelUp {
				t.Fatalf("split wheel burst: wheels=%d keys=%d last=%v; want 701 wheels, no keys, final up", wheelCount, keys, last)
			}
		})
	}
}

func TestTerminalMixedWheelsPreserveTargetsAcrossReadBoundaries(t *testing.T) {
	t.Parallel()
	for _, protocol := range []string{"SGR", "X10"} {
		t.Run(protocol, func(t *testing.T) {
			var data bytes.Buffer
			buttons := []uv.MouseButton{uv.MouseWheelUp, uv.MouseWheelDown, uv.MouseWheelLeft, uv.MouseWheelRight}
			for i := 0; i < 1000; i++ {
				x, y, button := (i*31)%180+1, (i*7)%80+1, 64+i%4
				if protocol == "SGR" {
					fmt.Fprintf(&data, "\x1b[<%d;%d;%dM", button, x, y)
				} else {
					data.Write([]byte{27, '[', 'M', byte(button + 32), byte(x + 32), byte(y + 32)})
				}
			}
			reader := uv.NewTerminalReader(bytes.NewReader(data.Bytes()), "xterm-256color")
			events := make(chan uv.Event, 2000)
			if err := reader.StreamEvents(context.Background(), events); err != nil {
				t.Fatal(err)
			}
			close(events)
			index := 0
			for event := range events {
				wheel, ok := event.(uv.MouseWheelEvent)
				if !ok {
					t.Fatalf("mouse stream became %T after %d events", event, index)
				}
				point := wheel.Mouse()
				if point.X != (index*31)%180 || point.Y != (index*7)%80 || point.Button != buttons[index%4] {
					t.Fatalf("event %d lost its original target/direction: %+v", index, point)
				}
				index++
			}
			if index != 1000 {
				t.Fatalf("lost mixed input: got %d wheels", index)
			}
		})
	}
}
