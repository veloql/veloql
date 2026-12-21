// Package composer maps introspection metadata to source-preserving GraphQL edits.
package composer

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/lexer"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/veloql/veloql/schema"
)

type State int

const (
	None State = iota
	Partial
	Full
)

// Row identifies a selection instance, rather than only a schema field name.
type Row struct {
	Key, Label, TypeName, Fragment string
	Field                          *schema.Field
	Argument                       *schema.InputValue
	Type                           *schema.Type
	Selection                      *ast.Field
	Spread                         *ast.FragmentSpread
	Set                            ast.SelectionSet
	Parent                         *Row
	Path                           []string
	State                          State
}

func (r *Row) Expandable() bool {
	return r.Field == nil && r.Argument == nil || r.Type != nil && (r.Type.Kind == "OBJECT" || r.Type.Kind == "INTERFACE" || r.Type.Kind == "UNION") || r.Field != nil && len(r.Field.Args) > 0
}
func (r *Row) String() string {
	if r.Argument != nil {
		return "  @" + r.Argument.Name + ": " + r.Argument.Type.String()
	}
	if r.Field == nil && (r.Fragment == "" || r.Parent == nil) {
		return r.Label
	}
	if r.Fragment != "" {
		return []string{"□", "◧", "■"}[r.State] + " " + r.Label
	}
	mark := []string{"□", "◧", "■"}[r.State]
	return mark + " " + r.Label + ": " + r.Field.Type.String()
}

type Document struct {
	Text      string
	Schema    *schema.Schema
	AST       *ast.QueryDocument
	Operation *ast.OperationDefinition
	Fragment  *ast.FragmentDefinition
	Root      *Row
	tokens    []lexer.Token
	braces    map[int]int
}

// CursorOffset converts Neovim's one-based line/UTF-8 byte column to parser runes.
func CursorOffset(text string, line, column int) int {
	if line < 1 {
		return 0
	}
	offset := 0
	for row := 1; row < line; row++ {
		prefix, rest, found := strings.Cut(text, "\n")
		offset += utf8.RuneCountInString(prefix)
		if !found {
			return offset
		}
		offset++
		text = rest
	}
	column = min(max(0, column), len(text))
	if newline := strings.IndexByte(text[:column], '\n'); newline >= 0 {
		column = newline
	}
	for column > 0 && column < len(text) && !utf8.RuneStart(text[column]) {
		column--
	}
	return offset + utf8.RuneCountInString(text[:column])
}

// Syntax is the schema-independent syntax of one immutable source revision.
// Retain even failed parses until the source revision changes.
type Syntax struct {
	Text     string
	AST      *ast.QueryDocument
	tokens   []lexer.Token
	braces   map[int]int
	err      error
	index    sync.Once
	indexErr error
}

func ParseSyntax(text string) *Syntax {
	syntax := &Syntax{Text: text}
	if strings.TrimSpace(text) == "" {
		return syntax
	}
	src := &ast.Source{Input: text}
	parsed, err := parser.ParseQuery(src)
	if err != nil {
		syntax.err = fmt.Errorf("Query is incomplete; finish its syntax before changing selections")
		return syntax
	}
	syntax.AST = parsed
	return syntax
}

