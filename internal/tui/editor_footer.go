package tui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The native ruler is placed against the shared UI grid's edge. Re-anchor its
// fields against the pane edge; that shared grid can be wider than this pane.
var editorRuler = regexp.MustCompile(`(?s)^(.*?)([0-9]+,[0-9]+(?:-[0-9]+)?)( +)(Top|Bot|All|[0-9]+%) *$`)

func editorFooter(text string, width int, command bool, cursor int) (string, int) {
	if command {
		offset := max(0, cursor-width+1)
		return padded(ansi.Cut(text, offset, offset+width), width), offset
	}
	plain := ansi.Strip(text)
	fields := editorRuler.FindStringSubmatchIndex(plain)
	if fields == nil {
		return padded(ansi.Cut(text, 0, width), width), 0
	}
	cut := func(start, end int) string {
		return ansi.Cut(text, ansi.StringWidth(plain[:start]), ansi.StringWidth(plain[:end]))
	}
	position := cut(fields[4], fields[5])
	percent := cut(fields[8], fields[9])
	tail := min(1, max(0, width-ansi.StringWidth(position)-ansi.StringWidth(percent)-1))
	gap := min(fields[7]-fields[6], max(1, width-tail-ansi.StringWidth(position)-ansi.StringWidth(percent)))
	ruler := position + strings.Repeat(" ", gap) + percent + strings.Repeat(" ", tail)
	if rulerWidth := ansi.StringWidth(ruler); rulerWidth > width {
		return ansi.Cut(ruler, rulerWidth-width, rulerWidth), 0
	}
	leftWidth := max(0, width-ansi.StringWidth(ruler)-1)
	left := ansi.Cut(text, 0, min(leftWidth, ansi.StringWidth(strings.TrimRight(plain[:fields[3]], " "))))
	return padded(left, max(0, width-ansi.StringWidth(ruler))) + ruler, 0
}

// editorFooterWithoutRuler is a command row with Neovim's ruler blanked: a
// read-only sheet shows its own hints instead of "1,1 All".
func editorFooterWithoutRuler(text string) string {
	plain := ansi.Strip(text)
	fields := editorRuler.FindStringSubmatchIndex(plain)
	if fields == nil {
		return text
	}
	return ansi.Cut(text, 0, ansi.StringWidth(strings.TrimRight(plain[:fields[3]], " ")))
}
