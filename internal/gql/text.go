package gql

import (
	"unicode/utf16"
	"unicode/utf8"
)

// Position is an LSP position: a zero-based line and a column in UTF-16 code
// units, the protocol's default encoding.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range is an LSP range.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Offset is the byte offset of an LSP position in text. A line past the end
// is the end of text; a column past the end of its line is the line's end.
// A column inside a surrogate pair rounds down to the character's start.
func Offset(text string, p Position) int {
	start := 0
	for line := 0; line < p.Line; line++ {
		i := indexByte(text, start, '\n')
		if i < 0 {
			return len(text)
		}
		start = i + 1
	}
	units := 0
	for i := start; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\n' {
			return i
		}
		width := utf16.RuneLen(r)
		if width < 0 {
			width = 1
		}
		if units+width > p.Character {
			return i
		}
		units += width
		i += size
	}
	return len(text)
}

// PositionAt is the LSP position of a byte offset in text.
func PositionAt(text string, offset int) Position {
	if offset > len(text) {
		offset = len(text)
	}
	var p Position
	lineStart := 0
	for i := 0; i < offset; i++ {
		if text[i] == '\n' {
			p.Line++
			lineStart = i + 1
		}
	}
	for i := lineStart; i < offset; {
		r, size := utf8.DecodeRuneInString(text[i:])
		width := utf16.RuneLen(r)
		if width < 0 {
			width = 1
		}
		p.Character += width
		i += size
	}
	return p
}

// runeColumnOffset is the byte offset of a 1-based line and rune column, as
// gqlparser reports error locations.
func runeColumnOffset(text string, line, column int) int {
	start := 0
	for l := 1; l < line; l++ {
		i := indexByte(text, start, '\n')
		if i < 0 {
			return len(text)
		}
		start = i + 1
	}
	i := start
	for c := 1; c < column && i < len(text) && text[i] != '\n'; c++ {
		_, size := utf8.DecodeRuneInString(text[i:])
		i += size
	}
	return i
}

func indexByte(s string, from int, b byte) int {
	for i := from; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}
