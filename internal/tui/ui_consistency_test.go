package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"charm.land/lipgloss/v2"
)

// cellsAt reads n cells of the frame from (x, y), skipping wide-cell
// continuations.
func cellsAt(f *lipgloss.Canvas, x, y, n int) string {
	out := ""
	for c := x; c < x+n; c++ {
		if cell := f.CellAt(c, y); cell != nil {
			out += cell.Content
		}
	}
	return out
}

// findCells is the first position whose cells spell text, scanning rows top
// to bottom.
func findCells(t *testing.T, f *lipgloss.Canvas, width, height int, text string) (int, int) {
	t.Helper()
	n := lipgloss.Width(text)
	for y := 0; y < height; y++ {
		for x := 0; x+n <= width; x++ {
			if cellsAt(f, x, y, n) == text {
				return x, y
			}
		}
	}
	t.Fatalf("no cells spell %q", text)
	return 0, 0
}

func sameColor(c interface{ RGBA() (r, g, b, a uint32) }, hex string) bool {
	r1, g1, b1, _ := c.RGBA()
	r2, g2, b2, _ := paletteColor(hex).RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2
}

// The sidebar's title is capitalized like every other pane title.
func TestSidebarTitleIsCapitalized(t *testing.T) {
	m := hostFixture(t)
	if got := cellsAt(m.frameCells(), 4, 0, 10); got != "Workspaces" {
		t.Fatalf("sidebar title cells read %q, want Workspaces", got)
	}
}

// The keybindings dialog names keys as the palette, help and footer do, and
// separates its title with a middle dot like the other dialogs.
func TestKeybindingsDialogUsesTheSharedKeyNames(t *testing.T) {
	m := hostFixture(t)
	m.openEditorBindings()
	d := m.bindingsDialog()
	for i, row := range d.table.Rows() {
		if d.rows[i].ID == "select_all" && row[1] != "Ctrl+A" {
			t.Fatalf("Select all key reads %q, want Ctrl+A", row[1])
		}
	}
	f := m.frameCells()
	x, y := findCells(t, f, m.width, m.height, "Keybindings")
	if got := cellsAt(f, x+11, y, 3); got != " · " {
		t.Fatalf("title separator reads %q, want \" · \"", got)
	}
}

// Find text is a compact form: its field has the input background and an
// underline like the name dialog's, and the box ends a row below its hint.
func TestFindPromptIsACompactForm(t *testing.T) {
	m := hostFixture(t)
	m.openEditorTextPrompt("find")
	f := m.frameCells()
	x, y := findCells(t, f, m.width, m.height, "Find text")
	if got := f.CellAt(x, y+3).Content; got != "─" {
		t.Fatalf("cell under the field is %q, want the field underline", got)
	}
	// The whole field, as wide as its underline, has the input background.
	for c := x; f.CellAt(c, y+3) != nil && f.CellAt(c, y+3).Content == "─"; c++ {
		if bg := f.CellAt(c, y+2).Style.Bg; bg == nil || !sameColor(bg, colors.nameField) {
			t.Fatalf("field cell %d background %v, want the input background %s", c-x, bg, colors.nameField)
		}
	}
	hx, hy := findCells(t, f, m.width, m.height, "Enter apply · Esc cancel")
	if hx != x || hy > y+6 {
		t.Fatalf("hint at (%d,%d), want column %d within 6 rows of the title at row %d", hx, hy, x, y)
	}
	if got := f.CellAt(x, hy+1).Content; got != "─" {
		t.Fatalf("cell below the hint is %q, want the bottom border", got)
	}
}

// Replace keeps every row of its form distinct: each field has a label
// directly above it and an underline below. In a short terminal an error
// takes the hint's row.
func TestReplacePromptRowsDoNotOverlap(t *testing.T) {
	for _, height := range []int{14, 40} {
		m := hostFixture(t)
		m.width, m.height = 100, height
		m.openEditorTextPrompt("replace")
		d := m.bindingsDialog()
		d.error = "Pattern error"
		f := m.frameCells()
		_, title := findCells(t, f, m.width, m.height, "Replace all matches")
		x, findLabel := findCells(t, f, m.width, m.height, "Find ")
		_, label := findCells(t, f, m.width, m.height, "Replace with")
		_, errRow := findCells(t, f, m.width, m.height, "Pattern error")
		for _, row := range []int{findLabel, label} {
			if under := f.CellAt(x, row+2).Content; under != "─" {
				t.Fatalf("height %d: the field under the label at row %d has underline cell %q", height, row, under)
			}
		}
		if !(title < findLabel && findLabel+2 < label && label+2 < errRow) {
			t.Fatalf("height %d: rows title %d, Find %d, Replace with %d, error %d overlap or are out of order", height, title, findLabel, label, errRow)
		}
		if f.CellAt(x, errRow+1).Content != "─" {
			if _, hint := findCells(t, f, m.width, m.height, "Enter apply · Tab next field · Esc cancel"); hint <= errRow {
				t.Fatalf("height %d: hint row %d is not below the error row %d", height, hint, errRow)
			}
		}
	}
}

