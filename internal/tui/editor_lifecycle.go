package tui

import (
	"fmt"
	ed "github.com/veloql/veloql/internal/editor"
	"path/filepath"
	"slices"
)

const (
	inactiveEditorRequests       = 3
	inactiveEditorBytes    int64 = 32 << 20
)

type pendingClose struct {
	kind                region
	workspaceID, itemID string
}

func (m *Model) deferClose(target contextMenu, owners []*requestLayout) bool {
	for _, owner := range owners {
		if owner.responseCommit {
			pending := m.pendingCloseFor(target)
			if !slices.Contains(m.pendingCloses, pending) {
				m.pendingCloses = append(m.pendingCloses, pending)
			}
			for _, r := range owners {
				r.closing = true
			}
			m.status = "Finishing response before Close"
			return true
		}
	}
	return false
}

// pendingCloseFor names a close target by identity, so it can be resumed
// after the indexes have changed.
func (m *Model) pendingCloseFor(target contextMenu) pendingClose {
	w := m.State.Workspaces[target.workspace]
	if target.kind == workspaces {
		w = m.State.Workspaces[target.index]
	}
	pending := pendingClose{kind: target.kind, workspaceID: w.ID}
	if target.kind == tabs {
		pending.itemID = w.Tabs[target.index].ID
	}
	return pending
}

func (m *Model) resumePendingCloses() {
	pending := m.pendingCloses
	m.pendingCloses = nil
	m.resumeCloses(pending)
}

// resumeCloses closes each target that still exists.
func (m *Model) resumeCloses(pending []pendingClose) {
	for _, item := range pending {
		for wi, w := range m.State.Workspaces {
			if w.ID != item.workspaceID {
				continue
			}
			if item.kind == workspaces {
				m.removeTarget(contextMenu{kind: workspaces, index: wi, workspace: wi})
				break
			}
			for ti, t := range w.Tabs {
				if t.ID == item.itemID {
					m.removeTarget(contextMenu{kind: tabs, index: ti, workspace: wi})
					break
				}
			}
		}
	}
}

// Shutdown is the one place allowed to wait for an authorized disk commit.
// Cancellation remains immediate for every attempt that has not reached it.
func (m *Model) stopRequestWork() {
	for wi := range m.State.Workspaces {
		for ti := range m.State.Workspaces[wi].Tabs {
			r := layoutOf(m.State.Workspaces[wi].Tabs[ti].Host)
			if r == nil {
				continue
			}
			if work := r.responseCommitWork; work != nil {
				<-work.done
				result := work.result
				// Pending Close is processed only during normal event handling.
				m.pendingCloses = nil
				if cleanup := m.receiveCommittedResponse(result); cleanup != nil {
					cleanup()
				}
			} else if r.responsePending {
				m.cancelRequest(r)
			}
			if r.composer != nil && r.composer.schemaCancel != nil {
				r.composer.schemaCancel()
				r.composer.schemaCancel = nil
			}
		}
	}
	for work := range m.requestWorkers {
		work.cancel()
	}
	for work := range m.requestWorkers {
		<-work.done
		result := work.result
		if cleanup := m.cleanupResponseStage(result.dir, result.snapshot); cleanup != nil {
			cleanup()
		}
		delete(m.requestWorkers, work)
	}
}

type editorResidency struct {
	needsTrim bool
	clock     uint64
	owners    map[*requestLayout]uint64
}

func (m *Model) trimEditorRequestsIfNeeded() {
	if p := m.neovimEditor; p != nil && p.lifecycle.needsTrim && !p.activation.pending && p.active == m.request().queryPath {
		m.activateEditorRequest()
	}
}

// Register both the session spelling and the native realpath once, at load.
// Notifications and worker completions never resolve symlinks or scan tabs.
func (m *Model) registerEditorRequest(r *requestLayout) {
	if r == nil || r.queryPath == "" || r.disposed {
		return
	}
	if m.requestPaths == nil {
		m.requestPaths = map[string]*requestLayout{}
	}
	register := func(path string) {
		path = filepath.Clean(path)
		if m.requestPaths[path] != r {
			m.requestPaths[path] = r
			r.pathKeys = append(r.pathKeys, path)
		}
	}
	register(r.queryPath)
	if canonical, err := filepath.EvalSymlinks(r.queryPath); err == nil {
		register(canonical)
	}
	dir := filepath.Dir(r.queryPath)
	dirs := []string{dir}
	if canonical, err := filepath.EvalSymlinks(dir); err == nil && canonical != dir {
		dirs = append(dirs, canonical)
	}
	for _, dir := range dirs {
		for _, name := range []string{"query.graphql", "variables.json", "headers.json"} {
			register(filepath.Join(dir, name))
		}
	}
	m.primeEditorTextCache(r)
}

func (m *Model) primeEditorTextCache(r *requestLayout) {
	p := m.neovimEditor
	if p == nil {
		return
	}
	p.queryMu.Lock()
	defer p.queryMu.Unlock()
	if p.queryTexts == nil {
		p.queryTexts = map[string]*queryDocument{}
	}
	for _, path := range r.pathKeys {
		if _, exists := p.queryTexts[path]; !exists {
			p.queryTexts[path] = newQueryDocument()
		}
	}
}

