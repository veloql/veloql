package tui

import (
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

func (m *Model) environmentsPath() string {
	if m.neovimEditor != nil {
		return filepath.Join(m.neovimEditor.root, "environments.jsonc")
	}
	return filepath.Join(filepath.Dir(m.sessionPath), "environments.jsonc")
}

// Snapshots are UI-owned and immutable after publication. All consumers share
// values (including nested JSON values) read-only; invalid source replaces values.
type environmentCache struct {
	path, source string
	revision     uint64
	ready        bool
	values       map[string]map[string]any
	err          error
	readErr      error
}

type environmentFreshnessResult struct {
	path         string
	baseRevision uint64
	source       string
	err          error
	snapshot     *environmentCache
}

// Narrow dependencies let the revision tests count real reads/parses and hold a
// freshness read without replacing the production cache or worker protocol.
var readEnvironmentFile = os.ReadFile
var parseEnvironmentDocument = parseEnvironments

// environmentFreshnessCmd captures only immutable inputs. Run for startup and
// explicit freshness triggers, then receive on the UI thread before using values.
func (m *Model) environmentFreshnessCmd() tea.Cmd {
	path, previous := m.environmentsPath(), m.environmentCache
	read := readEnvironmentFile
	return func() tea.Msg {
		result := readEnvironmentSource(path, previous.revision, read)
		if !previous.ready || previous.path != path || previous.source != result.source || !sameEnvironmentError(previous.readErr, result.err) {
			snapshot := parseEnvironmentSource(path, result.source, result.err, previous.revision+1)
			result.snapshot = &snapshot
		}
		return result
	}
}

func readEnvironmentSource(path string, revision uint64, read func(string) ([]byte, error)) environmentFreshnessResult {
	data, err := read(path)
	if os.IsNotExist(err) {
		data, err = []byte("{}"), nil
	}
	return environmentFreshnessResult{path: path, baseRevision: revision, source: string(data), err: err}
}

// False means a native edit or another freshness result won the race. A caller
// waiting to Send must retry freshness rather than execute against a stale read.
func (m *Model) receiveEnvironmentFreshness(result environmentFreshnessResult) bool {
	if result.path != m.environmentsPath() || result.baseRevision != m.environmentCache.revision {
		return false
	}
	if result.snapshot != nil {
		m.environmentCache = *result.snapshot
		m.environmentContext = environmentSignature{}
	}
	return true
}

func (m *Model) publishEnvironmentSource(path, source string, readErr error) {
	c := &m.environmentCache
	if c.ready && c.path == path && c.source == source && sameEnvironmentError(c.readErr, readErr) {
		return
	}
	*c = parseEnvironmentSource(path, source, readErr, c.revision+1)
	m.environmentContext = environmentSignature{}
}

func parseEnvironmentSource(path, source string, readErr error, revision uint64) environmentCache {
	values, err := map[string]map[string]any(nil), readErr
	if err == nil {
		values, err = parseEnvironmentDocument([]byte(source))
	}
	return environmentCache{path: path, source: source, revision: revision, ready: true, values: values, err: err, readErr: readErr}
}

func sameEnvironmentError(a, b error) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Error() == b.Error()
}

// loadEnvironments never touches disk. In particular a cold redraw is not an
// implicit freshness trigger: initialization must schedule the worker above.
func (m *Model) loadEnvironments() (map[string]map[string]any, error) {
	c := &m.environmentCache
	if !c.ready || c.path != m.environmentsPath() {
		return nil, fmt.Errorf("Environments have not been checked yet")
	}
	return c.values, c.err
}
func (m *Model) environmentValues() (map[string]any, error) {
	return m.namedEnvironmentValues(m.current().Environment)
}

// requestEnvironmentValues serves a request that may be hidden in another
// workspace. It walks every tab, so it is not for per-event paths.
func (m *Model) requestEnvironmentValues(r *requestLayout) (map[string]any, error) {
	for wi := range m.State.Workspaces {
		for ti := range m.State.Workspaces[wi].Tabs {
			if layoutOf(m.State.Workspaces[wi].Tabs[ti].Host) == r {
				return m.namedEnvironmentValues(m.State.Workspaces[wi].Environment)
			}
		}
	}
	return nil, fmt.Errorf("Request is no longer open")
}
func (m *Model) namedEnvironmentValues(name string) (map[string]any, error) {
	if name == "" {
		return map[string]any{}, nil
	}
	environments, err := m.loadEnvironments()
	if err != nil {
		return nil, err
	}
	values, ok := environments[name]
	if !ok {
		return nil, fmt.Errorf("Environment %q no longer exists; select an environment", name)
	}
	return values, nil
}