// Operation discovery needs only the AST. Build source-edit boundaries once,
// when Composer first selects a context, rather than lexing every Query twice.
func (syntax *Syntax) indexSource() {
	syntax.braces = map[int]int{}
	if syntax.AST == nil {
		return
	}
	lastBody := -1
	for _, op := range syntax.AST.Operations {
		lastBody = max(lastBody, op.SelectionSet[0].GetPosition().Start)
	}
	for _, fragment := range syntax.AST.Fragments {
		lastBody = max(lastBody, fragment.SelectionSet[0].GetPosition().Start)
	}
	if lastBody < 0 {
		return
	}
	lex := lexer.New(&ast.Source{Input: syntax.Text})
	stack := []int{}
	for {
		t, err := lex.ReadToken()
		if err != nil {
			syntax.indexErr = err
			return
		}
		if t.Kind == lexer.EOF {
			break
		}
		if t.Kind == lexer.Comment {
			continue
		}
		idx := len(syntax.tokens)
		syntax.tokens = append(syntax.tokens, t)
		if t.Kind == lexer.BraceL {
			stack = append(stack, idx)
		}
		if t.Kind == lexer.BraceR && len(stack) > 0 {
			open := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			syntax.braces[syntax.tokens[open].Pos.Start] = t.Pos.Start
			// ParseSyntax already validated the entire source. Once the final
			// definition closes, only ignored trailing text remains to index.
			// Its first selection excludes braces in variable/directive values.
			if len(stack) == 0 && t.Pos.Start >= lastBody {
				return
			}
		}
	}
}

func (s *Syntax) OperationNames() []string {
	var names []string
	if s.err == nil && s.AST != nil {
		for _, op := range s.AST.Operations {
			if op.Name != "" {
				names = append(names, op.Name)
			}
		}
	}
	return names
}

func Parse(text string, s *schema.Schema, cursor int, operation string) (*Document, error) {
	return ParseSyntax(text).Select(s, cursor, operation)
}

