package gql

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

// Server is the editor's GraphQL language service. Neovim's LSP client
// reaches it in process: each client has a key, and every message is one
// Handle call answered at once, without calling the editor. Diagnostics are
// computed afterwards on a goroutine and sent with notify, which must only
// queue them.
type Server struct {
	notify func(key int, method string, params []byte)

	mu       sync.Mutex
	sessions map[int]*session
	schemas  map[[32]byte]*sharedSchema
}

// sharedSchema is one parsed schema, shared by every client whose schema
// file has the same text.
type sharedSchema struct {
	hash   [32]byte
	schema *ast.Schema
	users  int
}

type session struct {
	mu     sync.Mutex
	schema *sharedSchema
	docs   map[string]*document
}

type document struct {
	text    string
	version int
}

// NewServer returns a language service that sends notifications (published
// diagnostics) with notify.
func NewServer(notify func(key int, method string, params []byte)) *Server {
	return &Server{notify: notify, sessions: map[int]*session{}, schemas: map[[32]byte]*sharedSchema{}}
}

// responseError is an LSP error.
type responseError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

const methodNotFound = -32601

// Handle serves one LSP message from client key. params and the answer are
// JSON; the answer is {"result": ...} or {"error": {...}}. Notifications
// answer {"result": null}.
func (s *Server) Handle(key int, method, params string) (string, error) {
	result, rerr := s.handle(key, method, []byte(params))
	envelope := struct {
		Result interface{}    `json:"result"`
		Error  *responseError `json:"error,omitempty"`
	}{Result: result, Error: rerr}
	out, err := json.Marshal(envelope)
	return string(out), err
}

// decode reads params into v. Neovim encodes an empty table as [], so an
// empty array is an empty object.
func decode(params []byte, v interface{}) error {
	if p := strings.TrimSpace(string(params)); p == "" || p == "[]" || p == "null" {
		return nil
	}
	return json.Unmarshal(params, v)
}

type textDocumentPosition struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position Position `json:"position"`
}

func (s *Server) handle(key int, method string, params []byte) (interface{}, *responseError) {
	switch method {
	case "initialize":
		var p struct {
			RootURI          string `json:"rootUri"`
			RootPath         string `json:"rootPath"`
			WorkspaceFolders []struct {
				URI string `json:"uri"`
			} `json:"workspaceFolders"`
		}
		if err := decode(params, &p); err != nil {
			return nil, &responseError{Code: -32602, Message: err.Error()}
		}
		root := uriPath(p.RootURI)
		if root == "" && len(p.WorkspaceFolders) > 0 {
			root = uriPath(p.WorkspaceFolders[0].URI)
		}
		if root == "" {
			root = p.RootPath
		}
		s.open(key, root)
		return map[string]interface{}{
			"capabilities": map[string]interface{}{
				"positionEncoding": "utf-16",
				"textDocumentSync": map[string]interface{}{"openClose": true, "change": 2},
				"completionProvider": map[string]interface{}{
					"triggerCharacters": []string{"$", "@", "(", ":"},
				},
				"hoverProvider": true,
			},
			"serverInfo": map[string]string{"name": "veloql-graphql"},
		}, nil
	case "shutdown":
		return nil, nil
	case "exit":
		s.close(key)
		return nil, nil
	case "textDocument/didOpen":
		var p struct {
			TextDocument struct {
				URI  string `json:"uri"`
				Text string `json:"text"`
			} `json:"textDocument"`
		}
		if decode(params, &p) == nil {
			s.update(key, p.TextDocument.URI, func(string) string { return p.TextDocument.Text })
		}
		return nil, nil
	case "textDocument/didChange":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			ContentChanges []struct {
				Range *Range `json:"range"`
				Text  string `json:"text"`
			} `json:"contentChanges"`
		}
		if decode(params, &p) == nil {
			s.update(key, p.TextDocument.URI, func(text string) string {
				for _, c := range p.ContentChanges {
					if c.Range == nil {
						text = c.Text
						continue
					}
					start, end := Offset(text, c.Range.Start), Offset(text, c.Range.End)
					if end < start {
						end = start
					}
					text = text[:start] + c.Text + text[end:]
				}
				return text
			})
		}
		return nil, nil
	case "textDocument/didClose":
		var p textDocumentPosition
		if decode(params, &p) == nil {
			if sess := s.session(key); sess != nil {
				sess.mu.Lock()
				delete(sess.docs, p.TextDocument.URI)
				sess.mu.Unlock()
			}
		}
		return nil, nil
	case "textDocument/completion":
		var p textDocumentPosition
		if err := decode(params, &p); err != nil {
			return nil, &responseError{Code: -32602, Message: err.Error()}
		}
		schema, text, ok := s.document(key, p.TextDocument.URI)
		items := []CompletionItem{}
		if ok {
			if found := Complete(schema, text, Offset(text, p.Position)); found != nil {
				items = found
			}
		}
		return map[string]interface{}{"isIncomplete": false, "items": items}, nil
	case "textDocument/hover":
		var p textDocumentPosition
		if err := decode(params, &p); err != nil {
			return nil, &responseError{Code: -32602, Message: err.Error()}
		}
		schema, text, ok := s.document(key, p.TextDocument.URI)
		if !ok {
			return nil, nil
		}
		value := Hover(schema, text, Offset(text, p.Position))
		if value == "" {
			return nil, nil
		}
		return map[string]interface{}{"contents": MarkupContent{Kind: "plaintext", Value: value}}, nil
	}
	if strings.HasPrefix(method, "$/") || method == "initialized" || strings.HasPrefix(method, "workspace/") {
		return nil, nil // notifications this service does not need
	}
	return nil, &responseError{Code: methodNotFound, Message: fmt.Sprintf("veloql-graphql does not support %s", method)}
}

func uriPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	return u.Path
}

// schemaPath is the schema file a project names in .graphqlrc.json, by
// default schema.graphql beside it.
func schemaPath(root string) string {
	name := "schema.graphql"
	if data, err := os.ReadFile(filepath.Join(root, ".graphqlrc.json")); err == nil {
		var config struct {
			Schema string `json:"schema"`
		}
		if json.Unmarshal(data, &config) == nil && config.Schema != "" && !filepath.IsAbs(config.Schema) {
			name = config.Schema
		}
	}
	return filepath.Join(root, name)
}

func (s *Server) open(key int, root string) {
	sess := &session{docs: map[string]*document{}}
	var sdl []byte
	if root != "" {
		sdl, _ = os.ReadFile(schemaPath(root))
	}
	s.mu.Lock()
	if old := s.sessions[key]; old != nil {
		s.release(old)
	}
	if len(sdl) > 0 {
		hash := sha256.Sum256(sdl)
		shared := s.schemas[hash]
		if shared == nil {
			shared = &sharedSchema{hash: hash}
			// A schema that does not load leaves completion empty;
			// syntax diagnostics still work.
			shared.schema, _ = gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: string(sdl)})
			s.schemas[hash] = shared
		}
		shared.users++
		sess.schema = shared
	}
	s.sessions[key] = sess
	s.mu.Unlock()
}

// release drops a session's hold on its schema. The caller holds s.mu.
func (s *Server) release(sess *session) {
	if sess.schema == nil {
		return
	}
	sess.schema.users--
	if sess.schema.users == 0 {
		delete(s.schemas, sess.schema.hash)
	}
	sess.schema = nil
}

func (s *Server) close(key int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess := s.sessions[key]; sess != nil {
		s.release(sess)
		delete(s.sessions, key)
	}
}

func (s *Server) session(key int) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[key]
}

func (s *Server) document(key int, uri string) (*ast.Schema, string, bool) {
	sess := s.session(key)
	if sess == nil {
		return nil, "", false
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	doc := sess.docs[uri]
	if doc == nil {
		return nil, "", false
	}
	var schema *ast.Schema
	if sess.schema != nil {
		schema = sess.schema.schema
	}
	return schema, doc.text, true
}

// update changes a document and diagnoses the new text on a goroutine. Only
// the newest text's diagnostics are sent, in order.
func (s *Server) update(key int, uri string, change func(string) string) {
	sess := s.session(key)
	if sess == nil {
		return
	}
	sess.mu.Lock()
	doc := sess.docs[uri]
	if doc == nil {
		doc = &document{}
		sess.docs[uri] = doc
	}
	doc.text = change(doc.text)
	doc.version++
	version, text := doc.version, doc.text
	var schema *ast.Schema
	if sess.schema != nil {
		schema = sess.schema.schema
	}
	sess.mu.Unlock()
	if s.notify == nil {
		return
	}
	go func() {
		diagnostics := Diagnose(schema, text)
		payload, err := json.Marshal(map[string]interface{}{"uri": uri, "diagnostics": diagnostics})
		if err != nil {
			return
		}
		sess.mu.Lock()
		defer sess.mu.Unlock()
		if current := sess.docs[uri]; current == doc && current.version == version {
			s.notify(key, "textDocument/publishDiagnostics", payload)
		}
	}()
}
