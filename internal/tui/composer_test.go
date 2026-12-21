package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/veloql/veloql/schema"
)

func loadComposerSchema(t *testing.T, m *Model) {
	t.Helper()
	raw, err := os.ReadFile("../../schema/testdata/rich.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := schema.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	m.composerEnabled = true
	c := m.composer()
	c.schema = s
	c.endpoint = "https://example.test/graphql"
	c.key = "fixture"
	m.request().url.SetValue(c.endpoint)
}

func TestPaneLocalHeadingsAndInitialRails(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{72, 14}, {100, 20}, {140, 42}} {
		for _, sidebar := range []int{collapsedSidebarWidth, defaultSidebarWidth} {
			m := fixture()
			m.width, m.height = size[0], size[1]
			m.setSidebarWidth(sidebar)
			m.composerEnabled = true
			c, r := m.composer(), m.request()
			for _, mode := range []string{"expanded", "composer", "query", "both", "response", "composer-response"} {
				c.collapsed = mode == "composer" || mode == "both" || mode == "composer-response"
				r.queryCollapsed = mode == "query" || mode == "both"
				r.responseCollapsed = mode == "response" || mode == "composer-response"
				frame, hits := m.layout()
				cells := uv.NewScreenBuffer(m.width, m.height)
				uv.NewStyledString(frame).Draw(cells, cells.Bounds())
				g := m.requestGeometry()
				origins := []int{m.sidebarWidth(), g.x, g.responseX()}
				widths := []int{m.composerWidth(), g.query, g.response}
				for i, action := range []string{"request-composer-toggle", "request-query", "request-response"} {
					h := target(t, m, uiActionNamed(action), 0)
					collapsed := []bool{m.composerWidth() == collapsedRequestWidth, r.queryCollapsed, r.responseCollapsed}[i]
					wantX := origins[i]
					if !collapsed {
						wantX += widths[i] - 3
					}
					if h.x != wantX || h.y != g.y {
						t.Fatalf("%v %s: control disconnected from pane: %+v", size, mode, h)
					}
					if collapsed {
						if h.width != 3 || h.height != g.height {
							t.Fatal("collapsed rail is not fully clickable")
						}
						for y := g.y; y < g.y+g.height; y++ {
							for x := h.x; x < h.x+h.width; x++ {
								want := " "
								if x == h.x+1 {
									if y == g.y {
										want = []string{"»", "»", "«"}[i]
									} else if y == g.y+1+(g.height-2)/2 {
										want = []string{"C", "Q", "R"}[i]
									}
								}
								cell := cells.CellAt(x, y)
								if cell.Content != want || cell.Style.Attrs&uv.AttrBold != 0 {
									t.Fatalf("%s: bad initial rail at %d,%d: %+v", mode, x, y, cell)
								}
								wr, wg, wb, wa := lipgloss.Color(colors.background).RGBA()
								cr, cg, cb, ca := cell.Style.Bg.RGBA()
								if wr != cr || wg != cg || wb != cb || wa != ca {
									t.Fatal("rail padding changed background")
								}
								if target := hitAt(hits, tea.Mouse{X: x, Y: y}); target == nil || target.action.String() != action {
									t.Fatal("rail padding does not restore its own pane")
								}
							}
						}
					} else {
						if cells.CellAt(h.x+1, h.y).Content != []string{"«", "«", "»"}[i] {
							t.Fatal("expanded pane chevron changed position or direction")
						}
						// The pane number, then one cell, then the title (Input spec).
						if number := cells.CellAt(origins[i], h.y).Content; number != []string{"3", "4", "6"}[i] {
							t.Fatalf("pane number %q, want %s", number, []string{"3", "4", "6"}[i])
						}
						for offset, letter := range []string{"Composer", "Query", "Response"}[i] {
							cell := cells.CellAt(origins[i]+2+offset, h.y)
							if cell.Content != string(letter) || cell.Style.Attrs&uv.AttrBold == 0 {
								t.Fatal("pane title does not sit above its content")
							}
						}
					}
				}
				for _, h := range hits {
					if strings.HasPrefix(h.action.String(), "request-") && (h.x < m.sidebarWidth() || h.x+h.width > m.width) {
						t.Fatalf("out of bounds target: %+v", h)
					}
				}
				for y := g.y; y < g.y+g.height; y++ {
					for x := m.sidebarWidth(); x < m.width; x++ {
						cell := cells.CellAt(x, y)
						if cell != nil && cell.Content == "" && cell.Width == 0 && x > m.sidebarWidth() {
							if leading := cells.CellAt(x-1, y); leading != nil && leading.Width == 2 {
								cell = leading
							}
						}
						if cell == nil || cell.Style.Bg == nil {
							t.Fatalf("%s: unpainted body cell %d,%d", mode, x, y)
						}
					}
				}
			}
		}
	}
	m := fixture()
	m.composerEnabled = true
	for _, action := range []string{"request-composer-toggle", "request-query", "request-response"} {
		click(m, target(t, m, uiActionNamed(action), 0))
		rail := target(t, m, uiActionNamed(action), 0)
		if rail.height != m.requestGeometry().height {
			t.Fatal("pane did not collapse to a rail")
		}
		click(m, hit{x: rail.x + 2, y: rail.y + rail.height - 1, width: 1, height: 1})
	}
	if m.composerWidth() == collapsedRequestWidth || m.request().queryCollapsed || m.request().responseCollapsed {
		t.Fatal("rail padding click did not restore pane")
	}
}