// Select derives cursor context without parsing, lexing, or altering syntax.
func (syntax *Syntax) Select(s *schema.Schema, cursor int, operation string) (*Document, error) {
	if s == nil {
		return nil, fmt.Errorf("Refresh the endpoint schema first")
	}
	if syntax.err != nil {
		return nil, syntax.err
	}
	syntax.index.Do(syntax.indexSource)
	if syntax.indexErr != nil {
		return nil, syntax.indexErr
	}
	d := &Document{Text: syntax.Text, Schema: s, AST: syntax.AST, tokens: syntax.tokens, braces: syntax.braces}
	if syntax.AST == nil {
		d.Root = &Row{Key: "query", Label: "Query", TypeName: s.QueryType.Name, Type: s.Type(s.QueryType.Name)}
		return d, nil
	}
	parsed := syntax.AST
	for _, op := range parsed.Operations {
		_, end := d.bounds(op.SelectionSet)
		if cursor >= op.Position.Start && cursor <= end+1 {
			d.Operation = op
			break
		}
	}
	for _, f := range parsed.Fragments {
		_, end := d.bounds(f.SelectionSet)
		if cursor >= f.Position.Start && cursor <= end+1 {
			d.Fragment = f
			break
		}
	}
	if d.Operation == nil {
		for _, op := range parsed.Operations {
			if op.Name == operation && operation != "" {
				d.Operation = op
				break
			}
		}
	}
	if d.Operation == nil && len(parsed.Operations) == 1 {
		d.Operation = parsed.Operations[0]
	}
	if d.Fragment != nil {
		f := d.Fragment
		d.Root = &Row{Key: "fragment:" + f.Name, Label: "fragment " + f.Name, Fragment: f.Name, TypeName: f.TypeCondition, Type: s.Type(f.TypeCondition), Set: f.SelectionSet}
		return d, nil
	}
	if d.Operation == nil {
		return nil, fmt.Errorf("Place the cursor inside an operation or select an operation")
	}
	op := d.Operation
	ref := s.QueryType
	label := "Query"
	if op.Operation == ast.Mutation {
		ref = s.MutationType
		label = "Mutation"
	}
	if op.Operation == ast.Subscription {
		ref = s.SubscriptionType
		label = "Subscription"
	}
	if ref == nil {
		return nil, fmt.Errorf("Schema has no %s root", op.Operation)
	}
	if op.Name != "" {
		label = op.Name
	}
	d.Root = &Row{Key: string(op.Operation) + ":" + op.Name, Label: label, TypeName: ref.Name, Type: s.Type(ref.Name), Set: op.SelectionSet}
	return d, nil
}
func (d *Document) bounds(set ast.SelectionSet) (int, int) {
	if len(set) == 0 {
		return -1, -1
	}
	first := set[0].GetPosition().Start
	best := -1
	end := -1
	for open, close := range d.braces {
		if open < first && close >= first && open > best {
			best, end = open, close
		}
	}
	return best, end
}
func (d *Document) Rows(parent *Row) []*Row {
	var rows []*Row
	if parent.Argument != nil {
		return rows
	}
	if parent.Field != nil {
		for i := range parent.Field.Args {
			a := &parent.Field.Args[i]
			rows = append(rows, &Row{Key: parent.Key + "/@" + a.Name, Label: a.Name, Argument: a, Type: d.Schema.Type(a.Type.Named()), TypeName: a.Type.Named(), Parent: parent, Path: appendPath(parent.Path, "@"+a.Name)})
		}
	}
	typ := parent.Type
	if typ == nil {
		return rows
	}
	set := parent.Set
	if parent.Selection != nil {
		set = parent.Selection.SelectionSet
	}
	for i := range typ.Fields {
		f := &typ.Fields[i]
		found := false
		for _, selection := range set {
			if selected, ok := selection.(*ast.Field); ok && selected.Name == f.Name {
				rows = append(rows, d.fieldRow(parent, f, selected))
				found = true
			}
		}
		if !found {
			rows = append(rows, d.fieldRow(parent, f, nil))
		}
	}
	// A union has no ordinary fields; __typename remains a valid starter selection.
	if typ.Kind == "OBJECT" || typ.Kind == "UNION" || typ.Kind == "INTERFACE" {
		f := &schema.Field{Name: "__typename", Type: schema.TypeRef{Kind: "SCALAR", Name: "String"}}
		var selected *ast.Field
		for _, sel := range set {
			if field, ok := sel.(*ast.Field); ok && field.Name == f.Name {
				selected = field
			}
		}
		rows = append(rows, d.fieldRow(parent, f, selected))
	}
	for index, sel := range set {
		switch sel := sel.(type) {
		case *ast.InlineFragment:
			name := sel.TypeCondition
			if name == "" {
				name = typ.Name
			}
			part := inlinePart(set, index, typ.Name)
			key := parent.Key + "/" + part
			rows = append(rows, &Row{Key: key, Label: "... on " + name, TypeName: name, Type: d.Schema.Type(name), Set: sel.SelectionSet, Parent: parent, Path: appendPath(parent.Path, part), State: Partial})
		case *ast.FragmentSpread:
			if frag := d.AST.Fragments.ForName(sel.Name); frag != nil {
				rows = append(rows, &Row{Key: parent.Key + "/..." + frag.Name, Label: "..." + frag.Name, Fragment: frag.Name, Spread: sel, TypeName: frag.TypeCondition, Type: d.Schema.Type(frag.TypeCondition), Set: frag.SelectionSet, Parent: parent, Path: appendPath(parent.Path, "..."+frag.Name), State: Full})
			}
		}
	}
	// Offer reusable fragments without recursively exposing cycles.
	if d.AST != nil {
		for _, frag := range d.AST.Fragments {
			exists := false
			for r := parent; r != nil; r = r.Parent {
				if r.Fragment == frag.Name {
					exists = true
				}
			}
			for _, row := range rows {
				if row.Fragment == frag.Name {
					exists = true
				}
			}
			compatible := frag.TypeCondition == typ.Name
			for _, p := range typ.PossibleTypes {
				if p.Name == frag.TypeCondition {
					compatible = true
				}
			}
			if t := d.Schema.Type(frag.TypeCondition); t != nil {
				for _, p := range t.PossibleTypes {
					if p.Name == typ.Name {
						compatible = true
					}
				}
			}
			if !exists && compatible {
				rows = append(rows, &Row{Key: parent.Key + "/..." + frag.Name, Label: "..." + frag.Name, Fragment: frag.Name, TypeName: frag.TypeCondition, Type: d.Schema.Type(frag.TypeCondition), Set: frag.SelectionSet, Parent: parent, Path: appendPath(parent.Path, "..."+frag.Name)})
			}
		}
	}

	// Expose concrete type branches even before an inline fragment exists.
	for _, possible := range typ.PossibleTypes {
		exists := false
		for _, r := range rows {
			if r.Field == nil && r.Argument == nil && r.TypeName == possible.Name {
				exists = true
			}
		}
		if !exists {
			rows = append(rows, &Row{Key: parent.Key + "/..." + possible.Name, Label: "... on " + possible.Name, TypeName: possible.Name, Type: d.Schema.Type(possible.Name), Parent: parent, Path: appendPath(parent.Path, "..."+possible.Name)})
		}
	}
	return rows
}

