package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/veloql/veloql/internal/client"
	"github.com/veloql/veloql/internal/composer"
	"github.com/veloql/veloql/internal/environment"
)

// requestFlags change a saved request, or make an ad hoc one, for one run.
type requestFlags struct {
	url, method, operation    string
	query, queryFile          string
	variables, variablesFile  string
	headers                   repeated
	env                       string
	noEnv                     bool
	timeout                   int
	setURL, setMethod, setEnv bool
	setOperation              bool
	setQuery, setVariables    bool
}

func (r *requestFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&r.url, "url", "", "endpoint (may use {{name}} references); required without TARGET")
	fs.StringVar(&r.method, "method", "", "POST or GET (default: the tab's, or POST)")
	fs.StringVar(&r.operation, "operation", "", "operation to run when Query has several (default: the tab's, or the first)")
	fs.StringVar(&r.query, "query", "", "Query text, replacing the tab's")
	fs.StringVar(&r.queryFile, "query-file", "", "read Query from a file, or - for stdin")
	fs.StringVar(&r.variables, "variables", "", "Variables as a JSON object, replacing the tab's")
	fs.StringVar(&r.variablesFile, "variables-file", "", "read Variables from a file, or - for stdin")
	fs.Var(&r.headers, "H", "header 'Name: value', added to or replacing the tab's; repeatable")
	fs.StringVar(&r.env, "env", "", "environment to resolve {{name}} with (default: the workspace's)")
	fs.BoolVar(&r.noEnv, "no-env", false, "resolve with no environment")
	fs.IntVar(&r.timeout, "timeout", 0, "request timeout in seconds (default: the environment's $timeoutSeconds, or 30)")
}

// visited records which flags were given, since "" is a valid value for some.
func (r *requestFlags) visited(fs *flag.FlagSet) {
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "url":
			r.setURL = true
		case "method":
			r.setMethod = true
		case "operation":
			r.setOperation = true
		case "query", "query-file":
			r.setQuery = true
		case "variables", "variables-file":
			r.setVariables = true
		case "env", "no-env":
			r.setEnv = true
		}
	})
}

// request is a request before environment resolution: what the tab saved,
// with the flags applied.
type request struct {
	tab                         *tab
	method, endpoint, operation string
	query, variables, headers   string
	environment                 string
	operationFlag               bool
	timeout                     time.Duration
}

// resolved is a request ready to send.
type resolved struct {
	request
	endpoint, variables string
	headers             http.Header
	operations          []string
}

func readInput(e *env, text, file string) (string, error) {
	if file == "" {
		return text, nil
	}
	if text != "" {
		return "", fmt.Errorf("give text or a file, not both")
	}
	if file == "-" {
		data, err := io.ReadAll(e.stdin)
		return string(data), err
	}
	data, err := os.ReadFile(file)
	return string(data), err
}

// build combines the target (or none) and the flags.
func build(e *env, s *session, target string, f *requestFlags) (*request, error) {
	r := &request{method: "POST", variables: "{}", headers: "{}"}
	if target != "" {
		t, err := s.find(target)
		if err != nil {
			return nil, err
		}
		docs, err := t.documents(s.root)
		if err != nil {
			return nil, err
		}
		r.tab, r.method, r.endpoint, r.operation = &t, t.method, t.url, t.operation
		r.query, r.variables, r.headers = docs["query"], docs["variables"], docs["headers"]
		r.environment = t.workspace.Environment
	} else if !f.setURL {
		return nil, fmt.Errorf("name a TARGET, or give --url and --query for an ad hoc request")
	}
	if f.setURL {
		r.endpoint = f.url
	}
	if f.setMethod {
		r.method = strings.ToUpper(strings.TrimSpace(f.method))
		if !slices.Contains(methods[:], r.method) {
			return nil, fmt.Errorf("--method must be POST or GET")
		}
	}
	if f.setOperation {
		r.operation, r.operationFlag = f.operation, true
	}
	if f.setQuery {
		text, err := readInput(e, f.query, f.queryFile)
		if err != nil {
			return nil, fmt.Errorf("query: %w", err)
		}
		r.query = text
	}
	if f.setVariables {
		text, err := readInput(e, f.variables, f.variablesFile)
		if err != nil {
			return nil, fmt.Errorf("variables: %w", err)
		}
		r.variables = text
	}
	if f.queryFile == "-" && f.variablesFile == "-" {
		return nil, fmt.Errorf("only one of --query-file and --variables-file can read stdin")
	}
	if len(f.headers) > 0 {
		text, err := overrideHeaders(r.headers, f.headers)
		if err != nil {
			return nil, err
		}
		r.headers = text
	}
	if f.noEnv {
		r.environment = ""
	} else if f.setEnv {
		r.environment = f.env
	}
	if f.timeout < 0 || f.timeout > 600 {
		return nil, fmt.Errorf("--timeout must be from 1 to 600 seconds")
	}
	r.timeout = time.Duration(f.timeout) * time.Second
	if strings.TrimSpace(r.query) == "" {
		return nil, fmt.Errorf("Query is empty; give --query or --query-file")
	}
	return r, nil
}

