package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Counterparts, on the fake, of real-Neovim tests that guard accepted
// terminal-UI rules (neovimTestGates in gates_test.go lists each pair). They run in
// make check. The fake records what the host asked the editor to do and renders
// through the production decoder, so wheel routing, focus and painted cells are
// checked here; Neovim's own behavior stays in make test and make e2e.

// scrollsSince returns the scroll requests recorded after the first n.
func (f *fakeEditor) scrollsSince(n int) []fakeScroll {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeScroll(nil), f.scrolls[n:]...)
}

func (f *fakeEditor) scrollCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.scrolls)
}

// Port of TestWheelOwnershipAcrossAllNativeViews: a wheel event moves exactly
// the pane under the pointer, one step in its own direction, and never changes
// focus, whichever pane has it and whichever views are showing.
func TestFakeWheelOwnershipAcrossAllNativeViews(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		for _, headers := range []bool{false, true} {
			for _, http := range []bool{false, true} {
				t.Run(fmt.Sprintf("vim=%t/headers=%t/http=%t", vim, headers, http), func(t *testing.T) {
					t.Parallel()
					m, f := fakeEditorModel(t)
					setVimMode(t, m, vim)
					lower := "variables"
					if headers {
						m.request().inputView = 1
						lower = "headers"
					}
					if http {
						m.request().responseView = 1
					}
					m.syncEditorPanes()
					panes := []string{"query", lower, "response"}
					for _, focus := range append([]string{""}, panes...) {
						if focus == "" {
							m.contentFocus = actNone
						} else {
							m.focusEditorPane(focus)
							m.syncEditorPanes()
						}
						for _, name := range panes {
							pane, ok := m.editorPane(name)
							if !ok {
								t.Fatalf("pane %s missing", name)
							}
							for _, direction := range []struct {
								button tea.MouseButton
								name   string
							}{{tea.MouseWheelDown, "down"}, {tea.MouseWheelUp, "up"}, {tea.MouseWheelRight, "right"}, {tea.MouseWheelLeft, "left"}} {
								before := f.scrollCount()
								contentFocus, navFocus := m.contentFocus, m.focus
								m.Update(tea.MouseWheelMsg{X: pane.x + 6, Y: pane.y, Button: direction.button})
								got := f.scrollsSince(before)
								if len(got) != 1 || got[0].Pane != name || got[0].Direction != direction.name {
									t.Fatalf("focus=%q target=%s %s: scroll requests %+v, want one for the target", focus, name, direction.name, got)
								}
								if m.contentFocus != contentFocus || m.focus != navFocus {
									t.Fatal("wheel changed focus")
								}
							}
						}
					}
				})
			}
		}
	}
}

// Port of TestModalWheelCaptureAcrossBackgroundRegions: while any dialog is
// open, no wheel event moves the background tabs, workspaces or editors.
func TestFakeModalWheelCaptureAcrossBackgroundRegions(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"help", "name", "menu", "bindings", "method", "operation", "environment-picker", "environment-editor", "response-details"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			for i := 0; i < 40; i++ {
				m.State.Workspaces = append(m.State.Workspaces, Workspace{Name: fmt.Sprint(i), Tabs: []Tab{{Name: "Only"}}})
				m.current().Tabs = append(m.current().Tabs, Tab{Name: fmt.Sprint(i)})
			}
			switch kind {
			case "help":
				m.pushOverlay(&helpOverlay{m: m})
			case "name":
				m.startName(actNewTab)
			case "menu":
				m.openMenu(hit{x: 50, y: 1, width: 10, height: 1, action: actTab, index: 0})
			case "bindings":
				m.openEditorBindings()
			case "method":
				m.request().methodDropdown = true
			case "operation":
				m.request().operations = []string{"One", "Two"}
				m.request().dropdown = true
			case "environment-picker":
				m.openEnvironmentPicker(0)
			case "environment-editor":
				m.openEnvironmentEditor()
			case "response-details":
				m.openResponseDetails()
			}
			before := f.scrollCount()
			for _, point := range [][2]int{{4, 5}, {40, 0}, {139, 38}} {
				for _, direction := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelLeft, tea.MouseWheelRight} {
					m.Update(tea.MouseWheelMsg{X: point[0], Y: point[1], Button: direction})
					if m.workspaceOffset != 0 || m.tabOffset != 0 || m.State.Active != 0 || m.current().Active != 0 {
						t.Fatal("modal wheel moved background navigation")
					}
					for _, scroll := range f.scrollsSince(before) {
						if scroll.Pane != "environments" {
							t.Fatalf("modal wheel reached background pane %s", scroll.Pane)
						}
					}
				}
			}
		})
	}
}

