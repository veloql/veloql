package tui

import (
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/veloql/veloql/internal/gql"
	"github.com/veloql/veloql/internal/store"
)

// The tour adds its environment as text and removes it by structure: the
// user's bytes come back exactly, even after the environment editor formats
// the file (which drops trailing commas and reindents).
func TestTourEnvironmentInsertAndRemove(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]string{
		"initial":  initialEnvironments,
		"empty":    "{}\n",
		"comments": "// mine\n/* block */ {\n  \"prod\": { \"endpoint\": \"https://p.test\" } // last\n}\n",
		"compact":  `{"a":{"x":1},"b":{"y":[1,2]}}`,
	} {
		inserted, ok := insertTourEnvironment([]byte(source), tourName)
		if !ok {
			t.Fatalf("%s: not inserted", name)
		}
		before, err := parseEnvironments([]byte(source))
		if err != nil {
			t.Fatal(name, err)
		}
		after, err := parseEnvironments([]byte(inserted))
		if err != nil {
			t.Fatalf("%s: inserted text does not parse: %v\n%s", name, err, inserted)
		}
		if after[tourName]["endpoint"] != tourEndpoint || after[tourName]["characterId"] != "1" {
			t.Fatalf("%s: tour environment %v", name, after[tourName])
		}
		delete(after, tourName)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%s: other environments changed: %v, want %v", name, after, before)
		}
		// Exactly the user's bytes; an empty "{}" gets the line break the
		// insertion put before its brace.
		if removed, ok := removeEnvironmentMember(inserted, tourName); !ok || removed != source && !(name == "empty" && removed == "{\n}\n") {
			t.Fatalf("%s: removal gave %q, want %q", name, removed, source)
		}
		formatted, err := gql.Format("environments.jsonc", inserted)
		if err != nil {
			t.Fatal(name, err)
		}
		removed, ok := removeEnvironmentMember(formatted, tourName)
		if !ok || strings.Contains(removed, "VeloQL tour") {
			t.Fatalf("%s: removal after formatting gave %q", name, removed)
		}
		if left, err := parseEnvironments([]byte(removed)); err != nil || !reflect.DeepEqual(before, left) {
			t.Fatalf("%s: after formatting and removal %v (%v), want %v\n%s", name, left, err, before, removed)
		}
	}
	if _, ok := insertTourEnvironment([]byte("[1]"), tourName); ok {
		t.Fatal("an array took the environment")
	}
	if _, ok := removeEnvironmentMember(`{"a":{}}`, tourName); ok {
		t.Fatal("removed an absent member")
	}
}

