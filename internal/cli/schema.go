package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/validator"

	"github.com/veloql/veloql/internal/client"
	"github.com/veloql/veloql/internal/composer"
	"github.com/veloql/veloql/internal/environment"
	"github.com/veloql/veloql/internal/gql"
	"github.com/veloql/veloql/schema"
)

// loadSchema reads the request's schema from the cache the TUI shares, or
// introspects the endpoint and caches it. The cache key is the endpoint and
// the headers introspection sends, as in Composer.
func (s *session) loadSchema(r *resolved, refresh bool) (*schema.Schema, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	return composer.LoadSchema(ctx, filepath.Join(s.root, "schema-cache"), r.endpoint, mergedIntrospectionHeaders(r), refresh, nil)
}

func readCachedSchema(path string) (*schema.Schema, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("no cached schema for this endpoint and headers; run without --offline once")
	}
	if err != nil {
		return nil, err
	}
	return schema.Parse(data)
}

// schemaRequest resolves only what introspection needs: the endpoint and the
// headers. Query may be empty.
func schemaRequest(e *env, s *session, target string, f *requestFlags) (*resolved, error) {
	if !f.setQuery {
		f.query, f.setQuery = "{ __typename }", true
	}
	r, err := build(e, s, target, f)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.query) == "" {
		r.query = "{ __typename }"
	}
	values, err := s.environmentValues(r.environment)
	if err != nil {
		return nil, err
	}
	if r.timeout == 0 {
		r.timeout = environment.RequestTimeout(values)
	}
	endpoint, err := environment.ResolveText(r.endpoint, values)
	if err != nil {
		return nil, fmt.Errorf("Endpoint: %w", err)
	}
	if strings.TrimSpace(endpoint) == "" {
		return nil, fmt.Errorf("the request has no endpoint; give --url")
	}
	if _, err := client.ParseHeaders(r.headers); err != nil {
		return nil, err
	}
	headerText, err := environment.ResolveJSON(r.headers, values, false)
	if err != nil {
		return nil, fmt.Errorf("Headers: %w", err)
	}
	headers, err := client.ParseHeaders(headerText)
	if err != nil {
		return nil, err
	}
	return &resolved{request: *r, endpoint: endpoint, headers: headers}, nil
}

func runSchema(e *env, args []string) int {
	var c common
	fs := newFlags(e, "schema", "", &c)
	var f requestFlags
	f.register(fs)
	var typeName string
	var refresh bool
	fs.StringVar(&typeName, "type", "", "print only this type (Query, Mutation, or any named type)")
	fs.BoolVar(&refresh, "refresh", false, "introspect again instead of using the cached schema")
	positional, code, ok := parse(fs, args)
	if !ok {
		return code
	}
	f.visited(fs)
	if len(positional) > 1 {
		return e.failf(exitUsage, "schema takes at most one TARGET")
	}
	s, err := openSession(c.state)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	target := ""
	if len(positional) == 1 {
		target = positional[0]
	}
	r, err := schemaRequest(e, s, target, &f)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	sc, cached, err := s.loadSchema(r, refresh)
	if err != nil {
		return e.failf(exitFailed, "introspect %s: %v", r.endpoint, err)
	}
	if typeName != "" {
		name := typeName
		switch strings.ToLower(typeName) {
		case "query":
			name = rootName(sc.QueryType, typeName)
		case "mutation":
			name = rootName(sc.MutationType, typeName)
		case "subscription":
			name = rootName(sc.SubscriptionType, typeName)
		}
		t := sc.Type(name)
		if t == nil {
			return e.failf(exitUsage, "the schema has no type %q", typeName)
		}
		if c.json {
			e.printJSON(t)
			return exitOK
		}
		sdl, _ := sc.TypeSDL(name)
		fmt.Fprint(e.stdout, sdl)
		return exitOK
	}
	if c.json {
		e.printJSON(map[string]any{"endpoint": r.endpoint, "cached": cached, "sdl": sc.SDL()})
		return exitOK
	}
	fmt.Fprint(e.stdout, sc.SDL())
	return exitOK
}

func rootName(ref *schema.TypeRef, fallback string) string {
	if ref == nil {
		return fallback
	}
	return ref.Name
}