// Port of TestWheelOwnershipOnSeparatorsAndCollapsedPanes: dividers, collapsed
// rails and the terminal's last cell belong to no editor.
func TestFakeWheelOwnershipOnSeparatorsAndCollapsedPanes(t *testing.T) {
	t.Parallel()
	for _, collapsed := range []string{"", "query", "response", "composer"} {
		t.Run(collapsed, func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			if collapsed == "composer" {
				m.composerEnabled = true
				m.composer().collapsed = true
			}
			m.request().queryCollapsed = collapsed == "query"
			m.request().responseCollapsed = collapsed == "response"
			m.syncEditorPanes()
			g := m.requestGeometry()
			points := [][2]int{{g.x + g.query, 8}, {m.width - 1, m.height - 1}}
			switch collapsed {
			case "query":
				points = append(points, [2]int{g.x + 1, 8})
			case "response":
				points = append(points, [2]int{g.responseX() + 1, 8})
			case "composer":
				points = append(points, [2]int{m.sidebarWidth() + 1, 8})
			default:
				points = append(points, [2]int{g.x + 3, g.y + g.split - 1})
			}
			before := f.scrollCount()
			for _, point := range points {
				m.Update(tea.MouseWheelMsg{X: point[0], Y: point[1], Button: tea.MouseWheelDown})
				if got := f.scrollsSince(before); len(got) != 0 {
					t.Fatalf("separator/collapsed wheel reached %s at %v", got[0].Pane, point)
				}
			}
		})
	}
}

// Port of TestEditorWheelRapidReversal: a reversal sequence reaches the editor
// event by event, in order, with no read between them, and ends on the row the
// same sequence gives in any order-preserving implementation.
func TestFakeEditorWheelRapidReversal(t *testing.T) {
	t.Parallel()
	for _, vim := range []bool{false, true} {
		t.Run(fmt.Sprintf("vim=%v", vim), func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			setVimMode(t, m, vim)
			m.focusEditorPane("response")
			m.syncEditorPanes()
			pane, _ := m.editorPane("response")
			events := []tea.MouseButton{tea.MouseWheelUp, tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelDown, tea.MouseWheelDown, tea.MouseWheelUp, tea.MouseWheelDown}
			names := map[tea.MouseButton]string{tea.MouseWheelUp: "up", tea.MouseWheelDown: "down"}
			for cycle := 0; cycle < 20; cycle++ {
				f.mu.Lock()
				f.top["response"] = 0
				f.render()
				f.mu.Unlock()
				f.deliver()
				before := f.scrollCount()
				for _, button := range events {
					wheelAt(m, pane, button, 1)
				}
				got := f.scrollsSince(before)
				if len(got) != len(events) {
					t.Fatalf("cycle %d: %d scroll requests for %d wheel events", cycle, len(got), len(events))
				}
				for i, button := range events {
					if got[i].Pane != "response" || got[i].Direction != names[button] {
						t.Fatalf("cycle %d: request %d is %+v, want response %s", cycle, i, got[i], names[button])
					}
				}
				if top, _ := f.view("response"); top != 2 {
					t.Fatalf("cycle %d: viewport ended on row %d, want 2", cycle, top)
				}
				if row := firstRowCell(m, "response"); row != "row 0003" {
					t.Fatalf("cycle %d: first drawn row %q, want row 0003", cycle, row)
				}
			}
		})
	}
}

// environmentModalFixture opens the environments editor on the fake with a
// document showing the given line.
func environmentModalFixture(t *testing.T, line string) (*Model, *fakeEditor) {
	t.Helper()
	m, f := fakeEditorModel(t)
	m.focus = workspaces
	m.openEnvironmentEditor()
	if m.environmentEditorOpen() == nil {
		t.Fatal("environment editor did not open")
	}
	f.setText("environments", line)
	return m, f
}

func frameCells(m *Model) (*uv.ScreenBuffer, string) {
	frame, _ := m.layout()
	cells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(frame).Draw(cells, cells.Bounds())
	return &cells, frame
}

