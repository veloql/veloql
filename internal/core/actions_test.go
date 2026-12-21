package core

import "testing"

func TestApplyKeepsTheSelectionOnTheItemItWasOn(t *testing.T) {
	s := State{Workspaces: []Workspace{{Name: "A", Tabs: []Tab{{Name: "1"}, {Name: "2"}, {Name: "3"}}, Active: 0}, {Name: "B", Tabs: []Tab{{Name: "1"}}}}}
	if r := s.Apply(Action{Kind: Move, Region: Tabs, Index: 0, Delta: 1}); !r.Changed || s.Workspaces[0].Tabs[1].Name != "1" || s.Workspaces[0].Active != 1 {
		t.Fatalf("moving the selected tab right: %+v, active %d", s.Workspaces[0].Tabs, s.Workspaces[0].Active)
	}
	if r := s.Apply(Action{Kind: Move, Region: Tabs, Index: 2, Delta: 1}); r.Changed {
		t.Fatal("moving the last tab right changed the state")
	}
	if r := s.Apply(Action{Kind: SelectRelative, Region: Workspaces, Delta: 5}); !r.WorkspaceChanged || s.Active != 1 {
		t.Fatalf("selection past the end: active %d", s.Active)
	}
	if r := s.Apply(Action{Kind: Create, Region: Tabs, Name: "New"}); !r.Changed || s.Current().Tabs[s.Current().Active].Name != "New" {
		t.Fatal("a created tab is not selected")
	}
	s.Apply(Action{Kind: Rename, Region: Tabs, Index: 0, Workspace: 0, Name: "Renamed"})
	if s.Workspaces[0].Tabs[0].Name != "Renamed" {
		t.Fatal("rename did not apply")
	}
}

func TestRestoredAttemptInterruptsAnAttemptInFlight(t *testing.T) {
	for _, phase := range []string{"pending", "running", "installing"} {
		if p, err := RestoredAttempt(phase, ""); p != AttemptFailed || err != InterruptedMessage {
			t.Errorf("%s restored as %s %q", phase, p, err)
		}
	}
	if p, err := RestoredAttempt("succeeded", ""); p != AttemptSucceeded || err != "" {
		t.Errorf("succeeded restored as %s %q", p, err)
	}
}
