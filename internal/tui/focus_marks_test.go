package tui

import (
	"strconv"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

// Request, pane 2, shows its number once, on its tab row, as a blue chip while
// it has focus (tab row or bar); the bar below has no number of its own.
func TestEveryPaneShowsItsNumberAndFocusIsAChip(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	side := m.sidebarWidth()
	at := map[paneID][2]int{paneRequest: {side, tabTop + tabHeight/2}}
	if c := renderedCells(t, m, colorprofile.TrueColor).CellAt(side, tabBarHeight); c != nil && c.Content == "3" {
		t.Fatal("the request bar still shows a number of its own")
	}
	m.focusURL()
	if m.currentPane() != paneRequest {
		t.Fatalf("the URL is in pane %d, want Request", m.currentPane())
	}
	for _, pane := range []paneID{paneRequest, paneWorkspaces} {
		m.focusPane(pane)
		cells := renderedCells(t, m, colorprofile.TrueColor)
		for number, xy := range at {
			c := cells.CellAt(xy[0], xy[1])
			if c == nil || c.Content != strconv.Itoa(int(number)) {
				t.Fatalf("pane %d's number at %v: %+v", number, xy, c)
			}
			chip := c.Style.Bg != nil && sameColor(c.Style.Bg, colors.blue)
			if chip != (number == pane) {
				t.Fatalf("with pane %d focused, pane %d's number has background %v", pane, number, c.Style.Bg)
			}
		}
	}
}

// The layout cycle keys work only outside text panes, so cycling never puts
// focus in one: the next press is a layout key again, not text.
func TestLayoutCycleNeverLandsInATextPane(t *testing.T) {
	m, _ := tourModel(t)
	m.composerEnabled = true
	m.focusPane(paneRequest)
	for i := 0; i < 8; i++ {
		m.Update(tea.KeyPressMsg{Code: '+', Text: "+"})
		if m.textLevel() || m.currentPane() != paneRequest {
			t.Fatalf("press %d (%s): focus in %s, text %v", i+1, m.status, paneNames[m.currentPane()], m.textLevel())
		}
	}
	// From a pane the next layout hides (Explore to Inspect hides
	// Composer), focus moves to Tabs.
	m.applyTaskLayout(3, true)
	if m.currentPane() != paneComposer {
		t.Fatalf("Explore from Help focuses %s", paneNames[m.currentPane()])
	}
	m.Update(tea.KeyPressMsg{Code: '_', Text: "_"})
	if m.currentPane() != paneRequest || m.textLevel() {
		t.Fatalf("leaving Explore: focus in %s", paneNames[m.currentPane()])
	}
}

// The focused pane, whichever it is, has the faint tint over its whole
// surface, editor text included, and no other pane does (Panes).
func TestEveryFocusedPaneIsTinted(t *testing.T) {
	m, _ := tourModel(t)
	m.composerEnabled = true
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	for pane := paneWorkspaces; pane <= paneResponse; pane++ {
		m.focusPane(pane)
		if m.currentPane() != pane {
			t.Fatalf("focusPane(%d) focused %d", pane, m.currentPane())
		}
		cells := renderedCells(t, m, colorprofile.TrueColor)
		rect := m.tintRect(pane)
		if pane <= paneRequest {
			rect = m.paneRect(pane)
		}
		tinted := 0
		for y := 0; y < m.height; y++ {
			for x := 0; x < m.width; x++ {
				c := cells.CellAt(x, y)
				if c == nil || c.Width == 0 || c.Style.Bg == nil {
					continue
				}
				inside := x >= rect.Min.X-1 && x < rect.Max.X && y >= rect.Min.Y && y < rect.Max.Y // with the divider it joins
				switch {
				case sameColor(c.Style.Bg, colors.focusedRegionBackground):
					if !inside {
						t.Fatalf("pane %d focused: tint at (%d,%d), outside %v", pane, x, y, rect)
					}
					tinted++
				case sameColor(c.Style.Bg, colors.background) && x >= rect.Min.X && x < rect.Max.X && y >= rect.Min.Y && y < rect.Max.Y:
					t.Fatalf("pane %d focused: (%d,%d) %q inside it is untinted", pane, x, y, c.Content)
				}
			}
		}
		if tinted == 0 {
			t.Fatalf("pane %d focused: nothing tinted", pane)
		}
	}
}
