package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

func ctrlO() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl} }

// Ctrl+O runs the next key as a pane key from a text pane, once: the URL
// keeps its text, and the key after that types again (Input spec, Routing).
func TestLeaderRunsOnePaneKeyFromATextPane(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.setContentFocus(actRequestUrl)
	if !m.textLevel() {
		t.Fatal("the URL is not a text pane")
	}
	url, collapsed := m.request().url.Value(), m.sidebarCollapsed()
	m.Update(ctrlO())
	if !m.leaderPending || !strings.Contains(m.contextualHint(), "1-6 Panes") {
		t.Fatalf("after Ctrl+O: pending %v, footer %q", m.leaderPending, m.contextualHint())
	}
	m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.sidebarCollapsed() == collapsed || m.request().url.Value() != url || m.leaderPending {
		t.Fatalf("Ctrl+O b: sidebar collapsed %v (was %v), URL %q, pending %v", m.sidebarCollapsed(), collapsed, m.request().url.Value(), m.leaderPending)
	}
	m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if m.request().url.Value() == url {
		t.Fatal("the key after the pane key did not type")
	}
	// Esc and a second Ctrl+O cancel; neither types or acts.
	for _, cancel := range []tea.KeyPressMsg{{Code: tea.KeyEscape}, ctrlO()} {
		before := m.request().url.Value()
		m.Update(ctrlO())
		m.Update(cancel)
		if m.leaderPending || m.request().url.Value() != before || m.overlayOpen() {
			t.Fatalf("Ctrl+O %s: pending %v, URL %q, overlay %v", cancel.String(), m.leaderPending, m.request().url.Value(), m.overlayOpen())
		}
	}
	// Ctrl+O then a number moves to that pane.
	m.Update(ctrlO())
	m.Update(tea.KeyPressMsg{Code: '1', Text: "1"})
	if m.currentPane() != paneWorkspaces {
		t.Fatalf("Ctrl+O 1 focused %s", paneNames[m.currentPane()])
	}
}

