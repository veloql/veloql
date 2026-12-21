package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	uvscreen "github.com/charmbracelet/ultraviolet/screen"
	"github.com/charmbracelet/x/ansi"
)

// Surface tokens follow the quiet sidebar and compact tab strip in the Herdr
// reference. Lip Gloss owns styling, cell composition, borders, and layering.
const (
	tabGap          = 1
	tabHeight       = 1
	tabTop          = 0
	tabBarHeight    = tabTop + tabHeight
	workspaceHeight = 1
	// U+1FB7D combines the existing left and upper one-eighth border strokes.
	dividerJunction      = "\U0001FB7D"
	lowerDividerJunction = "\U0001FB7C"
)

func surface(fg, bg string) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(paletteColor(fg)).Background(paletteColor(bg))
}

func padded(text string, width int) string {
	text = ansi.Truncate(text, max(0, width), "…")
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

// scene paints one frame straight onto the host's retained canvas, in call
// order: a later paint covers an earlier one, as a later layer did.
type scene struct {
	width, height    int
	geometryOnly     bool
	preserveComposer bool
	contentBounds    *uv.Rectangle
	canvas           *lipgloss.Canvas
	hits             []hit
	styles           map[paintStyleKey]uv.Style
	cell             uv.Cell // scratch for direct painting
}

// paintStyleKey is everything about a Lip Gloss style that reaches a cell
// when the style only colors text, and the colors a dialog fills in.
type paintStyleKey struct {
	fg, bg                              color.Color
	bold, italic, faint, blink, reverse bool
	fillFg, fillBg                      color.Color
}

// cellStyle is the cell style that style.Render gives one line of text,
// with a dialog's missing colors filled, when style only colors text.
// Underline and strikethrough style spaces apart from the text, and layout
// properties change the text, so those report false and take Render.
func (s *scene) cellStyle(style lipgloss.Style) (uv.Style, bool) {
	if style.GetWidth() != 0 || style.GetHeight() != 0 || style.GetMaxWidth() != 0 || style.GetMaxHeight() != 0 ||
		style.GetUnderline() || style.GetStrikethrough() || style.GetTransform() != nil {
		return uv.Style{}, false
	}
	if t, r, b, l := style.GetPadding(); t+r+b+l != 0 {
		return uv.Style{}, false
	}
	if t, r, b, l := style.GetMargin(); t+r+b+l != 0 {
		return uv.Style{}, false
	}
	if style.GetBorderStyle() != (lipgloss.Border{}) || style.GetBorderTop() || style.GetBorderRight() || style.GetBorderBottom() || style.GetBorderLeft() {
		return uv.Style{}, false
	}
	if link, _ := style.GetHyperlink(); link != "" {
		return uv.Style{}, false
	}
	key := paintStyleKey{fg: style.GetForeground(), bg: style.GetBackground(), bold: style.GetBold(), italic: style.GetItalic(), faint: style.GetFaint(), blink: style.GetBlink(), reverse: style.GetReverse()}
	if s.contentBounds != nil {
		key.fillFg, key.fillBg = paletteColor(colors.foreground), paletteColor(colors.panelBackground)
		if _, empty := key.bg.(lipgloss.NoColor); key.bg != nil && !empty {
			key.fillBg = key.bg
		}
		if _, empty := key.fg.(lipgloss.NoColor); key.fg != nil && !empty {
			key.fillFg = key.fg
		}
	}
	if st, ok := s.styles[key]; ok {
		return st, true
	}
	one := uv.NewScreenBuffer(1, 1)
	uv.NewStyledString(style.Render("x")).Draw(one, one.Bounds())
	if s.contentBounds != nil {
		// As paint fills a dialog's missing colors and draws the result's text.
		fillMissingCellColors(one, one.Bounds(), key.fillFg, key.fillBg)
		filled := one.Render()
		one = uv.NewScreenBuffer(1, 1)
		uv.NewStyledString(filled).Draw(one, one.Bounds())
	}
	st := one.CellAt(0, 0).Style
	if s.styles == nil {
		s.styles = map[paintStyleKey]uv.Style{}
	}
	s.styles[key] = st
	return st, true
}

// paintCells writes one line of plain text at x, y in style, cell by cell, as
// drawing its rendered form there would. It reports false, having written
// nothing, for text that is not plain printable graphemes.
func (s *scene) paintCells(x, y int, text string, style uv.Style) bool {
	for i := 0; i < len(text); i++ {
		if c := text[i]; c < 0x20 || c == 0x7f {
			return false
		}
	}
	p := ansi.GetParser()
	defer ansi.PutParser(p)
	var state byte
	for rest := text; len(rest) > 0; {
		_, width, n, next := ansi.DecodeSequence(rest, state, p)
		if n == 1 && len(rest) > 1 && rest[1] >= 0xc0 {
			if cluster, cw := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth); len(cluster) > 1 {
				width, n = cw, len(cluster)
			}
		}
		if width <= 0 {
			return false
		}
		rest, state = rest[n:], next
	}
	canvas := s.composeCanvas()
	state = 0
	for rest := text; len(rest) > 0; {
		seq, width, n, next := ansi.DecodeSequence(rest, state, p)
		if n == 1 && len(rest) > 1 && rest[1] >= 0xc0 {
			if cluster, cw := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth); len(cluster) > 1 {
				seq, width, n = cluster, cw, len(cluster)
			}
		}
		s.cell = uv.Cell{Content: seq, Width: width, Style: style}
		canvas.SetCell(x, y, &s.cell)
		x += width
		rest, state = rest[n:], next
	}
	return true
}

