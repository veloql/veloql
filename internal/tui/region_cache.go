package tui

import (
	"bytes"
	"encoding/binary"
	"fmt"

	uv "github.com/charmbracelet/ultraviolet"
)

// A region is a rectangle of the frame that one piece of paint code fills
// from inputs it can name. The frame keeps each region's last cells and
// targets with a key built from those inputs; a frame whose key is equal
// copies the cells back instead of painting again. Everything painted into
// the rectangle before the region's code (the frame's fills) must also follow
// from the key, and nothing painted after it may be read by it.
//
// verifyRegions repaints every region and compares it with the kept cells
// whenever the key is unchanged. Every test binary turns it on
// (region_verify_test.go), so an input missing from a key fails the test that
// changed it; the shipped binary does not link package testing.
var verifyRegions = false

type regionCache struct {
	name  string // for a stale-key failure
	key   []byte
	rect  uv.Rectangle
	cells []uv.Cell
	hits  []hit
	valid bool
	// reused counts frames served from the kept cells, for tests.
	reused int
}

// regionKey builds a region's key from ints, bools and strings.
type regionKey struct{ b []byte }

func (k *regionKey) int(v int) *regionKey {
	k.b = binary.AppendVarint(k.b, int64(v))
	return k
}

func (k *regionKey) bool(v bool) *regionKey {
	if v {
		return k.int(1)
	}
	return k.int(0)
}

func (k *regionKey) str(v string) *regionKey {
	k.int(len(v))
	k.b = append(k.b, v...)
	return k
}

// region paints rect with paint, or copies the cells kept from the last frame
// whose key was key. A geometry-only scene always paints: it has no cells.
func (c *regionCache) region(s *scene, name string, rect uv.Rectangle, key *regionKey, paint func()) {
	c.name = name
	if s.geometryOnly || s.canvas == nil {
		paint()
		return
	}
	same := c.valid && c.rect == rect && bytes.Equal(c.key, key.b)
	if same && !verifyRegions {
		c.restore(s)
		c.reused++
		return
	}
	before := len(s.hits)
	paint()
	cells := c.snapshot(s, rect, !same)
	hits := append([]hit(nil), s.hits[before:]...)
	if same {
		if i := firstDifferentCell(c.cells, cells); i >= 0 {
			panic(fmt.Sprintf("region %s: kept cell (%d, %d) %q differs from a fresh paint %q under an equal key: the key misses an input",
				c.name, rect.Min.X+i%rect.Dx(), rect.Min.Y+i/rect.Dx(), c.cells[i].Content, cells[i].Content))
		}
		if !equalHits(c.hits, hits) {
			panic(fmt.Sprintf("region %s: kept targets differ from a fresh paint under an equal key: the key misses an input", c.name))
		}
		c.reused++
	}
	c.key = append(c.key[:0], key.b...)
	c.rect, c.cells, c.hits, c.valid = rect, cells, hits, true
}

// snapshot is rect's cells, row by row. It reuses the kept slice only when
// the kept cells are not compared afterwards.
func (c *regionCache) snapshot(s *scene, rect uv.Rectangle, reuse bool) []uv.Cell {
	var cells []uv.Cell
	if reuse {
		cells = c.cells[:0]
	} else {
		cells = make([]uv.Cell, 0, rect.Dx()*rect.Dy())
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			if cell := s.canvas.CellAt(x, y); cell != nil {
				cells = append(cells, *cell)
			} else {
				cells = append(cells, uv.Cell{})
			}
		}
	}
	return cells
}

// restore copies the kept cells and targets into s, as copyFrame does: a wide
// cell covers the cells after it.
func (c *regionCache) restore(s *scene) {
	r, w := c.rect, c.rect.Dx()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; {
			cell := c.cells[(y-r.Min.Y)*w+x-r.Min.X]
			s.canvas.SetCell(x, y, &cell)
			x += max(1, cell.Width)
		}
	}
	s.hits = append(s.hits, c.hits...)
}

func firstDifferentCell(a, b []uv.Cell) int {
	if len(a) != len(b) {
		return 0
	}
	for i := range a {
		if !a[i].Equal(&b[i]) {
			return i
		}
	}
	return -1
}

func equalHits(a, b []hit) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// pointerKey adds the pointer to k when hover is shown, since a region's
// hover affordances follow it.
func (m *Model) pointerKey(k *regionKey) *regionKey {
	hover := m.supportsHover && m.pointerKnown && !m.hoverSuppressed
	k.bool(hover)
	if hover {
		k.int(m.pointer.X).int(m.pointer.Y)
	}
	return k
}

