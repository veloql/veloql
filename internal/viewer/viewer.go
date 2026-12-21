// Package viewer prepares a response body for VeloQL's read-only Response
// buffer. Go pretty-prints the body once, so no stored line is
// huge; Neovim then loads the stored file natively, with no undo, swap file,
// autocommands, filetype or syntax, and highlights only the visible lines.
package viewer

import (
	"bytes"
	"encoding/json"
)

// Indent is the indentation of each nesting level in a pretty-printed body.
const Indent = "  "

// Pretty is the body as the Response buffer shows it: indented JSON, keeping
// key order and every number's spelling, or the body unchanged when it is not
// valid JSON. json reports which.
func Pretty(body []byte) (text []byte, isJSON bool) {
	var out bytes.Buffer
	out.Grow(len(body) + len(body)/4)
	if err := json.Indent(&out, body, "", Indent); err != nil {
		return body, false
	}
	return out.Bytes(), true
}
