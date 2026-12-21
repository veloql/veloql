package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	ed "github.com/veloql/veloql/internal/editor"
)

// editorRequestsPending: host work that would only queue more requests behind
// an abandoned one (pane sync on every Update) waits until it has run.
func editorRequestsPending(c editor) bool {
	p, ok := c.(interface{ RequestsPending() bool })
	return ok && p.RequestsPending()
}

// literalKeys make Neovim take the next key literally: Ctrl-V and Ctrl-Q
// (with Shift, as some terminals report them) insert it as typed, or start a
// character code; Ctrl-K starts a digraph.
var literalKeys = map[string]bool{"ctrl+v": true, "ctrl+q": true, "ctrl+shift+v": true, "ctrl+shift+q": true, "ctrl+k": true}

// literalReplacePending names the literal key of a replace still waiting for
// its character, or returns "". keys are the keys last forwarded, newest
// last. After r (which also ends gr, Visual r and Insert Ctrl-O r), Ctrl-V,
// Ctrl-Q or Ctrl-K makes Neovim report mode n or v and blocking, exactly as
// for a count, but an Escape there is the replacement character, not a
// cancel: an Escape sent to settle once wrote "\x1bbc" into the document (see the table in
// docs/spec.md, Talking to Neovim). It reads keys
// only; callers act on it only while Neovim reports blocking.
func literalReplacePending(keys []string) string {
	end := len(keys) - 1
	i := end
	for ; i >= 0 && end-i <= 9 && !literalKeys[keys[i]]; i-- {
	}
	if i < 0 || end-i > 9 {
		return ""
	}
	start := i
	for start > 0 && literalKeys[keys[start-1]] {
		start--
	}
	if start == 0 || keys[start-1] != "r" {
		return ""
	}
	if !literalContinues(keys[i], keys[i+1:]) {
		return ""
	}
	return keys[start]
}

// literalContinues reports whether after is a prefix of what the literal key
// still waits for: one more character after Ctrl-K and its first; after
// Ctrl-V or Ctrl-Q, up to three decimal digits, o and up to three octal
// digits, x and two hex digits, u and four, or U and eight.
func literalContinues(literal string, after []string) bool {
	if literal == "ctrl+k" {
		return len(after) <= 1
	}
	if len(after) == 0 {
		return true
	}
	digits, limit := "0123456789", 3
	rest := after
	switch after[0] {
	case "o", "O":
		digits, rest = "01234567", after[1:]
	case "x", "X":
		digits, limit, rest = "0123456789abcdefABCDEF", 2, after[1:]
	case "u":
		digits, limit, rest = "0123456789abcdefABCDEF", 4, after[1:]
	case "U":
		digits, limit, rest = "0123456789abcdefABCDEF", 8, after[1:]
	}
	if len(rest) >= limit {
		return false
	}
	for _, k := range rest {
		if len(k) != 1 || !strings.Contains(digits, k) {
			return false
		}
	}
	return true
}

// rememberKey records a key forwarded to Neovim for literalReplacePending.
func (p *neovimEditor) rememberKey(key string) {
	const keep = 12
	if len(p.recentKeys) >= keep {
		copy(p.recentKeys, p.recentKeys[1:])
		p.recentKeys = p.recentKeys[:keep-1]
	}
	p.recentKeys = append(p.recentKeys, key)
}

// forgetKeys clears the key history when input that is not a forwarded key
// (a click, a drag, a paste) reaches Neovim: it may have ended the replace.
func (p *neovimEditor) forgetKeys() { p.recentKeys = p.recentKeys[:0] }

// pendingLiteral is literalReplacePending for the keys forwarded so far.
func (p *neovimEditor) pendingLiteral() string { return literalReplacePending(p.recentKeys) }

// editorSettled is delivered when every request handed back unfinished has
// run. The host then resyncs from Neovim's state.
type editorSettled struct{}

func (p *neovimEditor) waitSettled() tea.Cmd {
	c, ok := p.client.(interface{ Settled() <-chan struct{} })
	if !ok {
		return nil
	}
	if p.editorStarting() {
		// Its client waits for Neovim; nothing can have been handed back yet.
		return func() tea.Msg {
			<-c.Settled()
			return editorSettled{}
		}
	}
	settled := c.Settled()
	return func() tea.Msg {
		<-settled
		return editorSettled{}
	}
}

// resyncEditor is the one policy for every host request that was handed back
// unfinished (deferred behind a pending command, or not answered by the
// deadline): it may have run, so nothing the host decided from its failure is
// trusted. The host reads Neovim's real state where Neovim owns it and
// reapplies its own where the host owns it:
//   - Vim mode: Neovim's vim.g.veloql_nonmodal wins (a late F7 toggle ran);
//     the host bindings and the saved preference follow it.
//   - Panes, windows, focus and UI size: configured again from scratch on the
//     next pane sync, so a late or lost configure/resize/focus is replaced. A
//     held document (holding) gives way to the selected request, and a
//     recorded activation failure is forgotten.
//   - Composer transactions the host does not own (an apply handed back
//     unfinished): rolled back.
//   - Environment context: sent again.
//   - A response display that failed: retried from the durable manifest.
//
// If the resync's own request is deferred, it runs again at the next settle.
func (m *Model) resyncEditor() {
	p := m.neovimEditor
	if p == nil || p.closed || p.client == nil {
		return
	}
	var nonmodal bool
	if err := p.client.Call(ed.FnNonmodal, &nonmodal); err != nil {
		m.status = err.Error()
		return
	}
	if vim := !nonmodal; vim != m.State.VimMode {
		m.State.VimMode = vim
		if err := m.applyEditorBindings(); err != nil {
			m.status = err.Error()
		} else if err := p.saveEditorPreferences(vim); err != nil {
			m.status = err.Error()
		}
	}
	// A Composer apply handed back unfinished opened a transaction whose id
	// the host never learned: roll back every one the host does not own.
	owned := make([]int, 0, len(p.composerCallbacks))
	for id := range p.composerCallbacks {
		owned = append(owned, id)
	}
	if err := p.client.Call(ed.FnComposerReleaseUnowned, nil, owned); err != nil {
		m.status = err.Error()
		return
	}
	p.paneConfig, p.paneIdentity = paneSignature{}, paneSignature{}
	p.width, p.height = 0, 0
	// The command that held the installed document has ended: the next pane
	// sync installs the selected request.
	p.holding = false
	// An activation that failed while requests were handed back may have
	// failed because of them: install it again too.
	p.activation.failedSignature = paneSignature{}
	m.environmentContext = environmentSignature{}
	if r := m.request(); r.responseLoadErr != "" {
		r.responseFailureView = -1 // no view: the next pane sync retries the load
	}
	if strings.Contains(m.status, errEditorDeferred.Error()) || strings.Contains(m.status, errEditorNotAnswering.Error()) || strings.HasSuffix(m.status, editorHoldingSuffix) || strings.HasSuffix(m.status, editorEditRefusedSuffix) {
		m.status = "Ready"
	}
}
