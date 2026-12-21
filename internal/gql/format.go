// Package gql is VeloQL's GraphQL language service: formatting, completion
// and diagnostics for the editor's documents. It knows nothing about the UI.
package gql

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

// ErrUnchanged reports that a document was left as it is: it does not parse,
// or formatting would have changed its meaning. The text returned with it is
// the input, byte for byte.
var ErrUnchanged = errors.New("formatting failed")

// Format formats an editor document by its file extension: GraphQL for
// .graphql, strict JSON for .json and JSON with comments and trailing commas
// for .jsonc. Formatting never changes what a document means: comments stay
// where they are, strings and numbers keep their spelling, and text that does
// not parse is returned unchanged with ErrUnchanged. Other extensions are
// returned unchanged without an error.
func Format(path, text string) (string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".graphql", ".gql":
		return FormatGraphQL(text)
	case ".json":
		return FormatJSON(text)
	case ".jsonc":
		return FormatJSONC(text)
	}
	return text, nil
}

// FormatJSON indents strict JSON by two spaces, one member or element per
// line. It keeps key order and the spelling of every string and number.
func FormatJSON(text string) (string, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(text), "", "  "); err != nil {
		return text, ErrUnchanged
	}
	// Indent drops leading space and keeps trailing space.
	return strings.TrimRight(out.String(), " \t\r\n"), nil
}

// blankBetween reports whether the source has an empty line between two
// offsets: two line breaks with nothing but spaces between them.
func blankBetween(src []rune, from, to int) bool {
	breaks := 0
	for _, r := range src[from:to] {
		switch r {
		case '\n':
			breaks++
			if breaks == 2 {
				return true
			}
		case ' ', '\t', '\r', ',':
		default:
			breaks = 0
		}
	}
	return false
}

// printer writes lines with two-space indentation.
type printer struct {
	out       strings.Builder
	indent    int
	lineStart bool
}

func (p *printer) newline(blank bool) {
	if p.out.Len() == 0 {
		return
	}
	p.out.WriteByte('\n')
	if blank {
		p.out.WriteByte('\n')
	}
	p.lineStart = true
}

// write appends s, indenting it first at the start of a line. A space is put
// before it when space is true and the line already has text.
func (p *printer) write(s string, space bool) {
	if p.lineStart {
		p.out.WriteString(strings.Repeat("  ", p.indent))
		p.lineStart = false
	} else if space && p.out.Len() > 0 {
		p.out.WriteByte(' ')
	}
	p.out.WriteString(s)
}
