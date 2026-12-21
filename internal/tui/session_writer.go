package tui

import (
	"encoding/json"
	"sync"

	tea "charm.land/bubbletea/v2"
)

// sessionWriter owns serialization and disk I/O. There is one active write and
// one replaceable pending immutable snapshot. An idle/failed writer has no goroutine.
type sessionWriter struct {
	mu              sync.Mutex
	write           func(*sessionSnapshot) error
	sync            func() error // Optional durable checkpoint after the ordered drain.
	pending, latest *sessionSnapshot
	running         bool
	done            chan struct{}
	err             error
	committed       uint64
	active          uint64
	acks            chan sessionAck
}
type sessionAck struct {
	Revision uint64
	Err      error
}

func newSessionWriter(write func(*sessionSnapshot) error) *sessionWriter {
	return &sessionWriter{write: write, acks: make(chan sessionAck, 1)}
}
func (w *sessionWriter) submit(s *sessionSnapshot) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s.revision <= w.committed || s.revision == w.active || (w.pending != nil && s.revision == w.pending.revision) {
		return
	}
	if w.latest != nil && s.revision < w.latest.revision {
		return
	}
	w.latest, w.pending = s, s
	if !w.running {
		w.running = true
		w.done = make(chan struct{})
		go w.run()
	}
}
func (w *sessionWriter) run() {
	for {
		w.mu.Lock()
		s := w.pending
		w.pending = nil
		if s == nil {
			w.running = false
			close(w.done)
			w.mu.Unlock()
			return
		}
		w.active = s.revision
		w.mu.Unlock()
		err := w.write(s)
		w.mu.Lock()
		w.active = 0
		w.err = err
		if err == nil {
			w.committed = s.revision
		}
		// Acknowledgements describe the latest completed write. Coalescing them is
		// safe: committed revisions only increase, and the newest error is retained.
		select {
		case <-w.acks:
		default:
		}
		w.acks <- sessionAck{s.revision, err}
		w.mu.Unlock()
	}
}
func (w *sessionWriter) waitAck() tea.Cmd { return func() tea.Msg { return <-w.acks } }
func (w *sessionWriter) flush(s *sessionSnapshot) (uint64, error) {
	// Explicit flush retries a failed latest revision once; no background retry loop.
	w.mu.Lock()
	needed := w.committed < s.revision
	w.mu.Unlock()
	if needed {
		w.submit(s)
	}
	for {
		w.mu.Lock()
		if !w.running {
			revision, err := w.committed, w.err
			w.mu.Unlock()
			if err == nil && w.sync != nil {
				err = w.sync()
			}
			return revision, err
		}
		done := w.done
		w.mu.Unlock()
		<-done
	}
}

// Immutable tab tree: updating a request copies O(log tabs) nodes, while global
// focus/offset updates share the entire tree. Only the worker walks it to encode.
type sessionTabs struct {
	left, right *sessionTabs
	tab         *sessionTab
	size        int
	encoded     *sessionJSON
}
type sessionJSON struct {
	once sync.Once
	data []byte
	err  error
}
type sessionTab struct {
	Name    string        `json:"name"`
	ID      string        `json:"id,omitempty"`
	Request *savedRequest `json:"request,omitempty"`
}

func buildSessionTabs(tabs []Tab) *sessionTabs {
	if len(tabs) == 1 {
		t := tabs[0]
		return &sessionTabs{tab: &sessionTab{t.Name, t.ID, requestMetadata(layoutOf(t.Host))}, size: 1, encoded: &sessionJSON{}}
	}
	if len(tabs) == 0 {
		return nil
	}
	mid := len(tabs) / 2
	return &sessionTabs{left: buildSessionTabs(tabs[:mid]), right: buildSessionTabs(tabs[mid:]), size: len(tabs), encoded: &sessionJSON{}}
}
func (t *sessionTabs) at(i int) *sessionTab {
	if t.tab != nil {
		return t.tab
	}
	if i < t.left.size {
		return t.left.at(i)
	}
	return t.right.at(i - t.left.size)
}
func (t *sessionTabs) replace(i int, tab *sessionTab) *sessionTabs {
	copy := *t
	copy.encoded = &sessionJSON{}
	if t.tab != nil {
		copy.tab = tab
	} else if i < t.left.size {
		copy.left = t.left.replace(i, tab)
	} else {
		copy.right = t.right.replace(i-t.left.size, tab)
	}
	return &copy
}
func (t *sessionTabs) MarshalJSON() ([]byte, error) {
	t.encoded.once.Do(func() { t.encoded.data, t.encoded.err = t.encode() })
	return t.encoded.data, t.encoded.err
}

func (t *sessionTabs) encode() ([]byte, error) {
	if t.tab != nil {
		return json.Marshal([]*sessionTab{t.tab})
	}
	// Cache leaf records, not every intermediate subtree: only changed requests
	// need struct encoding, without retaining O(tabs*log(tabs)) JSON bytes.
	parts := make([]json.RawMessage, 0, t.size)
	var collect func(*sessionTabs) error
	collect = func(n *sessionTabs) error {
		if n.tab != nil {
			data, err := n.MarshalJSON()
			if err != nil {
				return err
			}
			part := data[1 : len(data)-1] // Each leaf encodes a one-record array.
			parts = append(parts, part)
			return nil
		}
		if err := collect(n.left); err != nil {
			return err
		}
		return collect(n.right)
	}
	if err := collect(t); err != nil {
		return nil, err
	}
	return json.Marshal(parts)
}

type sessionWorkspace struct {
	Environment string       `json:"environment,omitempty"`
	ID          string       `json:"id,omitempty"`
	Name        string       `json:"name"`
	Tabs        *sessionTabs `json:"tabs"`
	Active      int          `json:"active"`
}
type sessionSnapshot struct {
	revision           uint64
	EnvironmentPreview bool                `json:"environment_preview,omitempty"`
	UI                 *savedUI            `json:"ui,omitempty"`
	VimMode            bool                `json:"vim_mode,omitempty"`
	Workspaces         []*sessionWorkspace `json:"workspaces"`
	Active             int                 `json:"active"`
}