// newScene starts a frame on the retained canvas, cleared. A geometry-only
// scene has no canvas.
func (m *Model) newScene(geometryOnly bool) scene {
	s := scene{width: m.width, height: m.height, geometryOnly: geometryOnly}
	if !geometryOnly {
		if m.paintStyles == nil {
			m.paintStyles = map[paintStyleKey]uv.Style{}
		}
		s.styles = m.paintStyles
		if m.canvas == nil || m.canvas.Width() != m.width || m.canvas.Height() != m.height {
			m.canvas = lipgloss.NewCanvas(m.width, m.height)
		} else {
			m.canvas.Clear()
		}
		s.canvas = m.canvas
	}
	return s
}

// draw paints styled content with its top-left cell at x, y, over the cells
// its lines span, as a Lip Gloss layer there did.
func (s *scene) draw(x, y int, content string) {
	if s.geometryOnly {
		return
	}
	uv.NewStyledString(content).Draw(s.composeCanvas(), uv.Rect(x, y, lipgloss.Width(content), lipgloss.Height(content)))
}

// Solid padding is already a grid of terminal cells. Fill it through Charm
// rather than rendering a full screen of styled spaces and parsing it back.
func (s *scene) fill(area uv.Rectangle, content, fg, bg string) {
	if s.geometryOnly {
		return
	}
	cell := uv.Cell{Content: content, Width: 1, Style: uv.Style{Bg: paletteColor(bg)}}
	if content != " " {
		cell.Style.Fg = paletteColor(fg)
	}
	uvscreen.FillArea(s.composeCanvas(), &cell, area)
}

func (s *scene) paint(x, y int, text string, style lipgloss.Style, action uiAction, index int) {
	if x < 0 || y < 0 || x >= s.width || y >= s.height {
		return
	}
	if bounds := s.contentBounds; bounds != nil {
		if y < bounds.Min.Y || y >= bounds.Max.Y || x >= bounds.Max.X {
			return
		}
		if x < bounds.Min.X {
			text = ansi.Cut(text, bounds.Min.X-x, ansi.StringWidth(text))
			x = bounds.Min.X
		}
		text = ansi.Truncate(text, max(0, bounds.Max.X-x), "…")
	}
	text = ansi.Truncate(text, s.width-x, "")
	direct := false
	if !s.geometryOnly && !strings.Contains(text, "\n") {
		if st, ok := s.cellStyle(style); ok {
			direct = s.paintCells(x, y, text, st)
		}
	}
	if !s.geometryOnly && !direct {
		s.paintRendered(x, y, text, style)
	}
	if action != actNone {
		width := 0
		if strings.Contains(text, "\n") {
			width = lipgloss.Width(text)
		} else {
			width = ansi.StringWidth(text)
		}
		s.hits = append(s.hits, hit{x, y, width, action, index, 1})
	}
}

// paintRendered draws style.Render(text) at x, y: the path for styles and
// text that paintCells does not take.
func (s *scene) paintRendered(x, y int, text string, style lipgloss.Style) {
	rendered := style.Render(text)
	if s.contentBounds != nil {
		// Component ANSI resets can leave their own padding/cursor cells unstyled.
		// Preserve explicit component colors and fill only missing modal colors.
		cells := uv.NewScreenBuffer(lipgloss.Width(rendered), 1)
		uv.NewStyledString(rendered).Draw(cells, cells.Bounds())
		bg, fg := style.GetBackground(), style.GetForeground()
		if _, empty := bg.(lipgloss.NoColor); bg == nil || empty {
			bg = paletteColor(colors.panelBackground)
		}
		if _, empty := fg.(lipgloss.NoColor); fg == nil || empty {
			fg = paletteColor(colors.foreground)
		}
		fillMissingCellColors(cells, cells.Bounds(), fg, bg)
		rendered = cells.Render()
	}
	s.draw(x, y, rendered)
}

// Tab controls share the padded strip's full pointer target.
func (s *scene) tabControl(x int, text string, style lipgloss.Style, action uiAction) {
	width := lipgloss.Width(text)
	for y := 0; y < tabHeight; y++ {
		label := strings.Repeat(" ", width)
		if y == tabHeight/2 {
			label = text
		}
		s.paint(x, tabTop+y, label, style, actNone, 0)
	}
	s.hits = append(s.hits, hit{x, tabTop, width, action, 0, tabHeight})
}

// compose is the frame as styled text, for a host without a terminal screen.
func (s *scene) compose() string {
	if s.geometryOnly {
		return ""
	}
	return s.composeCanvas().Render()
}

func (s *scene) composeCanvas() *lipgloss.Canvas {
	if s.canvas == nil {
		s.canvas = lipgloss.NewCanvas(s.width, s.height)
	}
	return s.canvas
}

// Match the divider background to its right-hand neighbor and join horizontal
// strokes inside the divider cell instead of leaving that cell as a gutter.
func (s *scene) finishDividers(side, top, bottom int) {
	if s.geometryOnly {
		return
	}
	// Keep the composed Charm cell canvas. Rendering it to ANSI and then
	// parsing it back twice per frame delays input during a scroll burst.
	cells := s.composeCanvas()
	for y := max(0, top); y < min(s.height, bottom); y++ {
		cell, neighbor := cells.CellAt(side-1, y), cells.CellAt(side, y)
		if isPaneNumberChip(neighbor) {
			// The focused pane's number is a chip in its first cell; the
			// divider takes the pane's background beyond it.
			neighbor = cells.CellAt(side+1, y)
		}
		if cell != nil && neighbor != nil {
			updated := *cell
			updated.Style.Bg = neighbor.Style.Bg
			if cell.Content == "▏" && neighbor.Content == "▔" {
				updated.Content = dividerJunction
			}
			if cell.Content == "▏" && neighbor.Content == "▁" {
				updated.Content = lowerDividerJunction
			}
			cells.SetCell(side-1, y, &updated)
		}
	}
	// Footer/status layers are composed directly onto these cells later.
}

// paneTint is the focused pane's tint for pane, or its base background.
func (m *Model) paneTint(pane paneID, base string) string {
	if m.currentPane() == pane {
		return colors.focusedRegionBackground
	}
	return base
}