// Inline fragment identity uses sibling occurrence, not source positions, so
// adding variables or selections before it does not lose tree focus/expansion.
func inlinePart(set ast.SelectionSet, index int, fallback string) string {
	f := set[index].(*ast.InlineFragment)
	name := f.TypeCondition
	if name == "" {
		name = fallback
	}
	occurrence := 0
	for _, sel := range set[:index] {
		if previous, ok := sel.(*ast.InlineFragment); ok && previous.TypeCondition == f.TypeCondition {
			occurrence++
		}
	}
	return fmt.Sprintf("...%s:%d", name, occurrence)
}
func appendPath(path []string, part string) []string {
	p := append([]string(nil), path...)
	return append(p, part)
}
func (d *Document) fieldRow(parent *Row, f *schema.Field, selected *ast.Field) *Row {
	label := f.Name
	key := f.Name
	if selected != nil && selected.Alias != selected.Name {
		label = selected.Alias + ": " + f.Name
		key = selected.Alias
	}
	row := &Row{Key: parent.Key + "/" + key, Label: label, TypeName: f.Type.Named(), Type: d.Schema.Type(f.Type.Named()), Field: f, Selection: selected, Parent: parent, Path: appendPath(parent.Path, key)}
	if selected != nil {
		row.State = Full
		if row.Type != nil && len(row.Type.Fields) > 0 {
			for _, f := range row.Type.Fields {
				found := false
				for _, sel := range selected.SelectionSet {
					if child, ok := sel.(*ast.Field); ok && child.Name == f.Name {
						found = true
						break
					}
				}
				if !found {
					row.State = Partial
					break
				}
			}
		}
	}
	return row
}

// CursorPath identifies the exact nested selection at the cursor, including aliases.
func (d *Document) CursorPath(cursor int) []string {
	var walk func(ast.SelectionSet, []string, string) []string
	walk = func(set ast.SelectionSet, path []string, typeName string) []string {
		_, closing := d.bounds(set)
		for i, sel := range set {
			start := d.selectionStart(sel)
			end := closing
			if i+1 < len(set) {
				end = d.selectionStart(set[i+1])
			}
			if cursor < start || cursor >= end {
				continue
			}
			switch f := sel.(type) {
			case *ast.Field:
				p := appendPath(path, f.Alias)
				if len(f.SelectionSet) > 0 {
					open, close := d.bounds(f.SelectionSet)
					if cursor > open && cursor <= close {
						nextType := typeName
						if typ := d.Schema.Type(typeName); typ != nil {
							for _, field := range typ.Fields {
								if field.Name == f.Name {
									nextType = field.Type.Named()
									break
								}
							}
						}
						return walk(f.SelectionSet, p, nextType)
					}
				}
				return p
			case *ast.InlineFragment:
				name := f.TypeCondition
				if name == "" {
					name = typeName
				}
				return walk(f.SelectionSet, appendPath(path, inlinePart(set, i, typeName)), name)
			case *ast.FragmentSpread:
				return appendPath(path, "..."+f.Name)
			}
		}
		return path
	}
	return walk(d.Root.Set, nil, d.Root.TypeName)
}

