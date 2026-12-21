package gql

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

// LSP completion item kinds.
const (
	kindFunction  = 3
	kindField     = 5
	kindVariable  = 6
	kindClass     = 7
	kindInterface = 8
	kindProperty  = 10
	kindValue     = 12
	kindKeyword   = 14
	kindEnum      = 13
	kindReference = 18
	kindEnumValue = 20
)

// CompletionItem is an LSP completion item. TextEdit replaces the word being
// typed, from its start to the position.
type CompletionItem struct {
	Label         string         `json:"label"`
	Kind          int            `json:"kind"`
	Detail        string         `json:"detail,omitempty"`
	Documentation *MarkupContent `json:"documentation,omitempty"`
	SortText      string         `json:"sortText"`
	Deprecated    bool           `json:"deprecated,omitempty"`
	TextEdit      TextEdit       `json:"textEdit"`
	Command       *Command       `json:"command,omitempty"`
}

type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

type Command struct {
	Title   string `json:"title"`
	Command string `json:"command"`
}

// triggerSuggest asks the editor to complete again after an argument or
// input field name is inserted, to offer its values.
var triggerSuggest = &Command{Title: "Suggest", Command: "editor.action.triggerSuggest"}

// Complete lists what may be typed at the byte offset cursor of text, in the
// schema's order. schema may be nil: then only document keywords are offered.
func Complete(schema *ast.Schema, text string, cursor int) []CompletionItem {
	ctx := analyze(schema, text, cursor)
	return items(schema, text, cursor, ctx)
}

func items(schema *ast.Schema, text string, cursor int, ctx completionContext) []CompletionItem {
	var out []CompletionItem
	edit := Range{Start: PositionAt(text, ctx.start), End: PositionAt(text, cursor)}
	add := func(label string, kind int, detail, doc string, deprecated bool, newText string, command *Command) {
		item := CompletionItem{Label: label, Kind: kind, Detail: detail, Deprecated: deprecated,
			SortText: fmt.Sprintf("%05d", len(out)), TextEdit: TextEdit{Range: edit, NewText: newText}, Command: command}
		if doc != "" {
			item.Documentation = &MarkupContent{Kind: "markdown", Value: doc}
		}
		out = append(out, item)
	}
	if ctx.variable {
		if ctx.kind != ctxValue {
			return nil
		}
		for _, v := range ctx.variables {
			typ := ""
			if v.Type != nil {
				typ = v.Type.String()
			}
			add("$"+v.Variable, kindVariable, typ, "", false, "$"+v.Variable, nil)
		}
		return out
	}
	switch ctx.kind {
	case ctxDocument:
		for _, keyword := range []string{"query", "mutation", "subscription", "fragment"} {
			if schema != nil && (keyword == "mutation" && schema.Mutation == nil || keyword == "subscription" && schema.Subscription == nil) {
				continue
			}
			add(keyword, kindKeyword, "", "", false, keyword, nil)
		}
	case ctxSelection:
		if ctx.parent == nil {
			return nil
		}
		if ctx.parent.Kind == ast.Object || ctx.parent.Kind == ast.Interface {
			for _, f := range ctx.parent.Fields {
				if strings.HasPrefix(f.Name, "__") {
					continue
				}
				add(f.Name, kindField, fieldSignature(f), f.Description, f.Directives.ForName("deprecated") != nil, f.Name, nil)
			}
		}
		add("__typename", kindField, "String!", "The name of the current object type.", false, "__typename", nil)
	case ctxSpread:
		for _, f := range documentFragments(text) {
			if schema == nil || ctx.parent == nil || overlaps(schema, ctx.parent, schema.Types[f.on]) {
				add(f.name, kindReference, "fragment on "+f.on, "", false, f.name, nil)
			}
		}
		add("on", kindKeyword, "inline fragment", "", false, "on", nil)
	case ctxTypeCond:
		for _, def := range typeConditions(schema, ctx.parent) {
			add(def.Name, typeKind(def), string(def.Kind), def.Description, false, def.Name, nil)
		}
	case ctxArgument:
		for _, a := range ctx.args {
			if ctx.used[a.Name] {
				continue
			}
			add(a.Name, kindProperty, a.Type.String(), a.Description, a.Directives.ForName("deprecated") != nil, a.Name+": ", triggerSuggest)
		}
	case ctxObjectField:
		if ctx.input == nil || ctx.input.Kind != ast.InputObject {
			return nil
		}
		for _, f := range ctx.input.Fields {
			if ctx.used[f.Name] {
				continue
			}
			add(f.Name, kindProperty, f.Type.String(), f.Description, f.Directives.ForName("deprecated") != nil, f.Name+": ", triggerSuggest)
		}
	case ctxValue:
		if ctx.typ == nil || schema == nil {
			return nil
		}
		def := schema.Types[ctx.typ.Name()]
		switch {
		case def == nil:
		case def.Kind == ast.Enum:
			for _, v := range def.EnumValues {
				add(v.Name, kindEnumValue, def.Name, v.Description, v.Directives.ForName("deprecated") != nil, v.Name, nil)
			}
		case def.Name == "Boolean":
			add("true", kindValue, "Boolean", "", false, "true", nil)
			add("false", kindValue, "Boolean", "", false, "false", nil)
		}
	case ctxInputType:
		if schema == nil {
			return nil
		}
		for _, def := range sortedTypes(schema) {
			if def.Kind == ast.Scalar || def.Kind == ast.Enum || def.Kind == ast.InputObject {
				add(def.Name, typeKind(def), string(def.Kind), def.Description, false, def.Name, nil)
			}
		}
	case ctxDirective:
		if schema == nil {
			return nil
		}
		names := make([]string, 0, len(schema.Directives))
		for name := range schema.Directives {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			d := schema.Directives[name]
			for _, l := range d.Locations {
				if l == ctx.location {
					add(name, kindFunction, "directive", d.Description, false, name, nil)
					break
				}
			}
		}
	}
	return out
}

