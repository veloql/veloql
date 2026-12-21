package tui

import (
	"strings"

	"github.com/veloql/veloql/internal/composer"
	ed "github.com/veloql/veloql/internal/editor"
)

// The host's copy of each Query. Neovim sends the full text the
// first time and then only the line edits since its last publish; the host
// applies them here, on the RPC goroutine, and parses the result on a worker,
// so neither the edit's transfer nor its parse grows with the document on the
// Update loop.

// queryEdit replaces the 0-based lines [First, Last) with Lines, as Neovim's
// on_lines reports a change.
type queryEdit struct {
	First int      `msgpack:"first"`
	Last  int      `msgpack:"last"`
	Lines []string `msgpack:"lines"`
}

// queryDocument is the host's copy of one Query buffer. version is Neovim's
// content version of the text; -1 until a full text has arrived.
type queryDocument struct {
	text    string // valid unless stale; build it with textNow
	stale   bool
	lines   []string
	version int
}

func newQueryDocument() *queryDocument { return &queryDocument{version: -1} }

// update applies one publish. It reports false when the edits are based on a
// version the copy does not hold, which leaves the copy unchanged.
func (d *queryDocument) update(full bool, text string, base, version int, edits []queryEdit) bool {
	if full {
		d.text, d.stale, d.lines, d.version = text, false, strings.Split(text, "\n"), version
		return true
	}
	if base != d.version {
		return false
	}
	lines := d.lines
	for _, e := range edits {
		if e.First < 0 || e.First > e.Last || e.Last > len(lines) {
			return false
		}
		tail := len(lines) - e.Last
		grown := e.First + len(e.Lines) + tail
		if grown > cap(lines) {
			next := make([]string, grown, grown+grown/4)
			copy(next, lines[:e.First])
			copy(next[e.First+len(e.Lines):], lines[e.Last:])
			lines = next
		} else {
			old := len(lines)
			lines = lines[:grown]
			copy(lines[e.First+len(e.Lines):], lines[e.Last:old])
		}
		copy(lines[e.First:], e.Lines)
	}
	// The text is joined later, once, by the parser (textNow): joining here
	// copied the whole document for every key, on the RPC reader.
	d.lines, d.version, d.text, d.stale = lines, version, "", true
	return true
}

// offerState hands a state to the parser. A state still waiting when a newer
// one arrives is dropped: only the latest reaches the Update loop.
func (p *neovimEditor) offerState(s editorState) {
	p.parseMu.Lock()
	p.parsePending = &s
	if p.parsing {
		p.parseMu.Unlock()
		return
	}
	p.parsing = true
	p.parseMu.Unlock()
	go p.parseStates()
}

// parseStates parses each offered state's Query off the Update loop and
// delivers it, unless a newer state arrived meanwhile. It exits when none is
// waiting.
func (p *neovimEditor) parseStates() {
	var last *composer.Syntax
	for {
		p.parseMu.Lock()
		s := p.parsePending
		p.parsePending = nil
		if s == nil {
			p.parsing = false
			p.parseMu.Unlock()
			return
		}
		p.parseMu.Unlock()
		if s.queryDoc != nil {
			// Build the text for this state only. If the document has moved
			// on, the state for the newer version is already being offered.
			p.queryMu.Lock()
			current := s.queryDoc.version == s.queryVersion
			if current {
				s.QueryText = s.queryDoc.textNow()
			}
			p.queryMu.Unlock()
			if !current {
				continue
			}
			s.queryDoc = nil
		}
		if last == nil || last.Text != s.QueryText {
			last = parseQuerySyntax(s.QueryText)
		}
		s.Syntax = last
		p.parseMu.Lock()
		stale := p.parsePending != nil
		p.parseMu.Unlock()
		if stale {
			continue
		}
		select {
		case <-p.states:
		default:
		}
		p.states <- *s
	}
}

// republishQuery asks Neovim for the Query's full text after the host's copy
// fell out of step with the edits.
func (p *neovimEditor) republishQuery(path string) {
	if p.client != nil {
		p.client.Post(ed.FnRepublishQuery, path)
	}
}

// textNow returns the document's text, joining its lines if an edit made it
// stale. The caller holds queryMu.
func (d *queryDocument) textNow() string {
	if d.stale {
		d.text, d.stale = strings.Join(d.lines, "\n"), false
	}
	return d.text
}
