package gql

import (
	"github.com/vektah/gqlparser/v2/ast"
)

// contextKind is what may be typed at a position.
type contextKind uint8

const (
	ctxNone        contextKind = iota
	ctxDocument                // a definition keyword
	ctxSelection               // a field of parent, or __typename
	ctxSpread                  // after "...": a fragment name or "on"
	ctxTypeCond                // after "on": a type the fragment may apply to (parent nil: any composite type)
	ctxArgument                // an argument name of args
	ctxObjectField             // a field name of the input object input
	ctxValue                   // a value of type typ
	ctxInputType               // a variable's type
	ctxDirective               // a directive valid at location
)

// completionContext is the result of reading a document up to a position.
type completionContext struct {
	kind     contextKind
	parent   *ast.Definition
	args     ast.ArgumentDefinitionList
	input    *ast.Definition
	typ      *ast.Type
	location ast.DirectiveLocation
	used     map[string]bool
	// variables are the variables of the operation around the position.
	variables ast.VariableDefinitionList
	// variable: the word being typed starts with "$".
	variable bool
	// start is the byte offset where the word being typed starts; prefix is
	// the part of it before the position.
	start  int
	prefix string
	// word is the whole word around the position, for hover.
	word string
}

// analyze reads text up to the byte offset cursor and reports what may be
// typed there. It never fails: unfinished and invalid documents are read as
// far as they make sense.
func analyze(schema *ast.Schema, text string, cursor int) completionContext {
	toks := scan(text)
	ctx := completionContext{start: cursor}
	partial := -1 // index of the name token being typed
	for i, t := range toks {
		if t.start >= cursor {
			break
		}
		switch t.kind {
		case sComment:
			if cursor <= t.end {
				return completionContext{}
			}
		case sString, sBlockString:
			if cursor < t.end || t.open && cursor <= t.end {
				return completionContext{}
			}
		case sNumber:
			if cursor < t.end {
				return completionContext{}
			}
		case sName:
			if cursor <= t.end {
				partial = i
			}
		}
	}
	end := cursor // where the word around the position ends
	if partial >= 0 {
		t := toks[partial]
		ctx.start, ctx.prefix, end = t.start, text[t.start:cursor], t.end
		if partial > 0 && toks[partial-1].is("$") && toks[partial-1].end == t.start {
			ctx.variable, ctx.start = true, toks[partial-1].start
		}
	} else {
		for i := len(toks) - 1; i >= 0; i-- {
			if toks[i].start >= cursor {
				continue
			}
			if toks[i].end == cursor {
				if toks[i].is("$") {
					ctx.variable, ctx.start = true, toks[i].start
				}
				if toks[i].kind == sInvalid {
					return completionContext{}
				}
			}
			break
		}
	}
	for end < len(text) && isNameChar(text[end]) {
		end++
	}
	ctx.word = text[ctx.start:end]
	var prefix []scanToken
	for _, t := range toks {
		if t.end > ctx.start {
			break
		}
		if t.kind != sComment {
			prefix = append(prefix, t)
		}
	}
	p := &contextParser{schema: schema, toks: prefix}
	p.document()
	found := p.ctx
	found.start, found.prefix, found.word, found.variable = ctx.start, ctx.prefix, ctx.word, ctx.variable
	if found.kind == ctxArgument || found.kind == ctxObjectField {
		for name := range usedAfter(toks, end) {
			found.used[name] = true
		}
	}
	return found
}

// usedAfter collects the names given values after offset in the same
// argument list or object: "name:" at depth zero, up to the group's end.
func usedAfter(toks []scanToken, offset int) map[string]bool {
	used := map[string]bool{}
	depth := 0
	for i, t := range toks {
		if t.start < offset || t.kind == sComment {
			continue
		}
		switch {
		case t.is("(") || t.is("[") || t.is("{"):
			depth++
		case t.is(")") || t.is("]") || t.is("}"):
			depth--
			if depth < 0 {
				return used
			}
		case depth == 0 && t.kind == sName:
			for j := i + 1; j < len(toks); j++ {
				if toks[j].kind == sComment {
					continue
				}
				if toks[j].is(":") {
					used[t.text] = true
				}
				break
			}
		}
	}
	return used
}

// contextParser reads the tokens before the position. When the tokens run
// out it records what was expected next in ctx and sets done; every step
// returns as soon as done is set.
type contextParser struct {
	schema    *ast.Schema
	toks      []scanToken
	i         int
	done      bool
	ctx       completionContext
	variables ast.VariableDefinitionList
}