// overrideHeaders sets each "Name: value" in the Headers document, replacing
// a header of the same name in any case.
func overrideHeaders(text string, flags []string) (string, error) {
	if _, err := client.ParseHeaders(text); err != nil {
		return "", err
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(text), &values); err != nil {
		return "", err
	}
	for _, h := range flags {
		name, value, ok := strings.Cut(h, ":")
		name = strings.TrimSpace(name)
		if !ok || !client.ValidHeaderName(name) {
			return "", fmt.Errorf("-H %q: give a header as 'Name: value'", h)
		}
		for existing := range values {
			if strings.EqualFold(existing, name) {
				delete(values, existing)
			}
		}
		values[name] = strings.TrimSpace(value)
	}
	data, err := json.Marshal(values)
	return string(data), err
}

// resolve applies the environment and picks the operation, as Send does.
func (s *session) resolve(r *request) (*resolved, error) {
	values, err := s.environmentValues(r.environment)
	if err != nil {
		return nil, err
	}
	if r.timeout == 0 {
		r.timeout = environment.RequestTimeout(values)
	}
	if strings.TrimSpace(r.endpoint) == "" {
		return nil, fmt.Errorf("the request has no endpoint; give --url")
	}
	endpoint, variables, headerText, err := environment.ResolveRequestInputs(r.endpoint, r.variables, r.headers, values)
	if err != nil {
		return nil, err
	}
	headers, err := client.ParseHeaders(headerText)
	if err != nil {
		return nil, err
	}
	out := &resolved{request: *r, endpoint: endpoint, variables: variables, headers: headers}
	out.operations = composer.ParseSyntax(r.query).OperationNames()
	switch {
	case slices.Contains(out.operations, r.operation):
	case r.operationFlag && r.operation != "":
		return nil, fmt.Errorf("Query has no operation %q; it has: %s", r.operation, strings.Join(out.operations, ", "))
	case len(out.operations) > 0:
		out.operation = out.operations[0]
	default:
		out.operation = ""
	}
	return out, nil
}

// effectiveHeaders are the headers sent: the defaults, then the request's.
func (r *resolved) effectiveHeaders() http.Header {
	h := client.DefaultHeaders(r.method)
	for name, values := range r.headers {
		h[name] = values
	}
	return h
}

func flatHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for name, values := range h {
		out[name] = strings.Join(values, ", ")
	}
	return out
}

// --- list ---