// problem is one thing check found.
type problem struct {
	Document string `json:"document"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Message  string `json:"message"`
}

func runCheck(e *env, args []string) int {
	var c common
	fs := newFlags(e, "check", "", &c)
	var f requestFlags
	f.register(fs)
	var refresh, offline bool
	fs.BoolVar(&refresh, "refresh", false, "introspect again instead of using the cached schema")
	fs.BoolVar(&offline, "offline", false, "use only the cached schema; never introspect")
	positional, code, ok := parse(fs, args)
	if !ok {
		return code
	}
	f.visited(fs)
	if len(positional) > 1 {
		return e.failf(exitUsage, "check takes at most one TARGET")
	}
	if offline && refresh {
		return e.failf(exitUsage, "--offline and --refresh contradict each other")
	}
	s, err := openSession(c.state)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	target := ""
	if len(positional) == 1 {
		target = positional[0]
	}
	r, err := build(e, s, target, &f)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	var problems []problem
	var schemaErr error
	res, err := s.resolve(r)
	if err != nil {
		problems = append(problems, problem{Document: "request", Message: err.Error()})
	}
	var sc *ast.Schema
	if res != nil {
		if _, err := client.ParseVariables(res.variables); err != nil {
			problems = append(problems, problem{Document: "variables", Message: err.Error()})
		}
		sc, schemaErr = s.checkSchema(res, refresh, offline)
	} else {
		schemaErr = fmt.Errorf("the request did not resolve")
	}
	for _, d := range gql.Diagnose(sc, r.query) {
		line, column := lineColumn(r.query, d.Range.Start)
		problems = append(problems, problem{Document: "query", Line: line, Column: column, Message: d.Message})
	}
	if sc != nil && res != nil && len(problems) == 0 {
		problems = append(problems, checkVariables(sc, res)...)
	}
	if c.json {
		out := map[string]any{"ok": len(problems) == 0, "problems": problems, "schema_checked": sc != nil}
		if problems == nil {
			out["problems"] = []problem{}
		}
		if res != nil {
			out["operation"] = res.operation
		}
		if schemaErr != nil {
			out["schema_error"] = schemaErr.Error()
		}
		e.printJSON(out)
	} else {
		for _, p := range problems {
			if p.Line > 0 {
				fmt.Fprintf(e.stdout, "%s:%d:%d: %s\n", p.Document, p.Line, p.Column, p.Message)
			} else {
				fmt.Fprintf(e.stdout, "%s: %s\n", p.Document, p.Message)
			}
		}
		if schemaErr != nil {
			fmt.Fprintf(e.stderr, "veloql: checked syntax only; schema: %v\n", schemaErr)
		}
		if len(problems) == 0 {
			fmt.Fprintln(e.stderr, "veloql: no problems")
		}
	}
	if len(problems) > 0 {
		return exitFailed
	}
	return exitOK
}

// checkSchema loads the schema for validation as gqlparser's AST.
func (s *session) checkSchema(r *resolved, refresh, offline bool) (*ast.Schema, error) {
	var sc *schema.Schema
	var err error
	if offline {
		key, keyErr := composer.CacheKey(r.endpoint, mergedIntrospectionHeaders(r))
		if keyErr != nil {
			return nil, keyErr
		}
		sc, err = readCachedSchema(filepath.Join(s.root, "schema-cache", key+".json"))
	} else {
		sc, _, err = s.loadSchema(r, refresh)
	}
	if err != nil {
		return nil, err
	}
	parsed, gqlErr := gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: sc.SDL()})
	if gqlErr != nil {
		return nil, gqlErr
	}
	return parsed, nil
}

func mergedIntrospectionHeaders(r *resolved) http.Header {
	headers := client.DefaultHeaders("POST")
	for name, values := range r.headers {
		headers[name] = values
	}
	return headers
}

// checkVariables validates Variables against the operation's variable
// definitions: required variables, types and unknown names.
func checkVariables(sc *ast.Schema, r *resolved) []problem {
	// VariableValues needs the document validated against the schema, which
	// fills in each variable's type definition.
	doc, errs := gqlparser.LoadQuery(sc, r.query)
	if len(errs) > 0 {
		return nil
	}
	var op *ast.OperationDefinition
	for _, candidate := range doc.Operations {
		if candidate.Name == r.operation || r.operation == "" {
			op = candidate
			break
		}
	}
	if op == nil {
		return nil
	}
	var vars map[string]any
	if err := json.Unmarshal([]byte(r.variables), &vars); err != nil {
		return nil
	}
	var problems []problem
	if _, err := validator.VariableValues(sc, op, vars); err != nil {
		problems = append(problems, problem{Document: "variables", Message: err.Error()})
	}
	known := map[string]bool{}
	for _, d := range op.VariableDefinitions {
		known[d.Variable] = true
	}
	for name := range vars {
		if !known[name] {
			problems = append(problems, problem{Document: "variables", Message: fmt.Sprintf("operation %s declares no variable $%s", orAnonymous(op.Name), name)})
		}
	}
	return problems
}

func orAnonymous(name string) string {
	if name == "" {
		return "(anonymous)"
	}
	return name
}

// lineColumn is a one-based line and character column for a diagnostic.
func lineColumn(text string, p gql.Position) (int, int) {
	offset := gql.Offset(text, p)
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	return p.Line + 1, utf8.RuneCountInString(text[lineStart:offset]) + 1
}