func fieldSignature(f *ast.FieldDefinition) string {
	if len(f.Arguments) == 0 {
		return f.Type.String()
	}
	args := make([]string, len(f.Arguments))
	for i, a := range f.Arguments {
		args[i] = a.Name + ": " + a.Type.String()
	}
	return "(" + strings.Join(args, ", ") + "): " + f.Type.String()
}

func typeKind(def *ast.Definition) int {
	switch def.Kind {
	case ast.Interface:
		return kindInterface
	case ast.Enum:
		return kindEnum
	}
	return kindClass
}

// sortedTypes are the schema's named types without introspection types, in
// name order (the schema keeps them in a map).
func sortedTypes(schema *ast.Schema) []*ast.Definition {
	out := make([]*ast.Definition, 0, len(schema.Types))
	for name, def := range schema.Types {
		if !strings.HasPrefix(name, "__") {
			out = append(out, def)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// typeConditions are the types an inline fragment or fragment may name
// inside parent: every composite type when parent is unknown, else the
// composite types whose possible objects overlap parent's.
func typeConditions(schema *ast.Schema, parent *ast.Definition) []*ast.Definition {
	if schema == nil {
		return nil
	}
	var out []*ast.Definition
	for _, def := range sortedTypes(schema) {
		if def.Kind != ast.Object && def.Kind != ast.Interface && def.Kind != ast.Union {
			continue
		}
		if parent == nil || overlaps(schema, parent, def) {
			out = append(out, def)
		}
	}
	return out
}

// overlaps reports whether some object type is possible for both a and b.
func overlaps(schema *ast.Schema, a, b *ast.Definition) bool {
	if a == nil || b == nil {
		return false
	}
	possible := func(d *ast.Definition) []*ast.Definition {
		if d.Kind == ast.Object {
			return []*ast.Definition{d}
		}
		return schema.GetPossibleTypes(d)
	}
	for _, x := range possible(a) {
		for _, y := range possible(b) {
			if x.Name == y.Name {
				return true
			}
		}
	}
	return false
}

type fragmentInfo struct{ name, on string }

// documentFragments are the fragment definitions anywhere in text, read from
// tokens so an unfinished document still has them.
func documentFragments(text string) []fragmentInfo {
	var sig []scanToken
	for _, t := range scan(text) {
		if t.kind != sComment {
			sig = append(sig, t)
		}
	}
	var out []fragmentInfo
	depth := 0
	for i, t := range sig {
		switch {
		case t.is("{") || t.is("(") || t.is("["):
			depth++
		case t.is("}") || t.is(")") || t.is("]"):
			depth--
		case depth == 0 && t.kind == sName && t.text == "fragment" && i+3 < len(sig) &&
			sig[i+1].kind == sName && sig[i+2].kind == sName && sig[i+2].text == "on" && sig[i+3].kind == sName:
			out = append(out, fragmentInfo{name: sig[i+1].text, on: sig[i+3].text})
		}
	}
	return out
}

// Hover describes the word at the byte offset cursor: a field, argument,
// input field, type, enum value or directive. It is empty when the word is
// none of these.
func Hover(schema *ast.Schema, text string, cursor int) string {
	ctx := analyze(schema, text, cursor)
	if ctx.word == "" {
		return ""
	}
	start := ctx.start
	ctx = analyze(schema, text, start)
	word := text[start:]
	for i := 0; i < len(word); i++ {
		if !isNameChar(word[i]) && !(i == 0 && word[i] == '$') {
			word = word[:i]
			break
		}
	}
	for _, item := range items(schema, text, start, ctx) {
		if item.Label != word {
			continue
		}
		// Plain text: Neovim highlights a markdown hover with tree-sitter,
		// and VeloQL ships no parsers.
		value := item.Label
		if item.Detail != "" {
			if strings.HasPrefix(item.Detail, "(") {
				value += item.Detail
			} else {
				value += ": " + item.Detail
			}
		}
		if item.Documentation != nil {
			value += "\n\n" + item.Documentation.Value
		}
		return value
	}
	return ""
}
