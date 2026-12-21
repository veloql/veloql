package tui

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	ed "github.com/veloql/veloql/internal/editor"
	"os"
	"path/filepath"
)

func duplicateID() (string, error) {
	var id [12]byte
	_, err := rand.Read(id[:])
	return hex.EncodeToString(id[:]), err
}

func copyName(name string, names []string) string {
	for n := 1; ; n++ {
		candidate := name + " copy"
		if n > 1 {
			candidate += fmt.Sprintf(" %d", n)
		}
		found := false
		for _, existing := range names {
			found = found || existing == candidate
		}
		if !found {
			return candidate
		}
	}
}

// Clone persisted metadata rather than sharing live editor or Composer state.
func (m *Model) duplicateTab(source Tab, sourceWorkspaceID, workspaceID string) (Tab, error) {
	data, err := json.Marshal(source)
	if err != nil {
		return Tab{}, err
	}
	var copy Tab
	if err := json.Unmarshal(data, &copy); err != nil {
		return Tab{}, err
	}
	restoreRequestLayout(&copy)
	copy.ID, err = duplicateID()
	if err != nil {
		return Tab{}, err
	}
	if m.neovimEditor == nil {
		return copy, nil
	}
	root := m.neovimEditor.root
	dir := filepath.Join(root, "workspaces", workspaceID, copy.ID)
	sourceDir := filepath.Join(root, "workspaces", sourceWorkspaceID, source.ID)
	if layoutOf(source.Host) != nil && layoutOf(source.Host).queryPath != "" {
		sourceDir = filepath.Dir(layoutOf(source.Host).queryPath)
	}
	// An unopened tab may still have documents from an earlier session.
	if source.ID == "" && (layoutOf(source.Host) == nil || layoutOf(source.Host).queryPath == "") {
		return copy, nil
	}
	for _, name := range []string{"query.graphql", "variables.json", "headers.json", "schema.graphql", ".graphqlrc.json"} {
		data, err := os.ReadFile(filepath.Join(sourceDir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			os.RemoveAll(dir)
			return Tab{}, err
		}
		if err := atomicWriteFile(filepath.Join(dir, name), data); err != nil {
			os.RemoveAll(dir)
			return Tab{}, err
		}
	}
	if err := cloneResponse(sourceDir, dir); err != nil {
		_ = os.RemoveAll(dir)
		return Tab{}, err
	}
	return copy, nil
}

func (m *Model) duplicateTarget(target contextMenu) error {
	if m.neovimEditor != nil {
		var failure string
		if err := m.neovimEditor.client.Call(ed.FnSaveSession, &failure); err != nil {
			return err
		}
		if failure != "" {
			return fmt.Errorf("%s", failure)
		}
	}
	if target.kind == workspaces {
		source := m.State.Workspaces[target.index]
		copy := source
		var err error
		copy.ID, err = duplicateID()
		if err != nil {
			return err
		}
		copy.Tabs = make([]Tab, len(source.Tabs))
		for i, tab := range source.Tabs {
			copy.Tabs[i], err = m.duplicateTab(tab, source.ID, copy.ID)
			if err != nil {
				if m.neovimEditor != nil {
					os.RemoveAll(filepath.Join(m.neovimEditor.root, "workspaces", copy.ID))
				}
				return err
			}
		}
		names := make([]string, len(m.State.Workspaces))
		for i, w := range m.State.Workspaces {
			names[i] = w.Name
		}
		copy.Name = copyName(source.Name, names)
		i := target.index + 1
		m.State.Workspaces = append(m.State.Workspaces[:i], append([]Workspace{copy}, m.State.Workspaces[i:]...)...)
		if m.State.Active >= i {
			m.State.Active++
		}
	} else {
		w := &m.State.Workspaces[target.workspace]
		copy, err := m.duplicateTab(w.Tabs[target.index], w.ID, w.ID)
		if err != nil {
			return err
		}
		names := make([]string, len(w.Tabs))
		for i, tab := range w.Tabs {
			names[i] = tab.Name
		}
		copy.Name = copyName(copy.Name, names)
		i := target.index + 1
		w.Tabs = append(w.Tabs[:i], append([]Tab{copy}, w.Tabs[i:]...)...)
		if w.Active >= i {
			w.Active++
		}
	}
	m.status = "Duplicated"
	m.MarkSessionDirty()
	return nil
}
