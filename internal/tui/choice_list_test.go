package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestBoundedOperationChoices(t *testing.T) {
	t.Parallel()
	for _, width := range []int{72, 100} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := fixture()
			m.Update(tea.WindowSizeMsg{Width: width, Height: 14})
			r := m.request()
			for i := 0; i < 20; i++ {
				r.operations = append(r.operations, fmt.Sprintf("操作%02d_%s", i, strings.Repeat("界", 20)))
			}
			r.operation = 19
			m.requestAction(actRequestOperation, 0)
			check := func() []hit {
				frame, hits := m.layout()
				screen := uv.NewScreenBuffer(m.width, m.height)
				uv.NewStyledString(frame).Draw(screen, screen.Bounds())
				options := []hit{}
				for _, h := range hits {
					if h.action == actRequestOption {
						options = append(options, h)
						if h.index != r.operationOffset+len(options)-1 || h.y >= m.height-2 || h.x+h.width > m.width {
							t.Fatalf("invalid visible hit %+v offset=%d", h, r.operationOffset)
						}
						for x := h.x; x < h.x+h.width; x++ {
							c := screen.CellAt(x, h.y)
							if c != nil && c.Width == 0 {
								continue
							}
							if c == nil || c.Style.Bg == nil {
								t.Fatalf("unpainted choice at %d,%d", x, h.y)
							}
							if h.index == r.option {
								wr, wg, wb, wa := lipgloss.Color(colors.selection).RGBA()
								ar, ag, ab, aa := c.Style.Bg.RGBA()
								if ar != wr || ag != wg || ab != wb || aa != wa {
									t.Fatal("selection background lost")
								}
							}
						}
					}
				}
				if len(options) != m.operationChoiceCapacity() {
					t.Fatalf("visible options=%d", len(options))
				}
				return options
			}
			options := check()
			if options[len(options)-1].index != 19 {
				t.Fatal("opening did not reveal selection")
			}
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyHome})
			if r.option != 0 || r.operationOffset != 0 {
				t.Fatal("home failed")
			}
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyPgDown})
			if r.option != m.operationChoiceCapacity() {
				t.Fatalf("page down=%d", r.option)
			}
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyPgUp})
			if r.option != 0 {
				t.Fatal("page up failed")
			}
			options = check()
			focus := m.contentFocus
			for i := 0; i < 12; i++ {
				m.requestChoiceWheel(tea.Mouse{X: options[0].x, Y: options[0].y, Button: tea.MouseWheelDown})
			}
			if r.operationOffset != 12 || r.option != 0 || m.contentFocus != focus {
				t.Fatal("wheel changed focus/selection or wrong distance")
			}
			check() // Ordinary redraw must not snap back to the offscreen selection.
			m.requestChoiceWheel(tea.Mouse{X: options[0].x, Y: options[0].y, Button: tea.MouseWheelUp})
			if r.operationOffset != 11 {
				t.Fatal("immediate reversal failed")
			}
			m.Update(tea.WindowSizeMsg{Width: width, Height: 16})
			m.layout()
			if r.operationOffset != 0 {
				t.Fatal("resize did not reveal offscreen selection")
			}
			m.Update(tea.WindowSizeMsg{Width: width, Height: 14})
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyEnd})
			check()
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyDown})
			if r.option != 0 || r.operationOffset != 0 {
				t.Fatal("arrow wrap lost")
			}
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyUp})
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			if r.operation != 19 || r.dropdown {
				t.Fatal("keyboard confirmation failed")
			}
			m.requestAction(actRequestOperation, 0)
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyHome})
			m.routeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
			if r.operation != 19 || r.dropdown {
				t.Fatal("escape committed selection")
			}
			m.requestAction(actRequestOperation, 0)
			options = check()
			chosen := options[1]
			click(m, chosen)
			if r.operation != chosen.index || r.dropdown {
				t.Fatal("click did not map through offset")
			}
		})
	}
}

func TestBoundedMethodChoices(t *testing.T) {
	t.Parallel()
	m := fixture()
	r := m.request()
	m.requestAction(actRequestMethod, 0)
	m.routeKey(tea.KeyPressMsg{Code: tea.KeyEnd})
	if r.methodOption != 1 {
		t.Fatal("method End failed")
	}
	m.routeKey(tea.KeyPressMsg{Code: tea.KeyDown})
	if r.methodOption != 0 {
		t.Fatal("method wrap failed")
	}
	m.routeKey(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.routeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if r.method != 1 || r.methodDropdown {
		t.Fatal("method page/confirm failed")
	}
}

func TestBoundedEnvironmentChoices(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 14})
	d := &environmentPicker{m: m, workspace: 0, names: []string{""}}
	for i := 0; i < 20; i++ {
		d.names = append(d.names, fmt.Sprintf("env-%02d-界界界", i))
	}
	m.pushOverlay(d)
	m.revealEnvironmentOption()
	key := func(code rune) { m.updateEnvironments(tea.KeyPressMsg{Code: code}) }
	key(tea.KeyEnd)
	if d.selected != len(d.names) {
		t.Fatal("Edit action not reachable")
	}
	frame, hits := m.layout()
	options := []hit{}
	for _, h := range hits {
		if h.action == actEnvironmentOption {
			options = append(options, h)
		}
	}
	if len(options) != m.environmentPickerCapacity() {
		t.Fatal("wrong environment capacity")
	}
	// The popup is bounded by the same existing modal cell audit.
	width, height := min(42, m.width-4), min(max(8, len(d.names)+5), m.height-4)
	x, y, _, _ := m.environmentPickerGeometry(len(d.names)) // under the request bar's chip
	assertModalFrame(t, frame, m.width, m.height, x, y, width, height)
	assertModalHits(t, hits, x, y, width, height)
	key(tea.KeyHome)
	key(tea.KeyPgDown)
	if d.selected != m.environmentPickerCapacity() {
		t.Fatal("environment page down failed")
	}
	key(tea.KeyPgUp)
	if d.selected != 0 {
		t.Fatal("environment page up failed")
	}
	m.layout()
	first := target(t, m, actEnvironmentOption, 0)
	m.updateEnvironments(tea.MouseWheelMsg{X: first.x, Y: first.y, Button: tea.MouseWheelDown})
	if d.offset != 1 || d.selected != 0 {
		t.Fatal("environment wheel changed selection")
	}
	m.layout()
	if d.offset != 1 {
		t.Fatal("render snapped wheel viewport")
	}
	m.updateEnvironments(tea.MouseWheelMsg{X: first.x, Y: first.y, Button: tea.MouseWheelUp})
	if d.offset != 0 {
		t.Fatal("environment wheel reversal failed")
	}
	key(tea.KeyEscape)
	if m.environmentPickerOpen() != nil {
		t.Fatal("environment escape failed")
	}
}