// tintRect is the surface pane 2–6 paints, for its tint: Query ends at the
// stroke above Inputs' tabs, and Inputs starts at its tab row.
func (m *Model) tintRect(pane paneID) uv.Rectangle {
	g := m.requestGeometry()
	queryRows := g.split - 1
	if m.request().variablesCollapsed {
		queryRows = g.split
	}
	switch pane {
	case paneQuery:
		if m.request().queryCollapsed {
			return m.paneRect(pane)
		}
		return uv.Rect(g.x, g.y, g.query, queryRows)
	case paneInputs:
		return uv.Rect(g.x, g.y+queryRows, g.query, g.height-queryRows)
	case paneRequest:
		// Its bar; the tab row tints as it paints (region cache).
		return uv.Rect(m.sidebarWidth(), tabBarHeight, m.width-m.sidebarWidth(), max(0, g.y-tabBarHeight))
	case paneComposer, paneResponse:
		return m.paneRect(pane)
	}
	return uv.Rectangle{} // the sidebar tints as it paints (region cache)
}

// tintFocusedPane gives the focused pane among 2–6 the faint tint over its
// whole surface, as the sidebar and tab strip get it: every cell on the base
// background, editor text, gaps and padding included, takes the focused
// region background. Fields, selections and buttons keep their own colors.
// It runs before the dividers take their right-hand neighbor's background,
// so a divider joins the tinted pane to its right.
func (m *Model) tintFocusedPane(s *scene) {
	rect := m.tintRect(m.currentPane())
	if s.geometryOnly || rect.Empty() {
		return
	}
	cells := s.composeCanvas()
	base, tint := paletteColor(colors.background), paletteColor(colors.focusedRegionBackground)
	br, bg, bb, _ := base.RGBA()
	for y := max(0, rect.Min.Y); y < min(s.height, rect.Max.Y); y++ {
		for x := max(0, rect.Min.X); x < min(s.width, rect.Max.X); x++ {
			cell := cells.CellAt(x, y)
			if cell == nil || cell.Width == 0 || cell.Style.Bg == nil {
				continue
			}
			if r, g, b, _ := cell.Style.Bg.RGBA(); r != br || g != bg || b != bb {
				continue
			}
			updated := *cell
			updated.Style.Bg = tint
			cells.SetCell(x, y, &updated)
		}
	}
}

// isPaneNumberChip reports whether c is the focused pane's number chip.
func isPaneNumberChip(c *uv.Cell) bool {
	if c == nil || len(c.Content) != 1 || c.Content[0] < '1' || c.Content[0] > byte('0'+lastPane) || c.Style.Bg == nil {
		return false
	}
	r1, g1, b1, _ := c.Style.Bg.RGBA()
	r2, g2, b2, _ := paletteColor(colors.blue).RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 || c.Style.Attrs&uv.AttrReverse != 0
}

// Lower input tabs belong entirely to Query. The divider's background matching
// must not extend their selected background into Composer or the sidebar.
func (m *Model) finishRequestDividers(s *scene) {
	s.finishDividers(m.sidebarWidth(), 0, s.height)
	if m.composerEnabled {
		g := m.requestGeometry()
		s.finishDividers(g.x, g.y, g.y+g.height)
	}
	// The Query | Response divider joins Response, so a tinted Response has
	// no untinted gutter.
	if g := m.requestGeometry(); g.height >= 3 {
		s.finishDividers(g.responseX(), g.y, g.y+g.height)
	}
	if s.geometryOnly {
		return
	}
	g := m.requestGeometry()
	if m.request().queryCollapsed || g.height < 3 {
		return
	}
	y := g.y + g.split - 1
	if m.request().variablesCollapsed {
		y++
	}
	if cell := s.canvas.CellAt(g.x-1, y); cell != nil {
		neutral := *cell
		neutral.Style.Bg = paletteColor(m.paneTint(paneInputs, colors.background))
		s.canvas.SetCell(g.x-1, y, &neutral)
	}
}

func (m *Model) layout() (string, []hit) { return m.layoutFor(false) }

// layoutFor paints the frame and returns it as styled text with its targets.
func (m *Model) layoutFor(geometryOnly bool) (string, []hit) {
	s := m.paintFrame(geometryOnly)
	return s.compose(), s.hits
}

// frameCells paints the frame onto the retained canvas and returns it.
func (m *Model) frameCells() *lipgloss.Canvas {
	s := m.paintFrame(false)
	m.verifyPatchedArea(s.canvas)
	return s.canvas
}

// backdropCells is a copy of the frame for a dialog that keeps the screen it
// opened over.
func (m *Model) backdropCells() *uv.ScreenBuffer {
	canvas := m.frameCells()
	cells := uv.NewScreenBuffer(canvas.Width(), canvas.Height())
	cells.Method = ansi.GraphemeWidth
	canvas.Draw(cells, cells.Bounds())
	return &cells
}