// Port of TestEnvironmentModalPreservesBackdropAndPaintsCells: opening the
// dialog keeps the selected workspace highlight, and every cell of the dialog,
// border included, has an explicit background.
func TestFakeEnvironmentModalPreservesBackdropAndPaintsCells(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	m.focus = workspaces
	beforeCells, _ := frameCells(m)
	m.openEnvironmentEditor()
	f.setText("environments", `{"Local": {"endpoint": "http://localhost"}}`)
	cells, _ := frameCells(m)
	for y := 2; y < 4; y++ {
		for x := 0; x < 18; x++ {
			a, b := beforeCells.CellAt(x, y), cells.CellAt(x, y)
			if a == nil || b == nil || a.Style.Bg == nil || b.Style.Bg == nil {
				t.Fatal("unpainted selected workspace")
			}
			ar, ag, ab, aa := a.Style.Bg.RGBA()
			br, bg, bb, ba := b.Style.Bg.RGBA()
			if ar != br || ag != bg || ab != bb || aa != ba {
				t.Fatal("modal changed workspace highlight")
			}
		}
	}
	x, y, w, h := m.environmentEditorGeometry()
	for row := y; row < y+h+2; row++ {
		for col := x; col < x+w+2; col++ {
			if cell := cells.CellAt(col, row); cell == nil || cell.Style.Bg == nil {
				t.Fatalf("unpainted modal cell %d,%d", col, row)
			}
		}
	}
	if r, _, _, _ := cells.CellAt(x+1, y+1).Style.Bg.RGBA(); r == 0 {
		t.Fatal("unexpected modal background")
	}
	// One row in the expanded list; the collapsed boxes retain three rows.
	m.closeEnvironmentEditor()
	if m.workspaceRowHeight() != 1 {
		t.Fatal("expanded workspace is not one row")
	}
	m.sidebarSize = collapsedSidebarWidth
	if m.workspaceRowHeight() != 3 {
		t.Fatal("collapsed proportions changed")
	}
}

// Port of TestNativeModalKeepsWideCharacters, on cells: the double-width
// glyphs survive the dialog's styling and its border stays intact.
func TestFakeNativeModalKeepsWideCharacters(t *testing.T) {
	t.Parallel()
	label := "環境 🧪"
	m, _ := environmentModalFixture(t, `{"local":{"label":"環境 🧪"}}`)
	cells, frame := frameCells(m)
	x, y, w, h := m.environmentEditorGeometry()
	found := false
	for row := y; row < y+h && !found; row++ {
		if strings.Contains(cellsText(cells, x, row, w), label) {
			found = true
		}
	}
	if !found {
		t.Fatal("native modal styling erased wide characters")
	}
	assertModalFrame(t, frame, m.width, m.height, x, y, w, h)
}

// fakeComposerResizeFixture is composerResizeFixture without a Neovim: the
// Composer has a loaded schema and a long query in the fake's documents.
func fakeComposerResizeFixture(t *testing.T) (*Model, *fakeEditor) {
	t.Helper()
	return fakeComposerFixtureLines(t, 120)
}

// fakeComposerFixtureLines is the fixture with a query of the given number of
// selection lines; the real swipe test uses 600.
func fakeComposerFixtureLines(t *testing.T, lines int) (*Model, *fakeEditor) {
	t.Helper()
	m, f := fakeEditorModel(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	var text strings.Builder
	text.WriteString("query Hello {\n  user(id: \"1\") {\n")
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&text, "    item%d: id\n", i)
	}
	text.WriteString("  }\n}")
	f.edit(m.request().queryPath, text.String())
	m.refreshComposerDocument(true)
	return m, f
}

// Port of the expanded and collapsed Composer cases of
// TestEditorDividerRenderingMatchesFreshLayout (the disabled case is
// TestFakeDividerRenderingMatchesFreshLayout): a drag of any divider renders the
// same cells as a freshly composed layout at every step.
func TestFakeDividerRenderingMatchesFreshLayoutWithComposer(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"expanded", "collapsed"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			m, _ := fakeComposerResizeFixture(t)
			if m.composer().tree == nil && state == "expanded" {
				t.Fatal("the Composer fixture has no tree, so the expanded layout is not exercised")
			}
			if state == "collapsed" {
				m.composer().collapsed = true
				m.syncEditorPanes()
			}
			checkEditorDividerRenderingMatchesFreshLayout(t, m)
		})
	}
}