type edit struct {
	start, end int
	text       string
}

func apply(text string, edits []edit) string {
	r := []rune(text)
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	for _, e := range edits {
		r = append(append(append([]rune(nil), r[:e.start]...), []rune(e.text)...), r[e.end:]...)
	}
	return string(r)
}

// Fragment AST positions point to the name/type after the spread token.
// Include the token when finding source boundaries so adjacent edits preserve it.
func (d *Document) selectionStart(sel ast.Selection) int {
	start := sel.GetPosition().Start
	if _, field := sel.(*ast.Field); field {
		return start
	}
	for i := len(d.tokens) - 1; i >= 0; i-- {
		token := d.tokens[i]
		if token.Pos.Start > start {
			continue
		}
		if token.Kind == lexer.Spread {
			return token.Pos.Start
		}
		if token.Pos.Start < start && token.Kind != lexer.Name {
			break
		}
	}
	return start
}
func (d *Document) end(sel ast.Selection, set ast.SelectionSet) int {
	_, limit := d.bounds(set)
	for i, s := range set {
		if s == sel && i+1 < len(set) {
			limit = d.selectionStart(set[i+1])
		}
	}
	end := sel.GetPosition().End
	for _, t := range d.tokens {
		if t.Pos.Start >= sel.GetPosition().Start && t.Pos.Start < limit {
			end = t.Pos.End
		}
	}
	return end
}
func (d *Document) indent(close int) string {
	r := []rune(d.Text)
	start := close
	for start > 0 && r[start-1] != '\n' {
		start--
	}
	prefix := string(r[start:close])
	if strings.TrimSpace(prefix) != "" {
		return ""
	}
	return prefix
}

