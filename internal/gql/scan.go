package gql

// A tolerant GraphQL scanner for documents being typed: an unterminated
// string or block string ends at the line or the text's end instead of
// failing, and a lone dot is an invalid token instead of an error. Offsets
// are bytes.

type scanKind uint8

const (
	sName scanKind = iota
	sPunct
	sSpread
	sNumber
	sString
	sBlockString
	sComment
	sInvalid
)

type scanToken struct {
	kind       scanKind
	start, end int
	text       string
	// open: an unterminated string or block string.
	open bool
}

func (t scanToken) is(punct string) bool {
	return (t.kind == sPunct || t.kind == sSpread) && t.text == punct
}

func isNameStart(c byte) bool {
	return c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func isNameChar(c byte) bool { return isNameStart(c) || c >= '0' && c <= '9' }

func scan(text string) []scanToken {
	var toks []scanToken
	add := func(kind scanKind, start, end int, open bool) {
		toks = append(toks, scanToken{kind: kind, start: start, end: end, text: text[start:end], open: open})
	}
	for i := 0; i < len(text); {
		c := text[i]
		start := i
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',':
			i++
		case c == 0xEF && i+2 < len(text) && text[i+1] == 0xBB && text[i+2] == 0xBF: // BOM
			i += 3
		case c == '#':
			for i < len(text) && text[i] != '\n' && text[i] != '\r' {
				i++
			}
			add(sComment, start, i, false)
		case isNameStart(c):
			for i < len(text) && isNameChar(text[i]) {
				i++
			}
			add(sName, start, i, false)
		case c == '-' || c >= '0' && c <= '9':
			i++
			for i < len(text) && (text[i] >= '0' && text[i] <= '9' || text[i] == '.' || text[i] == 'e' || text[i] == 'E' ||
				(text[i] == '+' || text[i] == '-') && (text[i-1] == 'e' || text[i-1] == 'E')) {
				i++
			}
			add(sNumber, start, i, false)
		case c == '.':
			if i+2 < len(text) && text[i+1] == '.' && text[i+2] == '.' {
				i += 3
				add(sSpread, start, i, false)
			} else {
				i++
				add(sInvalid, start, i, false)
			}
		case c == '"' && i+2 < len(text) && text[i+1] == '"' && text[i+2] == '"':
			i += 3
			open := true
			for i < len(text) {
				if text[i] == '\\' && i+3 < len(text) && text[i+1:i+4] == `"""` {
					i += 4
					continue
				}
				if i+2 < len(text) && text[i:i+3] == `"""` {
					i += 3
					open = false
					break
				}
				i++
			}
			add(sBlockString, start, i, open)
		case c == '"':
			i++
			open := true
			for i < len(text) && text[i] != '\n' && text[i] != '\r' {
				if text[i] == '\\' {
					i += 2
					continue
				}
				if text[i] == '"' {
					i++
					open = false
					break
				}
				i++
			}
			if i > len(text) {
				i = len(text)
			}
			add(sString, start, i, open)
		case c == '!' || c == '$' || c == '&' || c == '(' || c == ')' || c == ':' || c == '=' || c == '@' ||
			c == '[' || c == ']' || c == '{' || c == '|' || c == '}':
			i++
			add(sPunct, start, i, false)
		default:
			_, size := decodeRune(text[i:])
			i += size
			add(sInvalid, start, i, false)
		}
	}
	return toks
}

func decodeRune(s string) (rune, int) {
	for size := 1; size <= 4 && size <= len(s); size++ {
		if size == len(s) || s[size]&0xC0 != 0x80 {
			return 0, size
		}
	}
	return 0, 1
}
