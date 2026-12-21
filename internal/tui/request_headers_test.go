package tui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestSharedInputPaneControlsAndCells(t *testing.T) {
	t.Parallel()
	for _, width := range []int{14, 18, 21, 22, 24, 25, 48} {
		m := fixture()
		m.request().queryWidth = width
		g := m.requestGeometry()
		click(m, target(t, m, actRequestInputHeaders, 0))
		if m.request().inputView != 1 || m.request().variablesCollapsed {
			t.Fatal("Headers did not select the shared pane")
		}
		frame, hits := m.layout()
		cells := uv.NewScreenBuffer(m.width, m.height)
		uv.NewStyledString(frame).Draw(cells, cells.Bounds())
		h := target(t, m, actRequestInputHeaders, 0)
		if h.y != g.y+g.split-1 {
			t.Fatal("lower tabs must occupy the row immediately after the bottom-edge divider")
		}
		for x := g.x; x < g.x+g.query; x++ {
			if cell := cells.CellAt(x, h.y+1); cell.Content != " " || cell.Style.Bg == nil {
				t.Fatal("freed row beneath the lower tabs must be blank and painted")
			}
		}
		for _, action := range []string{"request-input-variables", "request-input-headers"} {
			tab := target(t, m, uiActionNamed(action), 0)
			first := tab.x
			if action == "request-input-variables" && width >= 18 {
				// Its first cell holds the Inputs pane number, then a space.
				if cells.CellAt(tab.x, tab.y).Content != "5" {
					t.Fatal("the Inputs pane number is not in the Variables tab")
				}
				first = tab.x + 1
			}
			if cells.CellAt(first+1, tab.y).Style.Attrs&uv.AttrBold == 0 {
				t.Fatal("lower tabs must be bold")
			}
			if width >= 18 && action == "request-input-headers" && (cells.CellAt(tab.x, tab.y).Content != " " || cells.CellAt(tab.x+tab.width-1, tab.y).Content != " ") {
				t.Fatal("lower tabs must have the same inner padding as JSON/HTTP")
			}
		}
		// g.x holds pane 6's number, a chip while focused (its own test).
		for x := g.x + 1; x < g.x+g.query; x++ {
			cell := cells.CellAt(x, h.y)
			if cell != nil && cell.Content == "" && cell.Width == 0 && x > g.x {
				cell = cells.CellAt(x-1, h.y)
			}
			want := m.paneTint(paneInputs, colors.background) // focused after the click: tinted
			if x >= h.x && x < h.x+h.width {
				want = colors.selection
			}
			wr, wg, wb, wa := lipgloss.Color(want).RGBA()
			if cell == nil || cell.Style.Bg == nil {
				t.Fatalf("unpainted lower header at width %d", width)
			}
			r, g, b, a := cell.Style.Bg.RGBA()
			if r != wr || g != wg || b != wb || a != wa || cell.Style.Underline != 0 {
				t.Fatalf("incorrect shared header styles at width %d column %d", width, x)
			}
			if hitAt(hits, tea.Mouse{X: x, Y: h.y}) == nil {
				t.Fatal("shared header has a dead cell")
			}
		}
		click(m, target(t, m, actRequestVariables, 0))
		click(m, target(t, m, actRequestInputHeaders, 0))
		if m.request().variablesCollapsed {
			t.Fatal("clicking the selected tab did not reopen the pane")
		}
		m.setContentFocus(actRequestInputVariables)
		press(m, tea.KeyTab, 0)
		press(m, tea.KeyEnter, 0)
		if m.request().inputView != 1 {
			t.Fatal("Headers is not keyboard accessible")
		}
		path := filepath.Join(t.TempDir(), "session.json")
		if err := Save(path, m.State); err != nil {
			t.Fatal(err)
		}
		state, err := Load(path)
		if err != nil || New(state).request().inputView != 1 {
			t.Fatalf("shared pane selection not restored: %v", err)
		}
	}
}

