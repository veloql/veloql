package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Host behavior on the fake editor. The Neovim side of each behavior (a window
// really moving one row, a register really filled) stays covered by the
// real-editor tests and by make e2e; these tests prove what the host decides.

func wheelAt(m *Model, pane editorPane, button tea.MouseButton, n int) {
	for i := 0; i < n; i++ {
		m.Update(tea.MouseWheelMsg{X: pane.x + 10, Y: pane.y + 2, Button: button})
	}
}

func firstRowCell(m *Model, name string) string {
	grid := m.neovimEditor.frame.grids[pane2grid(m, name)]
	if grid.cells == nil {
		return ""
	}
	var text string
	for x := 0; x < len("row 0001"); x++ {
		if c := grid.cells.CellAt(x, 0); c != nil {
			text += c.Content
		}
	}
	return text
}

// One wheel event moves exactly one row, in both directions, in every pane.
func TestFakeWheelMovesOneRowPerEvent(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"query", "variables", "response"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			pane, _ := m.editorPane(name)
			wheelAt(m, pane, tea.MouseWheelDown, 1)
			if got := firstRowCell(m, name); got != "row 0002" {
				t.Fatalf("after one wheel down the first row is %q, want row 0002", got)
			}
			wheelAt(m, pane, tea.MouseWheelUp, 1)
			if got := firstRowCell(m, name); got != "row 0001" {
				t.Fatalf("after reversal the first row is %q, want row 0001", got)
			}
			if len(f.scrolls) != 2 || f.scrolls[0].Direction != "down" || f.scrolls[1].Direction != "up" {
				t.Fatalf("scroll calls = %+v, want down then up", f.scrolls)
			}
		})
	}
}

// Bursts and immediate reversals reach the editor one call per event and in
// order; nothing is merged, dropped or reordered.
func TestFakeWheelBurstsKeepEveryEventInOrder(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"query", "variables", "response"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			pane, _ := m.editorPane(name)
			var want []string
			for _, step := range []struct {
				button    tea.MouseButton
				direction string
				n         int
			}{{tea.MouseWheelDown, "down", 25}, {tea.MouseWheelUp, "up", 25}, {tea.MouseWheelUp, "up", 5}, {tea.MouseWheelDown, "down", 1}, {tea.MouseWheelDown, "down", 510}, {tea.MouseWheelUp, "up", 1}} {
				wheelAt(m, pane, step.button, step.n)
				for i := 0; i < step.n; i++ {
					want = append(want, step.direction)
				}
			}
			if len(f.scrolls) != len(want) {
				t.Fatalf("%d scroll calls for %d wheel events", len(f.scrolls), len(want))
			}
			for i, s := range f.scrolls {
				if s.Direction != want[i] || s.Pane != name {
					t.Fatalf("scroll %d = %+v, want %s on %s", i, s, want[i], name)
				}
			}
		})
	}
}

// Wheel input never changes focus and never types into the editor, so a
// selection held by the focused pane survives scrolling another pane.
func TestFakeWheelPreservesFocusAndInput(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	m.focusEditorPane("query")
	m.syncEditorPanes()
	focusCalls := len(f.callsTo("veloql_focus_pane"))
	for _, name := range []string{"response", "variables", "response"} {
		pane, _ := m.editorPane(name)
		wheelAt(m, pane, tea.MouseWheelDown, 10)
		wheelAt(m, pane, tea.MouseWheelUp, 3)
	}
	if m.focusedEditorPane() != "query" {
		t.Fatalf("wheel moved focus to %q", m.focusedEditorPane())
	}
	if len(f.keys) != 0 || len(f.mouse) != 0 || len(f.pastes) != 0 {
		t.Fatalf("wheel reached the editor as input: keys=%v mouse=%v pastes=%v", f.keys, f.mouse, f.pastes)
	}
	if got := len(f.callsTo("veloql_focus_pane")); got != focusCalls {
		t.Fatalf("wheel asked the editor to change focus %d times", got-focusCalls)
	}
}

// The window id, not the last frame, targets a wheel event, so a pending
// redraw cannot drop it.
func TestFakeWheelDoesNotDependOnRedrawGrid(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	pane, _ := m.editorPane("response")
	m.neovimEditor.frame = editorFrame{}
	wheelAt(m, pane, tea.MouseWheelDown, 1)
	wheelAt(m, pane, tea.MouseWheelUp, 1)
	if len(f.scrolls) != 2 || f.scrolls[0].Direction != "down" || f.scrolls[1].Direction != "up" {
		t.Fatalf("wheel dropped while redraw was pending: %+v", f.scrolls)
	}
}

// A click on the blank footer row must not press or drag in the editor, so the
// cursor stays; only the closing release may arrive.
func TestFakeFooterClickSendsNoMouseInput(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	m.focusEditorPane("response")
	m.syncEditorPanes()
	pane, _ := m.editorPane("response")
	m.Update(tea.MouseClickMsg{X: pane.x + 15, Y: pane.y + pane.height - 1, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: pane.x + 15, Y: pane.y + pane.height - 1, Button: tea.MouseLeft})
	for _, e := range f.mouse {
		if e.Action != "release" {
			t.Fatalf("footer click moved the editor cursor: %+v", e)
		}
	}
}

