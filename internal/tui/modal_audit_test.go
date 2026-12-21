package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func assertModalFrame(t *testing.T, frame string, width, height, x, y, w, h int) {
	t.Helper()
	cells := uv.NewScreenBuffer(width, height)
	uv.NewStyledString(frame).Draw(cells, cells.Bounds())
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			expected := ""
			switch {
			case row == 0 && col == 0:
				expected = "╭"
			case row == 0 && col == w-1:
				expected = "╮"
			case row == h-1 && col == 0:
				expected = "╰"
			case row == h-1 && col == w-1:
				expected = "╯"
			case row == 0 || row == h-1:
				expected = "─"
			case col == 0 || col == w-1:
				expected = "│"
			}
			cell := cells.CellAt(x+col, y+row)
			if cell != nil && cell.Width == 0 && col > 0 {
				if leading := cells.CellAt(x+col-1, y+row); leading != nil && leading.Width > 1 {
					cell = leading
				}
			}
			if cell == nil || cell.Style.Bg == nil {
				t.Fatalf("modal cell has no background at %d,%d", x+col, y+row)
			}
			if expected == "" {
				continue
			}
			if cell == nil || cell.Content != expected {
				t.Fatalf("modal border overwritten at %d,%d: want %q got %+v", x+col, y+row, expected, cell)
			}
			r, g, b, a := cell.Style.Bg.RGBA()
			wr, wg, wb, wa := lipgloss.Color(colors.panelBackground).RGBA()
			if r != wr || g != wg || b != wb || a != wa {
				t.Fatalf("modal border background differs at %d,%d", x+col, y+row)
			}
		}
	}
}
func TestEnvironmentModalKeepsEditorInsideFrame(t *testing.T) {
	for _, preview := range []bool{false, true} {
		t.Run(fmt.Sprintf("preview=%v", preview), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			if preview {
				m.request().url.SetValue("https://example.test/graphql")
				editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{}'})`, nil, m.neovimEditor.windows["variables"])
				m.openRequestPreview()
			} else {
				m.openEnvironmentEditor()
			}
			if m.environmentEditorOpen() == nil {
				t.Fatal(m.status)
			}
			for _, size := range [][2]int{{140, 42}, {72, 14}, {100, 20}, {140, 42}} {
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				check := func() {
					frame, hits := m.layout()
					x, y, w, h := m.environmentEditorGeometry()
					assertModalFrame(t, frame, m.width, m.height, x, y, w, h)
					assertModalHits(t, hits, x, y, w, h)
					assertModalBackdrop(t, m.environmentEditorOpen().backdrop.Render(), frame, m.width, m.height, x, y, w, h)
				}
				check() // The previous native grid must clip correctly before resize redraw.
				editorWait(t, m, func() bool {
					pane, _ := m.editorPane("environments")
					for _, g := range m.neovimEditor.frame.grids {
						if g.win == m.neovimEditor.windows["environments"] && g.width == pane.width && g.height == pane.height-1 {
							return true
						}
					}
					return false
				})
				check()
			}
		})
	}
}
func assertModalHits(t *testing.T, hits []hit, x, y, w, h int) {
	t.Helper()
	for _, target := range hits {
		if target.x < x+1 || target.y < y+1 || target.x+target.width > x+w-1 || target.y+max(1, target.height) > y+h-1 {
			t.Fatalf("modal hit target crosses border: %+v", target)
		}
	}
}
func assertModalBackdrop(t *testing.T, before, after string, width, height, x, y, w, h int) {
	t.Helper()
	a, b := uv.NewScreenBuffer(width, height), uv.NewScreenBuffer(width, height)
	uv.NewStyledString(before).Draw(a, a.Bounds())
	uv.NewStyledString(after).Draw(b, b.Bounds())
	for row := 0; row < height; row++ {
		for col := 0; col < width; col++ {
			if col >= x && col < x+w && row >= y && row < y+h {
				continue
			}
			ac, bc := a.CellAt(col, row), b.CellAt(col, row)
			if ac == nil || bc == nil {
				if ac != bc {
					t.Fatalf("modal altered backdrop at %d,%d", col, row)
				}
				continue
			}
			if ac.Content != bc.Content || !ac.Style.Equal(&bc.Style) {
				t.Fatalf("modal altered backdrop at %d,%d", col, row)
			}
		}
	}
}
func TestEnvironmentJSONCSyntaxAcceptsTrailingCommas(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.openEnvironmentEditor()
	var invalid []string
	editorLua(t, m, `local h=require('veloql.highlight');local bad={};for row,line in ipairs(vim.api.nvim_buf_get_lines(0,0,-1,false)) do for col=1,#line do local group=h.at(0,row,col);if group=='Error' then table.insert(bad,string.format('%d:%d %s',row,col,group)) end end end;return bad`, &invalid)
	if len(invalid) > 0 {
		t.Fatalf("valid JSONC has error highlighting: %v", invalid)
	}
	m.closeEnvironmentEditor()
	m.focusEditorPane("variables")
	var group string
	editorLua(t, m, `local line='{"limit":25,}';vim.api.nvim_buf_set_lines(0,0,-1,false,{line});return (require('veloql.highlight').at(0,1,line:find(',')))`, &group)
	if !strings.Contains(strings.ToLower(group), "error") {
		t.Fatal("JSONC override disabled strict JSON error highlighting", group)
	}
}
func TestHostModalFrameAudit(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{72, 14}, {100, 20}, {140, 42}} {
		for _, kind := range []string{"name", "name-error", "new-workspace", "new-tab", "rename-tab", "help", "help-controls", "bindings", "bindings-record", "bindings-test", "find", "replace", "goto", "rename", "context", "environments"} {
			t.Run(fmt.Sprintf("%s/%dx%d", kind, size[0], size[1]), func(t *testing.T) {
				m := fixture()
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				base, _ := m.layout()
				// Dialogs paint over the scene they open on, here the base frame.
				over := func(paint func(*scene)) (string, []hit) {
					s := m.newScene(false)
					s.draw(0, 0, base)
					paint(&s)
					return s.compose(), s.hits
				}
				w, h := 54, 11
				var frame string
				var hits []hit
				switch kind {
				case "name", "name-error", "new-workspace", "new-tab", "rename-tab":
					action := "rename"
					if kind == "new-workspace" || kind == "new-tab" {
						action = kind
					}
					if kind == "rename-tab" {
						m.focus = tabs
					}
					m.startName(uiActionNamed(action))
					if kind == "name-error" {
						m.namePrompt().err = strings.Repeat("Long validation message ", 8)
					}
					frame, hits = over(m.nameDialog)
				case "help", "help-controls":
					if kind == "help-controls" {
						m.contentFocus = actRequestUrl
					}
					w = min(66, m.width-4)
					frame, hits = over(m.helpDialog)
				case "bindings", "bindings-record", "bindings-test", "find", "replace", "goto", "rename":
					m.neovimEditor = &neovimEditor{}
					m.openEditorBindings()
					base = m.bindingsDialog().backdrop.Render()
					if kind == "bindings-record" {
						m.bindingsDialog().capture = "save"
						m.bindingsDialog().chord = true
						m.bindingsDialog().strokes = []string{"ctrl+k"}
					}
					if kind == "bindings-test" {
						m.bindingsDialog().testing = true
						m.bindingsDialog().report = strings.Repeat("Unbound test key ", 8)
					}
					if !strings.HasPrefix(kind, "bindings") {
						m.bindingsDialog().prompt = kind
						m.bindingsDialog().error = strings.Repeat("Long input error ", 8)
					}
					w, h = min(82, m.width-4), min(24, m.height-4)
					if !strings.HasPrefix(kind, "bindings") && w >= 42 && h >= 10 {
						if kind == "replace" {
							h = min(h, 13)
						} else {
							h = min(h, 9)
						}
					}
					frame, hits = over(m.editorBindingsView)
				case "context":
					m.pushOverlay(&contextMenu{m: m, kind: workspaces, index: 0, x: 2, y: 3})
					frame, hits = over(m.contextPopup)
					w, h = 26, 7
					x, y := min(max(1, m.contextMenuOpen().x), m.width-w-1), min(max(1, m.contextMenuOpen().y), m.height-h-1)
					assertModalFrame(t, frame, m.width, m.height, x, y, w, h)
					assertModalHits(t, hits, x, y, w, h)
					assertModalBackdrop(t, base, frame, m.width, m.height, x, y, w, h)
					return
				case "environments":
					m.pushOverlay(&environmentPicker{m: m, workspace: 0, names: []string{"", strings.Repeat("long-name-", 12)}, error: strings.Repeat("Long parse error ", 8)})
					frame, hits = over(m.environmentPickerView)
					w, h = min(42, m.width-4), min(8, m.height-4)
					x, y, _, _ := m.environmentPickerGeometry(2) // under the request bar's chip
					assertModalFrame(t, frame, m.width, m.height, x, y, w, h)
					assertModalHits(t, hits, x, y, w, h)
					assertModalBackdrop(t, base, frame, m.width, m.height, x, y, w, h)
					return
				}
				x, y := (m.width-w)/2, (m.height-h)/2
				assertModalFrame(t, frame, m.width, m.height, x, y, w, h)
				assertModalHits(t, hits, x, y, w, h)
				assertModalBackdrop(t, base, frame, m.width, m.height, x, y, w, h)
			})
		}
	}
}

func TestModalInputKeepsWideCharacters(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.startName(actRename)
	label := "環境 🧪"
	m.namePrompt().input.SetValue(label)
	frame, _ := m.layout()
	if !strings.Contains(ansi.Strip(frame), label) {
		t.Fatal("modal styling erased wide input characters")
	}
}

func TestNativeModalKeepsWideCharacters(t *testing.T) {
	m := editorUsabilityFixture(t)
	m.openEnvironmentEditor()
	label := "環境 🧪"
	editorLua(t, m, `vim.api.nvim_buf_set_lines(0,0,-1,false,{'{"local":{"label":"環境 🧪"}}'})`, nil)
	editorWait(t, m, func() bool {
		for _, grid := range m.neovimEditor.frame.grids {
			if grid.win == m.neovimEditor.windows["environments"] && strings.Contains(ansi.Strip(grid.render()), label) {
				return true
			}
		}
		return false
	})
	frame, _ := m.layout()
	if !strings.Contains(ansi.Strip(frame), label) {
		t.Fatal("native modal styling erased wide characters")
	}
	x, y, w, h := m.environmentEditorGeometry()
	assertModalFrame(t, frame, m.width, m.height, x, y, w, h)
}