func runList(e *env, args []string) int {
	var c common
	fs := newFlags(e, "list", "", &c)
	positional, code, ok := parse(fs, args)
	if !ok {
		return code
	}
	if len(positional) > 0 {
		return e.failf(exitUsage, "list takes no arguments")
	}
	s, err := openSession(c.state)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	all, envErr := s.environments()
	names := environment.Names(all)
	type tabJSON struct {
		Target    string `json:"target"`
		Name      string `json:"name"`
		ID        string `json:"id,omitempty"`
		Active    bool   `json:"active,omitempty"`
		Method    string `json:"method"`
		URL       string `json:"url"`
		Operation string `json:"operation,omitempty"`
	}
	type workspaceJSON struct {
		Name        string    `json:"name"`
		ID          string    `json:"id,omitempty"`
		Active      bool      `json:"active,omitempty"`
		Environment string    `json:"environment,omitempty"`
		Tabs        []tabJSON `json:"tabs"`
	}
	var workspaces []workspaceJSON
	for _, t := range s.tabs() {
		if len(workspaces) == 0 || workspaces[len(workspaces)-1].Name != t.workspace.Name || workspaces[len(workspaces)-1].ID != t.workspace.ID {
			workspaces = append(workspaces, workspaceJSON{Name: t.workspace.Name, ID: t.workspace.ID, Active: t.workspace == &s.state.Workspaces[s.state.Active], Environment: t.workspace.Environment})
		}
		w := &workspaces[len(workspaces)-1]
		w.Tabs = append(w.Tabs, tabJSON{t.target(), t.tab.Name, t.tab.ID, t.active, t.method, t.url, t.operation})
	}
	if c.json {
		out := map[string]any{"session": s.path, "workspaces": workspaces, "environments": names}
		if s.state.Fresh {
			out["fresh"] = true
		}
		if envErr != nil {
			out["environments_error"] = envErr.Error()
		}
		e.printJSON(out)
		return exitOK
	}
	if s.state.Fresh {
		fmt.Fprintf(e.stdout, "No session at %s yet; the TUI creates it.\n", s.path)
	}
	for _, w := range workspaces {
		line := w.Name
		if w.Environment != "" {
			line += "  (env " + w.Environment + ")"
		}
		fmt.Fprintln(e.stdout, line)
		for _, t := range w.Tabs {
			mark := " "
			if t.Active {
				mark = "*"
			}
			url := t.URL
			if url == "" {
				url = "(no endpoint)"
			}
			extra := ""
			if t.Operation != "" {
				extra = "  " + t.Operation
			}
			fmt.Fprintf(e.stdout, "%s %s  %s %s%s\n", mark, t.Target, t.Method, url, extra)
		}
	}
	if envErr != nil {
		fmt.Fprintf(e.stdout, "Environments: %v\n", envErr)
	} else if len(names) > 0 {
		fmt.Fprintf(e.stdout, "Environments: %s\n", strings.Join(names, ", "))
	}
	return exitOK
}

// --- show ---