func TestComposerCursorMouseAndRenderedCells(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width = 140
	m.height = 42
	loadComposerSchema(t, m)
	text := `query A { first: user(id:"1") { name } } query B { second: user(id:"2") { friends { id } } }`
	m.composerDocument(text, 1, strings.Index(text, "friends")+11, true)
	c := m.composer()
	row := m.selectedComposerRow()
	if row == nil || strings.Join(row.Path, "/") != "second/friends/id" || c.document.Operation.Name != "B" {
		t.Fatalf("cursor did not reveal exact selection: %+v", row)
	}
	frame, _ := m.layout()
	cells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(frame).Draw(cells, cells.Bounds())
	g := m.requestGeometry()
	x := m.sidebarWidth()
	w := m.composerWidth()
	for y := g.y; y < g.y+g.height; y++ {
		for col := x; col < x+w; col++ {
			cell := cells.CellAt(col, y)
			if cell != nil && cell.Width == 0 && col > x {
				cell = cells.CellAt(col-1, y)
			}
			if cell == nil || cell.Style.Bg == nil {
				t.Fatalf("unpainted composer cell %d,%d: cell=%+v previous=%+v line=%q", col, y, cells.CellAt(col, y), cells.CellAt(col-1, y), strings.Split(frame, "\n")[y])
			}
			want := colors.background
			selectedY := g.y + 1 + c.tree.NodeAtCurrentOffset().LineOffset() - c.tree.ViewportYOffset()
			if y == selectedY {
				want = colors.selection
			}
			wr, wg, wb, wa := lipgloss.Color(want).RGBA()
			r, g, b, a := cell.Style.Bg.RGBA()
			if r != wr || g != wg || b != wb || a != wa {
				t.Fatalf("wrong composer background at %d,%d", col, y)
			}

		}
	}
	if cells.CellAt(g.x-1, g.y+g.split-2).Content != lowerDividerJunction {
		t.Fatal("Query divider does not join Composer")
	}
	before := c.selected
	focus := m.contentFocus
	m.updateComposer(tea.MouseWheelMsg{X: x + w - 1, Y: g.y + 2, Button: tea.MouseWheelDown})
	if c.selected != before || m.contentFocus != focus {
		t.Fatal("wheel moved selection or focus")
	}
	// Right-hand padding takes focus without selecting another row.
	m.updateComposer(tea.MouseClickMsg{X: x + w - 1, Y: g.y + 2, Button: tea.MouseLeft})
	if c.selected != before || m.contentFocus != actRequestComposer {
		t.Fatal("padding changed selection")
	}
	// Disclosure is independent of inclusion and never changes source text.
	m.composerLocalKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	if c.text != text {
		t.Fatal("navigation changed query")
	}
	// Narrowing the terminal preserves occurrence selection and one-line hit rows.
	m.width = 96
	m.height = 26
	m.layout()
	previousOffset := -1
	for _, node := range c.tree.AllNodes() {
		if node.LineOffset() != previousOffset+1 {
			t.Fatal("tree labels wrapped after resize")
		}
		previousOffset = node.LineOffset()
	}
	if m.selectedComposerRow() == nil {
		t.Fatal("resize lost active field")
	}

	m.composer().infoSplit = 18
	m.composer().infoCollapsed = true
	m.composer().collapsed = true
	data, err := json.Marshal(m.State)
	if err != nil {
		t.Fatal(err)
	}
	var state State
	if err = json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	restored := New(state).composer()
	if !restored.collapsed || !restored.infoCollapsed || restored.infoSplit != 18 {
		t.Fatal("composer geometry not persisted")
	}
}