// tourModel is a fake-editor model whose tour queries a local server.
func tourModel(t *testing.T) (*Model, *int) {
	t.Helper()
	sent := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"character":{"name":"Rick Sanchez"}}}`))
	}))
	t.Cleanup(server.Close)
	saved := tourEndpoint
	tourEndpoint = server.URL
	t.Cleanup(func() { tourEndpoint = saved })
	m, _ := fakeEditorModel(t)
	return m, &sent
}

// tourKey presses key and then applies the step's scene, as the program
// does once the tour's request is installed.
func tourKey(m *Model, msg tea.KeyPressMsg) {
	m.Update(msg)
	if m.tour != nil {
		m.Update(tourSceneMsg{m.tour.step})
	}
}

func TestTourBuildsItsWorkspaceWalksEveryStepAndDeletes(t *testing.T) {
	m, _ := tourModel(t)
	before := len(m.State.Workspaces)
	m.runPaneCommand(editorCommand{ID: "tour"})
	if m.tour == nil || m.tour.offer || len(m.State.Workspaces) != before+1 || m.State.Active != before {
		t.Fatalf("the tour did not start: tour %+v, %d workspaces, active %d (%s)", m.tour, len(m.State.Workspaces), m.State.Active, m.status)
	}
	m.Update(tourSceneMsg{0})
	w := m.current()
	if w.Name != tourName || w.Environment != tourName || len(w.Tabs) != 2 || w.ID == "" {
		t.Fatalf("tour workspace %+v", w)
	}
	if r := m.request(); r.url.Value() != "{{endpoint}}" || r.savedOperation != "Character" {
		t.Fatalf("tour request %q operation %q", r.url.Value(), r.savedOperation)
	}
	root := m.neovimEditor.root
	read := func(path ...string) string {
		data, _ := os.ReadFile(filepath.Join(append([]string{root}, path...)...))
		return string(data)
	}
	if q := read("workspaces", w.ID, w.Tabs[0].ID, "query.graphql"); !strings.Contains(q, "query Character($id: ID!)") || !strings.Contains(q, "query Episodes") {
		t.Fatalf("tour query %q", q)
	}
	if v := read("workspaces", w.ID, w.Tabs[0].ID, "variables.json"); !strings.Contains(v, `"id": "{{characterId}}"`) {
		t.Fatalf("tour variables %q", v)
	}
	if env := read("environments.jsonc"); !strings.Contains(env, `"`+tourName+`"`) || !m.tour.created {
		t.Fatalf("tour environment file %q (created %v)", env, m.tour.created)
	}
	values, err := m.namedEnvironmentValues(tourName)
	if err != nil || values["characterId"] != "1" {
		t.Fatalf("tour environment values %v %v", values, err)
	}

	// Every step: its scene runs, focus goes where it says, the card stays.
	focus := map[string]paneID{"Workspaces": paneWorkspaces, "Requests": paneRequest, "Endpoint and environment": paneRequest, "Query": paneQuery, "Variables and headers": paneInputs, "Send": paneResponse, "Response": paneResponse, "Command palette": paneRequest, "Keys and help": paneRequest}
	// Steps whose keys are text in an editor; every other step leaves focus
	// where letter keys act, never in a text pane (the URL included).
	typing := map[string]bool{"Query": true, "Variables and headers": true, "Finish": true}
	for step := 1; step < len(tourSteps); step++ {
		tourKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.tour == nil || m.tour.step != step || !m.tour.focused {
			t.Fatalf("Enter on step %d: tour %+v", step, m.tour)
		}
		title := tourSteps[step].title
		if want, ok := focus[title]; ok && m.currentPane() != want {
			t.Fatalf("step %q focuses %s, want %s", title, paneNames[m.currentPane()], paneNames[want])
		}
		if title == "Composer" && m.composerEnabled && m.request().taskLayouts.Active != 3 {
			t.Fatalf("Composer step layout %d", m.request().taskLayouts.Active)
		}
		if title == "Send" && !m.request().responsePending && m.request().responseStatus == "" {
			t.Fatal("the Send step sent nothing")
		}
		if !typing[title] && m.textLevel() {
			t.Fatalf("step %q leaves focus in a text pane (%s): its letter keys would type", title, paneNames[m.currentPane()])
		}
		if title == "Endpoint and environment" && m.contentFocus != actRequestEnvironment {
			t.Fatalf("the request bar step focuses %v, not the environment chip", m.contentFocus)
		}
		for _, line := range func() []tourLine { _, _, body := m.tourLines(50); return body }() {
			if strings.Contains(line.key+line.text, "Unassigned") {
				t.Fatalf("step %q names an unassigned key: %q", title, line)
			}
		}
	}
	// Back, then forward again to Finish, whose default is Delete.
	tourKey(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	tourKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tour.step != len(tourSteps)-2 {
		t.Fatalf("Back went to step %d", m.tour.step)
	}
	tourKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	id := w.ID
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tour != nil {
		t.Fatal("Delete left the tour running")
	}
	for _, workspace := range m.State.Workspaces {
		if workspace.ID == id {
			t.Fatalf("Delete kept the workspace: %s", m.status)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "environments.jsonc")); !os.IsNotExist(err) {
		t.Fatalf("the file the tour created holds only its environment and stays: %v", err)
	}
	if !strings.Contains(m.status, "deleted") {
		t.Fatalf("status %q", m.status)
	}
}

func TestTourKeepsUserEnvironmentsAndEndTourAsks(t *testing.T) {
	m, _ := tourModel(t)
	path := filepath.Join(m.neovimEditor.root, "environments.jsonc")
	mine := "{\n  // mine\n  \"prod\": {\n    \"endpoint\": \"https://p.test\",\n  },\n}\n"
	if err := os.WriteFile(path, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	m.runPaneCommand(editorCommand{ID: "tour"})
	if m.tour == nil || !m.tour.added || m.tour.created {
		t.Fatalf("tour %+v", m.tour)
	}
	// End tour goes to the question; Keep leaves everything.
	m.tour.choice = 1 // End tour on the first step
	tourKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tour.step != len(tourSteps)-1 {
		t.Fatalf("End tour went to step %d", m.tour.step)
	}
	// Remove it the way it ends: Delete. The user's text comes back exactly.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if data, _ := os.ReadFile(path); string(data) != mine {
		t.Fatalf("environments.jsonc after the tour:\n%s\nwant:\n%s", data, mine)
	}

	// A second tour, kept: the workspace and environment stay.
	m.runPaneCommand(editorCommand{ID: "tour"})
	name := m.current().Name
	m.tour.choice = 1
	tourKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.tour.choice = 2 // Keep
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tour != nil || m.current().Name != name {
		t.Fatalf("Keep: tour %v, workspace %q", m.tour, m.current().Name)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), tourName) {
		t.Fatal("Keep removed the environment")
	}
}

// An environment an older tour left (the Countries endpoint, no characterId)
// does not fit, so the tour adds its own beside it under the next free name
// and leaves the old one byte for byte; one that fits is used as it is.
func TestTourAddsItsEnvironmentBesideAStaleOne(t *testing.T) {
	m, _ := tourModel(t)
	path := filepath.Join(m.neovimEditor.root, "environments.jsonc")
	stale := "{\n  \"VeloQL tour\": {\n    \"endpoint\": \"https://countries.trevorblades.com/graphql\",\n    \"countryCode\": \"JP\"\n  }\n}\n"
	if err := os.WriteFile(path, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	m.runPaneCommand(editorCommand{ID: "tour"})
	if m.tour == nil || !m.tour.added || m.tour.environment != tourName+" 2" || m.current().Environment != tourName+" 2" {
		t.Fatalf("tour %+v, workspace environment %q", m.tour, m.current().Environment)
	}
	values, err := m.environmentValues()
	if err != nil || !tourEnvironmentFits(values) {
		t.Fatalf("the tour's requests resolve with %v (%v)", values, err)
	}
	m.tour.choice = 1 // End tour
	tourKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // Delete
	if data, _ := os.ReadFile(path); string(data) != stale {
		t.Fatalf("environments.jsonc after Delete:\n%s\nwant:\n%s", data, stale)
	}

	fits := "{\n  \"VeloQL tour\": {\"endpoint\": \"" + tourEndpoint + "\", \"characterId\": \"1\"}\n}\n"
	if err := os.WriteFile(path, []byte(fits), 0o600); err != nil {
		t.Fatal(err)
	}
	m.runPaneCommand(editorCommand{ID: "tour"})
	if m.tour == nil || m.tour.added || m.tour.environment != tourName {
		t.Fatalf("a fitting environment was not reused: %+v", m.tour)
	}
}

// The card is not modal: a key it does not use goes on to the panes and
// hands them focus; F1 brings the card back; a click outside it goes to the
// panes, and its buttons answer clicks.
func TestTourCardSharesInputWithThePanes(t *testing.T) {
	m, _ := tourModel(t)
	m.runPaneCommand(editorCommand{ID: "tour"})
	tourKey(m, tea.KeyPressMsg{Code: tea.KeyEnter}) // Workspaces
	if !m.tour.focused || !m.editorBlurred() {
		t.Fatal("the card does not have the keys")
	}
	selected := m.State.Active
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.tour.focused {
		t.Fatal("a pane key left the card focused")
	}
	if m.State.Active != selected-1 {
		t.Fatalf("Up did not reach Workspaces: active %d, was %d", m.State.Active, selected)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if !m.tour.focused || m.helpDialogOpen() != nil {
		t.Fatal("F1 did not return to the card")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if m.helpDialogOpen() == nil || m.tour.focused {
		t.Fatal("F1 on the focused card did not open help")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tour.focused {
		t.Fatal("Esc did not hand the keys back")
	}
	card, _ := m.tourCardLayout()
	rect := card.rect
	var next tourButton
	for _, b := range m.tourButtons(rect, card.hint) {
		if b.action == tourNext {
			next = b
		}
	}
	step := m.tour.step
	m.Update(tea.MouseClickMsg{X: next.x + 1, Y: next.y, Button: tea.MouseLeft})
	if m.tour.step != step+1 || !m.tour.focused {
		t.Fatalf("clicking Next: step %d, focused %v", m.tour.step, m.tour.focused)
	}
	m.Update(tea.MouseReleaseMsg{X: next.x + 1, Y: next.y, Button: tea.MouseLeft})
	rect, _ = m.tourCardRect() // each step's card has its own height
	m.Update(tea.MouseClickMsg{X: rect.Min.X + 1, Y: rect.Min.Y + 1, Button: tea.MouseLeft})
	if m.tour.step != step+1 || !m.tour.focused {
		t.Fatal("a click on the card's text did something")
	}
	// A click on the tab strip, outside the card, reaches it.
	x, y := tabCellX(t, m, 0)
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.tour.focused || m.currentPane() != paneRequest {
		t.Fatalf("a click outside the card: focused %v, pane %s", m.tour.focused, paneNames[m.currentPane()])
	}
}

// The card paints every cell of its box on the dialog background, keeps the
// border color of its focus, and shows the focused button.
func TestTourCardPaintsItsCells(t *testing.T) {
	m, _ := tourModel(t)
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	m.runPaneCommand(editorCommand{ID: "tour"})
	m.Update(tourSceneMsg{0})
	card, ok := m.tourCardLayout()
	rect := card.rect
	if !ok {
		t.Fatal("no card")
	}
	same := func(a, b color.Color) bool {
		if a == nil || b == nil {
			return false
		}
		r1, g1, b1, _ := a.RGBA()
		r2, g2, b2, _ := b.RGBA()
		return r1 == r2 && g1 == g2 && b1 == b2
	}
	check := func(focused bool) {
		cells := renderedCells(t, m, colorprofile.TrueColor)
		for y := rect.Min.Y + 1; y < rect.Max.Y-1; y++ {
			for x := rect.Min.X + 1; x < rect.Max.X-1; x++ {
				if c := cells.CellAt(x, y); c == nil || !same(c.Style.Bg, paletteColor(colors.panelBackground)) && !same(c.Style.Bg, paletteColor(colors.nameField)) && !same(c.Style.Bg, paletteColor(colors.focusedCancel)) {
					t.Fatalf("cell %d,%d of the card has background %v", x, y, c)
				}
			}
		}
		border := paletteColor(colors.dialogBorder)
		if focused {
			border = paletteColor(colors.blue)
		}
		if c := cells.CellAt(rect.Min.X, rect.Min.Y); c == nil || c.Content != "╭" || !same(c.Style.Fg, border) {
			t.Fatalf("card corner %+v (focused %v)", c, focused)
		}
		b := m.tourButtons(rect, card.hint)[m.tour.choice]
		c := cells.CellAt(b.x+1, b.y)
		if focused != same(c.Style.Fg, paletteColor(colors.blue)) {
			t.Fatalf("button %q at %d,%d: %+v (focused %v)", b.label, b.x, b.y, c, focused)
		}
	}
	check(true)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	check(false)
}

func TestTourFirstRunOfferAndHelpButton(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	s, err := store.Load(path)
	if err != nil || !s.Fresh {
		t.Fatalf("a missing session is not fresh: %+v %v", s, err)
	}
	data, err := json.Marshal(s)
	if err != nil || strings.Contains(strings.ToLower(string(data)), "fresh") {
		t.Fatalf("Fresh is saved: %s %v", data, err)
	}
	if err := store.Save(path, s); err != nil {
		t.Fatal(err)
	}
	if s, _ := store.Load(path); s.Fresh {
		t.Fatal("a saved session is fresh")
	}

	m, _ := tourModel(t)
	before := len(m.State.Workspaces)
	m.OfferTour()
	if m.tour == nil || !m.tour.offer || !m.tour.focused {
		t.Fatalf("offer %+v", m.tour)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // Not now
	if m.tour != nil || len(m.State.Workspaces) != before {
		t.Fatalf("Not now: tour %+v, %d workspaces", m.tour, len(m.State.Workspaces))
	}
	m.OfferTour()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // Start tour
	if m.tour == nil || m.tour.offer || len(m.State.Workspaces) != before+1 {
		t.Fatalf("Start tour: tour %+v, %d workspaces", m.tour, len(m.State.Workspaces))
	}
	m.tour = nil

	// Help › Start's third button starts another tour.
	m.openHelp()
	m.helpPage = helpStart
	for range 2 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.helpDialogOpen() != nil || m.tour == nil || len(m.State.Workspaces) != before+2 || m.current().Name != tourName+" 2" {
		t.Fatalf("Help › Take the tour: help %v, tour %v, %d workspaces, %q", m.helpDialogOpen() != nil, m.tour, len(m.State.Workspaces), m.current().Name)
	}
}

// The card stays off the tab bar and the status bar, inside the request
// area, with its buttons inside it, at every step and size; from 80×24 it
// shows every step whole.
func TestTourCardFitsEveryStepAndSize(t *testing.T) {
	m, _ := tourModel(t)
	m.runPaneCommand(editorCommand{ID: "tour"})
	for _, size := range [][2]int{{72, 14}, {80, 24}, {140, 42}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for step := range tourSteps {
			m.tourGo(step)
			m.Update(tourSceneMsg{step})
			card, ok := m.tourCardLayout()
			r := card.rect
			if !ok || r.Min.Y < tabBarHeight || r.Max.Y > m.height-2 || r.Min.X < m.sidebarWidth() || r.Max.X > m.width {
				t.Fatalf("%v step %d: card %v on a %dx%d screen, sidebar %d", size, step, r, m.width, m.height, m.sidebarWidth())
			}
			if len(card.body)+6 > r.Dy() {
				t.Fatalf("%v step %d: %d body rows in a %d-row card", size, step, len(card.body), r.Dy())
			}
			for _, b := range m.tourButtons(r, card.hint) {
				if b.y <= r.Min.Y+2+len(card.body) || b.y >= r.Max.Y-1 || b.x+lipgloss.Width(b.label)+2 > r.Max.X-1 {
					t.Fatalf("%v step %d: button %+v outside card %v", size, step, b, r)
				}
			}
			whole := !strings.HasSuffix(card.body[len(card.body)-1].text, "…")
			if size[1] >= 24 && (!whole || !card.hint) {
				t.Fatalf("%v step %d is cut: %q", size, step, card.body)
			}
		}
	}
}
