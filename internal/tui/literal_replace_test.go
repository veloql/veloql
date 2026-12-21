package tui

import (
	"strings"
	"testing"
)

// The rule settle and the quit follow for a Normal or Visual mode that
// reports blocking: an Escape is safe after a count, a prefix or an operator,
// and is the replacement character after r and a literal or digraph key.
func TestLiteralReplacePending(t *testing.T) {
	for _, c := range []struct {
		keys string
		want string
	}{
		{"r ctrl+v", "ctrl+v"},
		{"g r ctrl+q", "ctrl+q"},
		{"v l r ctrl+shift+v", "ctrl+shift+v"},
		{"r ctrl+k", "ctrl+k"},
		{"r ctrl+k e", "ctrl+k"},
		{"r ctrl+v 1 2", "ctrl+v"},
		{"r ctrl+v u 1 2 3", "ctrl+v"},
		{"r ctrl+v U 1 2 3 4 5 6 7", "ctrl+v"},
		{"r ctrl+v x 4", "ctrl+v"},
		{"r ctrl+v o 7", "ctrl+v"},
		{"r ctrl+k ctrl+v", "ctrl+k"},
		{"", ""},
		{"3", ""},
		{"ctrl+v 3", ""},         // a count in Visual block mode
		{"f ctrl+k", ""},         // a find: Escape cancels it, no edit
		{"r a 3", ""},            // the replace is done; a count
		{"r ctrl+v a 3", ""},     // Ctrl-V took a; a count
		{"r ctrl+k e : 3", ""},   // the digraph is done; a count
		{"r ctrl+v 1 2 3 4", ""}, // the code ended after three digits
		{"r ctrl+v x 4 1 3", ""}, // after two hex digits
		{"d ctrl+v", ""},         // a forced blockwise operator
		{"r ctrl+v u 1 2 3 4 5 6 7 8 9", ""},
	} {
		keys := strings.Fields(c.keys)
		if got := literalReplacePending(keys); got != c.want {
			t.Errorf("literalReplacePending(%q) = %q, want %q", c.keys, got, c.want)
		}
	}
}
