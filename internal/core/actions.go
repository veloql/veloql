// Package core is VeloQL's domain state and its reducers: workspaces, tabs,
// the selection and the request attempt lifecycle. It knows no terminal,
// Neovim, disk or Bubble Tea package; the UI turns
// input into Actions and paints from this state.
package core

// Region is a navigation list: the workspaces or one workspace's tabs.
type Region int

const (
	Workspaces Region = iota
	Tabs
)

// ActionKind is what an Action does to the state.
type ActionKind uint8

const (
	// Select makes Index the selected item of Region (clamped).
	Select ActionKind = iota
	// SelectRelative moves the selection of Region by Delta (clamped).
	SelectRelative
	// Move swaps item Index of Region (of Workspace, for tabs) with the item
	// Delta away, keeping the selection on the item it was on.
	Move
	// Create adds a workspace (with one tab) or a tab to the active
	// workspace, named Name, and selects it.
	Create
	// Rename renames item Index of Region (of Workspace, for tabs) to Name.
	Rename
)

// Action is a typed change the UI asks of the domain state.
type Action struct {
	Kind      ActionKind
	Region    Region
	Index     int
	Delta     int
	Workspace int
	Name      string
}

// Result reports what an Action changed, for the UI to follow.
type Result struct {
	// Changed: the session changed and must be saved.
	Changed bool
	// WorkspaceChanged: a different workspace is now selected.
	WorkspaceChanged bool
}

// Current is the selected workspace.
func (s *State) Current() *Workspace { return &s.Workspaces[s.Active] }

// Apply runs a on the state.
func (s *State) Apply(a Action) Result {
	switch a.Kind {
	case Select:
		return s.selectIndex(a.Region, a.Index)
	case SelectRelative:
		index := s.Active
		if a.Region == Tabs {
			index = s.Current().Active
		}
		return s.selectIndex(a.Region, index+a.Delta)
	case Move:
		return s.move(a)
	case Create:
		if a.Region == Workspaces {
			s.Workspaces = append(s.Workspaces, Workspace{Name: a.Name, Tabs: []Tab{{Name: "Query 1"}}})
			s.Active = len(s.Workspaces) - 1
			return Result{Changed: true, WorkspaceChanged: true}
		}
		w := s.Current()
		w.Tabs = append(w.Tabs, Tab{Name: a.Name})
		w.Active = len(w.Tabs) - 1
		return Result{Changed: true}
	case Rename:
		if a.Region == Workspaces {
			s.Workspaces[a.Index].Name = a.Name
		} else {
			s.Workspaces[a.Workspace].Tabs[a.Index].Name = a.Name
		}
		return Result{Changed: true}
	}
	return Result{}
}

func (s *State) selectIndex(region Region, index int) Result {
	if region == Workspaces {
		next := min(max(0, index), len(s.Workspaces)-1)
		changed := s.Active != next
		s.Active = next
		return Result{WorkspaceChanged: changed}
	}
	w := s.Current()
	w.Active = min(max(0, index), len(w.Tabs)-1)
	return Result{}
}

func (s *State) move(a Action) Result {
	i, j := a.Index, a.Index+a.Delta
	if a.Region == Workspaces {
		if j < 0 || j >= len(s.Workspaces) {
			return Result{}
		}
		s.Workspaces[i], s.Workspaces[j] = s.Workspaces[j], s.Workspaces[i]
		if s.Active == i {
			s.Active = j
		} else if s.Active == j {
			s.Active = i
		}
		return Result{Changed: true}
	}
	w := &s.Workspaces[a.Workspace]
	if j < 0 || j >= len(w.Tabs) {
		return Result{}
	}
	w.Tabs[i], w.Tabs[j] = w.Tabs[j], w.Tabs[i]
	if w.Active == i {
		w.Active = j
	} else if w.Active == j {
		w.Active = i
	}
	return Result{Changed: true}
}
