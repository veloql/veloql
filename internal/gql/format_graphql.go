package gql

import (
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/lexer"
	"github.com/vektah/gqlparser/v2/parser"
)

// token is one lexical token with its exact source spelling. Offsets are in
// runes, as gqlparser reports them.
type token struct {
	kind          lexer.Type
	raw           string
	value         string
	start, end    int
	line, endLine int
}

// lexGraphQL returns every token of src, comments included, or false when
// src does not lex.
func lexGraphQL(text string, src []rune) ([]token, bool) {
	lex := lexer.New(&ast.Source{Input: text})
	var toks []token
	for {
		t, err := lex.ReadToken()
		if err != nil {
			return nil, false
		}
		if t.Kind == lexer.EOF {
			return toks, true
		}
		raw := string(src[t.Pos.Start:t.Pos.End])
		toks = append(toks, token{kind: t.Kind, raw: raw, value: t.Value, start: t.Pos.Start, end: t.Pos.End,
			line: t.Pos.Line, endLine: t.Pos.Line + strings.Count(raw, "\n")})
	}
}

// group is a bracketed span: a selection set, an argument or variable list,
// an object value or a list value.
type group struct {
	open, close int
	selection   bool
	// typ: a list type such as [String!], not a list value.
	typ bool
	// multiline: a comment inside forces one item per line.
	multiline bool
}

// FormatGraphQL formats an executable GraphQL document (operations and
// fragments). It works on tokens, so every comment stays where it was and
// every string, block string and number keeps its spelling; only whitespace
// and commas change. A selection set puts one selection per line. Argument,
// variable, object and list values stay on one line unless a comment is
// inside them. Up to one empty line between lines is kept. Text that does not
// parse as an executable document is returned unchanged with ErrUnchanged,
// and so is any result whose tokens would differ from the input's.
func FormatGraphQL(text string) (string, error) {
	if _, err := parser.ParseQuery(&ast.Source{Input: text}); err != nil {
		return text, ErrUnchanged
	}
	src := []rune(text)
	toks, ok := lexGraphQL(text, src)
	if !ok {
		return text, ErrUnchanged
	}
	out := printGraphQL(src, toks)
	if !sameGraphQLTokens(text, out) {
		return text, ErrUnchanged
	}
	return out, nil
}

// sameGraphQLTokens reports whether two documents have the same tokens and
// comments in the same order, so formatting cannot have changed their AST.
func sameGraphQLTokens(a, b string) bool {
	if _, err := parser.ParseQuery(&ast.Source{Input: b}); err != nil {
		return false
	}
	ta, okA := lexGraphQL(a, []rune(a))
	tb, okB := lexGraphQL(b, []rune(b))
	if !okA || !okB || len(ta) != len(tb) {
		return false
	}
	for i := range ta {
		if ta[i].kind != tb[i].kind || ta[i].raw != tb[i].raw {
			return false
		}
	}
	return true
}

