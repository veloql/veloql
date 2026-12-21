package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/veloql/veloql/internal/core"
	"github.com/veloql/veloql/internal/environment"
	"github.com/veloql/veloql/internal/store"
)

// methods are the request methods in the order the session stores them.
var methods = [...]string{"POST", "GET"}

// session is the saved state the TUI wrote, read once.
type session struct {
	path, root string
	state      core.State
}

func openSession(flagValue string) (*session, error) {
	path, err := statePath(flagValue)
	if err != nil {
		return nil, err
	}
	state, err := store.Load(path)
	if err != nil {
		return nil, fmt.Errorf("load session %s: %w", path, err)
	}
	return &session{path: path, root: filepath.Dir(path), state: state}, nil
}

// tab is one saved request: where it is and what its metadata says.
type tab struct {
	workspace *core.Workspace
	tab       *core.Tab
	active    bool
	method    string
	url       string
	operation string
}

// target is how list prints a tab and how commands name it.
func (t tab) target() string { return t.workspace.Name + "/" + t.tab.Name }

// dir holds the tab's documents; it is empty for a tab whose documents were
// never created.
func (t tab) dir(root string) string {
	if t.workspace.ID == "" || t.tab.ID == "" {
		return ""
	}
	return filepath.Join(root, "workspaces", t.workspace.ID, t.tab.ID)
}

func (s *session) tabs() []tab {
	var out []tab
	for wi := range s.state.Workspaces {
		w := &s.state.Workspaces[wi]
		for ti := range w.Tabs {
			t := tab{workspace: w, tab: &w.Tabs[ti], active: wi == s.state.Active && ti == w.Active, method: methods[0]}
			var saved struct {
				URL       string `json:"url"`
				Method    int    `json:"method"`
				Operation string `json:"operation"`
			}
			if len(t.tab.Request) > 0 && json.Unmarshal(t.tab.Request, &saved) == nil {
				t.url, t.operation = saved.URL, saved.Operation
				t.method = methods[min(max(0, saved.Method), len(methods)-1)]
			}
			out = append(out, t)
		}
	}
	return out
}

// find resolves a target: WORKSPACE/TAB by names or ids (a name may itself
// contain "/"), or a tab name or id that only one workspace has.
func (s *session) find(spec string) (tab, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return tab{}, fmt.Errorf("name a tab as WORKSPACE/TAB; veloql list prints them")
	}
	is := func(name, id, want string) bool {
		return core.CleanName(name) == want || id != "" && id == want
	}
	var matches []tab
	all := s.tabs()
	for i := 0; i < len(spec); i++ {
		if spec[i] != '/' {
			continue
		}
		ws, name := strings.TrimSpace(spec[:i]), strings.TrimSpace(spec[i+1:])
		for _, t := range all {
			if is(t.workspace.Name, t.workspace.ID, ws) && is(t.tab.Name, t.tab.ID, name) {
				matches = append(matches, t)
			}
		}
	}
	if len(matches) == 0 {
		for _, t := range all {
			if is(t.tab.Name, t.tab.ID, spec) {
				matches = append(matches, t)
			}
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return tab{}, fmt.Errorf("no tab %q; veloql list prints the tabs", spec)
	}
	names := make([]string, len(matches))
	for i, t := range matches {
		names[i] = fmt.Sprintf("%s/%s", idOr(t.workspace.ID, t.workspace.Name), idOr(t.tab.ID, t.tab.Name))
	}
	return tab{}, fmt.Errorf("%q names %d tabs; use WORKSPACE/TAB, or ids: %s", spec, len(matches), strings.Join(names, ", "))
}

func idOr(id, name string) string {
	if id != "" {
		return id
	}
	return name
}

// documents reads a tab's Query, Variables and Headers as last saved. A
// document that was never created reads as the TUI creates it.
func (t tab) documents(root string) (map[string]string, error) {
	docs := map[string]string{"query": "", "variables": "{}", "headers": "{}"}
	dir := t.dir(root)
	if dir == "" {
		return docs, nil
	}
	for key, name := range map[string]string{"query": "query.graphql", "variables": "variables.json", "headers": "headers.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		docs[key] = string(data)
	}
	return docs, nil
}

// environments reads the global environments file; a missing file has none.
func (s *session) environments() (map[string]map[string]any, error) {
	data, err := os.ReadFile(filepath.Join(s.root, "environments.jsonc"))
	if os.IsNotExist(err) {
		return map[string]map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	return environment.Parse(data)
}

// environmentValues are the values of the named environment; "" has none.
func (s *session) environmentValues(name string) (map[string]any, error) {
	if name == "" {
		return map[string]any{}, nil
	}
	all, err := s.environments()
	if err != nil {
		return nil, err
	}
	values, ok := all[name]
	if !ok {
		names := environment.Names(all)
		sort.Strings(names)
		return nil, fmt.Errorf("no environment %q; the environments are: %s", name, strings.Join(names, ", "))
	}
	return values, nil
}
