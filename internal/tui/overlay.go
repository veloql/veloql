package tui

import (
	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// overlay is a dialog or popup above the main layout: help, the name prompt,
// the context menu, the bindings dialog, the environment picker and the
// environment editor. They live on one stack (Model.overlays); input and
// paint go to the top one only. No overlay reads another overlay's state.
type overlay interface {
	// Update handles a message for the overlay. It returns the overlay that
	// takes its place: itself, another overlay, nil when it closed, or
	// passed{itself} when the message was not its to consume.
	Update(msg tea.Msg) (overlay, tea.Cmd)
	// Paint draws the overlay over s, whose content is the layout below it.
	Paint(s *scene, area uv.Rectangle)
	// HitTest is the overlay's target at a cell, or nil.
	HitTest(x, y int) *hit
}

// passed is an overlay's answer for a message it leaves to the layout below.
type passed struct{ overlay }

// overlayHitTest is the target at a cell of the layout as it is painted now.
func (m *Model) overlayHitTest(x, y int) *hit {
	_, hits := m.layoutFor(true)
	return hitAt(hits, tea.Mouse{X: x, Y: y})
}

func (m *Model) topOverlay() overlay {
	if len(m.overlays) == 0 {
		return nil
	}
	return m.overlays[len(m.overlays)-1]
}

// pushOverlay puts o on top, replacing an open overlay of the same kind.
func (m *Model) pushOverlay(o overlay) {
	m.leaderPending = false // the overlay takes the next key
	m.removeOverlayLike(o)
	m.overlays = append(m.overlays, o)
}

// closeOverlay removes o from the stack; a nil o is a no-op.
func (m *Model) closeOverlay(o overlay) {
	for i, open := range m.overlays {
		if open == o {
			m.overlays = append(m.overlays[:i:i], m.overlays[i+1:]...)
			return
		}
	}
}

func (m *Model) removeOverlayLike(o overlay) {
	for i, open := range m.overlays {
		if sameOverlayKind(open, o) {
			m.overlays = append(m.overlays[:i:i], m.overlays[i+1:]...)
			return
		}
	}
}

func sameOverlayKind(a, b overlay) bool {
	switch a.(type) {
	case *helpOverlay:
		_, ok := b.(*helpOverlay)
		return ok
	case *namePrompt:
		_, ok := b.(*namePrompt)
		return ok
	case *contextMenu:
		_, ok := b.(*contextMenu)
		return ok
	case *editorBindingsDialog:
		_, ok := b.(*editorBindingsDialog)
		return ok
	case *environmentPicker:
		_, ok := b.(*environmentPicker)
		return ok
	case *environmentEditorDialog:
		_, ok := b.(*environmentEditorDialog)
		return ok
	}
	return false
}

// withoutOverlay runs paint with o off the stack, for a backdrop of the
// layout below it, and puts it back where it was.
func (m *Model) withoutOverlay(o overlay, paint func()) {
	for i, open := range m.overlays {
		if open == o {
			m.overlays = append(m.overlays[:i:i], m.overlays[i+1:]...)
			paint()
			m.overlays = append(m.overlays[:i:i], append([]overlay{o}, m.overlays[i:]...)...)
			return
		}
	}
	paint()
}

// overlayOf is the open overlay of type T, or T's zero value.
func overlayOf[T overlay](m *Model) T {
	for i := len(m.overlays) - 1; i >= 0; i-- {
		if o, ok := m.overlays[i].(T); ok {
			return o
		}
	}
	var none T
	return none
}

func (m *Model) helpDialogOpen() *helpOverlay              { return overlayOf[*helpOverlay](m) }
func (m *Model) namePrompt() *namePrompt                   { return overlayOf[*namePrompt](m) }
func (m *Model) contextMenuOpen() *contextMenu             { return overlayOf[*contextMenu](m) }
func (m *Model) bindingsDialog() *editorBindingsDialog     { return overlayOf[*editorBindingsDialog](m) }
func (m *Model) environmentPickerOpen() *environmentPicker { return overlayOf[*environmentPicker](m) }
func (m *Model) environmentEditorOpen() *environmentEditorDialog {
	return overlayOf[*environmentEditorDialog](m)
}

// overlayOpen: any overlay covers the layout.
func (m *Model) overlayOpen() bool { return len(m.overlays) > 0 }

// dialogOpen: a dialog covers the layout. The environment editor is an
// editor surface with its own native pane, not a dialog over one.
func (m *Model) dialogOpen() bool {
	for _, o := range m.overlays {
		if _, editor := o.(*environmentEditorDialog); !editor {
			return true
		}
	}
	return false
}

// editorBlurred: an overlay has taken focus from the native editor pane. The
// environment picker and editor keep it (the picker is a chooser that keeps
// the pane's state; the editor is a pane itself).
func (m *Model) editorBlurred() bool {
	if m.tour != nil && m.tour.focused && !m.overlayOpen() {
		if _, shown := m.tourCardRect(); shown {
			return true
		}
	}
	for _, o := range m.overlays {
		switch o.(type) {
		case *environmentPicker, *environmentEditorDialog:
		default:
			return true
		}
	}
	return false
}

// updateOverlays gives msg to the top overlay. It reports whether the
// overlay consumed it.
func (m *Model) updateOverlays(msg tea.Msg) (bool, tea.Cmd) {
	top := m.topOverlay()
	if top == nil {
		return false, nil
	}
	if mouse, ok := msg.(tea.MouseMsg); ok {
		m.pointer, m.pointerKnown = mouse.Mouse(), true
		if _, wheel := msg.(tea.MouseWheelMsg); !wheel {
			m.hoverSuppressed = false
		}
	}
	next, cmd := top.Update(msg)
	if p, ok := next.(passed); ok {
		next = p.overlay
		if next == top {
			return false, cmd
		}
	}
	if next != top {
		i := -1
		for j, open := range m.overlays {
			if open == top {
				i = j
			}
		}
		if i >= 0 {
			if next == nil {
				m.overlays = append(m.overlays[:i:i], m.overlays[i+1:]...)
			} else {
				m.overlays[i] = next
			}
		}
	}
	return true, cmd
}

// paintTopOverlay draws the top overlay over s.
func (m *Model) paintTopOverlay(s *scene) {
	if top := m.topOverlay(); top != nil {
		top.Paint(s, uv.Rect(0, 0, m.width, m.height))
	}
}