// A text pane's footer names Ctrl+O; while it is pending every pane number
// stands out in blue, so the number to press is in sight.
func TestLeaderIsInTheFooterAndLightsThePaneNumbers(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
	m.setContentFocus(actRequestUrl)
	if hint := m.contextualHint(); !strings.Contains(hint, "Ctrl+O Pane keys") {
		t.Fatalf("text pane footer %q", hint)
	}
	at := [2]int{2, 0} // pane 1's number, in the sidebar title
	number := func() bool {
		c := renderedCells(t, m, colorprofile.TrueColor).CellAt(at[0], at[1])
		return c != nil && c.Content == "1" && c.Style.Fg != nil && sameColor(c.Style.Fg, colors.blue)
	}
	if number() {
		t.Fatal("pane 1's number is blue before Ctrl+O")
	}
	m.Update(ctrlO())
	if !number() {
		t.Fatal("pane 1's number is not blue while Ctrl+O waits for a key")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if number() {
		t.Fatal("pane 1's number stayed blue after Esc")
	}
}

// Vim mode keeps Insert Ctrl-O; Normal Space leads pane keys there.
func TestLeaderIsDefaultModeOnly(t *testing.T) {
	for _, vim := range []bool{false, true} {
		found := false
		for _, c := range editorCommands(vim) {
			found = found || c.ID == "pane_key"
		}
		if found == vim {
			t.Errorf("vim %v: pane_key present %v", vim, found)
		}
	}
}

// ? opens the Keys page with the focused pane's keys first, then the keys
// that work anywhere, then the pane keys.
func TestQuestionMarkListsTheFocusedPanesKeysFirst(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.focusPane(paneResponse)
	m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	if m.helpDialogOpen() == nil || m.helpPage != helpKeys {
		t.Fatalf("? opened help %v on page %d", m.helpDialogOpen() != nil, m.helpPage)
	}
	var headings []string
	for _, line := range m.keysPageLines(60) {
		if line.heading {
			headings = append(headings, line.text)
		}
	}
	if len(headings) != 3 || headings[0] != "6 Response (focused)" || !strings.HasPrefix(headings[1], "Anywhere") || !strings.HasPrefix(headings[2], "Pane keys") {
		t.Fatalf("Keys page headings %q", headings)
	}
	cells, _ := frameCells(m)
	page := ""
	for y := 0; y < m.height; y++ {
		page += cellsText(cells, 0, y, m.width) + "\n"
	}
	for _, want := range []string{"6 Response (focused)", "t JSON or HTTP", "Ctrl+O then a pane key", "b sidebar"} {
		if !strings.Contains(page, want) {
			t.Errorf("Keys page lacks %q:\n%s", want, page)
		}
	}
}

// A long confirmation gives way to the focused pane's own keys; an error
// keeps its room.
func TestFooterKeepsThePanesKeysAheadOfTheStatus(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	m.focusPane(paneResponse)
	m.note("Explore layout · changes remembered for this request until you choose another layout")
	cells, _ := frameCells(m)
	row := cellsText(cells, 0, m.height-1, m.width)
	if !strings.Contains(row, "/ Find · y Copy · t View · d Details") || !strings.Contains(row, "Explore layout") {
		t.Fatalf("footer %q", strings.TrimSpace(row))
	}
	m.status = `Missing environment key "path" in the request URL, so nothing was sent`
	cells, _ = frameCells(m)
	if row := cellsText(cells, 0, m.height-1, m.width); !strings.Contains(row, m.status) {
		t.Fatalf("error shortened: %q", strings.TrimSpace(row))
	}
}

// The Operation selector is in Query's heading, a button of pane 5: o opens
// it from another pane, and the request bar has no Operation stop.
func TestOperationSelectorIsInQuerysHeading(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	r := m.request()
	r.operations = []string{"Character", "Episodes"}
	for _, stop := range m.requestBarStops() {
		if stop == actRequestOperation {
			t.Fatal("the request bar still has an Operation stop")
		}
	}
	m.focusPane(paneResponse)
	m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if !r.dropdown || m.currentPane() != paneQuery {
		t.Fatalf("o: dropdown %v, pane %s", r.dropdown, paneNames[m.currentPane()])
	}
	g := m.requestGeometry()
	h := target(t, m, actRequestOperation, 0)
	if h.y != g.y || h.x <= g.x || h.x+h.width > g.x+g.query {
		t.Fatalf("selector at %+v, want in Query's heading row %d", h, g.y)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if r.operation != 1 || r.dropdown {
		t.Fatalf("choosing: operation %d, open %v", r.operation, r.dropdown)
	}
	r.operations = r.operations[:1]
	m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if r.dropdown || !strings.Contains(m.status, "one operation") {
		t.Fatalf("one operation: open %v, status %q", r.dropdown, m.status)
	}
}

// Request, pane 2, is the tab row and the request bar: 2 lands on the tab
// row (letter keys act), Down goes into the URL, Up comes back from the URL
// or a bar button, and u reaches the URL from any pane.
func TestRequestPaneIsTheTabRowAndTheBar(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.focusPane(paneResponse)
	m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if m.currentPane() != paneRequest || !m.onTabRow() || m.textLevel() {
		t.Fatalf("2: pane %s, tab row %v, typing %v", paneNames[m.currentPane()], m.onTabRow(), m.textLevel())
	}
	active := m.current().Active
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if m.current().Active == active {
		t.Fatal("Right on the tab row did not select the next request")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.contentFocus != actRequestUrl || !m.textLevel() {
		t.Fatal("Down did not go into the URL")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if !m.onTabRow() || m.request().url.Focused() {
		t.Fatal("Up in the URL did not go back to the tab row")
	}
	m.setContentFocus(actRequestEnvironment)
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if !m.onTabRow() {
		t.Fatal("Up on a bar button did not go back to the tab row")
	}
	m.focusPane(paneResponse)
	m.Update(tea.KeyPressMsg{Code: 'u', Text: "u"})
	if m.contentFocus != actRequestUrl || !m.request().url.Focused() {
		t.Fatal("u did not reach the URL")
	}
	if m.paneCommand("pane", "7") != nil {
		t.Fatal("7 is still a pane key; there are six panes")
	}
}

// Saved pane-number overrides keep their targets across the renumbering:
// 3 (the URL) becomes focus_url, 4–7 become 3–6.
func TestSavedPaneBindingsAreRenumbered(t *testing.T) {
	p := editorBindingProfiles{Nonmodal: map[string]string{"pane_2": "f2", "pane_3": "ctrl+u", "pane_4": "alt+4", "pane_7": "alt+7"}, Vim: map[string]string{"pane_5": "alt+5"}}
	p.renumberPanes()
	p.dropUnknown()
	want := map[string]string{"pane_2": "f2", "focus_url": "ctrl+u", "pane_3": "alt+4", "pane_6": "alt+7"}
	for id, key := range want {
		if p.Nonmodal[id] != key {
			t.Errorf("%s = %q, want %q (%v)", id, p.Nonmodal[id], key, p.Nonmodal)
		}
	}
	if len(p.Nonmodal) != len(want) || p.Vim["pane_4"] != "alt+5" || len(p.Vim) != 1 {
		t.Fatalf("renumbered %v / %v", p.Nonmodal, p.Vim)
	}
}