func (m *Model) paintTabStrip(s *scene) {
	side := m.sidebarWidth()
	tabRegionBackground, inactiveTabBackground := colors.sectionBackground, colors.tabBackground
	if m.currentPane() == paneRequest {
		// The focused pane's tint (Panes); inactive tabs lift with it.
		tabRegionBackground = colors.focusedRegionBackground
		inactiveTabBackground = colors.focusedTabBackground
	}
	if !s.geometryOnly {
		s.fill(uv.Rect(side, 0, m.width-side, tabBarHeight), " ", colors.foreground, tabRegionBackground)
	}
	muted := surface(colors.secondary, tabRegionBackground)
	// Tabs are application-specific navigation; Charm supplies their styles and
	// layout. Keep the + directly after the tabs, reserving its slot on overflow.
	// The strip's first cell holds pane 2's number; the tabs start after it.
	m.paintPaneNumber(s, side, tabTop+tabHeight/2, paneRequest, tabRegionBackground, actNone)
	x := side + 1
	if m.tabOffset > 0 {
		s.tabControl(x, " ‹ ", muted, actScrollLeft)
	}
	x += 3
	start := x
	end := start + m.stripWidth()
	tabCell := 0
	for i := m.tabOffset; i < len(m.current().Tabs); i++ {
		fullWidth := m.tabWidth(i)
		left := start + tabCell
		tabCell += fullWidth
		if left >= start+m.stripWidth() {
			break
		}
		width := fullWidth - tabGap
		style := surface(colors.secondary, inactiveTabBackground)
		if i == m.current().Active {
			style = surface(colors.onAccent, colors.blue).Bold(m.focus == tabs)
			if m.monochrome {
				style = style.Reverse(true)
			}
		}
		clippedLeft, clippedRight := max(start, left), min(start+m.stripWidth(), left+width)
		icon := "   "
		if clippedRight > clippedLeft {
			h := hit{clippedLeft, tabTop, clippedRight - clippedLeft, actTab, i, tabHeight}
			s.hits = append(s.hits, h)
			if m.hovered(h) {
				icon = " ⋯ "
			}
			menuLeft := max(start, left+width-3)
			if menuLeft < clippedRight {
				s.hits = append(s.hits, hit{menuLeft, tabTop, clippedRight - menuLeft, actTabMenu, i, tabHeight})
			}
		}
		label := padded(" "+cleanName(m.current().Tabs[i].Name), width-3) + icon
		if !s.geometryOnly {
			// The first tab starts whole; the strip clips only its right edge.
			for row := 0; row < tabHeight; row++ {
				text := strings.Repeat(" ", width)
				if row == tabHeight/2 {
					text = label
				}
				paintStripCell(s, left, tabTop+row, end, text, style)
				paintStripCell(s, left+width, tabTop+row, end, " ", muted)
			}
		}
	}
	if !s.geometryOnly {
		// The cells after the last tab keep the section background.
		for row := 0; row < tabHeight; row++ {
			x := start + min(tabCell, m.stripWidth())
			paintStripCell(s, x, tabTop+row, end, strings.Repeat(" ", max(0, end-x)), muted)
		}
	}
	x = start + min(tabCell, m.stripWidth())
	if m.maxTabOffset() > 0 {
		x = start + m.stripWidth()
		if m.tabOffset < m.maxTabOffset() {
			s.tabControl(x, " › ", muted, actScrollRight)
		}
		x += 3
	}
	s.tabControl(x, " + ", muted, actNewTab)

}

// paintStripCell paints text at x, y in style, cut where the tab strip ends.
func paintStripCell(s *scene, x, y, end int, text string, style lipgloss.Style) {
	if x >= end || text == "" {
		return
	}
	s.paint(x, y, ansi.Truncate(text, end-x, ""), style, actNone, 0)
}

// hitCache keeps the last geometry-only hit list. It is read and written only
// while handling a stateless pointer motion, when nothing can have changed
// since the list was built; every other message advances hitGeneration. The
// fingerprint additionally guards the fields most layouts depend on.
type hitCache struct {
	hits        []hit
	generation  uint64
	fingerprint hitFingerprint
	valid       bool
}
type hitFingerprint struct {
	width, height, sidebar, workspace, tab, tabOffset, workspaceOffset int
	focus                                                              region
	contentFocus                                                       uiAction
	overlay                                                            overlay
	dropdown, methodDropdown                                           bool
}

func (m *Model) hitFingerprint() hitFingerprint {
	r := m.request()
	return hitFingerprint{m.width, m.height, m.sidebarWidth(), m.State.Active, m.current().Active, m.tabOffset, m.workspaceOffset, m.focus, m.contentFocus,
		m.topOverlay(), r.dropdown, r.methodDropdown}
}

// retainedHits returns the hit list for pointer handling. Outside a stateless
// motion it recomputes, because the message itself may be changing layout.
func (m *Model) retainedHits() []hit {
	if !m.pointerStateless {
		_, hits := m.layoutFor(true)
		return hits
	}
	fingerprint := m.hitFingerprint()
	if c := &m.hitCache; c.valid && c.generation == m.hitGeneration && c.fingerprint == fingerprint {
		return c.hits
	}
	_, hits := m.layoutFor(true)
	m.hitCache = hitCache{hits, m.hitGeneration, fingerprint, true}
	return hits
}

