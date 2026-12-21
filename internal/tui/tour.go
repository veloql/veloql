package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/veloql/veloql/internal/core"
)

// The tour (docs/spec.md, Tour) builds a sample workspace against a public
// GraphQL API and walks through VeloQL on it, one step per card. The card is
// not an overlay: the panes stay live under it, so each key it names can be
// tried at once. It ends by asking whether to delete what it made.

// tourEndpoint is the public API the tour queries; tests point it at a
// local server. Its schema documents its fields, so Composer's Info has
// something to show.
var tourEndpoint = "https://rickandmortyapi.com/graphql"

const (
	tourName            = "VeloQL tour"
	tourEnvironmentNote = "// Added by the VeloQL tour; choosing Delete at its end removes it."
)

const tourCharacterQuery = `# The tour's sample request, against the public Rick and Morty API.
# Send runs the operation chosen in the Operation selector in Query's heading.
query Character($id: ID!) {
  character(id: $id) {
    name
    status
    species
    origin {
      name
    }
    episode {
      episode
      name
    }
  }
}

query Episodes {
  episodes {
    info {
      count
    }
    results {
      episode
      name
      air_date
    }
  }
}
`

const tourSearchQuery = `query CharactersByName($name: String) {
  characters(filter: { name: $name }) {
    info {
      count
    }
    results {
      name
      status
      species
    }
  }
}
`

// tour is a running tour, or the first-run offer of one.
type tour struct {
	offer       bool // the first-run offer: Start tour or Not now
	step        int
	focused     bool // the card takes keys; any other key hands them back
	choice      int  // the focused button
	workspaceID string
	tabIDs      []string
	// environment is the environment the workspace selects ("" when
	// environments.jsonc could not take one); added says the tour wrote it.
	environment string
	added       bool
	created     bool // the tour created environments.jsonc
}

// tourStep is one card: what it says and the scene it sets.
type tourStep struct {
	title string
	tab   int  // the tour tab the step shows, or -1
	left  bool // the card sits at the left, clear of Response
	body  func(m *Model) []string
	keys  func(m *Model) []tourKeyRow // listed under the body, one per row
	scene func(m *Model) tea.Cmd
}

// tourKeyRow is one key the card lists, and what it does.
type tourKeyRow struct{ key, action string }

// tourLine is one line of the card's body: text, or a key row.
type tourLine struct{ key, text string }

// tourSceneMsg sets a step's scene once the tour's request is installed:
// like any message it waits while a request switch is in flight.
type tourSceneMsg struct{ step int }

type tourAction int

const (
	tourBack tourAction = iota
	tourNext
	tourEnd
	tourDelete
	tourKeep
	tourStart
	tourLater
)

type tourButton struct {
	label  string
	action tourAction
	x, y   int
}

// tourKey is command id's effective key, as the card names it.
func (m *Model) tourKey(id string) string { return m.editorKeyLabel(id) }

// tourLeader names what runs one pane key from a text pane: Ctrl+O, or
// Normal Space in Vim mode, which keeps Insert Ctrl-O.
func (m *Model) tourLeader() string {
	if k := m.tourKey("pane_key"); k != "" && k != "Unassigned" {
		return k
	}
	return "Space in Vim Normal"
}

// tourKeys is the rows for pairs of command id (or a literal key, quoted
// with a leading '=') and action; ids joined by a space share a row.
func (m *Model) tourKeys(pairs ...string) []tourKeyRow {
	var rows []tourKeyRow
	for i := 0; i+1 < len(pairs); i += 2 {
		var keys []string
		if strings.HasPrefix(pairs[i], "=") {
			keys = []string{pairs[i][1:]}
		} else {
			for _, id := range strings.Fields(pairs[i]) {
				if k := m.tourKey(id); k != "" && k != "Unassigned" {
					keys = append(keys, k)
				}
			}
		}
		if len(keys) > 0 {
			rows = append(rows, tourKeyRow{strings.Join(keys, " "), pairs[i+1]})
		}
	}
	return rows
}

// focusEnvironmentChip focuses the request bar's environment chip: a button,
// so the pane keys the step names act rather than type into the URL.
func (m *Model) focusEnvironmentChip() tea.Cmd {
	m.focusPane(paneRequest)
	m.request().url.Blur()
	return m.setContentFocus(actRequestEnvironment)
}

