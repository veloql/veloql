package tui

import (
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func requireNoAllocs(t *testing.T, name string, f func()) {
	t.Helper()
	f() // reach steady state before counting
	if n := testing.AllocsPerRun(100, f); n != 0 {
		t.Errorf("%s: %v allocations per run; want 0", name, n)
	}
}

// Hit tests use the retained hit list, so a repeated pointer motion allocates
// nothing.
func TestPointerMotionAllocatesNothing(t *testing.T) {
	var motion tea.Msg = tea.MouseMotionMsg{X: 60, Y: 5}
	plain := fixture()
	requireNoAllocs(t, "motion without editor", func() { plain.Update(motion) })
	requireNoAllocs(t, "motion over the sidebar", func() { plain.Update(tea.Msg(tea.MouseMotionMsg{X: 3, Y: 3})) })
	hover := fixture()
	hover.supportsHover, hover.pointerKnown = true, true
	requireNoAllocs(t, "motion with hover", func() { hover.Update(motion) })

	m, _ := fakeEditorModel(t)
	requireNoAllocs(t, "motion over the native editor", func() { m.Update(motion) })
	_, hits := m.layoutFor(true)
	requireNoAllocs(t, "hitAt", func() { hitAt(hits, tea.Mouse{X: 60, Y: 5}) })
}

func TestRetainedHitsFollowLayoutChanges(t *testing.T) {
	m := fixture()
	var motion tea.Msg = tea.MouseMotionMsg{X: 60, Y: 1}
	same := func(label string) {
		t.Helper()
		m.pointerStateless = true
		got := append([]hit(nil), m.retainedHits()...)
		m.pointerStateless = false
		_, want := m.layoutFor(true)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: retained hits differ from a fresh layout", label)
		}
	}
	m.Update(motion)
	same("initial")
	for _, step := range []struct {
		label string
		msg   tea.Msg
	}{
		{"tab wheel", tea.MouseWheelMsg{X: 60, Y: 0, Button: tea.MouseWheelDown}},
		{"workspace wheel", tea.MouseWheelMsg{X: 3, Y: 4, Button: tea.MouseWheelDown}},
		{"key", tea.KeyPressMsg{Code: tea.KeyDown}},
		{"resize", tea.WindowSizeMsg{Width: 120, Height: 30}},
		{"sidebar toggle", tea.MouseClickMsg{X: m.sidebarWidth() - 4, Y: 0, Button: tea.MouseLeft}},
	} {
		m.Update(motion)
		m.Update(step.msg)
		m.Update(motion)
		same(step.label)
	}
}

// One command table is built at startup; resolving a key must not rebuild it.
func TestKeyResolutionAllocatesNothing(t *testing.T) {
	for _, vim := range []bool{false, true} {
		requireNoAllocs(t, "editorCommands", func() { editorCommands(vim) })
		requireNoAllocs(t, "resolve bound key", func() { resolveEditorBinding(vim, nil, "editor", "ctrl+j", true) })
		requireNoAllocs(t, "resolve unbound key", func() { resolveEditorBinding(vim, nil, "editor", "x", true) })
		requireNoAllocs(t, "resolve chord prefix", func() { resolveEditorBinding(vim, nil, "editor", "ctrl+k", true) })
	}
	m, _ := fakeEditorModel(t)
	m.contentFocus = actEditorQuery
	unbound := tea.KeyPressMsg{Code: 'x', Text: "x"}
	requireNoAllocs(t, "routeEditorBinding", func() { m.routeEditorBinding(unbound) })
}

// A message that changes nothing must not rebuild pane configuration.
func TestRepeatedMessagesAllocateNothing(t *testing.T) {
	m, _ := fakeEditorModel(t)
	m.syncEditorPanes()
	requireNoAllocs(t, "syncEditorPanes", func() { m.syncEditorPanes() })
	var size tea.Msg = tea.WindowSizeMsg{Width: m.width, Height: m.height}
	requireNoAllocs(t, "repeated window size", func() { m.Update(size) })
	m.focusTaskEditor("variables")
	m.syncEditorPanes()
	requireNoAllocs(t, "syncEditorPanes with Variables focused", func() { m.syncEditorPanes() })
}

func TestPaneSignatureChangesWithPlacementAndIdentity(t *testing.T) {
	m, _ := fakeEditorModel(t)
	m.syncEditorPanes()
	if m.neovimEditor.paneConfig.n == 0 {
		t.Fatal("pane signature was not recorded")
	}
	before, identity := m.neovimEditor.paneConfig, m.neovimEditor.paneIdentity
	m.focusTaskEditor("variables")
	m.syncEditorPanes()
	if p := m.neovimEditor; p.paneConfig == before || p.paneIdentity == identity {
		t.Fatal("focus change did not change the pane signature")
	}
	before, identity = m.neovimEditor.paneConfig, m.neovimEditor.paneIdentity
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.syncEditorPanes()
	if p := m.neovimEditor; p.paneConfig == before {
		t.Fatal("resize did not change the pane signature")
	} else if p.paneIdentity != identity {
		t.Fatal("resize changed pane identity; it must only resize windows")
	}
}
