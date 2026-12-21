package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/table"
	"charm.land/bubbles/v2/viewport"
)

type bindingSection int

const (
	bindingsApp bindingSection = iota
	bindingsNavigation
	bindingsNonmodal
	bindingsVim
)

var bindingSectionNames = []string{"App", "Panes", "Nonmodal", "Vim"}

type bindingMatch struct {
	section bindingSection
	vim     bool
	id      string
}

func commandSection(command editorCommand, vim bool) bindingSection {
	switch command.Context {
	case "anywhere":
		return bindingsApp
	case "pane":
		return bindingsNavigation
	}
	if vim {
		return bindingsVim
	}
	return bindingsNonmodal
}
func (d *editorBindingsDialog) storeDraft() {
	if value, ok := d.draft["request_preview"]; ok {
		if d.profiles.Global == nil {
			d.profiles.Global = map[string]string{}
		}
		d.profiles.Global["request_preview"] = value
	} else {
		delete(d.profiles.Global, "request_preview")
	}
	profile := cloneBindings(d.draft)
	delete(profile, "request_preview")
	if d.vim {
		d.profiles.Vim = profile
	} else {
		d.profiles.Nonmodal = profile
	}
}
func (d *editorBindingsDialog) selectProfile(vim bool) {
	d.storeDraft()
	changed := d.vim != vim
	d.vim = vim
	d.draft = d.profiles.forMode(vim)
	if changed {
		d.context = "editor"
		if vim {
			d.context = "normal"
		}
		d.sequence = ""
	}
}
func (d *editorBindingsDialog) refreshRows() {
	d.storeDraft()
	d.rows = nil
	d.rowVim = nil
	rows := []table.Row{}
	for _, vim := range []bool{false, true} {
		for _, c := range editorCommands(vim) {
			if c.ID == "request_preview" && vim {
				continue
			}
			if commandSection(c, vim) != d.section {
				continue
			}
			key := keyLabel(effectiveKey(c, d.profiles.forMode(vim)))
			if key == "" {
				key = "Unassigned"
			}
			label := c.Label
			if _, ok := d.profiles.forMode(vim)[c.ID]; ok {
				label += " *"
			}
			context := c.Context
			if d.section <= bindingsNavigation {
				context = "Nonmodal"
				if vim {
					context = "Vim"
				}
				if c.ID == "request_preview" {
					context = "All modes"
				}
			}
			d.rows = append(d.rows, c)
			d.rowVim = append(d.rowVim, vim)
			rows = append(rows, table.Row{label, key, context})
		}
	}
	d.table.SetRows(rows)
	// Keep the table complete; only the viewport scrolls. Rebuilding a sliding
	// table window during rendering can shift rows without new input.
	d.table.SetHeight(max(2, len(rows)+1))
	d.updateViewport()
}
func (d *editorBindingsDialog) updateViewport() {
	offset := d.viewport.YOffset()
	content := strings.SplitN(d.table.View(), "\n", 2)
	d.header = content[0]
	body := ""
	if len(content) > 1 {
		body = content[1]
	}
	d.viewport.SetContent(body)
	d.viewport.SetYOffset(offset)
}
func (d *editorBindingsDialog) selectRow(index int, reveal bool) {
	if len(d.rows) == 0 {
		return
	}
	index = min(max(0, index), len(d.rows)-1)
	d.table.SetCursor(index)
	if d.rows[index].ID != "request_preview" {
		d.selectProfile(d.rowVim[index])
	}
	if d.rows[index].Context == "pane" {
		d.context = "pane"
	}
	d.updateViewport()
	if len(d.matches) > 0 {
		d.matchIndex = -1
		d.report = fmt.Sprintf("%d matches · F5 next · Shift+F5 previous", len(d.matches))
		for i, match := range d.matches {
			if match.section == d.section && match.vim == d.vim && match.id == d.rows[index].ID {
				d.matchIndex = i
				d.report = fmt.Sprintf("Match %d of %d · F5 next · Shift+F5 previous", i+1, len(d.matches))
				break
			}
		}
	}
	if reveal {
		top := d.viewport.YOffset()
		if index < top {
			d.viewport.SetYOffset(index)
		} else if index >= top+d.viewport.Height() {
			d.viewport.SetYOffset(index - d.viewport.Height() + 1)
		}
	}
}
func (d *editorBindingsDialog) selectSection(section bindingSection) {
	d.section = section
	d.capture = ""
	d.sequence = ""
	d.report = ""
	d.error = ""
	d.viewport.SetYOffset(0)
	if section == bindingsNonmodal {
		d.selectProfile(false)
	} else if section == bindingsVim {
		d.selectProfile(true)
	}
	d.refreshRows()
	index := 0
	for i, vim := range d.rowVim {
		if vim == d.vim {
			index = i
			break
		}
	}
	for i, match := range d.matches {
		if match.section == section {
			for row, c := range d.rows {
				if c.ID == match.id && d.rowVim[row] == match.vim {
					index = row
					d.matchIndex = i
					break
				}
			}
			break
		}
	}
	d.selectRow(index, true)
}
func (d *editorBindingsDialog) searchAll() {
	d.storeDraft()
	d.matches = nil
	d.matchIndex = -1
	query := strings.Fields(strings.ToLower(strings.TrimSpace(d.search.Value())))
	if len(query) == 0 {
		d.report = ""
		return
	}
	best, bestRank := 0, -1
	for _, vim := range []bool{false, true} {
		profile := "nonmodal"
		if vim {
			profile = "vim"
		}
		for _, c := range editorCommands(vim) {
			if c.ID == "request_preview" && vim {
				continue
			}
			section := commandSection(c, vim)
			text := strings.ToLower(c.Label + " " + effectiveKey(c, d.profiles.forMode(vim)) + " " + c.Context + " " + profile + " " + bindingSectionNames[section])
			match := true
			for _, word := range query {
				if !strings.Contains(text, word) {
					match = false
					break
				}
			}
			if match {
				d.matches = append(d.matches, bindingMatch{section, vim, c.ID})
				rank := 0
				value := strings.ToLower(strings.TrimSpace(d.search.Value()))
				if strings.ToLower(c.Label) == value {
					rank += 1000
				}
				if strings.ToLower(effectiveKey(c, d.profiles.forMode(vim))) == value {
					rank += 900
				}
				if section == d.section {
					rank += 20
				}
				if vim == d.vim {
					rank += 10
				}
				if rank > bestRank {
					best, bestRank = len(d.matches)-1, rank
				}
			}
		}
	}
	if len(d.matches) == 0 {
		d.report = "No matching commands"
		return
	}
	d.jumpMatch(best)
}
func (d *editorBindingsDialog) jumpMatch(index int) {
	if len(d.matches) == 0 {
		return
	}
	index = (index + len(d.matches)) % len(d.matches)
	match := d.matches[index]
	d.section = match.section
	d.selectProfile(match.vim)
	d.refreshRows()
	for i, c := range d.rows {
		if c.ID == match.id && d.rowVim[i] == match.vim {
			d.selectRow(i, true)
			break
		}
	}
	d.matchIndex = index
	d.report = fmt.Sprintf("Match %d of %d · F5 next · Shift+F5 previous", index+1, len(d.matches))
}
func (d *editorBindingsDialog) configure(width, height int) {
	width = min(82, width-4)
	height = min(24, height-4)
	d.search.SetWidth(max(1, width-13))
	d.viewport.SetWidth(max(1, width-4))
	d.viewport.SetHeight(max(1, height-14))
	keyWidth := min(24, max(8, width/3))
	commandWidth := max(1, width-4-keyWidth-10)
	title := "Context"
	if d.section <= bindingsNavigation {
		title = "Mode"
	}
	d.table.SetColumns([]table.Column{{Title: "Command", Width: commandWidth}, {Title: "Key", Width: keyWidth}, {Title: title, Width: 10}})
	d.table.SetWidth(max(1, width-4))
	d.updateViewport()
}
func (m *Model) captureBindingBackdrop(d *editorBindingsDialog) {
	m.withoutOverlay(m.bindingsDialog(), func() { d.backdrop = m.backdropCells() })
	d.backdropWidth, d.backdropHeight = m.width, m.height
}
func newBindingViewport() viewport.Model {
	return viewport.New(viewport.WithWidth(78), viewport.WithHeight(10))
}