// The item menu shows a key on every row that has one, right-aligned.
func TestItemMenuShowsEachRowsKey(t *testing.T) {
	m := hostFixture(t)
	m.State.Workspaces[0].Tabs = append(m.State.Workspaces[0].Tabs, Tab{Name: "Two"}, Tab{Name: "Three"})
	m.current().Active = 1
	m.pushOverlay(&contextMenu{m: m, kind: tabs, index: 1, workspace: m.State.Active, x: m.sidebarWidth() + 4, y: 1})
	f := m.frameCells()
	for _, want := range []struct{ label, key string }{{"Rename", "F2"}, {"Close", "Ctrl+W"}} {
		_, y := findCells(t, f, m.width, m.height, " "+want.label+" ")
		kx, ky := findCells(t, f, m.width, m.height, want.key)
		if ky != y {
			t.Fatalf("%s key %q is on row %d, want the row %d", want.label, want.key, ky, y)
		}
		if after := cellsAt(f, kx+lipgloss.Width(want.key), y, 2); after != " │" {
			t.Fatalf("%s key is followed by %q, want one space and the border", want.label, after)
		}
	}
}

// Dialog hints put the key first, as the footer does.
func TestDialogHintsPutTheKeyFirst(t *testing.T) {
	m := hostFixture(t)
	m.startNameTarget("new-tab", contextMenu{kind: tabs, index: 0, workspace: m.State.Active})
	f := m.frameCells()
	findCells(t, f, m.width, m.height, "Enter create · Esc cancel")
	m.closeOverlay(m.overlays[len(m.overlays)-1])
	m.openEnvironmentEditor()
	f = m.frameCells()
	findCells(t, f, m.width, m.height, "F6 Close")
}

// A collapsed workspace's initial is the first letter of its name, so names
// that start with a number ("01 Playground", "02 Stress") stay apart; a name
// with no letter keeps its first character.
func TestCollapsedInitialsSkipLeadingNumbers(t *testing.T) {
	m := hostFixture(t)
	m.State.Workspaces = []Workspace{{Name: "01 Playground", Tabs: []Tab{{Name: "One"}}}, {Name: "02 stress", Tabs: []Tab{{Name: "One"}}}, {Name: "2024", Tabs: []Tab{{Name: "One"}}}}
	m.State.Active = 0
	m.setSidebarWidth(1)
	f := m.frameCells()
	for i, want := range []string{"P", "S", "2"} {
		if got := cellsAt(f, 1, 3+3*i, 5); got != "  "+want+"  " {
			t.Fatalf("workspace %d's box reads %q, want the initial %q centered", i, got, want)
		}
	}
}

// Below 100 columns the sidebar starts collapsed to its rail, without
// changing the saved width; widening brings it back. b expands it for the
// session, and collapsing it again is the saved choice at any width.
func TestSidebarCollapsesBelow100Columns(t *testing.T) {
	m := hostFixture(t)
	m.Update(tea.WindowSizeMsg{Width: 99, Height: 30})
	if got := cellsAt(m.frameCells(), 0, 0, collapsedSidebarWidth-1); got != "   »   " {
		t.Fatalf("at 99 columns the sidebar header reads %q, want the collapsed rail's »", got)
	}
	if m.sidebarSize != defaultSidebarWidth {
		t.Fatalf("auto-collapse changed the saved width to %d", m.sidebarSize)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.sidebarCollapsed() || m.sidebarWidth() != defaultSidebarWidth {
		t.Fatalf("at 100 columns the sidebar is %d wide, want %d", m.sidebarWidth(), defaultSidebarWidth)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.toggleSidebar()
	if m.sidebarCollapsed() || cellsAt(m.frameCells(), 4, 0, 10) != "Workspaces" {
		t.Fatalf("b at 80 columns left the sidebar %d wide, want it expanded", m.sidebarWidth())
	}
	m.toggleSidebar()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	if !m.sidebarCollapsed() {
		t.Fatal("a sidebar collapsed with b expanded again when the window widened")
	}
}

// Help's Start page ends in actions that read as buttons, not a second row
// of page tabs: "Go to", then Endpoint and Query on the input background,
// only the focused one highlighted, and no second Layouts (the page tab
// already opens it).
func TestHelpActionsReadAsButtons(t *testing.T) {
	m := hostFixture(t)
	m.openHelp()
	f := m.frameCells()
	x, y := findCells(t, f, m.width, m.height, "Go to")
	row := cellsAt(f, x, y, 40)
	if want := "Go to  Endpoint    Query "; row[:len(want)] != want {
		t.Fatalf("the action row reads %q, want %q", row, want)
	}
	button := func(at int, focused bool) {
		t.Helper()
		bg, fg := colors.nameField, colors.foreground
		if focused {
			bg, fg = colors.focusedCancel, colors.blue
		}
		cell := f.CellAt(at, y)
		if !sameColor(cell.Style.Bg, bg) || !sameColor(cell.Style.Fg, fg) {
			t.Fatalf("button cell %d is %+v, want focused %t", at, cell.Style, focused)
		}
	}
	button(x+6, true)   // Endpoint, focused first
	button(x+18, false) // Query
	press(m, tea.KeyTab, 0)
	f = m.frameCells()
	button(x+6, false)
	button(x+18, true)
	press(m, tea.KeyEnter, 0)
	if m.helpDialogOpen() != nil || m.focusedEditorPane() != "query" && m.contentFocus != actRequestQuery {
		t.Fatal("Enter on Query did not go to Query")
	}
}