// Every step leaves focus where the keys it lists act: letter keys outside
// text panes (Input spec, Text panes), editor keys in an editor.
var tourSteps = []tourStep{
	{title: "Welcome", tab: 0, body: func(m *Model) []string {
		lines := []string{
			"This tour made the workspace " + m.tourWorkspaceName() + ": two requests to the public Rick and Morty API (rickandmortyapi.com), whose schema documents its fields.",
		}
		if t := m.tour; t != nil && t.environment != "" {
			lines = append(lines, "It also added the environment \""+t.environment+"\" to environments.jsonc.")
		}
		return append(lines, "The panes stay live, so try each key a step lists. Letter keys act in panes that do not take typing; in Query, Variables and the URL they type, unless "+m.tourLeader()+" comes first.")
	}, keys: func(m *Model) []tourKeyRow {
		return m.tourKeys("=Enter", "next step", "=Esc", "hand the keys to the panes", "help_f1", "come back to this card", "pane_key", "then a letter key, even while typing")
	}, scene: func(m *Model) tea.Cmd { return m.focusPane(paneWorkspaces) }},
	{title: "Workspaces", tab: -1, body: func(m *Model) []string {
		return []string{"Pane 1 lists workspaces: groups of requests that share an environment."}
	}, keys: func(m *Model) []tourKeyRow {
		return append([]tourKeyRow{{"↑ ↓", "select"}}, m.tourKeys(
			"new_item", "new workspace",
			"rename_item", "rename",
			"item_menu", "actions menu (or right-click)",
			"move_earlier move_later", "move up, down (or drag)",
			"close_item", "close",
			"reopen_item", "reopen the last one closed",
			"sidebar", "show or hide the sidebar")...)
	}, scene: func(m *Model) tea.Cmd { return m.focusPane(paneWorkspaces) }},
	{title: "Requests", tab: -1, body: func(m *Model) []string {
		return []string{"Pane 2, Request, holds the workspace's requests as tabs on its top row, where focus rests. Each keeps its own query, variables, headers, response and history."}
	}, keys: func(m *Model) []tourKeyRow {
		return append([]tourKeyRow{{"← →", "select"}, {"↓", "into the bar below"}}, m.tourKeys(
			"prev_tab next_tab", "previous, next request",
			"switcher", "find a request by name",
			"new_item", "new request")...)
	}, scene: func(m *Model) tea.Cmd { return m.focusPane(paneRequest) }},
	{title: "Endpoint and environment", tab: 0, body: func(m *Model) []string {
		if m.tour == nil || m.tour.environment == "" {
			return []string{"Under the tabs, pane 2 has the request bar: method, URL, environment and Send. environments.jsonc could not take the tour's environment, so the URL is written out."}
		}
		return []string{"Under the tabs, pane 2 has the request bar: method, URL, environment and Send. The URL {{endpoint}} comes from the environment on the chip, which has focus."}
	}, keys: func(m *Model) []tourKeyRow {
		return append([]tourKeyRow{{"← →", "move along the bar"}, {"Enter", "open the focused control"}, {"↑", "back to the tabs"}}, m.tourKeys(
			"focus_url", "the URL, from any pane",
			"environment", "pick an environment",
			"environments", "edit environments.jsonc",
			"request_preview", "show resolved values")...)
	}, scene: func(m *Model) tea.Cmd { return m.focusEnvironmentChip() }},
	{title: "Query", tab: 0, body: func(m *Model) []string {
		return []string{
			"Pane 4 is the query editor, with completion from the schema as you type.",
			"This document has two operations; the selector beside the Query title picks the one Send runs.",
		}
	}, keys: func(m *Model) []tourKeyRow {
		return m.tourKeys(
			"pane_key operation", "choose the operation",
			"hover", "documentation at the cursor",
			"format_alt", "format",
			"vim", "Vim mode on or off",
			"pane_next_f6", "leave the editor")
	}, scene: func(m *Model) tea.Cmd { return m.focusPane(paneQuery) }},
	{title: "Variables and headers", tab: 0, body: func(m *Model) []string {
		if m.tour == nil || m.tour.environment == "" {
			return []string{"Pane 5 holds Variables and Headers, both JSON. Variables gives $id its value; the Headers tab beside it sets HTTP headers."}
		}
		return []string{
			"Pane 5 holds Variables and Headers. \"{{characterId}}\" takes the environment's value, keeping its JSON type.",
			"The Headers tab beside Variables sets HTTP headers, references included.",
		}
	}, keys: func(m *Model) []tourKeyRow {
		return m.tourKeys("pane_next_f6", "leave the editor")
	}, scene: func(m *Model) tea.Cmd { return m.focusTaskEditor("variables") }},
	{title: "Send", tab: 0, body: func(m *Model) []string {
		return []string{
			"The tour sent the request. The status bar shows its status, time and size.",
		}
	}, keys: func(m *Model) []tourKeyRow {
		return append([]tourKeyRow{{m.sendKeyLabel(), "send, from any pane"}}, m.tourKeys("cancel_request", "cancel a running request")...)
	}, scene: func(m *Model) tea.Cmd {
		focus := m.focusPane(paneResponse)
		if r := m.request(); r.responsePending || r.responseCommit {
			return focus
		}
		return tea.Batch(focus, m.sendEditorRequest())
	}},
	{title: "Response", tab: 0, left: true, body: func(m *Model) []string {
		return []string{"Pane 6 shows the response, read-only."}
	}, keys: func(m *Model) []tourKeyRow {
		return []tourKeyRow{{"/", "find"}, {"n N", "next, previous match"}, {"Shift+↑↓", "select"}, {"y", "copy the selection or all"}, {"t", "JSON or HTTP"}, {"d", "details"}}
	}, scene: func(m *Model) tea.Cmd { return m.focusPane(paneResponse) }},
	{title: "Composer", tab: 0, body: func(m *Model) []string {
		if !m.composerEnabled {
			return []string{"Composer, pane 3, browses the endpoint's schema. It is unavailable in this session."}
		}
		return []string{"Pane 3 browses the endpoint's schema; Info below it shows the API's documentation for the selected field."}
	}, keys: func(m *Model) []tourKeyRow {
		if !m.composerEnabled {
			return nil
		}
		return []tourKeyRow{{"↑ ↓", "move"}, {"→ ←", "expand, collapse"}, {"Space", "add or remove in Query"}, {"e", "show it in Query"}, {"i", "between the tree and Info"}, {"r", "reload the schema"}}
	}, scene: func(m *Model) tea.Cmd {
		if !m.composerEnabled {
			return nil
		}
		return m.applyTaskLayout(3, true)
	}},
	{title: "Task layouts", tab: 0, body: func(m *Model) []string {
		return []string{"Composer opened with the Explore layout; the tour went back to Manual. The layouts are Manual, Compose, Inspect and Explore, and each request remembers its own sizes."}
	}, keys: func(m *Model) []tourKeyRow {
		return append(m.tourKeys("layout_next layout_prev", "next, previous layout"), tourKeyRow{"Drag", "a divider to resize"})
	}, scene: func(m *Model) tea.Cmd { return m.applyTaskLayout(0, false) }},
	{title: "Command palette", tab: -1, body: func(m *Model) []string {
		return []string{"Every command is in the palette, with its keys: request history, Copy as cURL, Import cURL and the resolved request among them."}
	}, keys: func(m *Model) []tourKeyRow {
		return m.tourKeys("palette_ctrl_k", "palette, from any pane", "switcher", "find a request by name")
	}, scene: func(m *Model) tea.Cmd { return m.focusPane(paneRequest) }},
	{title: "Keys and help", tab: -1, body: func(m *Model) []string {
		return []string{
			"The status bar's right side lists the focused pane's keys; click one to press it. The focused pane has a blue number and a tinted background.",
			"Help › Start or the palette's \"Take the tour\" runs this tour again.",
		}
	}, keys: func(m *Model) []tourKeyRow {
		return m.tourKeys("help", "this pane's keys, then the rest", "pane_key", "then a pane key, even while typing", "help_f1", "help", "keys", "every key: rebind and test")
	}, scene: func(m *Model) tea.Cmd { return m.focusPane(paneRequest) }},
	{title: "Finish", tab: -1, body: func(m *Model) []string {
		what := "the workspace " + m.tourWorkspaceName()
		if t := m.tour; t != nil && t.environment != "" {
			what += " and the environment \"" + t.environment + "\""
		}
		return []string{"That is the tour. Delete " + what + "?", "Keep leaves them as ordinary items."}
	}, scene: func(m *Model) tea.Cmd { return nil }},
}

