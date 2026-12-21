package tui

import (
	"path/filepath"

	ed "github.com/veloql/veloql/internal/editor"
)

// Paths and the editor read protocol have one owner for Send, introspection,
// previews, and Composer. Returned strings are immutable worker inputs.
func requestDocumentPath(queryPath, name string) string {
	return filepath.Join(filepath.Dir(queryPath), name)
}

func canonicalDocumentPath(path string) string {
	if canonical, err := filepath.EvalSymlinks(path); err == nil {
		return canonical
	}
	return path
}

func (p *neovimEditor) readRequestDocuments(queryPath string) (map[string]string, error) {
	var documents map[string]string
	err := p.client.Call(ed.FnRequestDocuments, &documents, queryPath,
		requestDocumentPath(queryPath, "variables.json"), requestDocumentPath(queryPath, "headers.json"))
	return documents, err
}

// readSendDocuments reads the documents for Send: like readRequestDocuments,
// after any format a blur started for them has landed (bounded in Neovim).
func (p *neovimEditor) readSendDocuments(queryPath string) (map[string]string, error) {
	var documents map[string]string
	err := p.client.Call(ed.FnSendDocuments, &documents, queryPath,
		requestDocumentPath(queryPath, "variables.json"), requestDocumentPath(queryPath, "headers.json"))
	return documents, err
}

// documentPathMemo remembers the last joined path with the inputs that made it.
// Pane synchronization asks for the same paths on every message.
type documentPathMemo struct{ query, generation, name, path string }

// responseDocumentPath is the name of the displayed response's buffer.
func (r *requestLayout) responseDocumentPath() string {
	id := displayedResponseID(r.responseSnapshot)
	if m := &r.responsePath; m.path != "" && m.query == r.queryPath && m.generation == id {
		return m.path
	}
	path := responseBufferName(filepath.Dir(r.queryPath), id)
	r.responsePath = documentPathMemo{r.queryPath, id, "", path}
	return path
}

// inputDocumentPath is the Variables or Headers file beside the query.
func (r *requestLayout) inputDocumentPath(name string) string {
	if m := &r.inputPath; m.path != "" && m.query == r.queryPath && m.name == name {
		return m.path
	}
	path := requestDocumentPath(r.queryPath, name+".json")
	r.inputPath = documentPathMemo{query: r.queryPath, name: name, path: path}
	return path
}