func (m *Model) paintFrame(geometryOnly bool) scene {
	s := m.newScene(geometryOnly)
	// An overlay with a backdrop of its own does not need the layout below.
	switch top := m.topOverlay().(type) {
	case *environmentEditorDialog:
		top.Paint(&s, uv.Rect(0, 0, m.width, m.height))
		return s
	case *editorBindingsDialog:
		if top.backdropWidth == m.width && top.backdropHeight == m.height {
			top.Paint(&s, uv.Rect(0, 0, m.width, m.height))
			return s
		}
	}
	if m.width < 72 || m.height < 14 {
		s.draw(0, 0, ansi.Truncate(fmt.Sprintf("VeloQL · resize to 72×14 (now %d×%d) · Ctrl+C exits", m.width, m.height), max(0, m.width), ""))
		return s
	}
	muted := surface(colors.secondary, colors.background)
	side := m.sidebarWidth()
	sidebarRegionBackground, tabRegionBackground := m.paneTint(paneWorkspaces, colors.sidebarBackground), m.paneTint(paneRequest, colors.sectionBackground)
	sidebarMuted := surface(colors.secondary, sidebarRegionBackground)
	muted = sidebarMuted
	if !geometryOnly {
		s.fill(uv.Rect(0, 0, m.width, m.height), " ", colors.foreground, colors.background)
		s.fill(uv.Rect(0, 0, side-1, m.height), " ", colors.foreground, sidebarRegionBackground)
		s.fill(uv.Rect(side, 0, m.width-side, tabBarHeight), " ", colors.foreground, tabRegionBackground)
		s.fill(uv.Rect(side-1, 0, 1, m.height), "▏", colors.divider, colors.background)
	}
	s.hits = append(s.hits, hit{side - 1, 0, 1, actSidebarResize, 0, m.height})
	m.paintSidebar(&s)
	m.tabRegion.region(&s, "tab strip", uv.Rect(side, 0, m.width-side, tabBarHeight), m.tabStripKey(), func() { m.paintTabStrip(&s) })
	muted = surface(colors.secondary, colors.background)
	m.requestView(&s)
	status := "veloql"
	// Center inside the pane, excluding the divider, with a margin on each side.
	if m.sidebarCollapsed() && status == "veloql" {
		s.paint(0, m.height-2, lipgloss.PlaceHorizontal(side-1, lipgloss.Center, "vel"), sidebarMuted, actNone, 0)
		s.paint(0, m.height-1, lipgloss.PlaceHorizontal(side-1, lipgloss.Center, "oql"), sidebarMuted, actNone, 0)
	} else {
		s.paint(0, m.height-1, lipgloss.PlaceHorizontal(side-1, lipgloss.Center, ansi.Truncate(status, side-3, "…")), sidebarMuted, actNone, 0)
	}
	s.paint(side-1, m.height-1, "▏", surface(colors.divider, colors.background), actNone, 0)
	m.tintFocusedPane(&s)
	m.finishRequestDividers(&s)
	available := m.width - side - m.footerResponseWidth() - 2
	shownStatus := ""
	// The response status is the header at the left end; it is not repeated.
	if shown := m.shownStatus(); shown != "Ready" && shown != m.request().responseStatus {
		// A confirmation (note) gives way to the pane's own keys: it is
		// shortened, never below a third of the line. Errors, results and
		// a held editor's status keep their room.
		own, _ := m.footerParts()
		room := available
		if len(own) > 0 && shown == m.noteText && shown == m.status {
			room = max(available-lipgloss.Width(joinFooter(own))-3, available/3)
		}
		if lipgloss.Width(shown) > room {
			shown = ansi.Truncate(shown, max(1, room), "…")
		}
		shownStatus = shown
		available -= lipgloss.Width(shown) + 3
	}
	// Each footer item is its own click target (Input spec, Footer); the
	// status before them and the separators keep opening help.
	items := m.fittingItems(available)
	right := shownStatus
	if len(items) > 0 {
		right = strings.TrimPrefix(shownStatus+" · "+joinFooter(items), " · ")
	}
	right = ansi.Truncate(right, m.width-side-m.footerResponseWidth()-2, "…")
	x := m.width - lipgloss.Width(right)
	s.paint(x, m.height-1, right, muted, actHelp, 0)
	if hint := joinFooter(items); hint != "" && strings.HasSuffix(right, hint) {
		x = m.width - lipgloss.Width(hint)
		for i, item := range items {
			if i > 0 {
				x += lipgloss.Width(" · ")
			}
			label := item.key + " " + item.label
			s.paint(x, m.height-1, label, muted, actFooterItem, i)
			x += lipgloss.Width(label)
		}
	}
	responseStatus := "Not sent"
	if m.neovimEditor != nil {
		responseStatus = m.request().responseHeader(m.footerResponseWidth())
	}
	responseStyle := muted
	s.paint(side, m.height-1, responseStatus, responseStyle, actResponseDetails, 0)
	if m.drag != nil && m.drag.target >= 0 {
		d := m.drag
		// Boundaries next to the source would leave its order unchanged.
		if d.target != d.index && d.target != d.index+1 {
			indicator := surface(colors.blue, colors.background).Bold(true)
			if d.kind == workspaces {
				lineY := 2 + d.target*m.workspaceRowHeight() - m.workspaceOffset
				if d.target == len(m.State.Workspaces) {
					lineY--
				}
				lineY = max(1, lineY)
				if lineY >= 1 && lineY < m.height-3 {
					s.paint(3, lineY, strings.Repeat("─", side-7), indicator, actNone, 0)
				}
			} else {
				for _, h := range s.hits {
					if h.action != actTab {
						continue
					}
					if h.index == d.target {
						for row := 0; row < tabHeight; row++ {
							s.paint(h.x-1, tabTop+row, "│", indicator, actNone, 0)
						}
						break
					}
					if h.index+1 == d.target {
						for row := 0; row < tabHeight; row++ {
							s.paint(h.x+h.width+tabGap-1, tabTop+row, "│", indicator, actNone, 0)
						}
						break
					}
				}
			}
		}
	}

	m.paintTour(&s)
	if m.overlayOpen() {
		m.paintTopOverlay(&s)
	}
	return s
}