// Port of TestEnvironmentModalKeepsEditorInsideFrame: through terminal resizes,
// the dialog keeps its border, hit targets and backdrop, both with the stale
// native grid still pending and after its redraw lands.
func TestFakeEnvironmentModalKeepsEditorInsideFrame(t *testing.T) {
	t.Parallel()
	for _, preview := range []bool{false, true} {
		t.Run(fmt.Sprintf("preview=%v", preview), func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			if preview {
				m.request().url.SetValue("https://example.test/graphql")
				f.edit(requestDocumentPath(m.request().queryPath, "variables.json"), "{}")
				m.openRequestPreview()
			} else {
				m.openEnvironmentEditor()
			}
			if m.environmentEditorOpen() == nil {
				t.Fatal(m.status)
			}
			f.holdRedraws()
			for _, size := range [][2]int{{140, 42}, {72, 14}, {100, 20}, {140, 42}} {
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				check := func() {
					t.Helper()
					frame, hits := m.layout()
					x, y, w, h := m.environmentEditorGeometry()
					assertModalFrame(t, frame, m.width, m.height, x, y, w, h)
					assertModalHits(t, hits, x, y, w, h)
					assertModalBackdrop(t, m.environmentEditorOpen().backdrop.Render(), frame, m.width, m.height, x, y, w, h)
				}
				check() // The previous native grid must clip correctly before the resize redraw.
				f.releaseRedraws()
				check()
			}
		})
	}
}

// Port of TestEditorGeometryLeavesRootGridStable: the shared root grid follows
// the terminal size, and only a terminal resize changes it; each editor window
// is configured at its pane's size.
func TestFakeGeometryLeavesRootGridStable(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	check := func() {
		t.Helper()
		f.mu.Lock()
		root, configs := f.root, f.configs
		f.mu.Unlock()
		pane, ok := m.editorPane("query")
		var width, height int
		for _, c := range configs {
			if c["name"] == "query" {
				width, height = c["width"].(int), c["height"].(int)
			}
		}
		if !ok || root != [2]int{max(40, m.width), max(12, m.height)} || width != pane.width || height != pane.height-1 {
			t.Fatalf("root or external pane dimensions disagree: root=%v terminal=%dx%d window=%dx%d pane=%+v", root, m.width, m.height, width, height, pane)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42}) // the first size reaches the root grid
	check()
	toggleSidebarFromPaneLevel(t, m)
	check()
	toggleSidebarFromPaneLevel(t, m)
	check()
	m.resizingRequest = actRequestHorizontal
	g := m.requestGeometry()
	m.resizeRequest(g.x+g.query+2, g.y+2)
	m.syncEditorPanes()
	check()
	m.resizingRequest = actNone
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	check()
}

// Port of TestEditorProgramSwipeDrainLatency (on the fake, in make e2e): the real Bubble Tea loop and
// renderer drain 500 wheel events plus a reversal quickly, none lost. On the
// fake this measures the host (view reuse after a wheel); Neovim's own cost is
// not part of it.
func TestHostDrainsWheelSwipe(t *testing.T) {
	skipTimedUnderShort(t)
	m, f := fakeEditorModel(t)
	m.focusEditorPane("response")
	m.syncEditorPanes()
	pane, _ := m.editorPane("response")
	f.quiet = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	program := NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithWindowSize(140, 42), tea.WithoutSignals())
	done := make(chan error, 1)
	go func() { _, err := program.Run(); done <- err }()
	count := 500
	if editorResizeRaceBuild() {
		count = 30
	}
	started := time.Now()
	for i := 0; i < count; i++ {
		program.Send(tea.MouseWheelMsg{X: pane.x + 10, Y: pane.y + 2, Button: tea.MouseWheelDown})
	}
	program.Send(tea.MouseWheelMsg{X: pane.x + 10, Y: pane.y + 2, Button: tea.MouseWheelUp})
	program.Send(struct{}{}) // Dispatch barrier: the reversal finished before this arrives.
	elapsed := time.Since(started)
	program.Send(tea.QuitMsg{})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if top, _ := f.view("response"); top != count-1 {
		t.Fatalf("program lost the reversal: top=%d want %d", top, count-1)
	}
	if !editorResizeRaceBuild() && elapsed > 2*time.Second {
		t.Fatalf("input drained too slowly: %s", elapsed)
	}
}