func printGraphQL(src []rune, toks []token) string {
	n := len(toks)
	// parent is the innermost group around each token (-1 at top level); a
	// closer's parent is the group outside it. groupAt maps an opener or a
	// closer to its group.
	parent := make([]int, n)
	groupAt := make([]int, n)
	var groups []group
	var stack []int
	for i, t := range toks {
		groupAt[i] = -1
		top := -1
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		parent[i] = top
		switch t.kind {
		case lexer.Comment:
			for _, g := range stack {
				groups[g].multiline = true
			}
		case lexer.BraceL, lexer.ParenL, lexer.BracketL:
			selection := t.kind == lexer.BraceL && (top < 0 || groups[top].selection)
			// A list type follows a variable's colon ($v: [T]) or is nested in one.
			typ := t.kind == lexer.BracketL && (top >= 0 && groups[top].typ || variableColon(toks, i))
			groups = append(groups, group{open: i, close: -1, selection: selection, typ: typ})
			groupAt[i] = len(groups) - 1
			stack = append(stack, len(groups)-1)
		case lexer.BraceR, lexer.ParenR, lexer.BracketR:
			if top < 0 {
				break // unbalanced: the parser already rejected this
			}
			stack = stack[:len(stack)-1]
			groups[top].close = i
			groupAt[i] = top
			parent[i] = -1
			if len(stack) > 0 {
				parent[i] = stack[len(stack)-1]
			}
		}
	}
	prevSig := func(i int) int {
		for i--; i >= 0 && toks[i].kind == lexer.Comment; i-- {
		}
		return i
	}
	nextSig := func(i int) int {
		for i++; i < n && toks[i].kind == lexer.Comment; i++ {
		}
		return i
	}
	kindAt := func(i int) lexer.Type {
		if i < 0 || i >= n {
			return lexer.EOF
		}
		return toks[i].kind
	}
	// itemStart: the token begins a definition, a selection or an item of
	// an argument, variable, object or list group.
	itemStart := func(i int) bool {
		t, p := toks[i], prevSig(i)
		g := parent[i]
		if groupAt[i] >= 0 && groups[groupAt[i]].close == i {
			return false
		}
		if g < 0 {
			return p < 0 || (kindAt(p) == lexer.BraceR && parent[p] < 0)
		}
		if groups[g].typ {
			return false
		}
		if p == groups[g].open && !groups[g].selection {
			return true
		}
		switch {
		case groups[g].selection:
			if t.kind == lexer.Spread {
				return true
			}
			if t.kind != lexer.Name {
				return false
			}
			switch kindAt(p) {
			case lexer.Colon, lexer.At, lexer.Spread:
				return false
			case lexer.Name:
				return !(toks[p].raw == "on" && kindAt(prevSig(p)) == lexer.Spread)
			}
			return true
		case toks[groups[g].open].kind == lexer.BracketL:
			return kindAt(p) != lexer.Dollar
		case toks[groups[g].open].kind == lexer.ParenL && t.kind == lexer.Dollar:
			// A variable definition, not a variable used as an argument value.
			return kindAt(p) != lexer.Colon
		}
		return t.kind == lexer.Name && kindAt(nextSig(i)) == lexer.Colon && kindAt(p) != lexer.Dollar
	}
	spaceBefore := func(p, t int) bool {
		switch toks[t].kind {
		case lexer.ParenL:
			// An anonymous operation's variables: query ($a: ID).
			return parent[p] < 0 && toks[p].kind == lexer.Name &&
				(toks[p].raw == "query" || toks[p].raw == "mutation" || toks[p].raw == "subscription")
		case lexer.ParenR, lexer.BracketR, lexer.Colon, lexer.Bang:
			return false
		case lexer.BraceR:
			return groups[groupAt[t]].open != p
		}
		switch toks[p].kind {
		case lexer.ParenL, lexer.BracketL, lexer.Dollar, lexer.At:
			return false
		case lexer.Spread:
			return !(toks[t].kind == lexer.Name && toks[t].raw != "on")
		}
		return true
	}
	// opensLines: after this token, the next token starts a new line.
	opensLines := func(i int) bool {
		g := groupAt[i]
		return g >= 0 && groups[g].open == i && (groups[g].selection || groups[g].multiline)
	}

	var pr printer
	forceBreak := false
	last := -1 // the last significant token written
	for i, t := range toks {
		if t.kind == lexer.Comment {
			if i > 0 && t.line == toks[i-1].endLine {
				pr.write(t.raw, true)
			} else {
				pr.newline(i > 0 && blankBetween(src, toks[i-1].end, t.start) && !(last >= 0 && opensLines(last)))
				pr.write(t.raw, false)
			}
			forceBreak = true
			continue
		}
		g := groupAt[i]
		closes := g >= 0 && groups[g].close == i
		lines := parent[i] < 0 || groups[parent[i]].selection || groups[parent[i]].multiline
		if closes {
			lines = groups[g].selection || groups[g].multiline
		}
		start := itemStart(i)
		brk := forceBreak || (last >= 0 && lines && (start || closes))
		if closes && lines {
			pr.indent--
		}
		switch {
		case brk:
			blank := !closes && last >= 0 && !opensLines(last) && blankBetween(src, toks[i-1].end, t.start)
			pr.newline(blank)
			pr.write(t.raw, false)
		case last < 0:
			pr.write(t.raw, false)
		case start && !lines && parent[i] >= 0 && prevSig(i) != groups[parent[i]].open:
			// A further item of a one-line group.
			pr.write(",", false)
			pr.write(t.raw, true)
		default:
			pr.write(t.raw, spaceBefore(last, i))
		}
		if opensLines(i) {
			pr.indent++
		}
		forceBreak = false
		last = i
	}
	return pr.out.String()
}

// variableColon reports whether the token before i (comments aside) is the
// colon of a variable definition: $name :.
func variableColon(toks []token, i int) bool {
	sig := make([]lexer.Type, 0, 3)
	for j := i - 1; j >= 0 && len(sig) < 3; j-- {
		if toks[j].kind != lexer.Comment {
			sig = append(sig, toks[j].kind)
		}
	}
	return len(sig) == 3 && sig[0] == lexer.Colon && sig[1] == lexer.Name && sig[2] == lexer.Dollar
}