// paintSidebar paints the sidebar left of its divider, or copies its cells
// from the last frame while nothing it reads has changed.
func (m *Model) paintSidebar(s *scene) {
	side := m.sidebarWidth()
	sidebarRegionBackground := m.paneTint(paneWorkspaces, colors.sidebarBackground)
	muted := surface(colors.secondary, sidebarRegionBackground)
	geometryOnly := s.geometryOnly
	m.sidebarRegion.region(s, "sidebar", uv.Rect(0, 0, side-1, m.height), m.sidebarKey(), func() {
		s.fill(uv.Rect(0, 0, side-1, m.height), " ", colors.foreground, sidebarRegionBackground)
		if m.sidebarCollapsed() {
			s.paint(0, 0, lipgloss.PlaceHorizontal(side-1, lipgloss.Center, "»"), muted, actSidebarToggle, 0)
		} else {
			s.paint(2, 0, ansi.Truncate("  Workspaces", side-6, "…"), muted.Bold(true), actNone, 0)
			if side-6 >= 3 {
				m.paintPaneNumber(s, 2, 0, paneWorkspaces, sidebarRegionBackground, actNone)
			}
			s.paint(side-4, 0, " « ", muted, actSidebarToggle, 0)
		}

		// Bubbles viewport clips the sidebar, preserving fixed header and creation
		// controls. Selection remains application state so wheel scrolling need not
		// change the active workspace.
		var workspaceRows []string
		listWidth := side - 1
		firstWorkspace := m.workspaceOffset / m.workspaceRowHeight()
		lastWorkspace := min(len(m.State.Workspaces), (m.workspaceOffset+m.listHeight()+m.workspaceRowHeight()-1)/m.workspaceRowHeight())
		if !geometryOnly && !m.sidebarCollapsed() {
			// The list's blank cells carry its foreground, as the viewport that
			// used to clip the list painted them.
			blank := uv.Cell{Content: " ", Width: 1, Style: uv.Style{Fg: paletteColor(colors.foreground), Bg: paletteColor(sidebarRegionBackground)}}
			uvscreen.FillArea(s.composeCanvas(), &blank, uv.Rect(0, 2, listWidth, m.listHeight()))
		}
		for i := firstWorkspace; i < lastWorkspace; i++ {
			w := m.State.Workspaces[i]
			row := surface(colors.foreground, sidebarRegionBackground)
			rowBackground := sidebarRegionBackground
			if i == m.State.Active {
				rowBackground = colors.selection
				row = surface(colors.foreground, colors.selection).Bold(m.focus == workspaces)
				if m.focus == workspaces {
					row = row.Foreground(paletteColor(colors.blue))
				}
				if m.monochrome {
					row = row.Reverse(true)
				}
			}
			menuIcon := "   "
			if !m.sidebarCollapsed() && m.hovered(hit{0, 2 + i*m.workspaceRowHeight() - m.workspaceOffset, listWidth, actWorkspace, i, m.workspaceRowHeight()}) {
				menuIcon = " ⋯ "
			}
			label := padded(cleanName(w.Name), listWidth-7) + menuIcon
			if !geometryOnly {
				if m.sidebarCollapsed() {
					initial := workspaceInitial(w.Name)
					// Center initials within the box's usable interior width.
					boxBackground := sidebarRegionBackground
					if i == m.State.Active {
						boxBackground = colors.selection
					}
					centeredInitial := lipgloss.PlaceHorizontal(listWidth-2, lipgloss.Center, initial)
					box := row.Width(listWidth).Bold(true).Border(lipgloss.NormalBorder()).BorderForeground(paletteColor(colors.secondary)).BorderBackground(paletteColor(boxBackground)).Render(centeredInitial)
					workspaceRows = append(workspaceRows, box)
				} else {
					// The visible line goes straight to cells, clipped to the list;
					// rendering every row and parsing it back cost most of a sidebar patch.
					if y := 2 + i*m.workspaceRowHeight() - m.workspaceOffset; y >= 2 && y < 2+m.listHeight() {
						// Lip Gloss padding takes only the row's background; the
						// left padding keeps the list's foreground.
						// In reverse video it takes the whole row style but bold.
						left, right := surface(colors.foreground, rowBackground), lipgloss.NewStyle().Background(paletteColor(rowBackground))
						if row.GetReverse() {
							left, right = row.UnsetBold(), row.UnsetBold()
						}
						s.paint(0, y, "  ", left, actNone, 0)
						s.paint(2, y, padded(label, listWidth-4), row, actNone, 0)
						s.paint(listWidth-2, y, "  ", right, actNone, 0)
					}
				}
			}
		}
		if !geometryOnly && m.sidebarCollapsed() {
			list := sizedViewport(&m.listView, listWidth, m.listHeight())
			list.Style = surface(colors.foreground, sidebarRegionBackground)
			list.SetContent(strings.Join(workspaceRows, "\n"))
			list.SetYOffset(m.workspaceOffset - firstWorkspace*m.workspaceRowHeight())
			s.draw(0, 2, list.View())
		}
		for i := firstWorkspace; i < lastWorkspace; i++ {
			top := 2 + i*m.workspaceRowHeight() - m.workspaceOffset
			if top >= 2+m.listHeight() {
				break
			}
			y := max(2, top)
			height := min(top+m.workspaceRowHeight(), 2+m.listHeight()) - y
			s.hits = append(s.hits, hit{0, y, listWidth, actWorkspace, i, height})
			nameY := top
			if !m.sidebarCollapsed() && nameY >= 2 && nameY < 2+m.listHeight() {
				s.hits = append(s.hits, hit{side - 6, nameY, 3, actWorkspaceMenu, i, 1})
			}
		}
		newLabel, newX := "+ New", 2
		if m.sidebarCollapsed() {
			newLabel, newX = lipgloss.PlaceHorizontal(side-1, lipgloss.Center, "+"), 0
		}
		s.paint(newX, m.height-3, newLabel, muted, actNewWorkspace, 0)
		scrollX, upLabel, downLabel := side-4, " ↑ ", " ↓ "
		if m.sidebarCollapsed() {
			scrollX = 0
			upLabel = lipgloss.PlaceHorizontal(side-1, lipgloss.Center, "↑")
			downLabel = lipgloss.PlaceHorizontal(side-1, lipgloss.Center, "↓")
		}
		if m.workspaceOffset > 0 {
			s.paint(scrollX, 1, upLabel, muted, actScrollUp, 0)
		}
		if m.workspaceOffset+m.listHeight() < len(m.State.Workspaces)*m.workspaceRowHeight() {
			s.paint(scrollX, m.height-4, downLabel, muted, actScrollDown, 0)
		}
	})
}

// Modal dimensions include their border, as Lip Gloss v2 defines Width/Height.
// Content painting and mouse targets must remain within that interior.
func (s *scene) boundModalContent(x, y, width, height int) {
	bounds := uv.Rect(x+1, y+1, max(0, width-2), max(0, height-2))
	s.contentBounds = &bounds
}

