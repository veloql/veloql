package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// A frame that changes nothing in the sidebar or the tab strip reuses their
// cells, and the result equals a full paint. (verifyRegions repaints and
// compares under every test; this checks reuse happens at all.)
func TestRegionsAreReusedAcrossFrames(t *testing.T) {
	m := New(DefaultState())
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.frameCells()
	m.status = "something else" // the status row is not in either region
	m.frameCells()
	if m.sidebarRegion.reused != 1 || m.tabRegion.reused != 1 {
		t.Fatalf("reused sidebar %d, tab strip %d; want 1 each", m.sidebarRegion.reused, m.tabRegion.reused)
	}
	m.State.Workspaces[0].Name = "Renamed"
	m.frameCells()
	if m.sidebarRegion.reused != 1 {
		t.Fatal("a renamed workspace reused the kept sidebar")
	}
}

// The verifier fails a region whose key misses an input it paints from.
func TestRegionVerifierCatchesAMissingInput(t *testing.T) {
	m := New(DefaultState())
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	s := m.newScene(false)
	var c regionCache
	label := "one"
	paint := func() { s.paint(0, 0, label, surface(colors.foreground, colors.background), actNone, 0) }
	key := func() *regionKey { return (&regionKey{}).int(1) } // label is missing
	c.region(&s, "test", uv.Rect(0, 0, 10, 1), key(), paint)
	label = "two"
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(r.(string), "misses an input") {
			t.Fatalf("recovered %v, want a stale-key failure", r)
		}
	}()
	c.region(&s, "test", uv.Rect(0, 0, 10, 1), key(), paint)
}

// A key that selects another tab yields a patch of the tab strip, and the
// frame painted next shows the same cells there. Another workspace (the
// sidebar changes too), nothing changed or a dialog open: no patch.
func TestRegionPatchesShowTheNextFrame(t *testing.T) {
	m := perfModel(20)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: "Second", Tabs: []Tab{{Name: "Other"}}})
	m.frameCells()
	if p := m.regionPatches(); p != nil {
		t.Fatalf("no change gave %d patches", len(p))
	}
	check := func(what string, want int) {
		t.Helper()
		patches := m.regionPatches()
		if len(patches) != want {
			t.Fatalf("%s: %d patches, want %d", what, len(patches), want)
		}
		kept := make([]regionPatch, len(patches))
		for i, p := range patches {
			kept[i] = regionPatch{p.rect, append([]uv.Cell(nil), p.cells...)}
		}
		frame := m.frameCells()
		for _, p := range kept {
			w := p.rect.Dx()
			for y := p.rect.Min.Y; y < p.rect.Max.Y; y++ {
				for x := p.rect.Min.X; x < p.rect.Max.X; x++ {
					if c := frame.CellAt(x, y); c == nil || !c.Equal(&p.cells[(y-p.rect.Min.Y)*w+x-p.rect.Min.X]) {
						t.Fatalf("%s: patch cell (%d, %d) differs from the frame", what, x, y)
					}
				}
			}
		}
	}
	m.focus = tabs
	m.frameCells()
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	check("next tab", 1)
	m.focus = workspaces
	m.frameCells()
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	check("next workspace", 0) // the sidebar changed too: the frame paints it
	m.openHelp()
	m.focus = tabs
	if p := m.regionPatches(); p != nil {
		t.Fatalf("a dialog open gave %d patches", len(p))
	}
}