// Toggle returns one source edit and any new required-variable placeholders.
// Existing variable values and unrelated operations are never replaced.
func (d *Document) Toggle(row *Row, variables string) (string, string, error) {
	if row != nil && row.Fragment != "" {
		return d.toggleSpread(row, variables)
	}
	if row == nil || row.Field == nil {
		return "", "", fmt.Errorf("Choose a field to add or remove")
	}
	if d.sharedFragmentParent(row.Parent) {
		return "", "", fmt.Errorf("Shared fragment: open its definition in Query to edit it explicitly")
	}
	if row.Selection != nil {
		parent := row.Parent
		set := parent.Set
		if parent.Selection != nil {
			set = parent.Selection.SelectionSet
		}
		replacement := ""
		if len(set) == 1 {
			replacement = "__typename"
		}
		text := apply(d.Text, []edit{{row.Selection.Position.Start, d.end(row.Selection, set), replacement}})
		if _, err := parser.ParseQuery(&ast.Source{Input: text}); err != nil {
			return "", "", err
		}
		return text, variables, nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal([]byte(variables), &values); err != nil || values == nil || !strings.HasPrefix(strings.TrimSpace(variables), "{") {
		return "", "", fmt.Errorf("Variables must be a valid JSON object before composing")
	}
	defs := map[string]string{}
	varChanged := false
	render := func(item *Row) string {
		args := []string{}
		for _, arg := range item.Field.Args {
			if arg.Type.Kind != "NON_NULL" || arg.DefaultValue != nil {
				continue
			}
			base := strings.Join(appendPath(item.Path, arg.Name), "_")
			base = strings.NewReplacer("...", "", "/", "_", ":", "_").Replace(base)
			name := base
			for n := 2; ; n++ {
				_, used := values[name]
				if _, exists := defs[name]; exists {
					used = true
				}
				if d.Operation != nil {
					for _, v := range d.Operation.VariableDefinitions {
						if v.Variable == name {
							used = true
						}
					}
				}
				if !used {
					break
				}
				name = fmt.Sprintf("%s%d", base, n)
			}
			defs[name] = arg.Type.String()
			args = append(args, arg.Name+": $"+name)
			values[name] = json.RawMessage("null")
			varChanged = true
		}
		text := item.Field.Name
		if len(args) > 0 {
			text += "(" + strings.Join(args, ", ") + ")"
		}
		return text
	}
	selection := render(row)
	if row.Type != nil && (row.Type.Kind == "OBJECT" || row.Type.Kind == "INTERFACE" || row.Type.Kind == "UNION") {
		selection += " { __typename }"
	}
	parent := row.Parent
	for parent != nil {
		if parent.Field != nil && parent.Selection == nil {
			selection = render(parent) + " { " + selection + " }"
			parent = parent.Parent
			continue
		}
		if parent.Parent != nil && parent.Field == nil && parent.Fragment == "" && len(parent.Set) == 0 {
			selection = "... on " + parent.TypeName + " { " + selection + " }"
			parent = parent.Parent
			continue
		}
		break
	}
	if parent == nil {
		return "", "", fmt.Errorf("No selection target")
	}
	set := parent.Set
	if parent.Selection != nil {
		set = parent.Selection.SelectionSet
	}
	edits := []edit{}
	if d.AST == nil {
		header := "query"
		if len(defs) > 0 {
			header += "(" + definitionText(defs) + ")"
		}
		text := header + " {\n  " + selection + "\n}\n"
		raw := variables
		if varChanged {
			b, _ := json.MarshalIndent(values, "", "  ")
			raw = string(b) + "\n"
		}
		return text, raw, nil
	}
	_, close := d.bounds(set)
	if close < 0 {
		return "", "", fmt.Errorf("Expand a selected parent before adding this field")
	}
	indent := d.indent(close)
	edits = append(edits, edit{close, close, "\n" + indent + "  " + selection + "\n" + indent})
	if len(defs) > 0 {
		if d.Fragment != nil || withinFragment(parent) {
			return "", "", fmt.Errorf("Add required arguments in the query editor when composing a shared fragment")
		}
		if d.Operation == nil {
			return "", "", fmt.Errorf("Choose the owning operation for required arguments")
		}
		edits = append(edits, d.variableEdit(defs))
	}
	text := apply(d.Text, edits)
	if _, err := parser.ParseQuery(&ast.Source{Input: text}); err != nil {
		return "", "", fmt.Errorf("Composer edit rejected: %w", err)
	}
	raw := variables
	if varChanged {
		b, _ := json.MarshalIndent(values, "", "  ")
		raw = string(b) + "\n"
	}
	return text, raw, nil
}
func (d *Document) toggleSpread(row *Row, variables string) (string, string, error) {
	if row.Parent == nil || d.sharedFragmentParent(row.Parent) {
		return "", "", fmt.Errorf("Open the shared fragment definition in Query to edit it explicitly")
	}
	parent := row.Parent
	set := parent.Set
	if parent.Selection != nil {
		set = parent.Selection.SelectionSet
	}
	_, close := d.bounds(set)
	if close < 0 {
		return "", "", fmt.Errorf("Select the parent field before adding a fragment")
	}
	e := edit{close, close, "\n" + d.indent(close) + "  ..." + row.Fragment + "\n" + d.indent(close)}
	if row.Spread != nil {
		replacement := ""
		if len(set) == 1 {
			replacement = "__typename"
		}
		e = edit{d.selectionStart(row.Spread), d.end(row.Spread, set), replacement}
	}
	text := apply(d.Text, []edit{e})
	if _, err := parser.ParseQuery(&ast.Source{Input: text}); err != nil {
		return "", "", err
	}
	return text, variables, nil
}

// A spread's children belong to its definition, even when browsed from a
// different fragment. Only an explicit cursor in that definition grants ownership.
func (d *Document) sharedFragmentParent(row *Row) bool {
	for row != nil {
		if row.Fragment != "" && (d.Fragment == nil || row.Fragment != d.Fragment.Name) {
			return true
		}
		row = row.Parent
	}
	return false
}
func withinFragment(row *Row) bool {
	for row != nil {
		if row.Fragment != "" {
			return true
		}
		row = row.Parent
	}
	return false
}
func definitionText(defs map[string]string) string {
	names := make([]string, 0, len(defs))
	for n := range defs {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := []string{}
	for _, n := range names {
		parts = append(parts, "$"+n+": "+defs[n])
	}
	return strings.Join(parts, ", ")
}
func (d *Document) variableEdit(defs map[string]string) edit {
	op := d.Operation
	open, _ := d.bounds(op.SelectionSet)
	headerEnd := op.Position.Start
	index := 0
	for index < len(d.tokens) && d.tokens[index].Pos.Start < op.Position.Start {
		index++
	}
	if index >= len(d.tokens) || d.tokens[index].Kind == lexer.BraceL {
		return edit{open, open, "query(" + definitionText(defs) + ") "}
	}
	headerEnd = d.tokens[index].Pos.End
	index++
	if op.Name != "" && index < len(d.tokens) && d.tokens[index].Kind == lexer.Name {
		headerEnd = d.tokens[index].Pos.End
		index++
	}
	if index < len(d.tokens) && d.tokens[index].Kind == lexer.ParenL {
		depth := 0
		for _, token := range d.tokens[index:] {
			if token.Kind == lexer.ParenL {
				depth++
			}
			if token.Kind == lexer.ParenR {
				depth--
				if depth == 0 {
					return edit{token.Pos.Start, token.Pos.Start, ", " + definitionText(defs)}
				}
			}
		}
	}
	return edit{headerEnd, headerEnd, "(" + definitionText(defs) + ")"}
}

// SetArgument changes only this field's argument list, accepting a GraphQL value.
func (d *Document) SetArgument(row *Row, value string) (string, error) {
	if row == nil || row.Argument == nil || row.Parent == nil || row.Parent.Selection == nil {
		return "", fmt.Errorf("Select the field before editing its arguments")
	}
	if d.sharedFragmentParent(row.Parent) {
		return "", fmt.Errorf("Open the shared fragment definition in Query to edit its arguments")
	}
	if _, err := parser.ParseQuery(&ast.Source{Input: "{ f(a: " + value + ") }"}); err != nil {
		return "", fmt.Errorf("Enter a GraphQL value such as \"IN\", 10, true or $variable")
	}
	f := row.Parent.Selection
	parts := []string{}
	found := false
	for _, a := range f.Arguments {
		if a.Name == row.Argument.Name {
			parts = append(parts, a.Name+": "+value)
			found = true
		} else {
			parts = append(parts, a.Name+": "+a.Value.String())
		}
	}
	if !found {
		parts = append(parts, row.Argument.Name+": "+value)
	}
	start, end := f.Position.End, f.Position.End
	seenName := false
	for i, t := range d.tokens {
		if t.Pos.Start < f.Position.Start {
			continue
		}
		if t.Kind == lexer.Name {
			end = t.Pos.End
			start = end
			if seenName || f.Alias == f.Name {
				if i+1 < len(d.tokens) && d.tokens[i+1].Kind == lexer.ParenL {
					depth := 0
					start = d.tokens[i+1].Pos.Start
					for _, p := range d.tokens[i+1:] {
						if p.Kind == lexer.ParenL {
							depth++
						}
						if p.Kind == lexer.ParenR {
							depth--
							if depth == 0 {
								end = p.Pos.End
								break
							}
						}
					}
				}
				break
			}
			seenName = true
		}
	}
	text := apply(d.Text, []edit{{start, end, "(" + strings.Join(parts, ", ") + ")"}})
	if _, err := parser.ParseQuery(&ast.Source{Input: text}); err != nil {
		return "", err
	}
	return text, nil
}