func (m *Model) findRequestByPath(path string) *requestLayout {
	if path == "" {
		return nil
	}
	r := m.requestPaths[filepath.Clean(path)]
	if r == nil || r.disposed {
		return nil
	}
	return r
}

func (m *Model) forgetEditorRequest(r *requestLayout) {
	for _, path := range r.pathKeys {
		if m.requestPaths[path] == r {
			delete(m.requestPaths, path)
		}
	}
	r.pathKeys = nil
	if p := m.neovimEditor; p != nil {
		delete(p.lifecycle.owners, r)
	}
}

func requestRoots(owners []*requestLayout) []string {
	roots := []string{}
	for _, r := range owners {
		if r != nil && r.queryPath != "" {
			roots = append(roots, filepath.Dir(r.queryPath))
		}
	}
	return roots
}

// Save every owner before disposing any owner. A failed workspace close leaves
// every tab available, including documents already successfully flushed.
func (m *Model) flushEditorRequests(owners []*requestLayout) error {
	p := m.neovimEditor
	if p == nil || p.client == nil || p.closed {
		return nil
	}
	var failure string
	if err := p.client.Call(ed.FnFlushRequests, &failure, requestRoots(owners)); err != nil {
		return err
	}
	if failure != "" {
		return fmt.Errorf("save request: %s", failure)
	}
	return nil
}

func (m *Model) releaseEditorRequest(r *requestLayout) error {
	p := m.neovimEditor
	if p != nil && p.client != nil && !p.closed && r.queryPath != "" {
		if err := p.client.Call(ed.FnReleaseRequests, nil, requestRoots([]*requestLayout{r})); err != nil {
			return err
		}
	}
	m.releaseEditorRequestCaches(r)
	return nil
}

// Apply native disposal only after its checkpoint and release have succeeded.
func (m *Model) releaseEditorRequestCaches(r *requestLayout) {
	p := m.neovimEditor
	if p != nil {
		p.queryMu.Lock()
		for _, path := range r.pathKeys {
			delete(p.queryTexts, path)
		}
		p.queryMu.Unlock()
		for id, path := range p.composerOwners {
			if path == r.queryPath {
				delete(p.composerOwners, id)
				delete(p.composerCallbacks, id)
			}
		}
		delete(p.lifecycle.owners, r)
	}
	// Preserve small presentation state, discard document/schema/tree ownership.
	r.responsePreparedID = ""
	r.operationDocument = ""
	r.syntax = nil
	if c := r.composer; c != nil {
		c.activationHeaders = nil
		key := c.key
		if c.schemaCancel != nil {
			c.schemaCancel()
			c.schemaCancel = nil
		}
		c.generation++
		c.loading = false
		c.schema, c.document, c.tree = nil, nil, nil
		c.syntax = nil
		c.text, c.infoText = "", ""
		c.info.SetContent("")
		c.key = ""
		m.releaseSchema(key)
	}
}

// A selection must not pay one synchronous RPC per resident owner. Build one
// ordered, immutable lifecycle plan and execute it in the pane configuration
// batch. Checkpoint-before-release remains entirely native and synchronous.
type editorTrimResult struct {
	Released  []int  `msgpack:"released"`
	Failure   string `msgpack:"failure"`
	NeedsTrim bool   `msgpack:"needs_trim"`
}

func (m *Model) editorTrimPlan() ([]*requestLayout, []map[string]interface{}) {
	p := m.neovimEditor
	if p == nil || p.client == nil || m.environmentEditorOpen() != nil {
		return nil, nil
	}
	active := m.request()
	if p.lifecycle.owners == nil {
		p.lifecycle.owners = map[*requestLayout]uint64{}
	}
	owners := make([]*requestLayout, 0, len(p.lifecycle.owners))
	for owner := range p.lifecycle.owners {
		if owner != active {
			owners = append(owners, owner)
		}
	}
	slices.SortFunc(owners, func(a, b *requestLayout) int {
		if p.lifecycle.owners[a] < p.lifecycle.owners[b] {
			return -1
		}
		if p.lifecycle.owners[a] > p.lifecycle.owners[b] {
			return 1
		}
		return 0
	})
	plan := make([]map[string]interface{}, 0, len(owners))
	for _, owner := range owners {
		plan = append(plan, map[string]interface{}{"path": filepath.Dir(owner.queryPath), "pinned": owner.responsePending})
	}
	return owners, plan
}

func (m *Model) receiveEditorTrim(active *requestLayout, owners []*requestLayout, result editorTrimResult) {
	p := m.neovimEditor
	p.lifecycle.clock++
	p.lifecycle.owners[active] = p.lifecycle.clock
	for _, index := range result.Released {
		if index >= 1 && index <= len(owners) {
			m.releaseEditorRequestCaches(owners[index-1])
		}
	}
	m.neovimEditor.lifecycle.needsTrim = result.NeedsTrim
	if result.Failure != "" {
		m.status = result.Failure
	}
}

func (m *Model) activateEditorRequest() {
	owners, plan := m.editorTrimPlan()
	if plan == nil {
		return
	}
	var result editorTrimResult
	if err := m.neovimEditor.client.Call(ed.FnTrimRequests, &result, plan, inactiveEditorRequests, inactiveEditorBytes); err != nil {
		m.status = err.Error()
		return
	}
	m.receiveEditorTrim(m.request(), owners, result)
}