func (p *contextParser) eof() bool { return p.i >= len(p.toks) }
func (p *contextParser) peek() scanToken {
	if p.eof() {
		return scanToken{kind: sInvalid}
	}
	return p.toks[p.i]
}
func (p *contextParser) next()            { p.i++ }
func (p *contextParser) at(s string) bool { return !p.eof() && p.toks[p.i].is(s) }
func (p *contextParser) atName() bool     { return !p.eof() && p.toks[p.i].kind == sName }

// expect records the context when the tokens have run out.
func (p *contextParser) expect(ctx completionContext) bool {
	if !p.eof() {
		return false
	}
	ctx.variables = p.variables
	p.ctx, p.done = ctx, true
	return true
}

func (p *contextParser) typeDef(name string) *ast.Definition {
	if p.schema == nil {
		return nil
	}
	return p.schema.Types[name]
}

func (p *contextParser) document() {
	for !p.done {
		if p.expect(completionContext{kind: ctxDocument}) {
			return
		}
		t := p.peek()
		switch {
		case t.is("{"):
			p.variables = nil
			p.selectionSet(p.root("query"))
		case t.kind == sName && (t.text == "query" || t.text == "mutation" || t.text == "subscription"):
			p.operation(t.text)
		case t.kind == sName && t.text == "fragment":
			p.fragment()
		default:
			p.next()
		}
	}
}

func (p *contextParser) root(operation string) *ast.Definition {
	if p.schema == nil {
		return nil
	}
	switch operation {
	case "mutation":
		return p.schema.Mutation
	case "subscription":
		return p.schema.Subscription
	}
	return p.schema.Query
}

func (p *contextParser) operation(keyword string) {
	p.next()
	p.variables = nil
	location := map[string]ast.DirectiveLocation{"query": ast.LocationQuery, "mutation": ast.LocationMutation, "subscription": ast.LocationSubscription}[keyword]
	if p.expect(completionContext{}) {
		return
	}
	if p.atName() {
		p.next()
		if p.expect(completionContext{}) {
			return
		}
	}
	if p.at("(") {
		p.variableDefinitions()
		if p.done {
			return
		}
	}
	p.directives(location)
	if p.done {
		return
	}
	if p.at("{") {
		p.selectionSet(p.root(keyword))
	}
}

func (p *contextParser) variableDefinitions() {
	p.next()
	for !p.done {
		if p.expect(completionContext{}) {
			return
		}
		switch {
		case p.at(")"):
			p.next()
			return
		case p.at("$"):
			p.next()
			if p.expect(completionContext{}) || !p.atName() {
				continue
			}
			def := &ast.VariableDefinition{Variable: p.peek().text}
			p.next()
			if p.expect(completionContext{}) || !p.at(":") {
				continue
			}
			p.next()
			def.Type = p.typeRef()
			if p.done {
				return
			}
			p.variables = append(p.variables, def)
			if p.at("=") {
				p.next()
				p.value(def.Type)
				if p.done {
					return
				}
			}
			p.directives(ast.LocationVariableDefinition)
		default:
			p.next()
		}
	}
}

// typeRef reads a type such as [ID!]!.
func (p *contextParser) typeRef() *ast.Type {
	if p.expect(completionContext{kind: ctxInputType}) {
		return nil
	}
	var t *ast.Type
	switch {
	case p.at("["):
		p.next()
		elem := p.typeRef()
		if p.done {
			return nil
		}
		if p.at("]") {
			p.next()
		}
		t = ast.ListType(elem, nil)
	case p.atName():
		t = ast.NamedType(p.peek().text, nil)
		p.next()
	default:
		return nil
	}
	if p.at("!") {
		p.next()
		t.NonNull = true
	}
	return t
}

func (p *contextParser) fragment() {
	p.next()
	p.variables = nil
	if p.expect(completionContext{}) || !p.atName() {
		return
	}
	p.next()
	if p.expect(completionContext{}) || !p.atName() || p.peek().text != "on" {
		return
	}
	p.next()
	if p.expect(completionContext{kind: ctxTypeCond}) || !p.atName() {
		return
	}
	def := p.typeDef(p.peek().text)
	p.next()
	p.directives(ast.LocationFragmentDefinition)
	if p.done {
		return
	}
	if p.at("{") {
		p.selectionSet(def)
	}
}

func (p *contextParser) selectionSet(parent *ast.Definition) {
	p.next()
	for !p.done {
		if p.expect(completionContext{kind: ctxSelection, parent: parent}) {
			return
		}
		switch {
		case p.at("}"):
			p.next()
			return
		case p.at("..."):
			p.spread(parent)
		case p.atName():
			p.field(parent)
		default:
			p.next()
		}
	}
}