// OfferTour shows the first-run offer of the tour (a session that did not
// exist yet, cmd/veloql).
func (m *Model) OfferTour() {
	if m.tour == nil {
		m.tour = &tour{offer: true, focused: true}
	}
}

// startTour builds the tour's workspace and environment and shows its first
// step; a running tour returns to its card.
func (m *Model) startTour() tea.Cmd {
	if t := m.tour; t != nil && !t.offer {
		return m.tourGo(t.step)
	}
	m.tour = nil
	p := m.neovimEditor
	if p == nil || p.root == "" {
		m.status = "The tour needs the editor"
		return nil
	}
	t := &tour{}
	t.environment, t.added, t.created = m.addTourEnvironment()
	if err := m.createTourWorkspace(t); err != nil {
		m.removeTourEnvironment(t)
		m.status = "Tour: " + err.Error()
		return nil
	}
	m.tour = t
	return m.tourGo(0)
}

// tourGo shows step: it brings back the tour's request, then sets the scene
// once that request is installed.
func (m *Model) tourGo(step int) tea.Cmd {
	t := m.tour
	t.step = min(max(step, 0), len(tourSteps)-1)
	t.focused = true
	t.choice = 0
	if t.step > 0 {
		t.choice = 1 // Next, or Delete on the last step
	}
	m.closeOverlay(m.helpDialogOpen())
	if wi := m.tourWorkspace(t); wi >= 0 {
		if m.State.Active != wi {
			m.State.Apply(core.Action{Kind: core.Select, Region: workspaces, Index: wi})
			m.tabOffset = 0
		}
		if tab := tourSteps[t.step].tab; tab >= 0 && tab < len(t.tabIDs) {
			w := m.current()
			for i, candidate := range w.Tabs {
				if candidate.ID == t.tabIDs[tab] {
					w.Active = i
				}
			}
		}
		m.reveal()
	}
	step = t.step
	return func() tea.Msg { return tourSceneMsg{step} }
}

