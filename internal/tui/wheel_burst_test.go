package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// wheelCounter counts the wheel events its model has applied.
type wheelCounter struct {
	*Model
	wheels atomic.Int64
}

func (w *wheelCounter) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := w.Model.Update(msg)
	if _, ok := msg.(tea.MouseWheelMsg); ok {
		w.wheels.Add(1)
	}
	return w, cmd
}

// runWheelBurst runs m on Bubble Tea's event loop with a pipe as the terminal
// and writes count SGR wheel-downs at (x, y), then one wheel-up, in a single
// write, as a trackpad swipe and its reversal reach a terminal program. The
// input reader decodes them and marks where each read ends, so the program
// applies every event and paints once per read, as in production. It returns
// the time from the write to the last wheel applied, and stops the program.
// A limit above zero fails the test when that time exceeds it; race builds
// pass zero, since their instrumentation slows rendering on purpose.
func runWheelBurst(t *testing.T, m *Model, x, y, count int, limit time.Duration) time.Duration {
	t.Helper()
	input, terminal := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	counter := &wheelCounter{Model: m}
	program := NewProgram(counter, tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithWindowSize(m.width, m.height), tea.WithoutSignals())
	done := make(chan error, 1)
	go func() { _, err := program.Run(); done <- err }()
	down := fmt.Sprintf("\x1b[<65;%d;%dM", x+1, y+1)
	up := fmt.Sprintf("\x1b[<64;%d;%dM", x+1, y+1)
	burst := strings.Repeat(down, count) + up
	started := time.Now()
	go io.WriteString(terminal, burst)
	deadline := time.Now().Add(30 * time.Second)
	for counter.wheels.Load() < int64(count+1) {
		if time.Now().After(deadline) {
			t.Fatalf("applied %d of %d wheels", counter.wheels.Load(), count+1)
		}
		time.Sleep(time.Millisecond)
	}
	elapsed := time.Since(started)
	program.Send(tea.QuitMsg{})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	terminal.Close()
	if limit > 0 && elapsed > limit {
		t.Fatalf("input drained too slowly: %s for %d wheels plus reversal", elapsed, count)
	}
	return elapsed
}

// Verification for the merged paint: tab-strip wheel bursts through the real
// event loop and input reader, in SGR and X10, at 200 and 2000 tabs, over
// tabs, gaps, controls and strip padding, with immediate reversals and both
// axes, and no capability replies (the pipe never answers). Each event moves
// one tab index; selection and focus stay.
func TestProgramTabWheelBurstsMoveOneIndexPerEvent(t *testing.T) {
	for _, count := range []int{200, 2000} {
		for _, protocol := range []string{"SGR", "X10"} {
			t.Run(fmt.Sprintf("%d/%s", count, protocol), func(t *testing.T) {
				m := manyTabsModel(count)
				m.tabOffset = m.maxTabOffset() / 2
				active, focus := m.current().Active, m.focus
				wheel := func(button, x, y int) string {
					if protocol == "SGR" {
						return fmt.Sprintf("\x1b[<%d;%d;%dM", button, x+1, y+1)
					}
					return string([]byte{27, '[', 'M', byte(button + 32), byte(x + 33), byte(y + 33)})
				}
				// down, up, left, right: +1, -1, -1, +1 tab index.
				steps := map[int]int{65: 1, 64: -1, 66: -1, 67: 1}
				var chunks []string
				var events []int
				var chunk strings.Builder
				side := m.sidebarWidth()
				for i := 0; i < 400; i++ {
					button := 65
					switch {
					case i%50 >= 30 && i%50 < 45:
						button = 64 // reversal mid-burst
					case i%17 == 0:
						button = 66
					case i%19 == 0:
						button = 67
					}
					x := side + (i*7)%(m.width-side) // tabs, gaps, controls, padding
					chunk.WriteString(wheel(button, x, 0))
					events = append(events, button)
					if i%97 == 96 {
						chunks = append(chunks, chunk.String())
						chunk.Reset()
					}
				}
				chunks = append(chunks, chunk.String())
				want := m.tabOffset
				for _, button := range events {
					want = min(max(0, want+steps[button]), m.maxTabOffset())
				}

				input, terminal := io.Pipe()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				counter := &wheelCounter{Model: m}
				program := NewProgram(counter, tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithWindowSize(m.width, m.height), tea.WithoutSignals())
				done := make(chan error, 1)
				go func() { _, err := program.Run(); done <- err }()
				go func() {
					for _, c := range chunks {
						io.WriteString(terminal, c)
					}
				}()
				deadline := time.Now().Add(30 * time.Second)
				for counter.wheels.Load() < int64(len(events)) {
					if time.Now().After(deadline) {
						t.Fatalf("applied %d of %d wheels", counter.wheels.Load(), len(events))
					}
					time.Sleep(time.Millisecond)
				}
				program.Send(tea.QuitMsg{})
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				terminal.Close()
				if m.tabOffset != want {
					t.Fatalf("tab offset %d after %d wheels, want %d (one index per event)", m.tabOffset, len(events), want)
				}
				if m.current().Active != active || m.focus != focus {
					t.Fatalf("wheels changed selection %d->%d or focus %v->%v", active, m.current().Active, focus, m.focus)
				}
			})
		}
	}
}