// frameKey starts a key with what every region depends on: the frame size,
// the sidebar width, the color depth and monochrome.
func (m *Model) frameKey() *regionKey {
	k := &regionKey{b: make([]byte, 0, 64)}
	k.int(m.width).int(m.height).int(m.sidebarWidth()).bool(useANSI256Ramp.Load()).bool(m.monochrome)
	return k
}

// sidebarKey is everything the sidebar's list, header and controls read.
func (m *Model) sidebarKey() *regionKey {
	k := m.pointerKey(m.frameKey())
	k.bool(m.focus == workspaces).bool(m.currentPane() == paneWorkspaces && !m.overlayOpen()).bool(m.paneKeyPending())
	k.bool(m.currentPane() == paneWorkspaces) // its tint, under dialogs too
	k.int(m.workspaceOffset).int(m.State.Active).int(len(m.State.Workspaces))
	for _, w := range m.State.Workspaces {
		k.str(w.Name).str(w.Environment)
	}
	return k
}

// tabStripKey is everything the tab strip reads.
func (m *Model) tabStripKey() *regionKey {
	k := m.pointerKey(m.frameKey())
	k.bool(m.focus == tabs).int(m.State.Active).int(m.current().Active).int(m.tabOffset)
	// Pane 2's number is a chip while the pane has focus and no overlay is up.
	k.bool(m.currentPane() == paneRequest && !m.overlayOpen()).bool(m.monochrome).bool(m.paneKeyPending())
	k.bool(m.currentPane() == paneRequest) // its tint, under dialogs too
	for _, t := range m.current().Tabs {
		k.str(t.Name)
	}
	return k
}

// regionPatch is a region's cells to write ahead of the frame.
type regionPatch struct {
	rect  uv.Rectangle
	cells []uv.Cell // row by row, rect.Dx() wide
}

// patchable reports whether nothing the frame paints after the tab strip
// covers it: no overlay, drop-down, drag or tiny-terminal notice.
func (m *Model) patchable() bool {
	if m.overlayOpen() || m.drag != nil || m.width < 72 || m.height < 14 || m.canvas == nil {
		return false
	}
	r := m.request()
	return !r.dropdown && !r.methodDropdown
}

func (m *Model) stripRect() uv.Rectangle {
	side := m.sidebarWidth()
	return uv.Rect(side, 0, m.width-side, tabBarHeight)
}

// regionPatches paints the tab strip when input changed only it since the
// last frame (another tab selected, scrolled or hovered), into its kept
// cells, and returns them for the terminal to show at once: a terminal shows
// a reply quickly only when it comes within about 1 ms of the input, and the
// full frame takes longer. The full paint that follows reuses the kept cells.
// A change to the sidebar as well (another workspace) gets no patch: on
// Terminal.app the extra write delayed that frame by a refresh (31 ms).
func (m *Model) regionPatches() []regionPatch {
	if !m.patchable() {
		return nil
	}
	side := m.sidebarWidth()
	rect := m.stripRect()
	sidebar, strip := &m.sidebarRegion, &m.tabRegion
	// A changed size or sidebar width moves everything; the frame paints it.
	if !sidebar.valid || !strip.valid || sidebar.rect != uv.Rect(0, 0, side-1, m.height) || strip.rect != rect {
		return nil
	}
	if m.canvas.Width() != m.width || m.canvas.Height() != m.height {
		return nil
	}
	key := m.tabStripKey()
	if bytes.Equal(strip.key, key.b) || !bytes.Equal(sidebar.key, m.sidebarKey().b) {
		return nil
	}
	// The strip paints every cell of its rectangle, so the canvas is not
	// cleared; the frame after the patch clears it.
	s := scene{width: m.width, height: m.height, styles: m.paintStyles, canvas: m.canvas}
	strip.region(&s, "tab strip", rect, key, func() { m.paintTabStrip(&s) })
	return []regionPatch{{rect, strip.cells}}
}

// verifyPatchedArea fails a test when the finished frame differs from the
// kept tab strip: something painted later covers it, and patchable must say
// so.
func (m *Model) verifyPatchedArea(canvas uv.Screen) {
	c := &m.tabRegion
	if !verifyRegions || !m.patchable() || !c.valid || c.rect != m.stripRect() {
		return
	}
	w := c.rect.Dx()
	for y := c.rect.Min.Y; y < c.rect.Max.Y; y++ {
		for x := c.rect.Min.X; x < c.rect.Max.X; x++ {
			kept := c.cells[(y-c.rect.Min.Y)*w+x-c.rect.Min.X]
			if cell := canvas.CellAt(x, y); cell == nil || !cell.Equal(&kept) {
				panic(fmt.Sprintf("region %s: the frame paints over (%d, %d) after it; patchable must exclude this state", c.name, x, y))
			}
		}
	}
}