// tourWorkspace is the index of t's workspace, or -1 once closed.
func (m *Model) tourWorkspace(t *tour) int {
	if t == nil || t.workspaceID == "" {
		return -1
	}
	for i, w := range m.State.Workspaces {
		if w.ID == t.workspaceID {
			return i
		}
	}
	return -1
}

func (m *Model) tourWorkspaceName() string {
	if i := m.tourWorkspace(m.tour); i >= 0 {
		return "\"" + cleanName(m.State.Workspaces[i].Name) + "\""
	}
	return "\"" + tourName + "\""
}

// createTourWorkspace writes the sample requests' documents, then adds their
// workspace and selects it. A write failure adds nothing.
func (m *Model) createTourWorkspace(t *tour) error {
	workspaceID, err := duplicateID()
	if err != nil {
		return err
	}
	url, id := tourEndpoint, `"1"`
	if t.environment != "" {
		url, id = "{{endpoint}}", `"{{characterId}}"`
	}
	requests := []struct {
		name, operation, query, variables string
	}{
		{"Character", "Character", tourCharacterQuery, "{\n  \"id\": " + id + "\n}\n"},
		{"Search", "", tourSearchQuery, "{\n  \"name\": \"Smith\"\n}\n"},
	}
	root := filepath.Join(m.neovimEditor.root, "workspaces", workspaceID)
	w := Workspace{ID: workspaceID, Name: m.uniqueWorkspaceName(tourName), Environment: t.environment}
	for _, req := range requests {
		tabID, err := duplicateID()
		if err == nil {
			err = os.MkdirAll(filepath.Join(root, tabID), 0o700)
		}
		for name, text := range map[string]string{"query.graphql": req.query, "variables.json": req.variables} {
			if err == nil {
				err = os.WriteFile(filepath.Join(root, tabID, name), []byte(text), 0o600)
			}
		}
		var metadata []byte
		if err == nil {
			metadata, err = json.Marshal(savedRequest{URL: url, Operation: req.operation})
		}
		if err != nil {
			_ = os.RemoveAll(root) // only the tour's own directory
			return err
		}
		tab := Tab{ID: tabID, Name: req.name, Request: metadata}
		restoreRequestLayout(&tab)
		w.Tabs = append(w.Tabs, tab)
		t.tabIDs = append(t.tabIDs, tabID)
	}
	t.workspaceID = workspaceID
	m.State.Workspaces = append(m.State.Workspaces, w)
	m.State.Active = len(m.State.Workspaces) - 1
	m.tabOffset = 0
	m.focus = workspaces
	m.MarkSessionDirty()
	m.reveal()
	return nil
}

