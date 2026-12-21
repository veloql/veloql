package tui

import (
	tea "charm.land/bubbletea/v2"

	ed "github.com/veloql/veloql/internal/editor"
)

// startingEditor is the client of a Neovim that is still starting. The
// launcher draws its first frame before Neovim is ready (decision
// 2026-11-22): each method waits until the start has finished, then runs on
// the real client, so the event loop first blocks at its first editor call
// and Bubble Tea keeps the input that arrives meanwhile, in order. A failed
// start fails every call with its error.
type startingEditor struct {
	ready  chan struct{}
	client editor // set before ready closes
	err    error
}

func newStartingEditor() *startingEditor { return &startingEditor{ready: make(chan struct{})} }

// finish publishes the started client, or the error that stopped it.
func (s *startingEditor) finish(client editor, err error) {
	s.client, s.err = client, err
	close(s.ready)
}

func (s *startingEditor) get() (editor, error) {
	<-s.ready
	return s.client, s.err
}

// starting reports, without waiting, whether the start is still running.
func (s *startingEditor) starting() bool {
	select {
	case <-s.ready:
		return false
	default:
		return true
	}
}

func (s *startingEditor) Call(fn ed.Fn, result interface{}, args ...interface{}) error {
	c, err := s.get()
	if err != nil {
		return err
	}
	return c.Call(fn, result, args...)
}

func (s *startingEditor) CallOrLater(fn ed.Fn, result interface{}, later func(error), args ...interface{}) error {
	c, err := s.get()
	if err != nil {
		return err
	}
	return c.CallOrLater(fn, result, later, args...)
}

func (s *startingEditor) Post(fn ed.Fn, args ...interface{}) {
	if c, err := s.get(); err == nil {
		c.Post(fn, args...)
	}
}

func (s *startingEditor) Input(keys string) (int, error) {
	c, err := s.get()
	if err != nil {
		return 0, err
	}
	return c.Input(keys)
}

func (s *startingEditor) InputMouse(button, action, modifier string, grid, row, col int) error {
	c, err := s.get()
	if err != nil {
		return err
	}
	return c.InputMouse(button, action, modifier, grid, row, col)
}

func (s *startingEditor) NewBatch() editorBatch {
	c, err := s.get()
	if err != nil {
		return failedBatch{err}
	}
	return c.NewBatch()
}

func (s *startingEditor) Close() error {
	c, err := s.get()
	if err != nil {
		return nil
	}
	return c.Close()
}

// The optional capabilities of the real client (editor.Client), forwarded
// once it exists; without them the host behaves as for a client that lacks
// them.

func (s *startingEditor) Settle(literal bool) bool {
	c, _ := s.get()
	if settler, ok := c.(interface{ Settle(bool) bool }); ok {
		return settler.Settle(literal)
	}
	return true
}

func (s *startingEditor) Settled() <-chan struct{} {
	c, _ := s.get()
	if settled, ok := c.(interface{ Settled() <-chan struct{} }); ok {
		return settled.Settled()
	}
	return nil
}

func (s *startingEditor) TakeResync() bool {
	c, _ := s.get()
	r, ok := c.(interface{ TakeResync() bool })
	return ok && r.TakeResync()
}

func (s *startingEditor) FinalSaveDeferred(literal bool) bool {
	c, _ := s.get()
	if d, ok := c.(interface{ FinalSaveDeferred(bool) bool }); ok {
		return d.FinalSaveDeferred(literal)
	}
	return true
}

func (s *startingEditor) WaitDeferredRequests() bool {
	c, _ := s.get()
	if w, ok := c.(interface{ WaitDeferredRequests() bool }); ok {
		return w.WaitDeferredRequests()
	}
	return true
}

type failedBatch struct{ err error }

func (failedBatch) Call(ed.Fn, interface{}, ...interface{}) {}
func (failedBatch) TryResizeUI(int, int)                    {}
func (b failedBatch) Execute() error                        { return b.err }

// editorStartFinished reports the end of a start the launcher did not wait
// for; a failure ends the program, and main reports it.
type editorStartFinished struct{ err error }

// waitEditorStart delivers editorStartFinished once a start the launcher did
// not wait for ends, or is nil when there is none.
func (m *Model) waitEditorStart() tea.Cmd {
	if !m.deferUntilStarted {
		return nil
	}
	s := m.neovimEditor.client.(*startingEditor)
	return func() tea.Msg {
		_, err := s.get()
		return editorStartFinished{err}
	}
}

// deferUntilEditorStarted keeps msg, in order, until the start has finished:
// every message may call the editor, and the loop must not block while the
// first frames are drawn. A resize applies to the painted size at once. When
// the start finishes, the kept messages run as they arrived; a failed start
// ends the program.
func (m *Model) deferUntilEditorStarted(msg tea.Msg) tea.Cmd {
	finished, ok := msg.(editorStartFinished)
	if !ok {
		if size, resize := msg.(tea.WindowSizeMsg); resize {
			if m.startupSize == nil {
				m.startupSize = &[2]int{m.width, m.height}
			}
			m.width, m.height = size.Width, size.Height
		}
		m.startupDeferred = append(m.startupDeferred, msg)
		return nil
	}
	m.deferUntilStarted = false
	deferred := m.startupDeferred
	m.startupDeferred = nil
	if finished.err != nil {
		m.editorStartErr = finished.err
		return tea.Quit
	}
	if m.startupSize != nil {
		// The deferred resize then runs as the resize it was.
		m.width, m.height = m.startupSize[0], m.startupSize[1]
		m.startupSize = nil
	}
	cmds := make([]tea.Cmd, 0, len(deferred)+1)
	for _, msg := range deferred {
		_, cmd := m.Update(msg)
		cmds = append(cmds, cmd)
	}
	if len(deferred) == 0 {
		cmds = append(cmds, m.syncNeovimEditor())
	}
	return tea.Batch(cmds...)
}

// editorStarting reports whether the editor's Neovim is still starting.
func (p *neovimEditor) editorStarting() bool {
	s, ok := p.client.(*startingEditor)
	return ok && s.starting()
}

// EditorStartError is the error that stopped the editor's start, if any.
func (m *Model) EditorStartError() error { return m.editorStartErr }

// editorStartGate, when set by a test, runs before the start goroutine starts
// Neovim, so a test can hold the start.
var editorStartGate func()
