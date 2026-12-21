package tui

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/veloql/veloql/internal/core"
)

// closedItem is the most recently closed tab or workspace, which z reopens
// : one level, this session only. Its documents stay on disk under its
// IDs, so reopening it finds them again.
type closedItem struct {
	kind        region
	index       int
	workspaceID string // the tab's workspace; "" before it has documents
	workspaceAt int    // the tab's workspace index, when it has no ID
	tab         Tab
	workspace   Workspace
}

// closedEntry is target as a reopenable entry, its hosts saved the way a
// session save keeps them.
func (m *Model) closedEntry(target contextMenu) *closedItem {
	w := m.State.Workspaces[target.workspace]
	if target.kind == workspaces {
		w = m.State.Workspaces[target.index]
		saved := w
		saved.Tabs = make([]Tab, len(w.Tabs))
		for i, tab := range w.Tabs {
			saved.Tabs[i] = savedTab(tab)
		}
		return &closedItem{kind: workspaces, index: target.index, workspace: saved}
	}
	return &closedItem{kind: tabs, index: target.index, workspaceID: w.ID, workspaceAt: target.workspace, tab: savedTab(w.Tabs[target.index])}
}

// savedTab drops a tab's live host, keeping its request as a save would.
func savedTab(tab Tab) Tab {
	if tab.Host != nil && core.EncodeRequest != nil {
		if data, err := core.EncodeRequest(tab.Host); err == nil && data != nil {
			tab.Request = data
		}
	}
	tab.Host = nil
	return tab
}

// reopenClosed puts the last closed item back where it was and selects it.
func (m *Model) reopenClosed() {
	c := m.lastClosed
	if c == nil {
		m.status = "Nothing to reopen"
		return
	}
	if c.kind == workspaces {
		w := c.workspace
		w.Tabs = append([]Tab(nil), w.Tabs...)
		for i := range w.Tabs {
			restoreRequestLayout(&w.Tabs[i])
		}
		i := min(c.index, len(m.State.Workspaces))
		m.State.Workspaces = append(m.State.Workspaces[:i], append([]Workspace{w}, m.State.Workspaces[i:]...)...)
		m.State.Active = i
		m.focus = workspaces
	} else {
		wi := -1
		for i, w := range m.State.Workspaces {
			if c.workspaceID != "" && w.ID == c.workspaceID {
				wi = i
			}
		}
		if c.workspaceID == "" && c.workspaceAt < len(m.State.Workspaces) && m.State.Workspaces[c.workspaceAt].ID == "" {
			wi = c.workspaceAt
		}
		if wi < 0 {
			m.status = "Nothing to reopen"
			m.lastClosed = nil
			return
		}
		tab := c.tab
		restoreRequestLayout(&tab)
		w := &m.State.Workspaces[wi]
		i := min(c.index, len(w.Tabs))
		w.Tabs = append(w.Tabs[:i], append([]Tab{tab}, w.Tabs[i:]...)...)
		w.Active = i
		m.State.Active = wi
		m.focus = tabs
	}
	m.lastClosed = nil
	m.MarkSessionDirty()
	m.status = "Reopened"
	m.reveal()
}

// recordClosedFiles notes the directory of an item being closed. A clean quit
// deletes it once the session has saved, unless the item was reopened (U11;
// decision of 2026-11-23). Call it before the item is removed.
func (m *Model) recordClosedFiles(target contextMenu) {
	if target.kind == workspaces {
		if id := m.State.Workspaces[target.index].ID; id != "" {
			m.closedDirs = append(m.closedDirs, []string{id})
		}
		return
	}
	w := m.State.Workspaces[target.workspace]
	if id := w.Tabs[target.index].ID; w.ID != "" && id != "" {
		m.closedDirs = append(m.closedDirs, []string{w.ID, id})
	}
}

// deleteClosedFiles removes the directories recordClosedFiles noted that the
// session no longer refers to, with Neovim's undo files for the documents in
// them. Only Shutdown calls it, after a successful save and after Neovim has
// closed, so nothing writes into them. A failure leaves files behind, as
// before U11, and is not an error of the quit.
func (m *Model) deleteClosedFiles(root string) {
	open := map[string]bool{}
	for _, w := range m.State.Workspaces {
		open[w.ID] = true
		for _, tab := range w.Tabs {
			open[w.ID+"/"+tab.ID] = true
		}
	}
	for _, parts := range m.closedDirs {
		safe := true
		for _, part := range parts {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
				safe = false
			}
		}
		if !safe || open[strings.Join(parts, "/")] {
			continue
		}
		dir := filepath.Join(append([]string{root, "workspaces"}, parts...)...)
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				for _, p := range undoNames(path) {
					os.Remove(filepath.Join(root, "undo", p))
				}
			}
			return nil
		})
		os.RemoveAll(dir)
	}
	m.closedDirs = nil
}

// undoNames: Vim names an undo file after the document's full path with each
// separator replaced by %; the path Neovim saw may have its symlinks resolved.
func undoNames(path string) []string {
	names := []string{strings.ReplaceAll(path, string(filepath.Separator), "%")}
	if real, err := filepath.EvalSymlinks(path); err == nil && real != path {
		names = append(names, strings.ReplaceAll(real, string(filepath.Separator), "%"))
	}
	return names
}