func (m *Model) uniqueWorkspaceName(name string) string {
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s %d", name, n)
		}
		taken := false
		for _, w := range m.State.Workspaces {
			taken = taken || w.Name == candidate
		}
		if !taken {
			return candidate
		}
	}
}

// tourEnvironmentMember is the environment the tour adds: inserted as text
// after the file's opening brace, so the user's comments, order and
// formatting stay as they are. The trailing comma is valid JSONC.
func tourEnvironmentMember(name string) string {
	return "\n  " + tourEnvironmentNote + "\n  \"" + name + "\": {\n    \"endpoint\": \"" + tourEndpoint + "\",\n    \"characterId\": \"1\"\n  },"
}

// tourEnvironmentFits reports whether an existing environment is the one the
// tour adds, so the tour can use it. One an older tour left (another
// endpoint, other keys) or the user changed does not fit.
func tourEnvironmentFits(values map[string]any) bool {
	return len(values) == 2 && values["endpoint"] == tourEndpoint && values["characterId"] == "1"
}

// tourEnvironmentName is the environment the tour uses: the first of
// "VeloQL tour", "VeloQL tour 2", ... that fits or is free, and whether it
// is free.
func tourEnvironmentName(environments map[string]map[string]any) (string, bool) {
	for n := 1; ; n++ {
		name := tourName
		if n > 1 {
			name = fmt.Sprintf("%s %d", tourName, n)
		}
		values, taken := environments[name]
		if !taken {
			return name, true
		}
		if tourEnvironmentFits(values) {
			return name, false
		}
	}
}

// addTourEnvironment makes sure environments.jsonc has the tour's
// environment. It returns its name ("" when the file cannot take it), whether
// the tour added it, and whether the tour created the file.
func (m *Model) addTourEnvironment() (name string, added, created bool) {
	path := m.environmentsPath()
	data, err := readEnvironmentFile(path)
	if os.IsNotExist(err) {
		source := "{" + tourEnvironmentMember(tourName) + "\n}\n"
		if atomicWriteFile(path, []byte(source)) != nil {
			return "", false, false
		}
		m.publishEnvironmentSource(path, source, nil)
		return tourName, true, true
	}
	if err != nil {
		return "", false, false
	}
	environments, err := parseEnvironments(data)
	if err != nil {
		return "", false, false
	}
	name, free := tourEnvironmentName(environments)
	if !free {
		return name, false, false
	}
	source, ok := insertTourEnvironment(data, name)
	if !ok || atomicWriteFile(path, []byte(source)) != nil {
		return "", false, false
	}
	m.publishEnvironmentSource(path, source, nil)
	return name, true, false
}

// insertTourEnvironment is data with the tour's environment, named name,
// inserted after its opening brace, or false when data is not an
// environments document.
func insertTourEnvironment(data []byte, name string) (string, bool) {
	open := topLevelBrace(data)
	if open < 0 {
		return "", false
	}
	insert := tourEnvironmentMember(name)
	if rest := bytes.TrimLeft(data[open+1:], " \t"); len(rest) > 0 && rest[0] == '}' {
		insert += "\n"
	}
	source := string(data[:open+1]) + insert + string(data[open+1:])
	if _, err := parseEnvironments([]byte(source)); err != nil {
		return "", false
	}
	return source, true
}

// topLevelBrace is the offset of the opening brace of a JSONC document, past
// leading blanks and comments, or -1.
func topLevelBrace(data []byte) int {
	clean, err := cleanJSONC(data)
	if err != nil {
		return -1
	}
	for i, c := range clean {
		switch c {
		case ' ', '\t', '\r', '\n':
		case '{':
			return i
		default:
			return -1
		}
	}
	return -1
}