func (p *contextParser) spread(parent *ast.Definition) {
	p.next()
	if p.expect(completionContext{kind: ctxSpread, parent: parent}) {
		return
	}
	switch {
	case p.atName() && p.peek().text == "on":
		p.next()
		if p.expect(completionContext{kind: ctxTypeCond, parent: parent}) || !p.atName() {
			return
		}
		def := p.typeDef(p.peek().text)
		p.next()
		p.directives(ast.LocationInlineFragment)
		if !p.done && p.at("{") {
			p.selectionSet(def)
		}
	case p.atName():
		p.next()
		p.directives(ast.LocationFragmentSpread)
	default:
		p.directives(ast.LocationInlineFragment)
		if !p.done && p.at("{") {
			p.selectionSet(parent)
		}
	}
}

func (p *contextParser) field(parent *ast.Definition) {
	name := p.peek().text
	p.next()
	if p.at(":") { // an alias
		p.next()
		if p.expect(completionContext{kind: ctxSelection, parent: parent}) || !p.atName() {
			return
		}
		name = p.peek().text
		p.next()
	}
	var def *ast.FieldDefinition
	if parent != nil {
		def = parent.Fields.ForName(name)
	}
	if p.at("(") {
		var args ast.ArgumentDefinitionList
		if def != nil {
			args = def.Arguments
		}
		p.arguments(args)
		if p.done {
			return
		}
	}
	p.directives(ast.LocationField)
	if p.done {
		return
	}
	if p.at("{") {
		var child *ast.Definition
		if def != nil {
			child = p.typeDef(def.Type.Name())
		}
		p.selectionSet(child)
	}
}

func (p *contextParser) arguments(args ast.ArgumentDefinitionList) {
	p.next()
	used := map[string]bool{}
	for !p.done {
		if p.expect(completionContext{kind: ctxArgument, args: args, used: used}) {
			return
		}
		switch {
		case p.at(")"):
			p.next()
			return
		case p.atName():
			name := p.peek().text
			used[name] = true
			p.next()
			if p.expect(completionContext{kind: ctxArgument, args: args, used: used}) || !p.at(":") {
				continue
			}
			p.next()
			var typ *ast.Type
			if def := args.ForName(name); def != nil {
				typ = def.Type
			}
			p.value(typ)
		default:
			p.next()
		}
	}
}

func (p *contextParser) value(typ *ast.Type) {
	if p.expect(completionContext{kind: ctxValue, typ: typ}) {
		return
	}
	switch {
	case p.at("$"):
		p.next()
		if p.expect(completionContext{kind: ctxValue, typ: typ}) {
			return
		}
		if p.atName() {
			p.next()
		}
	case p.at("{"):
		var input *ast.Definition
		if typ != nil {
			input = p.typeDef(typ.Name())
		}
		p.objectValue(input)
	case p.at("["):
		var elem *ast.Type
		if typ != nil {
			elem = typ.Elem
			if elem == nil {
				elem = typ // a single value where a list is expected
			}
		}
		p.next()
		for !p.done {
			if p.expect(completionContext{kind: ctxValue, typ: elem}) {
				return
			}
			if p.at("]") {
				p.next()
				return
			}
			before := p.i
			p.value(elem)
			if p.i == before {
				p.next()
			}
		}
	case p.peek().kind == sName || p.peek().kind == sNumber || p.peek().kind == sString || p.peek().kind == sBlockString:
		p.next()
	}
}

func (p *contextParser) objectValue(input *ast.Definition) {
	p.next()
	used := map[string]bool{}
	for !p.done {
		if p.expect(completionContext{kind: ctxObjectField, input: input, used: used}) {
			return
		}
		switch {
		case p.at("}"):
			p.next()
			return
		case p.atName():
			name := p.peek().text
			used[name] = true
			p.next()
			if p.expect(completionContext{kind: ctxObjectField, input: input, used: used}) || !p.at(":") {
				continue
			}
			p.next()
			var typ *ast.Type
			if input != nil {
				if f := input.Fields.ForName(name); f != nil {
					typ = f.Type
				}
			}
			p.value(typ)
		default:
			p.next()
		}
	}
}

func (p *contextParser) directives(location ast.DirectiveLocation) {
	for !p.done && p.at("@") {
		p.next()
		if p.expect(completionContext{kind: ctxDirective, location: location}) || !p.atName() {
			return
		}
		var args ast.ArgumentDefinitionList
		if p.schema != nil {
			if def := p.schema.Directives[p.peek().text]; def != nil {
				args = def.Arguments
			}
		}
		p.next()
		if p.at("(") {
			p.arguments(args)
		}
	}
}