// Port of TestEditorProgramDividerDragDrainLatency: 300 drag events and the
// release go through the real loop; the gesture ends and the width returns.
func TestHostDrainsDividerDrag(t *testing.T) {
	skipTimedUnderShort(t)
	m, f := fakeEditorModel(t)
	g := m.requestGeometry()
	f.quiet = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	program := NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithWindowSize(140, 42), tea.WithoutSignals())
	done := make(chan error, 1)
	go func() { _, err := program.Run(); done <- err }()
	count := 300
	if editorResizeRaceBuild() {
		count = 30
	}
	start := time.Now()
	program.Send(tea.MouseClickMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	for i := 0; i < count; i++ {
		program.Send(tea.MouseMotionMsg{X: g.x + g.query + i%20 - 10, Y: g.y + 3, Button: tea.MouseLeft})
	}
	program.Send(tea.MouseReleaseMsg{X: g.x + g.query, Y: g.y + 3, Button: tea.MouseLeft})
	program.Send(tea.Quit())
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		program.Kill()
		t.Fatal("divider input did not drain")
	}
	if m.resizingRequest != actNone || m.requestGeometry().query != g.query {
		t.Fatal("release or reversal was not applied")
	}
	var width int
	f.mu.Lock()
	for _, c := range f.configs {
		if c["name"] == "query" {
			width = c["width"].(int)
		}
	}
	f.mu.Unlock()
	if width != g.query {
		t.Fatalf("editor ended at width %d, want %d", width, g.query)
	}
	if !editorResizeRaceBuild() && time.Since(start) > 2*time.Second {
		t.Fatalf("divider input backlog: %s", time.Since(start))
	}
}

// M2: every way back into an editor pane tells Neovim, so a blur remembered for
// a buffer does not outlive the blur. The terminal blurring and refocusing, a
// terminal that reports no focus (the next key is the refocus), and closing help
// each end with veloql_refocus for the focused pane.
func TestFakeRefocusAfterEveryBlurPath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		leave tea.Msg
		back  []tea.Msg
	}{
		{"terminal focus", tea.BlurMsg{}, []tea.Msg{tea.FocusMsg{}}},
		{"terminal without focus reports", tea.BlurMsg{}, []tea.Msg{tea.KeyPressMsg{Code: 'a', Text: "a"}}},
		{"help", tea.KeyPressMsg{Code: tea.KeyF1}, []tea.Msg{tea.KeyPressMsg{Code: tea.KeyEscape}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, f := fakeEditorModel(t)
			m.focusEditorPane("query")
			m.syncEditorPanes()
			blurs, refocus := len(f.callsTo("veloql_blur")), len(f.callsTo("veloql_refocus"))
			m.Update(tc.leave)
			if got := len(f.callsTo("veloql_blur")); got != blurs+1 {
				t.Fatalf("leaving: %d blur calls, want %d", got, blurs+1)
			}
			if got := len(f.callsTo("veloql_refocus")); got != refocus {
				t.Fatalf("refocus called before returning: %d", got)
			}
			for _, msg := range tc.back {
				m.Update(msg)
			}
			calls := f.callsTo("veloql_refocus")
			if len(calls) != refocus+1 {
				t.Fatalf("returning: %d refocus calls, want %d", len(calls), refocus+1)
			}
			pane, _ := m.editorPane("query")
			if len(calls[len(calls)-1].Args) == 0 || calls[len(calls)-1].Args[0] != pane.path {
				t.Errorf("refocus args %v, want the Query path %q", calls[len(calls)-1].Args, pane.path)
			}
		})
	}
}

// M3: the fake's redraws reach the host the way a Neovim's do. The frame is not
// written into the editor when the fake renders; it becomes a message that goes
// through Update, so the production editorFrame handler runs on the fake as
// well.
func TestFakeFramesArriveAsMessages(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	p := m.neovimEditor
	rows := func() string {
		for _, grid := range p.frame.grids {
			if grid.win == p.windows["query"] && grid.win != 0 {
				return strings.TrimSpace(ansi.Strip(grid.render()))
			}
		}
		return ""
	}
	before := rows()
	f.mu.Lock()
	f.text = map[string][]string{"query": {"typed in Neovim"}}
	f.render()
	f.mu.Unlock()
	if got := rows(); got != before {
		t.Fatalf("the fake wrote the frame into the host itself: %q", got)
	}
	m.Update(tea.MouseMotionMsg{X: 0, Y: 0}) // the next message takes the frame
	if got := rows(); !strings.HasPrefix(got, "typed in Neovim") {
		t.Fatalf("the frame did not arrive through Update: %.40q", got)
	}
}