// removeEnvironmentMember removes the top-level member name from a JSONC
// document, with its own trailing comma and the tour's note above it, and
// leaves every other byte as it was. The environment editor formats on close,
// so the member is found by structure, not by its original text.
func removeEnvironmentMember(source, name string) (string, bool) {
	data := []byte(source)
	clean, err := cleanJSONC(data)
	if err != nil {
		return source, false
	}
	dec := json.NewDecoder(bytes.NewReader(clean))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return source, false
	}
	for dec.More() {
		before := int(dec.InputOffset())
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return source, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return source, false
		}
		if key != name {
			continue
		}
		start := before + bytes.IndexByte(clean[before:], '"')
		end := int(dec.InputOffset())
		// The member's own comma, then the rest of its line when blank.
		j := end
		for j < len(clean) && (clean[j] == ' ' || clean[j] == '\t') {
			j++
		}
		if j < len(clean) && clean[j] == ',' {
			end = j + 1
		}
		wholeLine := false
		if rest := bytes.IndexByte(clean[end:], '\n'); rest >= 0 && len(bytes.TrimSpace(clean[end:end+rest])) == 0 {
			end += rest + 1
			wholeLine = true
		}
		// The member's line from its start when only blanks precede it.
		lineStart := bytes.LastIndexByte(data[:start], '\n') + 1
		if len(bytes.TrimSpace(data[lineStart:start])) == 0 {
			start = lineStart
			// And the tour's note on the line above.
			if start > 0 {
				noteStart := bytes.LastIndexByte(data[:start-1], '\n') + 1
				if strings.TrimSpace(string(data[noteStart:start])) == tourEnvironmentNote {
					start = noteStart
				}
			}
			// Text follows on the member's last line: join it to the line
			// before the removed ones instead.
			if !wholeLine && start > 0 && data[start-1] == '\n' {
				start--
			}
		}
		return string(data[:start]) + string(data[end:]), true
	}
	return source, false
}

// removeTourEnvironment takes the tour's environment out of
// environments.jsonc, or the file itself when the tour created it and holds
// nothing else. It reports whether the environment is gone.
func (m *Model) removeTourEnvironment(t *tour) bool {
	if t.environment == "" {
		return true
	}
	path := m.environmentsPath()
	data, err := readEnvironmentFile(path)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil {
		return false
	}
	source, removed := removeEnvironmentMember(string(data), t.environment)
	if !removed {
		environments, err := parseEnvironments(data)
		_, present := environments[t.environment]
		return err == nil && !present
	}
	if t.created && strings.Join(strings.Fields(source), "") == "{}" {
		if err := os.Remove(path); err != nil {
			return false
		}
		m.publishEnvironmentSource(path, "{}", nil)
	} else {
		if atomicWriteFile(path, []byte(source)) != nil {
			return false
		}
		m.publishEnvironmentSource(path, source, nil)
	}
	for i := range m.State.Workspaces {
		if m.State.Workspaces[i].Environment == t.environment {
			m.State.Workspaces[i].Environment = ""
			m.MarkSessionDirty()
		}
	}
	m.invalidateEnvironmentSchema()
	return true
}

// finishTour ends the tour, deleting what it made when asked.
func (m *Model) finishTour(remove bool) {
	t := m.tour
	m.tour = nil
	if t == nil || !remove {
		m.status = "Tour finished; its workspace stays"
		return
	}
	if i := m.tourWorkspace(t); i >= 0 {
		m.removeTarget(contextMenu{kind: workspaces, index: i, workspace: m.State.Active})
	}
	if !m.removeTourEnvironment(t) {
		m.status = "Tour finished; remove \"" + t.environment + "\" in environments.jsonc (" + m.tourKey("environments") + ")"
		return
	}
	m.status = "Tour finished; its workspace and environment are deleted"
}

// tourButtons are the card's buttons at their painted cells.
func (m *Model) tourButtons(rect uv.Rectangle, hint bool) []tourButton {
	t := m.tour
	var buttons []tourButton
	switch {
	case t.offer:
		buttons = []tourButton{{label: "Start tour", action: tourStart}, {label: "Not now", action: tourLater}}
	case t.step == len(tourSteps)-1:
		buttons = []tourButton{{label: "Back", action: tourBack}, {label: "Delete", action: tourDelete}, {label: "Keep", action: tourKeep}}
	case t.step == 0:
		buttons = []tourButton{{label: "Next", action: tourNext}, {label: "End tour", action: tourEnd}}
	default:
		buttons = []tourButton{{label: "Back", action: tourBack}, {label: "Next", action: tourNext}, {label: "End tour", action: tourEnd}}
	}
	x := rect.Min.X + 3
	for i := range buttons {
		buttons[i].x, buttons[i].y = x, rect.Max.Y-2
		if hint {
			buttons[i].y--
		}
		x += lipgloss.Width(buttons[i].label) + 4
	}
	return buttons
}