func TestComposerEditsNativeBuffersAndUndo(t *testing.T) {
	m := editorUsabilityFixture(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	text := `query A { user(id:"1") { id } }`
	editorLua(t, m, `local wins,text=...;_G.veloql_composer_enabled=true;for _,name in ipairs({'query','variables'}) do local b=vim.api.nvim_win_get_buf(wins[name]);vim.api.nvim_buf_set_lines(b,0,-1,false,{name=='query' and text or '{}'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b) end;vim.api.nvim_win_set_cursor(wins.query,{1,25});_G.veloql_publish()`, nil, m.neovimEditor.windows, text)
	m.refreshComposerDocument(true)
	c := m.composer()
	user := findComposerRow(c.document, c.document.Root, []string{"user"})
	if user == nil {
		t.Fatal("missing user")
	}
	c.expanded[user.Key] = true
	for _, row := range c.document.Rows(user) {
		if row.Field != nil && row.Field.Name == "name" {
			c.selected = row.Key
		}
	}
	m.rebuildComposerTree(true)
	m.setContentFocus(actRequestComposer)
	m.composerLocalKey(tea.KeyPressMsg{Code: ' ', Text: " "})
	waitComposerFormatting(t, m)
	docs, err := m.readComposerDocuments()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(docs.Query, "name") || !strings.Contains(docs.Query, `user(id:"1") { id`) {
		t.Fatal("native composer edit failed", docs.Query, m.status)
	}
	disk, err := os.ReadFile(m.request().queryPath)
	if err != nil || strings.TrimSuffix(string(disk), "\n") != docs.Query {
		t.Fatalf("composer edit did not autosave: disk=%q live=%q err=%v", disk, docs.Query, err)
	}
	// Native undo restores the explicit composer edit as one operation.
	editorLua(t, m, `vim.api.nvim_win_call(...,function() vim.cmd('undo') end)`, nil, m.neovimEditor.windows["query"])
	docs, err = m.readComposerDocuments()
	if err != nil || strings.TrimSpace(docs.Query) != text {
		t.Fatal("native undo did not restore source", docs.Query, err)
	}
	// A marker click edits inclusion; clicking the surrounding label does not.
	c.text = ""
	m.refreshComposerDocument(false)
	clickedMarker := false
	for _, node := range c.tree.AllNodes() {
		row := composerRow(node)
		if row == nil || row.Field == nil || row.Field.Name != "name" || len(row.Path) != 2 {
			continue
		}
		y := m.requestGeometry().y + 1 + node.LineOffset() - c.tree.ViewportYOffset()
		lines := strings.Split(m.composerTreeView(), "\n")
		local := y - m.requestGeometry().y - 1
		plain := ansi.Strip(lines[local])
		marker := strings.Index(plain, "□")
		if marker < 0 {
			t.Fatal("missing absent inclusion marker", plain)
		}
		x := m.sidebarWidth() + ansi.StringWidth(plain[:marker])
		m.updateComposer(tea.MouseClickMsg{X: x + 2, Y: y, Button: tea.MouseLeft})
		before, _ := m.readComposerDocuments()
		if strings.Contains(before.Query, "name") {
			t.Fatal("label click edited Query")
		}
		m.updateComposer(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		waitComposerFormatting(t, m)
		after, _ := m.readComposerDocuments()
		if !strings.Contains(after.Query, "name") {
			t.Fatal("marker click did not edit Query", m.status)
		}
		clickedMarker = true
		break
	}
	if !clickedMarker {
		t.Fatal("missing mouse-editable field")
	}

	// Malformed live text must survive an explicit composer edit attempt.
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'query Broken {'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b)`, nil, m.neovimEditor.windows["query"])
	m.editComposerSelection(false)
	waitComposerFormatting(t, m)
	disk, err = os.ReadFile(filepath.Join(filepath.Dir(m.request().queryPath), "query.graphql"))
	if err != nil || !strings.Contains(string(disk), "query Broken {") {
		t.Fatal("incomplete query was overwritten", err)
	}
	if !strings.Contains(ansi.Strip(m.status), "incomplete") {
		t.Fatal(m.status)
	}
}

func TestComposerDividersResizeAndPersist(t *testing.T) {
	m := hostFixture(t)
	loadComposerSchema(t, m)
	seedDocuments(t, m, map[string]string{m.request().queryPath: `query A { user(id:"1") { id } }`, requestDocumentPath(m.request().queryPath, "variables.json"): "{}"})
	m.syncEditorPanes()
	m.refreshComposerDocument(true)
	m.setContentFocus(actRequestComposer)
	selected := m.composer().selected
	before, _ := m.readComposerDocuments()
	for _, action := range []string{"request-composer-divider", "request-composer-info-divider"} {
		h := target(t, m, uiActionNamed(action), 0)
		initialWidth, initialSplit := m.composerWidth(), m.composerSplit()
		m.View()
		click(m, h)
		if m.resizingRequest.String() != action {
			t.Fatal("divider did not capture mouse", action)
		}
		for _, delta := range []int{8, -4} {
			x, y := h.x, h.y
			if action == "request-composer-divider" {
				x += delta
			} else {
				y += delta
			}
			m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
			if action == "request-composer-divider" && m.composerWidth() != initialWidth+delta {
				t.Fatal("Composer did not resize immediately")
			}
			if action == "request-composer-info-divider" && m.composerSplit() != min(initialSplit+delta, m.requestGeometry().height-3) {
				t.Fatal("Info did not resize immediately")
			}
			cached := uv.NewScreenBuffer(m.width, m.height)
			uv.NewStyledString(m.View().Content).Draw(cached, cached.Bounds())
			text, _ := m.layout()
			fresh := uv.NewScreenBuffer(m.width, m.height)
			uv.NewStyledString(text).Draw(fresh, fresh.Bounds())
			for row := 0; row < m.height; row++ {
				for col := 0; col < m.width; col++ {
					if !cached.CellAt(col, row).Equal(fresh.CellAt(col, row)) {
						t.Fatalf("%s cached frame differs at %d,%d", action, col, row)
					}
				}
			}
		}
		x, y := h.x, h.y
		if action == "request-composer-divider" {
			x -= 4
		} else {
			y -= 4
		}
		m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
		if m.resizingRequest != actNone || m.contentFocus != actRequestComposer || m.composer().selected != selected {
			t.Fatal("resize changed focus or selection")
		}
	}
	after, _ := m.readComposerDocuments()
	if after.Query != before.Query || after.Variables != before.Variables {
		t.Fatal("divider resize changed documents")
	}
	// Dividers are not focus stops (Input spec); they resize by drag only.
	data, err := json.Marshal(m.State)
	if err != nil {
		t.Fatal(err)
	}
	var state State
	if err = json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	c := New(state).composer()
	if c.width != m.composer().width || c.infoSplit != m.composer().infoSplit {
		t.Fatal("divider sizes did not persist")
	}
}

func TestComposerMinimalDisclosureMouseTargets(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width = 140
	m.height = 42
	loadComposerSchema(t, m)
	query := `query A { user(id:"1") { id } }`
	m.composerDocument(query, 1, strings.LastIndex(query, "id"), true)
	c := m.composer()
	plain := ansi.Strip(m.composerTreeView())
	if !strings.HasPrefix(plain, "A") || strings.ContainsAny(plain, "▶▼─├└") || !strings.Contains(plain, "│ ") {
		t.Fatal("tree must show thin disclosure and vertical-only guides", plain)
	}
	user := findComposerRow(c.document, c.document.Root, []string{"user"})
	// Leaf squares align with branch squares at the same depth, and move two
	// cells right for children. Argument labels align with the field text.
	for _, node := range c.tree.AllNodes() {
		row := composerRow(node)
		if row == nil {
			continue
		}
		line := ansi.Strip(strings.Split(m.composerTreeView(), "\n")[node.LineOffset()-c.tree.ViewportYOffset()])
		if row.Field != nil {
			at := strings.IndexAny(line, "□◧■")
			if at < 0 {
				t.Fatal("missing marker", line)
			}
			if col := ansi.StringWidth(line[:at]); col != 2*len(row.Path)+2 {
				t.Fatalf("misaligned depth %d marker at %d: %q", len(row.Path), col, line)
			}
		}
	}
	for _, node := range c.tree.AllNodes() {
		if row := composerRow(node); row == nil || row.Key != user.Key {
			continue
		}
		y := node.LineOffset() - c.tree.ViewportYOffset()
		if !strings.HasPrefix(strings.Split(plain, "\n")[y], "│ ⌄ ◧ user") {
			t.Fatal("branch must preserve its two-cell gutter and single-space marker gap", plain)
		}
		x := m.sidebarWidth() + 2
		y += m.requestGeometry().y + 1
		m.updateComposer(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if c.expanded[user.Key] || !strings.Contains(ansi.Strip(m.composerTreeView()), "│ › ◧ user") {
			t.Fatal("thin chevron click did not collapse branch")
		}
		m.updateComposer(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if !c.expanded[user.Key] || c.document.Text != query {
			t.Fatal("disclosure changed selection contents")
		}
		return
	}
	t.Fatal("missing user branch")
}

func TestComposerRootAlwaysExpanded(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", `query A { user(id:"1") { id } } query B { __typename }`, `fragment UserFields on User { id }`} {
		m := fixture()
		m.width, m.height = 140, 42
		loadComposerSchema(t, m)
		m.composerDocument(text, 1, max(0, len(text)-2), true)
		c := m.composer()
		if c.document == nil {
			t.Fatal("missing parsed composer root", c.editError)
		}
		c.selected = c.document.Root.Key
		delete(c.expanded, c.selected) // Even stale state cannot hide the operation.
		m.rebuildComposerTree(true)
		m.setContentFocus(actRequestComposer)
		before := len(c.tree.AllNodes())
		if before <= 1 {
			t.Fatal("root has no browsable fields")
		}
		check := func() {
			t.Helper()
			if !c.expanded[c.document.Root.Key] || len(c.tree.AllNodes()) != before {
				t.Fatal("root collapsed")
			}
			first := strings.Split(ansi.Strip(m.composerTreeView()), "\n")[0]
			if !strings.HasPrefix(first, c.document.Root.Label) || strings.ContainsAny(first, "›⌄") {
				t.Fatalf("root still has a disclosure control: %q", first)
			}
		}
		check()
		for _, key := range []tea.KeyPressMsg{{Code: tea.KeyLeft}, {Code: 'h', Text: "h"}, {Code: tea.KeyEnter}, {Code: ' ', Text: " "}} {
			m.composerLocalKey(key)
			check()
		}
		m.updateComposer(tea.MouseClickMsg{X: m.sidebarWidth(), Y: m.requestGeometry().y + 1, Button: tea.MouseLeft})
		check()
		frame, _ := m.layout()
		cells := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(frame).Draw(cells, cells.Bounds())
		for offset, letter := range []rune(c.document.Root.Label) {
			cell := cells.CellAt(m.sidebarWidth()+offset, m.requestGeometry().y+1)
			if cell.Content != string(letter) || cell.Style.Bg == nil {
				t.Fatal("root label does not align with the Composer heading")
			}
		}

	}
}

func TestComposerEditsRevealOffscreenChangesWithoutTakingFocus(t *testing.T) {
	m := editorUsabilityFixture(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	var query strings.Builder
	query.WriteString("query Hello {\n  user(id: \"1\") {\n")
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&query, "    item%d: id\n", i)
	}
	query.WriteString("  }\n}")
	editorLua(t, m, `local wins,text=...;for _,name in ipairs({'query','variables'}) do local b=vim.api.nvim_win_get_buf(wins[name]);vim.api.nvim_buf_set_lines(b,0,-1,false,name=='query' and vim.split(text,'\n',{plain=true}) or {'{}'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b) end;vim.api.nvim_win_set_cursor(wins.query,{1,0});_G.veloql_focus_pane(wins.response);_G.veloql_publish()`, nil, m.neovimEditor.windows, query.String())
	m.refreshComposerDocument(true)
	c := m.composer()
	user := findComposerRow(c.document, c.document.Root, []string{"user"})
	c.expanded[user.Key] = true
	name := findComposerRow(c.document, c.document.Root, []string{"user", "name"})
	c.selected = name.Key
	m.rebuildComposerTree(true)
	m.setContentFocus(actRequestComposer)
	for _, adding := range []bool{true, false} {
		editorLua(t, m, `local w=...;vim.api.nvim_win_set_cursor(w,{1,0});vim.api.nvim_win_call(w,function() vim.fn.winrestview({topline=1}) end)`, nil, m.neovimEditor.windows["query"])
		var before []interface{}
		editorLua(t, m, `return {vim.api.nvim_get_current_win(),vim.api.nvim_get_mode().mode}`, &before)
		m.editComposerSelection(false)
		waitComposerFormatting(t, m)
		docs, err := m.readComposerDocuments()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(docs.Query, "    name") != adding {
			t.Fatalf("inclusion change failed: %s", m.status)
		}
		var view []int
		editorLua(t, m, `local w=...;return vim.api.nvim_win_call(w,function() return {vim.api.nvim_win_get_cursor(w)[1],vim.fn.line('w0'),vim.fn.line('w$')} end)`, &view, m.neovimEditor.windows["query"])
		if view[0] < 80 || view[0] < view[1] || view[0] > view[2] {
			t.Fatalf("offscreen change was not revealed (adding=%v): %v", adding, view)
		}
		var after []interface{}
		editorLua(t, m, `return {vim.api.nvim_get_current_win(),vim.api.nvim_get_mode().mode}`, &after)
		if fmt.Sprint(before) != fmt.Sprint(after) || m.contentFocus != actRequestComposer {
			t.Fatalf("reveal stole focus: %v => %v, %s", before, after, m.contentFocus)
		}
	}
}

func TestComposerEditKeepsOperationContextAfterQueryScroll(t *testing.T) {
	m := editorUsabilityFixture(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	var text strings.Builder
	text.WriteString("query First {\n  user(id: \"1\") {\n    id\n  }\n}\nquery Second {\n  user(id: \"2\") {\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&text, "    item%d: id\n", i)
	}
	text.WriteString("  }\n}")
	editorLua(t, m, `local wins,text=...;for _,name in ipairs({'query','variables'}) do local b=vim.api.nvim_win_get_buf(wins[name]);vim.api.nvim_buf_set_lines(b,0,-1,false,name=='query' and vim.split(text,'\n',{plain=true}) or {'{}'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b) end;vim.api.nvim_win_set_cursor(wins.query,{2,2});_G.veloql_composer_enabled=true`, nil, m.neovimEditor.windows, text.String())
	m.refreshComposerDocument(true)
	c := m.composer()
	user := findComposerRow(c.document, c.document.Root, []string{"user"})
	c.expanded[user.Key] = true
	c.selected = findComposerRow(c.document, c.document.Root, []string{"user", "name"}).Key
	m.rebuildComposerTree(true)
	m.setContentFocus(actRequestComposer)
	pane, _ := m.editorPane("query")
	editorWheel(m, pane, tea.MouseWheelDown, 50)
	m.editComposerSelection(false)
	waitComposerFormatting(t, m)
	docs, err := m.readComposerDocuments()
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(docs.Query, "query Second")
	if len(parts) != 2 || !strings.Contains(parts[0], "name") || strings.Contains(parts[1], "name") || c.document.Operation.Name != "First" {
		t.Fatalf("wheel retargeted Composer edit: %s\n%s", m.status, docs.Query)
	}
	var cursor []int
	editorLua(t, m, `return vim.api.nvim_win_get_cursor(...)`, &cursor, m.neovimEditor.windows["query"])
	if cursor[0] > 6 || m.contentFocus != actRequestComposer {
		t.Fatalf("did not reveal edit in original operation: cursor=%v focus=%s", cursor, m.contentFocus)
	}
}

func TestComposerTreeResizeRetainsStateAndMatchesRebuild(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width = 140
	m.height = 42
	loadComposerSchema(t, m)
	text := `query ALongOperationName { user(id:"1") { friends { name } } }`
	m.composerDocument(text, 1, strings.Index(text, "name")+1, true)
	c := m.composer()
	for _, size := range [][3]int{{24, 8, 0}, {53, 12, 3}, {20, 4, 3}, {45, 10, 0}} {
		c.tree.SetViewportYOffset(size[2])
		tree, selected, top := c.tree, c.selected, c.tree.ViewportYOffset()
		m.resizeComposerTree(size[0], size[1])
		if c.tree != tree || c.selected != selected || c.tree.ViewportYOffset() != top {
			t.Fatal("geometry rebuilt tree or changed selection/scroll position")
		}
		actual := m.composerTreeView()
		for i, node := range c.tree.AllNodes() {
			if node.LineOffset() != i {
				t.Fatal("resize wrapped a tree row")
			}
		}
		for _, line := range strings.Split(actual, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatal("tree escaped pane width")
			}
		}
		// Rebuild independently with identical geometry and compare rendered cells.
		// This catches stale truncation, wrapping, guides, and selected backgrounds.
		c.width = size[0] + 1
		c.infoSplit = size[1] + 3
		m.rebuildComposerTree(false)
		expected := m.composerTreeView()
		left, right := uv.NewScreenBuffer(size[0], size[1]), uv.NewScreenBuffer(size[0], size[1])
		uv.NewStyledString(actual).Draw(left, left.Bounds())
		uv.NewStyledString(expected).Draw(right, right.Bounds())
		for y := 0; y < size[1]; y++ {
			for x := 0; x < size[0]; x++ {
				if !left.CellAt(x, y).Equal(right.CellAt(x, y)) {
					t.Fatalf("resize %v differs from rebuild at %d,%d (old top=%d):\n%s\n%s", size, x, y, top, actual, expected)
				}
			}
		}
	}
}

// Space on an argument row writes the argument and shows it in Query, but
// keeps the keys in Composer: what follows is never typed into the query.
func TestComposerArgumentRowKeepsFocus(t *testing.T) {
	m := editorUsabilityFixture(t)
	loadComposerSchema(t, m)
	m.syncEditorPanes()
	editorLua(t, m, `local wins,text=...;for _,name in ipairs({'query','variables'}) do local b=vim.api.nvim_win_get_buf(wins[name]);vim.api.nvim_buf_set_lines(b,0,-1,false,name=='query' and vim.split(text,'\n',{plain=true}) or {'{}'});vim.b[b].veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(b) end;vim.api.nvim_win_set_cursor(wins.query,{1,0});_G.veloql_focus_pane(wins.response);_G.veloql_publish()`, nil, m.neovimEditor.windows, "query Hello {\n  user(id: \"1\") {\n    name\n  }\n}")
	m.refreshComposerDocument(true)
	c := m.composer()
	user := findComposerRow(c.document, c.document.Root, []string{"user"})
	c.expanded[user.Key] = true
	c.selected = user.Key + "/@id"
	m.rebuildComposerTree(true)
	m.setContentFocus(actRequestComposer)
	m.composerLocalKey(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	waitComposerFormatting(t, m)
	if m.contentFocus != actRequestComposer || m.textLevel() {
		t.Fatalf("an argument row moved focus to %v (%s)", m.contentFocus, m.status)
	}
	if !strings.Contains(m.status, "e edits") {
		t.Fatalf("status %q does not say how to edit the value", m.status)
	}
}

// A query that does not parse hides the tree and says so, instead of
// asking for an endpoint the request already has.
func TestComposerSaysWhenQueryDoesNotParse(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width, m.height = 140, 42
	loadComposerSchema(t, m)
	m.composerDocument("query Hello { user(id: \"1\" j) { name } }", 1, 1, true)
	frame, _ := m.layout()
	if c := m.composer(); c.tree != nil || c.editError == "" {
		t.Fatalf("tree %v, error %q", c.tree != nil, c.editError)
	}
	if !strings.Contains(frame, "Query does not parse") || strings.Contains(frame, "Set an endpoint") {
		t.Fatalf("Composer's message:\n%s", frame)
	}
}

// i always shows where the keys went: it opens a collapsed Info, Info's
// heading turns blue, and the footer lists Info's keys.
func TestComposerInfoKeyOpensAndMarksInfo(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width, m.height = 140, 42
	loadComposerSchema(t, m)
	m.composerDocument("query Hello { user(id: \"1\") { name } }", 1, 1, true)
	m.composer().infoCollapsed = true
	m.setContentFocus(actRequestComposer)
	m.composerLocalKey(tea.KeyPressMsg{Code: 'i', Text: "i"})
	if m.composer().infoCollapsed || m.contentFocus != actRequestComposerInfo {
		t.Fatalf("i: collapsed %v, focus %v", m.composer().infoCollapsed, m.contentFocus)
	}
	if hint := m.contextualHint(); !strings.Contains(hint, "i Tree") || strings.Contains(hint, "Add/remove") {
		t.Fatalf("footer with Info focused: %q", hint)
	}
	m.composerLocalKey(tea.KeyPressMsg{Code: 'i', Text: "i"})
	if m.contentFocus != actRequestComposer {
		t.Fatalf("i again: focus %v", m.contentFocus)
	}
}
