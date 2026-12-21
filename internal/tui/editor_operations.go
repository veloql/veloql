package tui

import (
	"slices"

	"github.com/veloql/veloql/internal/composer"
)

// Keep the parser at the analysis boundary so call-budget tests can observe
// both operation discovery and Composer through the same real implementation.
var parseQuerySyntax = composer.ParseSyntax

func (r *requestLayout) querySyntax(text string) *composer.Syntax {
	if r.syntax == nil || r.syntax.Text != text {
		r.syntax = parseQuerySyntax(text)
	}
	return r.syntax
}

// Discover syntax-level operations without schema validation. Strings, comments,
// fragments and nested fields must never manufacture operation names.
func (r *requestLayout) updateOperations(text string) bool {
	if r.operationDocument == text {
		return false
	}
	r.operationDocument = text
	selected := r.savedOperation
	if r.operation >= 0 && r.operation < len(r.operations) {
		selected = r.operations[r.operation]
	}
	r.savedOperation = selected
	operations := r.querySyntax(text).OperationNames()
	if slices.Equal(r.operations, operations) {
		return false
	}
	r.operations = operations
	r.operation = max(0, slices.Index(operations, selected))
	if len(operations) > 0 {
		r.savedOperation = operations[r.operation]
	}
	r.option = r.operation
	r.dropdown = false
	return true
}

func (m *Model) receiveEditorOperations(path, text string) {
	r := m.findRequestByPath(path)
	if r == nil {
		return
	}
	if p := m.neovimEditor; p != nil && r != m.request() {
		if _, resident := p.lifecycle.owners[r]; !resident {
			// A notification queued before eviction cannot reacquire the AST
			// and source bytes that the residency policy just released.
			return
		}
	}
	if !r.updateOperations(text) {
		return
	}
	if r == m.request() && len(r.operations) < 2 && m.contentFocus == actRequestOperation {
		// The selector is gone; its heading stays focused in Query.
		m.setContentFocus(actRequestQuery)
	}
}