// modal opens a centered dialog over s: over its frame, or over base when the
// dialog keeps the screen it opened over. Background targets go away.
func (m *Model) modal(s *scene, base *uv.ScreenBuffer, width, height int) (int, int) {
	x, y := (m.width-width)/2, (m.height-height)/2
	m.openDialog(s, base, x, y, width, height, colors.dialogBorder)
	return x, y
}

// openDialog draws a dialog box at x, y over s (or over base) and bounds the
// content painted after it to the box's interior.
func (m *Model) openDialog(s *scene, base *uv.ScreenBuffer, x, y, width, height int, border string) {
	s.hits = nil
	s.contentBounds = nil
	// Overlay the dialog while preserving the navigation's selection colors.
	if !s.geometryOnly {
		if base != nil {
			canvas := s.composeCanvas()
			canvas.Clear()
			base.Draw(canvas, canvas.Bounds())
		}
		m.drawDialogBox(s, x, y, width, height, border)
	}
	s.boundModalContent(x, y, width, height)
}

// dialogBoxKey is everything a dialog box's cells depend on.
type dialogBoxKey struct {
	width, height             int
	border, foreground, panel string
}

// drawDialogBox draws the rounded box Lip Gloss renders for a dialog. The
// cells are rendered once per size and colors: rendering and parsing the box
// was half of the palette's paint.
func (m *Model) drawDialogBox(s *scene, x, y, width, height int, border string) {
	key := dialogBoxKey{width, height, border, colors.foreground, colors.panelBackground}
	cells, ok := m.dialogBoxes[key]
	if !ok {
		box := surface(colors.foreground, colors.panelBackground).Border(lipgloss.RoundedBorder()).BorderForeground(paletteColor(border)).BorderBackground(paletteColor(colors.panelBackground)).Width(width).Height(height)
		rendered := box.Render("")
		cells = uv.NewScreenBuffer(lipgloss.Width(rendered), lipgloss.Height(rendered))
		uv.NewStyledString(rendered).Draw(cells, cells.Bounds())
		if m.dialogBoxes == nil || len(m.dialogBoxes) > 32 {
			m.dialogBoxes = map[dialogBoxKey]uv.ScreenBuffer{}
		}
		m.dialogBoxes[key] = cells
	}
	canvas := s.composeCanvas()
	area := uv.Rect(x, y, cells.Width(), cells.Height()).Intersect(canvas.Bounds())
	for row := area.Min.Y; row < area.Max.Y; row++ {
		for col := area.Min.X; col < area.Max.X; col++ {
			if cell := cells.CellAt(col-x, row-y); cell != nil {
				canvas.SetCell(col, row, cell)
			}
		}
	}
}

func (m *Model) nameDialog(s *scene) {
	p := m.namePrompt()
	width, height := min(54, m.width-8), 11
	x, y := m.modal(s, nil, width, height)
	text := surface(colors.foreground, colors.panelBackground)
	muted := surface(colors.secondary, colors.panelBackground)
	title := "Rename workspace"
	if p.target.kind == tabs {
		title = "Rename tab"
	}
	primary := "Save changes"
	if p.kind == "new-workspace" {
		title = "New workspace"
		primary = "Create"
	}
	if p.kind == "new-tab" {
		title = "New tab"
		primary = "Create"
	}
	label, hint := "Name", "Enter "+strings.ToLower(primary)+" · Esc cancel"
	if p.kind == "import-curl" {
		title, primary, label, hint = "Import cURL", "Import", "cURL command", "Accepts -X, -H, -d, --data-raw, -G, --compressed"
	}
	s.paint(x+3, y+2, title, text.Bold(true), actNone, 0)
	s.paint(x+3, y+4, label, muted, actNone, 0)
	fieldWidth := width - 6
	fieldStyle := surface(colors.foreground, colors.nameField)
	input := p.input.View()
	field := fieldStyle.Render(" ") + input + fieldStyle.Render(strings.Repeat(" ", max(0, fieldWidth-1-lipgloss.Width(input))))
	s.paint(x+3, y+5, field, fieldStyle, actNameInput, 0)
	fieldBorder := colors.fieldBorder
	if p.focus == 0 {
		fieldBorder = colors.blue
	}
	s.paint(x+3, y+6, strings.Repeat("─", fieldWidth), surface(fieldBorder, colors.panelBackground), actNone, 0)
	if p.err != "" {
		s.paint(x+3, y+7, p.err, surface(colors.nameError, colors.panelBackground), actNone, 0)
	}
	buttonY := y + 8
	primaryX := x + width - 3 - lipgloss.Width(primary) - 4
	cancelX := primaryX - 12
	cancelStyle := muted
	if p.focus == 1 {
		cancelStyle = surface(colors.foreground, colors.focusedCancel).Underline(true)
	}
	s.paint(cancelX, buttonY, "  Cancel  ", cancelStyle, actCancel, 0)
	primaryStyle := surface(colors.onAccentButton, colors.blue).Bold(true)
	if m.monochrome {
		primaryStyle = primaryStyle.Reverse(true)
	}
	if p.focus == 2 {
		primaryStyle = primaryStyle.Underline(true)
	}
	s.paint(primaryX, buttonY, "  "+primary+"  ", primaryStyle, actSave, 0)
	s.paint(x+3, y+9, hint, muted, actNone, 0)
}

