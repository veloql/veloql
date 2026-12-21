package gql

import (
	"encoding/json"
	"strings"
)

type jsonKind uint8

const (
	jsonPunct   jsonKind = iota // { } [ ] : ,
	jsonScalar                  // string, number, true, false, null
	jsonComment                 // // line or /* block */
)

type jsonToken struct {
	kind          jsonKind
	raw           string
	start, end    int
	line, endLine int
}

// lexJSONC splits JSON with comments into tokens, or reports false for an
// unterminated string or comment.
func lexJSONC(src []rune) ([]jsonToken, bool) {
	var toks []jsonToken
	line := 1
	for i := 0; i < len(src); {
		r := src[i]
		start, startLine := i, line
		switch {
		case r == '\n':
			line++
			i++
			continue
		case r == ' ' || r == '\t' || r == '\r' || r == 0xFEFF:
			i++
			continue
		case strings.ContainsRune("{}[]:,", r):
			i++
			toks = append(toks, jsonToken{kind: jsonPunct, raw: string(r), start: start, end: i, line: line, endLine: line})
			continue
		case r == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' && src[i] != '\r' {
				i++
			}
			toks = append(toks, jsonToken{kind: jsonComment, raw: string(src[start:i]), start: start, end: i, line: line, endLine: line})
			continue
		case r == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 >= len(src) {
				return nil, false
			}
			i += 2
		case r == '"':
			for i++; i < len(src) && src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
				if i < len(src) && src[i] == '\n' {
					return nil, false
				}
			}
			if i >= len(src) {
				return nil, false
			}
			i++
			toks = append(toks, jsonToken{kind: jsonScalar, raw: string(src[start:i]), start: start, end: i, line: line, endLine: line})
			continue
		default:
			// A number or a literal: anything up to the next delimiter. The
			// strict check below rejects what is not JSON.
			for i < len(src) && !strings.ContainsRune("{}[]:,\"/ \t\r\n", src[i]) {
				i++
			}
			toks = append(toks, jsonToken{kind: jsonScalar, raw: string(src[start:i]), start: start, end: i, line: line, endLine: line})
			continue
		}
		toks = append(toks, jsonToken{kind: jsonComment, raw: string(src[start:i]), start: start, end: i, line: startLine, endLine: line})
	}
	return toks, true
}

// strictJSON is the document without comments and trailing commas, or false
// when that is not JSON.
func strictJSON(toks []jsonToken) (string, bool) {
	var b strings.Builder
	sig := make([]jsonToken, 0, len(toks))
	for _, t := range toks {
		if t.kind != jsonComment {
			sig = append(sig, t)
		}
	}
	for i, t := range sig {
		if t.raw == "," && i+1 < len(sig) && (sig[i+1].raw == "}" || sig[i+1].raw == "]") {
			continue
		}
		b.WriteString(t.raw)
		b.WriteByte(' ')
	}
	return b.String(), json.Valid([]byte(b.String()))
}

// FormatJSONC formats JSON with comments and trailing commas (the
// environments file). It indents like FormatJSON, keeps every comment where
// it was, keeps the spelling of strings and numbers, and drops trailing
// commas. Text that does not parse is returned unchanged with ErrUnchanged.
func FormatJSONC(text string) (string, error) {
	src := []rune(text)
	toks, ok := lexJSONC(src)
	if !ok {
		return text, ErrUnchanged
	}
	before, ok := strictJSON(toks)
	if !ok {
		return text, ErrUnchanged
	}
	out := printJSONC(src, toks)
	outToks, ok := lexJSONC([]rune(out))
	if !ok {
		return text, ErrUnchanged
	}
	after, ok := strictJSON(outToks)
	if !ok || after != before || !sameComments(toks, outToks) {
		return text, ErrUnchanged
	}
	return out, nil
}

func sameComments(a, b []jsonToken) bool {
	var ca, cb []string
	for _, t := range a {
		if t.kind == jsonComment {
			ca = append(ca, t.raw)
		}
	}
	for _, t := range b {
		if t.kind == jsonComment {
			cb = append(cb, t.raw)
		}
	}
	return strings.Join(ca, "\x00") == strings.Join(cb, "\x00") && len(ca) == len(cb)
}

func printJSONC(src []rune, toks []jsonToken) string {
	n := len(toks)
	nextSig := func(i int) int {
		for i++; i < n && toks[i].kind == jsonComment; i++ {
		}
		return i
	}
	closer := func(i int) bool { return i < n && (toks[i].raw == "}" || toks[i].raw == "]") }
	var pr printer
	pendingBreak := false
	afterColon := false
	for i := 0; i < n; i++ {
		t := toks[i]
		sameLine := i > 0 && t.line == toks[i-1].endLine
		blank := i > 0 && blankBetween(src, toks[i-1].end, t.start) && !opener(toks, i-1)
		if t.kind == jsonComment {
			if sameLine {
				pr.write(t.raw, true)
			} else {
				pr.newline(blank)
				pr.write(t.raw, false)
			}
			// A line comment ends the line; so does a block comment that
			// the next token does not follow on the same line.
			pendingBreak = strings.HasPrefix(t.raw, "//") || i+1 >= n || toks[i+1].line != t.endLine
			continue
		}
		switch t.raw {
		case "{", "[":
			if j := nextSig(i); j == i+1 && closer(j) {
				// Empty: {} or [].
				writeJSONToken(&pr, t.raw+toks[j].raw, pendingBreak, afterColon, false)
				pendingBreak, afterColon = false, false
				i = j
				continue
			}
			writeJSONToken(&pr, t.raw, pendingBreak, afterColon, false)
			pr.indent++
			pendingBreak, afterColon = true, false
		case "}", "]":
			pr.indent--
			pr.newline(false)
			pr.write(t.raw, false)
			pendingBreak, afterColon = false, false
		case ",":
			if closer(nextSig(i)) {
				continue // a trailing comma
			}
			pr.write(",", false)
			pendingBreak = true
		case ":":
			pr.write(":", false)
			afterColon = true
		default:
			writeJSONToken(&pr, t.raw, pendingBreak, afterColon, blank)
			pendingBreak, afterColon = false, false
		}
	}
	return pr.out.String()
}

func opener(toks []jsonToken, i int) bool {
	return i >= 0 && (toks[i].raw == "{" || toks[i].raw == "[")
}

func writeJSONToken(pr *printer, s string, brk, afterColon, blank bool) {
	if brk {
		pr.newline(blank)
	}
	pr.write(s, afterColon)
}