// A drag that leaves its origin pane keeps targeting that pane's grid with
// coordinates clamped inside it.
func TestFakeDragStaysInOriginPane(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	pane, _ := m.editorPane("query")
	m.Update(tea.MouseClickMsg{X: pane.x + 8, Y: pane.y + 1, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 0, Y: pane.y + 4, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 0, Y: pane.y + 4, Button: tea.MouseLeft})
	if len(f.mouse) < 3 {
		t.Fatalf("drag reached the editor as %d events, want press, drag, release", len(f.mouse))
	}
	grid := pane2grid(m, "query")
	for i, e := range f.mouse {
		if e.Grid != grid {
			t.Fatalf("event %d targeted grid %d, want the query grid %d", i, e.Grid, grid)
		}
		if e.Col < 0 || e.Col >= pane.width || e.Row < 0 || e.Row >= pane.height-1 {
			t.Fatalf("event %d at row %d col %d is outside the %dx%d pane", i, e.Row, e.Col, pane.width, pane.height-1)
		}
	}
	if last := f.mouse[len(f.mouse)-1]; last.Col != 0 || last.Row != 4 {
		t.Fatalf("release landed at row %d col %d, want clamped row 4 col 0", last.Row, last.Col)
	}
	if m.focusedEditorPane() != "query" {
		t.Fatal("drag changed focus")
	}
}

// Ctrl+J and F5 send in both editing modes from every focus, with no Kitty key
// reporting.
func TestFakeSendAnswersToCtrlJAndF5(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()
	keys := map[string]tea.KeyPressMsg{"ctrl+j": {Code: 'j', Mod: tea.ModCtrl}, "f5": {Code: tea.KeyF5}}
	for _, vim := range []bool{false, true} {
		for name, key := range keys {
			for _, focus := range []string{"", "request-url", "editor-query", "editor-variables", "request-composer"} {
				t.Run(fmt.Sprintf("%s/vim=%v/focus=%q", name, vim, focus), func(t *testing.T) {
					t.Parallel()
					m, f := fakeEditorModel(t)
					setVimMode(t, m, vim)
					f.edit(requestDocumentPath(m.request().queryPath, "variables.json"), "{}")
					m.request().url.SetValue(server.URL)
					m.setContentFocus(uiActionNamed(focus))
					m.syncEditorPanes()
					_, cmd := m.Update(key)
					if cmd == nil || !m.request().responsePending {
						t.Errorf("did not send: status %q", m.status)
					}
				})
			}
		}
	}
}

// Response is navigable from the keyboard in both modes. Default mode runs
// the named editor command; Vim mode forwards the native key. Focus stays in
// Response either way.
func TestFakeResponseKeysReachTheEditor(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		t.Run(fmt.Sprintf("vim=%v", vim), func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			setVimMode(t, m, vim)
			m.focusTaskEditor("response")
			m.syncEditorPanes()
			if m.focusedEditorPane() != "response" {
				t.Fatal("response not focused")
			}
			for _, key := range []struct {
				msg            tea.KeyPressMsg
				command, vimed string
			}{
				{tea.KeyPressMsg{Code: tea.KeyDown}, "down", "<down>"},
				{tea.KeyPressMsg{Code: tea.KeyUp}, "up", "<up>"},
				{tea.KeyPressMsg{Code: tea.KeyPgDown}, "page_down", "<PageDown>"},
				{tea.KeyPressMsg{Code: tea.KeyPgUp}, "page_up", "<PageUp>"},
				{tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl}, "bottom", "<C-end>"},
				{tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl}, "top", "<C-home>"},
				// Keyboard selection in Response (once lost in an input-model change).
				{tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}, "select_down", "<S-down>"},
				{tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModShift}, "select_end", "<S-end>"},
			} {
				keys, executed := len(f.keys), len(f.callsTo("veloql_execute"))
				m.Update(key.msg)
				if vim {
					if len(f.keys) != keys+1 || f.keys[keys] != key.vimed {
						t.Fatalf("%v sent %v, want the native key %s", key.msg, f.keys[keys:], key.vimed)
					}
					continue
				}
				// Desktop mode: the command's keys (desktopKeys), sent as typing.
				calls := f.callsTo("veloql_execute")
				if len(calls) != executed || len(f.keys) != keys+1 || f.keys[keys] != desktopKeys[key.command] {
					t.Fatalf("%v ran %v with keys %v, want the %s keys %q only", key.msg, calls[executed:], f.keys[keys:], key.command, desktopKeys[key.command])
				}
			}
			if !vim {
				m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
				if m.bindingsDialog() == nil || m.bindingsDialog().prompt != "find" {
					t.Error("/ did not open Response search in default mode")
				}
				m.closeOverlay(m.bindingsDialog())
			}
			if m.focusedEditorPane() != "response" {
				t.Error("keys moved focus out of Response")
			}
		})
	}
}

// Shutdown is the one exit path: the session is saved once, and closing again
// afterwards neither saves nor closes the editor twice.
func TestFakeShutdownSavesSessionOnce(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	if err := m.Shutdown(); err != nil {
		t.Fatal(err)
	}
	m.CloseNeovimEditor()
	m.CloseNeovimEditor()
	if n := len(f.callsTo("veloql_save_session")); n != 1 {
		t.Fatalf("session saved %d times during shutdown; want 1", n)
	}
	if !f.closed {
		t.Fatal("shutdown did not close the editor")
	}
}