// tourLines are the card's title and wrapped body.
func (m *Model) tourLines(width int) (title, counter string, body []tourLine) {
	t := m.tour
	paragraphs := []string{"Take a short tour? It builds a sample workspace on a public GraphQL API (rickandmortyapi.com) and shows each part of VeloQL. At its end you choose whether to delete it.", "Later: Help › Start, or Take the tour in the palette."}
	var keys []tourKeyRow
	title = "Welcome to VeloQL"
	if !t.offer {
		step := tourSteps[t.step]
		title, counter = step.title, fmt.Sprintf("Tour · %d of %d", t.step+1, len(tourSteps))
		paragraphs = step.body(m)
		if step.keys != nil {
			keys = step.keys(m)
		}
	}
	for i, p := range paragraphs {
		if i > 0 {
			body = append(body, tourLine{})
		}
		for _, line := range strings.Split(ansi.Wordwrap(p, width, ""), "\n") {
			body = append(body, tourLine{text: line})
		}
	}
	// Keys are a column, one per row, so they read as a list, not prose.
	column := 0
	for _, k := range keys {
		column = max(column, lipgloss.Width(k.key))
	}
	column = min(column, width/2)
	if len(keys) > 0 {
		body = append(body, tourLine{})
	}
	for _, k := range keys {
		key := ansi.Truncate(k.key, column, "…")
		body = append(body, tourLine{key: padded(key, column), text: "  " + ansi.Truncate(k.action, max(1, width-column-2), "…")})
	}
	return title, counter, body
}

// tourCard is the card's box and what it shows there.
type tourCard struct {
	rect           uv.Rectangle
	title, counter string
	body           []tourLine
	hint           bool // the key hint row fits
}

// tourCardLayout places the card in the request area's lower corner, clear
// of the status bar, at the left when the step shows Response. When the
// terminal is short it drops the blank lines between paragraphs, then the
// hint row, then ends the body with "…".
func (m *Model) tourCardLayout() (tourCard, bool) {
	t := m.tour
	if t == nil || m.width < 72 || m.height < 14 {
		return tourCard{}, false
	}
	side := m.sidebarWidth()
	width := min(56, m.width-side-2)
	c := tourCard{hint: true}
	c.title, c.counter, c.body = m.tourLines(width - 6)
	rows := m.height - tabBarHeight - 2 - 7 // border, title, gap, gap, buttons, hint
	if len(c.body) > rows {
		var packed []tourLine
		for _, line := range c.body {
			if line != (tourLine{}) {
				packed = append(packed, line)
			}
		}
		c.body = packed
	}
	if len(c.body) > rows {
		c.hint = false
		rows++
	}
	if len(c.body) > rows {
		last := c.body[max(rows-1, 0)]
		last.text = ansi.Truncate(last.text, width-7-lipgloss.Width(last.key), "") + "…"
		c.body = append(c.body[:max(rows-1, 0):max(rows-1, 0)], last)
	}
	height := len(c.body) + 6
	if c.hint {
		height++
	}
	x := m.width - width - 1
	if !t.offer && tourSteps[t.step].left {
		x = side + 1
	}
	c.rect = uv.Rect(x, max(tabBarHeight, m.height-2-height), width, height)
	return c, true
}

// tourCardRect is the card's box.
func (m *Model) tourCardRect() (uv.Rectangle, bool) {
	c, ok := m.tourCardLayout()
	return c.rect, ok
}

