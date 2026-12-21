package tui

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

func TestRequestLayoutInteractions(t *testing.T) {
	t.Parallel()
	m := fixture()
	r := m.request()
	click(m, target(t, m, actRequestUrl, 0))
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if r.url.Value() != "q" {
		t.Fatal("URL input intercepted by navigation")
	}
	header := target(t, m, actRequestVariablesHeader, 0)
	click(m, header)
	m.Update(tea.MouseReleaseMsg{X: header.x, Y: header.y, Button: tea.MouseLeft})
	if !r.variablesCollapsed || m.requestGeometry().split != m.requestGeometry().height-1 {
		t.Fatal("Variables header did not collapse to one row")
	}
	header = target(t, m, actRequestVariablesHeader, 0)
	click(m, header)
	m.Update(tea.MouseReleaseMsg{X: header.x, Y: header.y, Button: tea.MouseLeft})
	if r.variablesCollapsed {
		t.Fatal("Variables header click did not expand")
	}

	press(m, tea.KeyEscape, 0)
	before := m.requestGeometry()
	h := target(t, m, actRequestHorizontal, 0)
	click(m, h)
	m.Update(tea.MouseMotionMsg{X: h.x + 4, Y: h.y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: h.x + 4, Y: h.y, Button: tea.MouseLeft})
	if m.requestGeometry().query != before.query+4 || m.resizingRequest != actNone {
		t.Fatal("horizontal drag did not resize/release")
	}
	h = target(t, m, actRequestVertical, 0)
	click(m, h)
	m.Update(tea.MouseReleaseMsg{X: h.x, Y: h.y - 2, Button: tea.MouseLeft})
	if m.requestGeometry().split != before.split-2 {
		t.Fatal("subsection divider did not resize")
	}
	header = target(t, m, actRequestVariablesHeader, 0)
	startSplit := m.requestGeometry().split
	click(m, header)
	for _, delta := range []int{1, 2, 0, -1} {
		m.Update(tea.MouseMotionMsg{X: header.x, Y: header.y + delta, Button: tea.MouseLeft})
		if m.requestGeometry().split != startSplit+delta {
			t.Fatal("Variables header drag jumped or failed to reverse")
		}
	}
	m.Update(tea.MouseReleaseMsg{X: header.x, Y: header.y - 1, Button: tea.MouseLeft})
	click(m, target(t, m, actRequestQuery, 0))
	if !r.queryCollapsed || m.requestGeometry().query != collapsedRequestWidth {
		t.Fatal("query did not collapse")
	}
	click(m, target(t, m, actRequestQuery, 0))
	// Owner decision (2026-11-23): restoring returns the width before the
	// collapse, here the one dragged 4 columns wider above.
	if r.queryCollapsed || m.requestGeometry().query != before.query+4 {
		t.Fatalf("query restored to width %d, want the width before collapsing, %d", m.requestGeometry().query, before.query+4)
	}
	click(m, target(t, m, actRequestResponse, 0))
	if !r.responseCollapsed {
		t.Fatal("response did not collapse")
	}
	click(m, target(t, m, actRequestQuery, 0))
	if r.responseCollapsed {
		t.Fatal("both panes collapsed")
	}
	click(m, target(t, m, actRequestQuery, 0))
	click(m, target(t, m, actRequestVariables, 0))
	if !r.variablesCollapsed {
		t.Fatal("variables did not collapse")
	}
	click(m, target(t, m, actRequestHttp, 0))
	if r.responseView != 1 {
		t.Fatal("response view did not switch")
	}
	press(m, tea.KeyEscape, 0)
	m.selectIndex(1)
	if m.request() == r || m.request().url.Value() != "" {
		t.Fatal("tabs share request layout")
	}
	m.selectIndex(0)
	if m.request() != r || r.url.Value() != "q" {
		t.Fatal("tab layout lost")
	}
}