func TestRequestHeadersValidationAndTransport(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", "null", "[]", `{"X":null}`, `{"X":3}`, `{"X":[]}`, `{"bad name":"x"}`, `{"X":"a\r\nb"}`, `{"X":"\u007f"}`, `{"é":"x"}`, `{"x":"a","X":"b"}`} {
		if _, err := parseEditorHeaders(text); err == nil {
			t.Fatalf("accepted invalid headers %s", text)
		}
	}
	headers, err := parseEditorHeaders(`{"authorization":"Bearer test","accept":"application/json","Content-Type":"application/custom","Host":"virtual.test","X-Empty":""}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "POST"} {
		client := editorTestClient(func(w http.ResponseWriter, req *http.Request) {
			if req.Header.Get("Authorization") != "Bearer test" || req.Header.Get("Accept") != "application/json" || req.Header.Get("Content-Type") != "application/custom" || req.Host != "virtual.test" {
				t.Fatalf("headers not applied: %v host=%s", req.Header, req.Host)
			}
			w.Write([]byte(`{"data":{}}`))
		})
		if _, _, _, err := performEditorRequest(context.Background(), client, method, "https://example.test/graphql", "query{x}", "{}", "", headers); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExistingHeadersExposeDefaultsWithoutReplacingEdits(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ method, input, accept, contentType string }{
		{"POST", `{}`, "application/graphql-response+json, application/json;q=0.9", "application/json"},
		{"GET", `{}`, "application/graphql-response+json, application/json;q=0.9", ""},
		{"POST", `{"accept":"custom","content-type":"custom-type","X-Saved":"yes"}`, "custom", "custom-type"},
		{"POST", `{"accept":"custom","X-Saved":"yes"}`, "custom", "application/json"},
	} {
		path := filepath.Join(t.TempDir(), "headers.json")
		if err := os.WriteFile(path, []byte(test.input), 0600); err != nil {
			t.Fatal(err)
		}
		if err := ensureRequestHeaderDefaults(path, test.method); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(path)
		headers, err := parseEditorHeaders(string(data))
		if err != nil || headers.Get("Accept") != test.accept || headers.Get("Content-Type") != test.contentType {
			t.Fatalf("incorrect visible defaults/overrides: %s %v", data, err)
		}
		if strings.Contains(test.input, "X-Saved") && headers.Get("X-Saved") != "yes" {
			t.Fatal("custom header lost")
		}
	}
	path := filepath.Join(t.TempDir(), "headers.json")
	input := `{"Authorization":`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensureRequestHeaderDefaults(path, "POST"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != input {
		t.Fatal("incomplete header edits were overwritten")
	}
}

func TestEditorSharedHeadersBufferAndSend(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'{}'})`, nil, m.neovimEditor.windows["variables"])
	click(m, target(t, m, actRequestInputHeaders, 0))
	if _, ok := m.editorPane("variables"); ok {
		t.Fatal("Variables still occupies shared pane")
	}
	headers, ok := m.editorPane("headers")
	if !ok || headers.readonly {
		t.Fatal("Headers editor missing or read-only")
	}
	m.focusEditorPane("headers")
	editorLua(t, m, `vim.api.nvim_buf_set_lines(0,0,-1,false,{'{"Authorization":"Bearer live"}'})`, nil)
	editorWait(t, m, func() bool {
		data, _ := os.ReadFile(headers.path)
		return strings.Contains(string(data), "Bearer live")
	})
	// The input fixture uses /usr/bin/true as its formatter. Keep this test
	// about native buffer retention; the PTY audit uses the real JSON formatter.
	editorLua(t, m, `vim.b.veloql_formatted_tick=vim.api.nvim_buf_get_changedtick(0)`, nil)
	click(m, target(t, m, actRequestInputVariables, 0))
	click(m, target(t, m, actRequestInputHeaders, 0))
	var text string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false),'\n')`, &text, m.neovimEditor.windows["headers"])
	if !strings.Contains(text, "Bearer live") {
		t.Fatal("Headers buffer lost on view switch")
	}
	click(m, target(t, m, actRequestInputVariables, 0))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer live" {
			t.Error("Send did not read hidden Headers buffer")
		}
		w.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()
	r.url.SetValue(server.URL)
	cmd := m.sendEditorRequest()
	if cmd == nil {
		t.Fatal(m.status)
	}
	result := cmd().(editorHTTPResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	finishEditorResponse(t, m, result)
	click(m, target(t, m, actRequestInputHeaders, 0))
	editorLua(t, m, `vim.api.nvim_buf_set_lines(vim.api.nvim_win_get_buf(...),0,-1,false,{'{"X":false}'})`, nil, m.neovimEditor.windows["headers"])
	click(m, target(t, m, actRequestVariables, 0))
	if m.sendEditorRequest() != nil || !strings.Contains(m.status, "Header") || r.responsePending {
		t.Fatal("invalid hidden headers did not block Send", m.status)
	}
}

func TestResponseEmptyState(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	frame, _ := m.layout()
	if !strings.Contains(frame, "No response yet") || !strings.Contains(frame, "Send a request to see the response.") {
		t.Fatal("unsent response has no empty state")
	}
	g := m.requestGeometry()
	cells := uv.NewScreenBuffer(m.width, m.height)
	uv.NewStyledString(frame).Draw(cells, cells.Bounds())
	for y := g.y + 1; y < g.y+g.height; y++ {
		for x := g.x + g.query + 1; x < m.width; x++ {
			cell := cells.CellAt(x, y)
			if cell == nil || cell.Style.Bg == nil {
				t.Fatalf("unpainted response empty-state cell %d,%d", x, y)
			}
		}
	}
	m.request().responseAvailable = true
	frame, _ = m.layout()
	if strings.Contains(frame, "No response yet") || strings.Contains(frame, "Send a request to see the response.") {
		t.Fatal("empty state covers an available response")
	}
}

func TestInputTabHighlightStaysInsidePane(t *testing.T) {
	t.Parallel()
	for _, composerState := range []string{"disabled", "expanded", "collapsed"} {
		for _, input := range []int{0, 1} {
			for _, collapsed := range []bool{false, true} {
				t.Run(composerState+fmt.Sprint(input, collapsed), func(t *testing.T) {
					m := fixture()
					m.composerEnabled = composerState != "disabled"
					m.composer().collapsed = composerState == "collapsed"
					m.request().inputView = input
					m.request().variablesCollapsed = collapsed
					g := m.requestGeometry()
					content, _ := m.layout()
					cells := uv.NewScreenBuffer(m.width, m.height)
					uv.NewStyledString(content).Draw(cells, cells.Bounds())
					y := g.y + g.split - 1
					if collapsed {
						y++
					}
					border := cells.CellAt(g.x-1, y)
					glyph := "▏"
					if composerState == "collapsed" {
						glyph = "▕"
					}
					if border.Content != glyph {
						t.Fatalf("divider glyph changed: %q want %q", border.Content, glyph)
					}
					want := lipgloss.Color(colors.background)
					if border.Style.Bg == nil || border.Style.Bg != want {
						t.Fatalf("tab highlight leaks into left divider: %v want %v", border.Style.Bg, want)
					}
					tab := cells.CellAt(g.x, y)
					tabColor := colors.background
					if input == 0 {
						tabColor = colors.selection
					}
					if tab.Style.Bg != lipgloss.Color(tabColor) {
						t.Fatalf("tab highlight lost: %v", tab.Style.Bg)
					}
				})
			}
		}
	}
}
