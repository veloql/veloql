package tui

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/veloql/veloql/internal/composer"
)

// composerList is the Composer's schema browser: the visible
// rows of the expanded schema as a flat list, of which only the rows inside
// the Bubbles viewport are styled. Each row is one line. It replaced a local
// copy of the Bubbles tree, and draws and navigates as that did.
type composerList struct {
	rows      []*composerNode
	width     int // the render width: every full row fits
	selected  int
	scrollOff int
	viewport  viewport.Model
	styles    composerListStyles
	dirty     bool // the visible rows need styling before the next View
}

// composerNode is one row: a schema row, its guides and its label.
type composerNode struct {
	row        *composer.Row
	label      string // composerLabel's text, already carrying its icon style
	ancestors  string // styled guides of the ancestors' levels
	enumerator string // this row's own guide, unstyled
	offset     int
}

func (n *composerNode) LineOffset() int { return n.offset }
func (n *composerNode) YOffset() int    { return n.offset }

type composerListStyles struct {
	node, root, selected, enumerator, indenter lipgloss.Style
}

// composerListKeys are the browser's movement keys. Enter, Space, the arrows
// sideways, h and l belong to the Composer before they reach the list.
var composerListKeys = struct {
	down, up, pageDown, pageUp, halfDown, halfUp, top, bottom key.Binding
}{
	down:     key.NewBinding(key.WithKeys("down", "j", "ctrl+n")),
	up:       key.NewBinding(key.WithKeys("up", "k", "ctrl+p")),
	pageDown: key.NewBinding(key.WithKeys("pgdown", "f")),
	pageUp:   key.NewBinding(key.WithKeys("pgup", "b")),
	halfDown: key.NewBinding(key.WithKeys("d", "ctrl+d")),
	halfUp:   key.NewBinding(key.WithKeys("u", "ctrl+u")),
	top:      key.NewBinding(key.WithKeys("g", "home")),
	bottom:   key.NewBinding(key.WithKeys("G", "shift+g", "end")),
}

func newComposerList(rows []*composerNode, width, height int, styles composerListStyles) *composerList {
	l := &composerList{rows: rows, width: width, scrollOff: 2, viewport: viewport.New(), styles: styles}
	l.viewport.KeyMap = viewport.KeyMap{}
	for i, row := range rows {
		row.offset = i
	}
	l.viewport.SetWidth(width)
	l.viewport.SetHeight(height)
	l.move(0)
	return l
}

func (l *composerList) AllNodes() []*composerNode { return l.rows }
func (l *composerList) YOffset() int              { return l.selected }
func (l *composerList) ViewportYOffset() int      { return l.viewport.YOffset() }

func (l *composerList) NodeAtCurrentOffset() *composerNode {
	if l.selected < 0 || l.selected >= len(l.rows) {
		return nil
	}
	return l.rows[l.selected]
}

// SetYOffset selects the row at offset and scrolls to it.
func (l *composerList) SetYOffset(offset int) { l.move(offset - l.selected) }
func (l *composerList) Down()                 { l.move(1) }

// SetViewportYOffset scrolls without changing the selection. The visible rows
// are styled when a frame needs them, so a burst of wheel steps styles once.
func (l *composerList) SetViewportYOffset(offset int) {
	l.viewport.SetYOffset(offset)
	l.dirty = true
}

func (l *composerList) SetHeight(height int) {
	if height == l.viewport.Height() {
		return
	}
	l.viewport.SetHeight(height)
	l.render()
}

func (l *composerList) View() string {
	if l.dirty {
		l.render()
	}
	return l.viewport.View()
}

// Update moves the selection for a movement key.
func (l *composerList) Update(msg tea.KeyPressMsg) {
	height := l.viewport.Height()
	switch k := composerListKeys; {
	case key.Matches(msg, k.down):
		l.move(1)
	case key.Matches(msg, k.up):
		l.move(-1)
	case key.Matches(msg, k.pageDown):
		l.move(height)
	case key.Matches(msg, k.pageUp):
		l.move(-height)
	case key.Matches(msg, k.halfDown):
		l.move(height / 2)
	case key.Matches(msg, k.halfUp):
		l.move(-height / 2)
	case key.Matches(msg, k.top):
		l.move(-l.selected)
	case key.Matches(msg, k.bottom):
		l.move(len(l.rows))
	}
}

func (l *composerList) move(movement int) {
	count := len(l.rows)
	if count == 0 {
		return
	}
	l.selected = max(min(count-1, l.selected+movement), 0)
	l.viewport.SetContent(strings.Repeat("\n", count-1))
	l.reveal(movement)
	l.render()
}

// reveal keeps scrollOff rows above and below the selection in view. The
// first draw leaves the top row showing.
func (l *composerList) reveal(movement int) {
	if l.selected == 0 && movement == 0 {
		return
	}
	height := l.viewport.VisibleLineCount()
	scrollOff := min(l.scrollOff, height/2)
	minTop := max(l.selected-scrollOff, 0)
	minBottom := min(l.viewport.TotalLineCount()-1, l.selected+scrollOff)
	if l.viewport.YOffset() > minTop {
		l.viewport.SetYOffset(minTop)
	} else if l.viewport.YOffset()+height < minBottom+1 {
		l.viewport.SetYOffset(minBottom - height + 1)
	}
}

// render styles the visible rows. Offscreen lines stay empty so the
// viewport keeps the full line count.
func (l *composerList) render() {
	l.dirty = false
	count := len(l.rows)
	if count == 0 {
		return
	}
	height := max(1, l.viewport.Height())
	top := min(l.viewport.YOffset(), max(0, count-height))
	l.viewport.SetYOffset(top)
	end := min(count, top+height)
	var content strings.Builder
	content.WriteString(strings.Repeat("\n", top))
	frame := lipgloss.NewStyle().Width(l.width).MaxWidth(l.width)
	for i := top; i < end; i++ {
		if i > top {
			content.WriteByte('\n')
		}
		row := l.rows[i]
		var line string
		if i == 0 {
			style := l.styles.root
			if l.selected == 0 {
				style = style.Inherit(l.styles.selected)
			}
			name := style.Render(row.label)
			line = style.Render(name)
			if pad := l.width - ansi.StringWidth(line); pad > 0 {
				line = name + style.Render(strings.Repeat(" ", pad))
			}
			line = style.Render(line)
		} else {
			style := l.styles.node
			if i == l.selected {
				style = l.styles.selected
			}
			prefix := lipgloss.NewStyle().Background(l.styles.enumerator.GetBackground()).Render("") + l.styles.enumerator.Render(row.enumerator)
			line = lipgloss.JoinHorizontal(lipgloss.Top, row.ancestors, prefix, style.Render(style.Render(row.label)))
			if pad := l.width - ansi.StringWidth(line); pad > 0 {
				line += style.Render(strings.Repeat(" ", pad))
			}
		}
		content.WriteString(frame.Render(line))
	}
	content.WriteString(strings.Repeat("\n", count-end))
	l.viewport.SetContent(content.String())
}