func TestRequestKeyboardAndOperationVisibility(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.focus = tabs
	m.focus = workspaces
	press(m, tea.KeyF6, 0)
	if m.currentPane() != paneRequest || !m.onTabRow() {
		t.Fatal("F6 did not reach Request's tab row")
	}
	// Down goes on from the tab row into the URL, typing.
	press(m, tea.KeyDown, 0)
	if m.contentFocus != actRequestUrl || !m.request().url.Focused() {
		t.Fatal("Down did not reach the URL, typing")
	}
	pressText(m, "ab")
	if m.request().url.Value() != "ab" {
		t.Fatalf("typing after F6 gave URL %q", m.request().url.Value())
	}
	press(m, tea.KeyRight, 0) // at the end, with no operation stop: the environment
	if m.contentFocus != actRequestEnvironment {
		t.Fatalf("Right at the URL's end chose %v, want the environment (a single operation is no stop)", m.contentFocus)
	}
	press(m, tea.KeyLeft, 0) // back into the URL, at its end
	press(m, tea.KeyLeft, 0)
	press(m, tea.KeyLeft, 0)
	if m.contentFocus != actRequestUrl || m.request().url.Position() != 0 {
		t.Fatal("Left inside the URL did not move the caret")
	}
	press(m, tea.KeyLeft, 0)
	if m.contentFocus != actRequestMethod || m.request().url.Focused() {
		t.Fatal("Left at the URL's start did not choose the method")
	}
	press(m, tea.KeyRight, 0)
	if !m.request().url.Focused() || !m.textLevel() || m.request().url.Position() != 0 {
		t.Fatal("Right from the method did not type in the URL at its start")
	}
	press(m, tea.KeyEscape, 0)
	if !m.request().url.Focused() {
		t.Fatal("Esc in the URL left the field")
	}
	press(m, tea.KeyTab, 0)
	if m.currentPane() != paneQuery {
		t.Fatalf("Tab in the URL did not act as pane-level Tab: %v", m.currentPane())
	}
	r := m.request()
	click(m, target(t, m, actRequestMethod, 0))
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyEnter, 0)
	if r.method != 1 || r.methodDropdown {
		t.Fatal("method keyboard selection failed")
	}
	click(m, target(t, m, actRequestMethod, 0))
	click(m, target(t, m, actRequestMethodOption, 0))
	if r.method != 0 || r.methodDropdown {
		t.Fatal("method mouse selection failed")
	}
	for _, operations := range [][]string{nil, {"Only"}, {"One", "Two"}} {
		r.operations = operations
		_, hits := m.layout()
		found := false
		for _, h := range hits {
			if h.action == actRequestOperation {
				found = true
			}
		}
		if found != (len(operations) > 1) {
			t.Fatal("operation visibility does not follow operation count")
		}
	}
	click(m, target(t, m, actRequestOperation, 0))
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyEnter, 0)
	if r.operation != 1 || r.dropdown {
		t.Fatal("operation selection failed")
	}
	click(m, target(t, m, actRequestOperation, 0))
	click(m, target(t, m, actRequestOption, 0))
	if r.operation != 0 || r.dropdown {
		t.Fatal("operation mouse selection failed")
	}
}