// Port of the composer=false case of TestEditorWheelReusesOnlyUnchangedView: a
// wheel step leaves the composed frame alone until Neovim's redraw changes it,
// and the redraw then replaces it with what a fresh layout draws. Both cases
// (with and without the Composer) also run on real Neovim in make integration.
func TestFakeWheelReusesOnlyUnchangedView(t *testing.T) {
	t.Parallel()
	m, f := fakeEditorModel(t)
	pane, _ := m.editorPane("response")
	before := m.View()
	f.holdRedraws()
	editorWheel(m, pane, tea.MouseWheelDown, 1)
	if got := m.View(); got.Content != before.Content {
		t.Fatal("wheel recomposed a frame before native redraw changed it")
	}
	f.releaseRedraws()
	view := m.View()
	if row := strings.Split(ansi.Strip(view.Content), "\n")[pane.y]; !strings.Contains(row, "row 0002") {
		t.Fatalf("the redraw did not reach the frame: %q", row)
	}
	assertEditorViewMatchesFreshLayout(t, m, view.Content)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.View()
}

// Ports of the timed Composer runs (TestComposerPaneResizeDrainLatency,
// TestComposerProgramPaneResizeDrainLatency, TestEditorProgramSwipeWithComposerDrainLatency),
// on the fake: the host loop with a loaded Composer drains a divider drag or a
// swipe without backlog. Neovim's own cost under a loaded Composer is not part
// of them (make perf measures it); the real-Neovim runs stay in make test. They
// are timed, so they must not share the machine with six other Neovims, which
// is why they are here and not in make integration.
func TestHostComposerPaneResizeLatency(t *testing.T) {
	skipTimedUnderShort(t)
	for _, action := range []string{"request-horizontal", "request-vertical", "request-composer-divider", "request-composer-info-divider"} {
		t.Run(action, func(t *testing.T) {
			m, _ := fakeComposerResizeFixture(t)
			h := target(t, m, uiActionNamed(action), 0)
			m.Update(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			m.View()
			count := 30
			if editorResizeRaceBuild() {
				count = 5
			}
			start := time.Now()
			for i := 0; i < count; i++ {
				x, y := h.x, h.y
				if action == "request-composer-info-divider" || action == "request-vertical" {
					y += i%6 - 3
				} else {
					x += i%6 - 3
				}
				m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
				m.View()
			}
			m.Update(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			m.View()
			if elapsed := time.Since(start); !editorResizeRaceBuild() && elapsed > time.Second {
				t.Fatalf("Composer pane resize backlog: %s", elapsed)
			}
		})
	}
}

func TestHostDrainsComposerPaneResize(t *testing.T) {
	skipTimedUnderShort(t)
	for _, action := range []string{"request-horizontal", "request-vertical", "request-composer-divider", "request-composer-info-divider"} {
		t.Run(action, func(t *testing.T) {
			m, _ := fakeComposerResizeFixture(t)
			h := target(t, m, uiActionNamed(action), 0)
			selected := m.composer().selected
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			program := NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithWindowSize(140, 42), tea.WithoutSignals())
			done := make(chan error, 1)
			go func() { _, err := program.Run(); done <- err }()
			count := 150
			if editorResizeRaceBuild() {
				count = 10
			}
			start := time.Now()
			program.Send(tea.MouseClickMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			for i := 0; i < count; i++ {
				x, y := h.x, h.y
				if action == "request-vertical" || action == "request-composer-info-divider" {
					y += i%6 - 3
				} else {
					x += i%6 - 3
				}
				program.Send(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
			}
			program.Send(tea.MouseReleaseMsg{X: h.x, Y: h.y, Button: tea.MouseLeft})
			program.Send(tea.QuitMsg{})
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(15 * time.Second):
				program.Kill()
				t.Fatal("resize input stalled")
			}
			if m.resizingRequest != actNone || m.composer().selected != selected {
				t.Fatal("resize lost release or selection")
			}
			if elapsed := time.Since(start); !editorResizeRaceBuild() && elapsed > 2*time.Second {
				t.Fatalf("resize input backlog: %s", elapsed)
			}
		})
	}
}

func TestHostDrainsWheelSwipeWithComposer(t *testing.T) {
	skipTimedUnderShort(t)
	m, f := fakeComposerFixtureLines(t, 600) // the real test's document
	m.focusEditorPane("query")
	m.syncEditorPanes()
	pane, _ := m.editorPane("query")
	count := 500
	if editorResizeRaceBuild() {
		count = 30
	}
	limit := 2 * time.Second
	if editorResizeRaceBuild() {
		limit = 0
	}
	runWheelBurst(t, m, pane.x+10, pane.y+2, count, limit)
	if top, _ := f.view("query"); top != count-1 {
		t.Fatalf("program lost the reversal: top=%d want %d", top, count-1)
	}
}
