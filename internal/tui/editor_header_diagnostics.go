package tui

import (
	"errors"

	ed "github.com/veloql/veloql/internal/editor"
)

type editorHeaderSnapshot struct {
	Buffer   int    `msgpack:"buffer"`
	Revision int    `msgpack:"revision"`
	Text     string `msgpack:"text"`
}

// validateEditorHeaderDiagnostics snapshots a loaded header buffer and tags the
// result with its native revision. The guarded apply discards stale results and
// never loads a closed buffer. Send uses the same authoritative Go parser.
func (m *Model) validateEditorHeaderDiagnostics(path string) error {
	p := m.neovimEditor
	if p == nil || p.client == nil {
		return nil
	}
	var snapshot editorHeaderSnapshot
	if err := p.client.Call(ed.FnHeaderSnapshot, &snapshot, path); err != nil {
		return err
	}
	if snapshot.Buffer == 0 {
		return nil
	}
	return m.publishEditorHeaderDiagnostics(path, snapshot)
}

func (m *Model) publishEditorHeaderDiagnostics(path string, snapshot editorHeaderSnapshot) error {
	message, line, column := "", 0, 0
	if _, err := parseEditorHeaders(snapshot.Text); err != nil {
		message = err.Error()
		var diagnostic *headerValidationError
		if errors.As(err, &diagnostic) {
			line, column = diagnostic.Line-1, diagnostic.Column-1
		}
	}
	return m.neovimEditor.client.Call(ed.FnSetHeaderDiagnostics, nil, snapshot.Buffer, path, snapshot.Revision, message, line, column)
}