func runShow(e *env, args []string) int {
	var c common
	var resolvedFlag bool
	fs := newFlags(e, "show", "", &c)
	fs.BoolVar(&resolvedFlag, "resolved", false, "apply the environment: resolved endpoint, Variables and the headers sent (may print secrets)")
	var f requestFlags
	f.register(fs)
	positional, code, ok := parse(fs, args)
	if !ok {
		return code
	}
	f.visited(fs)
	if len(positional) != 1 {
		return e.failf(exitUsage, "show takes one TARGET")
	}
	s, err := openSession(c.state)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	r, err := build(e, s, positional[0], &f)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	out := map[string]any{
		"target": r.tab.target(), "workspace": r.tab.workspace.Name, "tab": r.tab.tab.Name,
		"environment": r.environment, "method": r.method, "url": r.endpoint, "operation": r.operation,
		"operations": composer.ParseSyntax(r.query).OperationNames(),
		"query":      r.query, "variables": r.variables, "headers": r.headers,
	}
	if resolvedFlag {
		res, err := s.resolve(r)
		if err != nil {
			return e.failf(exitUsage, "%v", err)
		}
		out["url"], out["operation"], out["variables"] = res.endpoint, res.operation, res.variables
		out["headers"] = flatHeaders(res.effectiveHeaders())
		out["timeout_seconds"] = int(res.timeout / time.Second)
	}
	if c.json {
		e.printJSON(out)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Target:      %s\n", out["target"])
	fmt.Fprintf(e.stdout, "Environment: %s\n", orNone(r.environment))
	fmt.Fprintf(e.stdout, "Request:     %s %s\n", out["method"], out["url"])
	if ops := out["operations"].([]string); len(ops) > 1 {
		fmt.Fprintf(e.stdout, "Operation:   %s (of %s)\n", orNone(out["operation"].(string)), strings.Join(ops, ", "))
	}
	fmt.Fprintf(e.stdout, "\n# Query\n%s\n", strings.TrimRight(r.query, "\n"))
	fmt.Fprintf(e.stdout, "\n# Variables\n%s\n", strings.TrimRight(fmt.Sprint(out["variables"]), "\n"))
	if h, ok := out["headers"].(map[string]string); ok {
		names := make([]string, 0, len(h))
		for name := range h {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintln(e.stdout, "\n# Headers")
		for _, name := range names {
			fmt.Fprintf(e.stdout, "%s: %s\n", name, h[name])
		}
	} else {
		fmt.Fprintf(e.stdout, "\n# Headers\n%s\n", strings.TrimRight(r.headers, "\n"))
	}
	return exitOK
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// --- send ---

// sendHTTPClient has no timeout of its own: each request's context has one.
var sendHTTPClient = &http.Client{}

func runSend(e *env, args []string) int {
	var c common
	fs := newFlags(e, "send", "", &c)
	var f requestFlags
	f.register(fs)
	var head bool
	fs.BoolVar(&head, "i", false, "print the status line and response headers before the body")
	positional, code, ok := parse(fs, args)
	if !ok {
		return code
	}
	f.visited(fs)
	if len(positional) > 1 {
		return e.failf(exitUsage, "send takes at most one TARGET")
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
	res, err := s.resolve(r)
	if err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	if _, err := client.ParseVariables(res.variables); err != nil {
		return e.failf(exitUsage, "%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), res.timeout)
	defer cancel()
	started := time.Now()
	status, rawHead, body, err := client.Perform(ctx, sendHTTPClient, res.method, res.endpoint, res.query, res.variables, res.operation, res.headers)
	var data []byte
	if err == nil {
		data, err = io.ReadAll(body)
		body.Close()
	}
	elapsed := time.Since(started)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("no response within %s", res.timeout)
	}
	statusCode := 0
	if fields := strings.Fields(status); len(fields) > 0 {
		statusCode, _ = strconv.Atoi(fields[0])
	}
	graphqlErrors := countGraphQLErrors(data)
	failed := err != nil || statusCode < 200 || statusCode > 299 || graphqlErrors > 0
	if c.json {
		out := map[string]any{
			"ok": !failed, "duration_ms": elapsed.Milliseconds(),
			"request": map[string]any{"method": res.method, "url": res.endpoint, "operation": res.operation, "environment": res.environment},
		}
		if res.tab != nil {
			out["request"].(map[string]any)["target"] = res.tab.target()
		}
		if err != nil {
			out["error"] = err.Error()
		}
		if status != "" {
			out["status"], out["status_code"] = status, statusCode
			out["headers"] = parseHead(rawHead)
			out["graphql_errors"] = graphqlErrors
			if json.Valid(data) {
				out["body"] = json.RawMessage(data)
			} else {
				out["body_text"] = string(data)
			}
		}
		e.printJSON(out)
	} else {
		if head && rawHead != "" {
			fmt.Fprintf(e.stdout, "%s\n", rawHead)
		}
		e.stdout.Write(data)
		if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
			fmt.Fprintln(e.stdout)
		}
		if err != nil {
			fmt.Fprintf(e.stderr, "veloql: %v\n", err)
		} else {
			summary := fmt.Sprintf("%s in %d ms", status, elapsed.Milliseconds())
			if graphqlErrors > 0 {
				summary += fmt.Sprintf(", %d GraphQL error(s)", graphqlErrors)
			}
			fmt.Fprintf(e.stderr, "veloql: %s\n", summary)
		}
	}
	if failed {
		return exitFailed
	}
	return exitOK
}

// countGraphQLErrors is the length of a response's top-level "errors".
func countGraphQLErrors(data []byte) int {
	var body struct {
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(data, &body) != nil {
		return 0
	}
	return len(body.Errors)
}

// parseHead turns Perform's header lines into a map, values joined.
func parseHead(head string) map[string]string {
	out := map[string]string{}
	lines := strings.Split(strings.TrimRight(head, "\n"), "\n")
	for _, line := range lines[min(1, len(lines)):] {
		if name, value, ok := strings.Cut(line, ": "); ok {
			if previous, seen := out[name]; seen {
				value = previous + ", " + value
			}
			out[name] = value
		}
	}
	return out
}