func (m *Model) contextPopup(s *scene) {
	width := 26
	height := 7
	x := min(max(1, m.contextMenuOpen().x), m.width-width-1)
	y := min(max(1, m.contextMenuOpen().y), m.height-height-1)
	// Background actions are inaccessible until this menu closes.
	m.openDialog(s, nil, x, y, width, height, colors.divider)
	index, count := m.contextMenuOpen().index, len(m.State.Workspaces)
	if m.contextMenuOpen().kind == tabs {
		count = len(m.State.Workspaces[m.contextMenuOpen().workspace].Tabs)
	}
	for i, item := range contextMenuItems {
		label, action := item.workspaceLabel, item.workspaceAction
		if m.contextMenuOpen().kind == tabs {
			label, action = item.tabLabel, item.tabAction
		}
		style := surface(colors.foreground, colors.panelBackground)
		if i == m.contextMenuOpen().selected {
			style = surface(colors.foreground, colors.dialogSelection)
			if m.monochrome {
				style = style.Reverse(true)
			}
		}
		if (item.command == menuMovePrevious && index == 0) || (item.command == menuMoveNext && index == count-1) {
			style = surface(colors.hint, colors.panelBackground)
			action = actNone
		}
		key := ""
		for _, id := range item.keys {
			if k := m.editorKeyLabel(id); k != "" && k != "Unassigned" {
				key = k
				break
			}
		}
		gap := max(1, width-4-lipgloss.Width(label)-lipgloss.Width(key))
		s.paint(x+1, y+1+i, " "+label+strings.Repeat(" ", gap)+key+" ", style, action, i)
	}
}

func (m *Model) helpDialog(s *scene) {
	width := min(66, m.width-4)
	style := surface(colors.foreground, colors.panelBackground)
	muted := surface(colors.secondary, colors.panelBackground)
	if m.helpPage != helpKeys {
		x, y := m.modal(s, nil, width, 11)
		s.paint(x+3, y+1, "VeloQL help", style.Bold(true), actNone, 0)
		m.paintHelpPages(s, x, y, width)
		s.paint(x+3, y+9, padded("Left/Right pages · Tab actions · Enter choose · Esc close", min(60, m.width-10)), muted, actNone, 0)
		closeStyle := style
		if m.helpChoice == m.helpChoiceCount() {
			closeStyle = surface(colors.blue, colors.selection)
		}
		s.paint(x+width-10, y+1, " Close ", closeStyle, actCloseHelp, 0)
		return
	}
	// The Keys page grows with its list: the focused pane's keys, then the
	// Anywhere keys, then the pane keys (Overlays, palette and footer).
	lines := m.keysPageLines(width - 6)
	if most := max(1, m.height-8); len(lines) > most {
		lines = append(lines[:most-1], keysLine{text: "… F9 lists every key"})
	}
	x, y := m.modal(s, nil, width, len(lines)+6)
	s.paint(x+3, y+1, "VeloQL help", style.Bold(true), actNone, 0)
	m.paintHelpPages(s, x, y, width)
	keyStyle := surface(colors.blue, colors.panelBackground).Bold(true)
	for i, line := range lines {
		row := y + 3 + i
		s.paint(x+3, row, strings.Repeat(" ", width-6), muted, actNone, 0)
		if line.heading {
			s.paint(x+3, row, line.text, style.Bold(true), actNone, 0)
			continue
		}
		cx := x + 3
		if len(line.pairs) == 0 {
			s.paint(cx, row, line.text, muted, actNone, 0)
		}
		for j, pair := range line.pairs {
			if j > 0 {
				s.paint(cx, row, " · ", muted, actNone, 0)
				cx += 3
			}
			s.paint(cx, row, pair.key, keyStyle, actNone, 0)
			cx += lipgloss.Width(pair.key)
			s.paint(cx, row, " "+pair.action, muted, actNone, 0)
			cx += 1 + lipgloss.Width(pair.action)
		}
	}
	s.paint(x+3, y+len(lines)+4, padded("F9 bindings · Left/Right pages · Esc close", min(60, m.width-10)), muted, actNone, 0)
	s.paint(x+width-10, y+1, " Close ", surface(colors.blue, colors.selection), actCloseHelp, 0)
}

func (m *Model) View() tea.View {
	content, _ := m.layout()
	return m.viewFor(content)
}

// presentFrame paints the frame and returns its cells with the view's modes
// and cursor; a terminal screen copies the cells, with no text in between.
func (m *Model) presentFrame() (tea.View, *lipgloss.Canvas) {
	cells := m.frameCells()
	return m.viewFor(""), cells
}

func (m *Model) viewFor(content string) tea.View {
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	if m.supportsHover {
		v.MouseMode = tea.MouseModeAllMotion
	}
	if p := m.neovimEditor; p != nil && p.mouse != nil && !*p.mouse {
		v.MouseMode = tea.MouseModeNone
	}
	v.ReportFocus = m.supportsHover || m.neovimEditor != nil
	if m.neovimEditor != nil && m.focusedEditorPane() != "" && !m.editorBlurred() {
		v.Cursor = m.editorCursor()
		if c := v.Cursor; c != nil && m.tourCovers(c.Position.X, c.Position.Y) {
			v.Cursor = nil
		}
	}
	if d := m.bindingsDialog(); d != nil && !d.testing && d.capture == "" && (d.searchFocus || d.prompt != "") {
		width, height := min(82, m.width-4), min(24, m.height-4)
		if d.prompt != "" {
			height = min(height, 12)
		}
		if width >= 42 && (d.prompt != "" && height >= 10 || d.prompt == "" && height >= 16) {
			cursor := d.search.Cursor()
			row, col := 3, 10
			if d.prompt != "" {
				row, col = 3, 2
			}
			if d.prompt == "replace" && d.inputFocus == 1 {
				cursor = d.replace.Cursor()
				row = 6
			}
			if cursor != nil {
				cursor.Position.X += (m.width-width)/2 + col
				cursor.Position.Y += (m.height-height)/2 + row
				v.Cursor = cursor
			}
		}
	}
	return v
}

// sizedViewport returns v at width x height, made the first time and when its
// size changes; callers set its style, content and offset every frame.
func sizedViewport(v *viewport.Model, width, height int) *viewport.Model {
	if v.Width() != width || v.Height() != height || v.KeyMap.Up.Keys() == nil {
		*v = viewport.New(viewport.WithWidth(width), viewport.WithHeight(height))
	}
	return v
}