func TestRequestRenderedCellsAndBounds(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{72, 14}, {100, 20}, {160, 45}} {
		m := New(DefaultState())
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, mode := range []string{"expanded", "query", "response", "variables", "operations", "variables-focused"} {
			r := m.request()
			r.operations = nil
			if mode == "operations" {
				r.operations = []string{"First", "Second"}
			}
			r.queryCollapsed = mode == "query"
			r.responseCollapsed = mode == "response"
			r.variablesCollapsed = mode == "variables"
			m.contentFocus = actNone
			if mode == "variables-focused" {
				m.contentFocus = actRequestVariables
			}
			content, hits := m.layout()
			rows := strings.Split(content, "\n")
			if len(rows) != m.height {
				t.Fatalf("%v %s: invalid frame height", size, mode)
			}
			for _, row := range rows {
				if lipgloss.Width(row) != m.width {
					t.Fatal("invalid frame width")
				}
			}
			for _, h := range hits {
				if strings.HasPrefix(h.action.String(), "request-") && (h.x < m.sidebarWidth() || h.y < 0 || h.x+h.width > m.width || h.y+h.height > m.height-1) {
					t.Fatalf("out of bounds hit: %+v", h)
				}
			}
			screen := uv.NewScreenBuffer(m.width, m.height)
			uv.NewStyledString(content).Draw(screen, screen.Bounds())
			for y := 3; y < m.height; y++ {
				for x := m.sidebarWidth(); x < m.width; x++ {
					cell := screen.CellAt(x, y)
					// Ultraviolet represents the second cell of a wide glyph as an
					// empty continuation; it displays with the leading cell's style.
					if cell != nil && cell.Content == "" && cell.Width == 0 && x > 0 {
						leading := screen.CellAt(x-1, y)
						if leading != nil && leading.Width == 2 && leading.Style.Bg != nil {
							continue
						}
					}
					if cell == nil || cell.Style.Bg == nil {
						t.Fatalf("unpainted request cell %d,%d", x, y)
					}
				}
			}
			g := m.requestGeometry()
			if r.queryCollapsed && (g.query != collapsedRequestWidth || g.response != g.width-collapsedRequestWidth-1) {
				t.Fatal("collapsed Query rail changed width")
			}
			if r.responseCollapsed && g.response != collapsedRequestWidth+1 {
				t.Fatal("collapsed Response lost its accepted outer spacing")
			}

			if g.x != m.sidebarWidth() || g.width != m.width-m.sidebarWidth() || g.y != tabBarHeight+requestToolbarHeight || g.y+g.height != m.height-2 {
				t.Fatal("request area has outer padding, toolbar gap, or extra status row")
			}
			url := target(t, m, actRequestUrl, 0)
			if url.y != tabBarHeight || url.height != requestToolbarHeight {
				t.Fatal("URL does not match toolbar height")
			}
			checkBackground := func(x, y int, expected string) {
				t.Helper()
				actual := screen.CellAt(x, y).Style.Bg
				wr, wg, wb, wa := lipgloss.Color(expected).RGBA()
				ar, ag, ab, aa := actual.RGBA()
				if ar != wr || ag != wg || ab != wb || aa != wa {
					t.Fatalf("cell %d,%d background: got %v want %s", x, y, actual, expected)
				}
			}
			for row := 0; row < requestToolbarHeight; row++ {
				for x := url.x; x < url.x+url.width; x++ {
					checkBackground(x, url.y+row, colors.panelBackground)
				}
				for x := m.width - 8; x < m.width; x++ {
					checkBackground(x, url.y+row, colors.tabBackground)
				}
				checkBackground(url.x+url.width, url.y+row, colors.background)
			}
			method := target(t, m, actRequestMethod, 0)
			if method.x != g.x || method.height != url.height || method.y != url.y {
				t.Fatal("method dropdown does not precede URL or match its size")
			}
			for row := 0; row < requestToolbarHeight; row++ {
				for x := method.x; x < method.x+method.width; x++ {
					checkBackground(x, method.y+row, colors.panelBackground)
				}
				expected := " "
				if row == requestToolbarHeight/2 {
					expected = "P"
				}
				if screen.CellAt(method.x+1, method.y+row).Content != expected {
					t.Fatal("method text not vertically centered")
				}
				expected = " "
				if row == requestToolbarHeight/2 {
					expected = "S"
				}
				if screen.CellAt(m.width-6, method.y+row).Content != expected {
					t.Fatal("Send text not vertically centered")
				}
			}
			if r.url.Placeholder != "https://api.example.com/graphql" {
				t.Fatal("missing fully qualified endpoint placeholder")
			}
			for x := g.x; x < m.width; x++ {
				glyph := "▔"
				if screen.CellAt(x, m.height-2).Content != glyph {
					t.Fatal("status top border missing")
				}
				checkBackground(x, m.height-2, colors.background)
			}
			if len(r.operations) > 1 {
				// The selector is in Query's heading, one row (Request area).
				operation := target(t, m, actRequestOperation, 0)
				if operation.y != g.y || operation.height != 1 || operation.x <= g.x || operation.x+operation.width > g.x+g.query {
					t.Fatalf("Operation at %+v, want in Query's heading", operation)
				}
				for x := operation.x; x < operation.x+operation.width; x++ {
					checkBackground(x, operation.y, colors.panelBackground)
				}
			}
			if !r.queryCollapsed {
				if screen.CellAt(g.x, g.y+1).Content == "▔" {
					t.Fatal("Query header still has underline")
				}
				variables := target(t, m, actRequestVariables, 0)
				for x := g.x; x < g.x+g.query; x++ {
					cell := screen.CellAt(x, variables.y)
					if cell.Content == "▔" || cell.Style.Underline != 0 {
						t.Fatal("Variables text row must not contain a rule or underline")
					}
					if (screen.CellAt(x, variables.y-1).Content == "▁") == r.variablesCollapsed {
						t.Fatal("Variables divider must be visible only while open")
					}
				}
				label := "Variables"
				if g.query < 25 {
					label = "Vars"
				}
				// The first cell holds the Inputs pane number (Input spec).
				if g.query >= 18 && screen.CellAt(g.x, variables.y).Content != "5" {
					t.Fatal("the Inputs pane number is not in the Variables tab's first cell")
				}
				start := g.x + 2
				if g.query < 18 {
					start = g.x
				}
				for i, letter := range label {
					cell := screen.CellAt(start+i, variables.y)
					if cell.Content != string(letter) || cell.Style.Attrs&uv.AttrBold == 0 {
						t.Fatal("Variables tab must be bold after the pane number")
					}
				}
				_, hits := m.layoutFor(true)
				for _, x := range []int{g.x, g.x + g.query/2, g.x + g.query - 1} {
					h := hitAt(hits, tea.Mouse{X: x, Y: variables.y})
					if h == nil || h.action != actRequestVariables && h.action != actRequestVariablesHeader && h.action != actRequestInputVariables && h.action != actRequestInputHeaders {
						t.Fatal("Variables header is not fully clickable")
					}
				}
				if variables.x+variables.width != g.x+g.query || variables.width != 4 {
					t.Fatal("Variables icon is not at the header end")
				}
				icon := "︾"
				if r.variablesCollapsed {
					icon = "︽"
				}
				if screen.CellAt(variables.x+1, variables.y).Content != icon {
					t.Fatal("Variables uses inconsistent collapse icon")
				}
			}
			wantR, wantG, wantB, _ := lipgloss.Color(colors.background).RGBA()
			for y := g.y + 1; !r.queryCollapsed && !r.responseCollapsed && y < g.y+g.height; y++ {
				cell := screen.CellAt(g.x+g.query, y)
				red, green, blue, _ := cell.Style.Bg.RGBA()
				if red != wantR || green != wantG || blue != wantB {
					t.Fatal("divider background changed")
				}
			}
			if strings.Contains(ansi.Strip(content), "Query editing is not connected") {
				t.Fatal("old empty state remains")
			}
		}
	}
}
