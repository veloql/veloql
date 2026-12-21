package tea

// VeloQL patch tests: programs started WithoutRenderer paint themselves, so
// Bubble Tea must not wake them with a frame ticker, must write queued
// sequences as each message finishes, and must say where each terminal read's
// input ends.

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type selfPaintingModel struct {
	program *Program
	output  *lockedBuffer
	log     []string
	ticker  bool
	written string
}

type probeMsg struct{}

func (m *selfPaintingModel) Init() Cmd { return nil }

func (m *selfPaintingModel) Update(msg Msg) (Model, Cmd) {
	switch msg := msg.(type) {
	case KeyPressMsg:
		m.log = append(m.log, "key "+msg.String())
		m.ticker = m.program.ticker != nil
		if msg.String() == "q" {
			return m, Quit
		}
	case InputBatchEndMsg:
		m.log = append(m.log, "batch end")
		if len(m.log) > 1 {
			return m, Quit
		}
	case probeMsg:
		m.written = m.output.String()
		return m, Quit
	}
	return m, nil
}

func (m *selfPaintingModel) View() View { return View{} }

func runSelfPainting(t *testing.T, input string, send ...Msg) *selfPaintingModel {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	out := &lockedBuffer{}
	m := &selfPaintingModel{output: out}
	opts := []ProgramOption{WithContext(ctx), WithOutput(out), WithoutRenderer()}
	if input != "" {
		opts = append(opts, WithInput(strings.NewReader(input)))
	} else {
		opts = append(opts, WithInput(nil))
	}
	p := NewProgram(m, opts...)
	m.program = p
	for _, msg := range send {
		go p.Send(msg)
	}
	if _, err := p.Run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	return m
}

// The reader announces itself with a batch end before any input, so the
// program knows from the first event on that batch ends will come.
func TestWithoutRendererReportsTheEndOfEachInputRead(t *testing.T) {
	m := runSelfPainting(t, "ab")
	want := []string{"batch end", "key a", "key b", "batch end"}
	if strings.Join(m.log, ", ") != strings.Join(want, ", ") {
		t.Fatalf("messages = %q, want %q", m.log, want)
	}
}

func TestWithoutRendererRunsNoFrameTicker(t *testing.T) {
	m := runSelfPainting(t, "q")
	if m.ticker {
		t.Fatal("a program without a renderer started the frame ticker")
	}
}

func TestWithoutRendererWritesQueuedSequencesAfterEachMessage(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	out := &lockedBuffer{}
	m := &selfPaintingModel{output: out}
	p := NewProgram(m, WithContext(ctx), WithOutput(out), WithInput(nil), WithoutRenderer())
	m.program = p
	go func() {
		p.Send(RawMsg{Msg: "\x1b]0;title\x07"})
		p.Send(probeMsg{})
	}()
	if _, err := p.Run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(m.written, "\x1b]0;title\x07") {
		t.Fatalf("output before the next message = %q, want the raw sequence", m.written)
	}
}

type countingModel struct {
	views   atomic.Int32
	release chan struct{}
	seen    int
}

func (m *countingModel) Init() Cmd { return nil }

func (m *countingModel) Update(msg Msg) (Model, Cmd) {
	if _, ok := msg.(probeMsg); ok {
		m.seen++
		if m.seen == 1 {
			<-m.release // hold the loop while the next messages queue up
		}
		if m.seen == 3 {
			return m, Quit
		}
	}
	return m, nil
}

func (m *countingModel) View() View { m.views.Add(1); return NewView("") }

// VeloQL patch: the event loop renders once after the messages already
// waiting, not after each of them; every message is still applied in order.
func TestRenderWaitsForMessagesAlreadyQueued(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	m := &countingModel{release: make(chan struct{})}
	p := NewProgram(m, WithContext(ctx), WithOutput(&lockedBuffer{}), WithInput(nil), WithoutRenderer())
	go func() {
		p.Send(probeMsg{})
		p.Send(probeMsg{}) // queued while the first is applied
		p.Send(probeMsg{})
		close(m.release)
	}()
	if _, err := p.Run(); err != nil {
		t.Fatalf("run: %v", err)
	}
	if m.seen != 3 {
		t.Fatalf("applied %d messages, want 3", m.seen)
	}
	// The initial render, then none while two messages wait, then the end.
	if v := m.views.Load(); v > 3 {
		t.Fatalf("%d views for 3 messages that arrived together, want at most 3", v)
	}
}