// paintTour draws the card over the layout, under any dialog.
func (m *Model) paintTour(s *scene) {
	card, ok := m.tourCardLayout()
	if !ok || s.geometryOnly {
		return
	}
	t, rect := m.tour, card.rect
	border := colors.dialogBorder
	if t.focused {
		border = colors.blue
	}
	m.drawDialogBox(s, rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy(), border)
	saved := s.contentBounds
	bounds := uv.Rect(rect.Min.X+1, rect.Min.Y+1, rect.Dx()-2, rect.Dy()-2)
	s.contentBounds = &bounds
	defer func() { s.contentBounds = saved }()
	text := surface(colors.foreground, colors.panelBackground)
	muted := surface(colors.secondary, colors.panelBackground)
	inner := rect.Dx() - 6
	s.paint(rect.Min.X+3, rect.Min.Y+1, card.title, text.Bold(true), actNone, 0)
	if card.counter != "" && lipgloss.Width(card.title)+lipgloss.Width(card.counter)+2 <= inner {
		s.paint(rect.Max.X-3-lipgloss.Width(card.counter), rect.Min.Y+1, card.counter, muted, actNone, 0)
	}
	keyStyle := surface(colors.blue, colors.panelBackground).Bold(true)
	for i, line := range card.body {
		x := rect.Min.X + 3
		if line.key != "" {
			s.paint(x, rect.Min.Y+3+i, line.key, keyStyle, actNone, 0)
			x += lipgloss.Width(line.key)
		}
		s.paint(x, rect.Min.Y+3+i, line.text, text, actNone, 0)
	}
	for i, b := range m.tourButtons(rect, card.hint) {
		st := surface(colors.foreground, colors.nameField)
		if t.focused && t.choice == i {
			st = surface(colors.blue, colors.focusedCancel)
		}
		s.paint(b.x, b.y, " "+b.label+" ", st, actNone, 0)
	}
	if card.hint {
		hint := m.tourKey("help_f1") + " returns here"
		if t.focused {
			hint = "Tab buttons · Enter choose · Esc try it"
		}
		s.paint(rect.Min.X+3, rect.Max.Y-2, hint, muted, actNone, 0)
	}
}

// tourCovers reports whether screen row y crosses the card.
func (m *Model) tourCovers(x, y int) bool {
	rect, ok := m.tourCardRect()
	return ok && y >= rect.Min.Y && y < rect.Max.Y && (x < 0 || x >= rect.Min.X && x < rect.Max.X)
}

// focusTour gives the card the keys (F1 while the tour runs).
func (m *Model) focusTour() bool {
	if m.tour == nil || m.tour.focused {
		return false
	}
	m.tour.focused = true
	return true
}

// updateTour handles the card's input before the panes: its keys while it
// has focus, and every pointer event over it. Any other key hands focus back
// to the panes and goes on to them.
func (m *Model) updateTour(msg tea.Msg) (bool, tea.Cmd) {
	t := m.tour
	if t == nil {
		return false, nil
	}
	if scene, ok := msg.(tourSceneMsg); ok {
		if !t.offer && scene.step == t.step {
			if cmd := tourSteps[t.step].scene(m); cmd != nil {
				return true, cmd
			}
		}
		return true, nil
	}
	if m.overlayOpen() {
		return false, nil
	}
	card, shown := m.tourCardLayout()
	rect := card.rect
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if !t.focused || !shown {
			return false, nil
		}
		buttons := m.tourButtons(rect, card.hint)
		key := normalizeEditorKey(msg.String())
		switch key {
		case "tab", "right":
			t.choice = (t.choice + 1) % len(buttons)
		case "shift+tab", "left":
			t.choice = (t.choice + len(buttons) - 1) % len(buttons)
		case "enter", "space", " ":
			return true, m.tourPress(buttons[min(t.choice, len(buttons)-1)].action)
		case "esc":
			t.focused = false
		default:
			if c := m.paneCommand("anywhere", key); c != nil && c.ID == "help_f1" {
				t.focused = false
				m.openHelp()
				return true, nil
			}
			t.focused = false
			return false, nil
		}
		return true, nil
	case tea.MouseMsg:
		point := msg.Mouse()
		if !shown || point.X < rect.Min.X || point.X >= rect.Max.X || point.Y < rect.Min.Y || point.Y >= rect.Max.Y {
			if _, click := msg.(tea.MouseClickMsg); click {
				t.focused = false
			}
			return false, nil
		}
		m.pointer, m.pointerKnown = point, true
		if click, ok := msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft {
			t.focused = true
			for i, b := range m.tourButtons(rect, card.hint) {
				if point.Y == b.y && point.X >= b.x && point.X < b.x+lipgloss.Width(b.label)+2 {
					t.choice = i
					return true, m.tourPress(b.action)
				}
			}
		}
		return true, nil
	}
	return false, nil
}

func (m *Model) tourPress(action tourAction) tea.Cmd {
	t := m.tour
	switch action {
	case tourStart:
		m.tour = nil
		return m.startTour()
	case tourLater:
		m.tour = nil
		m.status = "Tour: Help › Start, or Take the tour in the palette"
	case tourBack:
		return m.tourGo(t.step - 1)
	case tourNext:
		return m.tourGo(t.step + 1)
	case tourEnd:
		return m.tourGo(len(tourSteps) - 1)
	case tourDelete, tourKeep:
		m.finishTour(action == tourDelete)
	}
	return nil
}
