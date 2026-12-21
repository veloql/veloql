package gql

import (
	"errors"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
)

// Diagnostic is an LSP diagnostic.
type Diagnostic struct {
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
	Source   string `json:"source"`
	Message  string `json:"message"`
}

const severityError = 1

// Diagnose reports a syntax error, or, when the document parses and schema
// is not nil, every validation error against the schema.
func Diagnose(schema *ast.Schema, text string) []Diagnostic {
	doc, err := parser.ParseQuery(&ast.Source{Input: text})
	if err != nil {
		var e *gqlerror.Error
		if errors.As(err, &e) {
			return []Diagnostic{diagnostic(text, e)}
		}
		return []Diagnostic{{Severity: severityError, Source: "graphql", Message: err.Error()}}
	}
	out := []Diagnostic{}
	if schema == nil {
		return out
	}
	for _, e := range validator.ValidateWithRules(schema, doc, nil) {
		out = append(out, diagnostic(text, e))
	}
	return out
}

// diagnostic places an error on the word at its location, or on one
// character when no word starts there.
func diagnostic(text string, e *gqlerror.Error) Diagnostic {
	d := Diagnostic{Severity: severityError, Source: "graphql", Message: e.Message}
	if len(e.Locations) == 0 {
		return d
	}
	start := runeColumnOffset(text, e.Locations[0].Line, e.Locations[0].Column)
	end := start
	for end < len(text) && isNameChar(text[end]) {
		end++
	}
	if end == start && end < len(text) && text[end] != '\n' {
		_, size := decodeRune(text[end:])
		end += size
	}
	d.Range = Range{Start: PositionAt(text, start), End: PositionAt(text, end)}
	return d
}
