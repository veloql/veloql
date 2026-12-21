package tui

// choiceList shares viewport transitions without coupling the callers' actions.
// Call configure with reveal on open/resize, never on an ordinary redraw: wheel
// scrolling deliberately permits the selected item to remain off screen.
type choiceList struct {
	capacity int
}

func (c *choiceList) configure(selected, offset *int, count, capacity int, reveal bool) {
	capacity = max(1, capacity)
	resized := c.capacity != capacity
	c.capacity = capacity
	*selected = min(max(0, *selected), max(0, count-1))
	*offset = min(max(0, *offset), max(0, count-capacity))
	if reveal || resized {
		if *selected < *offset {
			*offset = *selected
		}
		if *selected >= *offset+capacity {
			*offset = *selected - capacity + 1
		}
	}
}

func (c *choiceList) key(key string, selected, offset *int, count int, wrap bool) bool {
	if count == 0 {
		return false
	}
	next := *selected
	switch key {
	case "up":
		next--
		if wrap && next < 0 {
			next = count - 1
		}
	case "down":
		next++
		if wrap && next == count {
			next = 0
		}
	case "home":
		next = 0
	case "end":
		next = count - 1
	case "pgup":
		next -= c.capacity
	case "pgdown":
		next += c.capacity
	default:
		return false
	}
	*selected = min(max(0, next), count-1)
	c.configure(selected, offset, count, c.capacity, true)
	return true
}

func (c *choiceList) wheel(offset *int, count, delta int) {
	*offset = min(max(0, *offset+delta), max(0, count-c.capacity))
}
