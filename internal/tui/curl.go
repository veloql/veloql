package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/veloql/veloql/internal/client"
	"github.com/veloql/veloql/internal/core"
	ed "github.com/veloql/veloql/internal/editor"
)

// U15: cURL export and import. Export keeps {{templates}} unresolved, so the
// command carries no resolved secret. Import accepts only -X, -H, -d, --data
// and --data-raw with a JSON body holding a "query" string; anything else is
// an error and makes no tab.

// curlRequest is an imported command.
type curlRequest struct {
	method, url, query, variables, operation string
	headers                                  map[string]string
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// curlCommand is the request as a send makes it: the default headers, then
// the tab's, and the body (or, for GET, the URL parameters) a send uses.
func curlCommand(method, endpoint, query, variables, operation, headersText string) (string, error) {
	vars, err := parseEditorVariables(variables)
	if err != nil {
		return "", err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, vars); err != nil {
		return "", err
	}
	headers := client.DefaultHeaders(method)
	own, err := parseEditorHeaders(headersText)
	if err != nil {
		return "", err
	}
	for name, values := range own {
		headers[name] = values
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	parts := []string{"curl -X POST " + shellQuote(endpoint)}
	if method == "GET" {
		parts[0] = "curl -G " + shellQuote(endpoint)
	}
	for _, name := range names {
		for _, value := range headers[name] {
			parts = append(parts, "-H "+shellQuote(name+": "+value))
		}
	}
	if method == "GET" {
		parts = append(parts, "--data-urlencode "+shellQuote("query="+query), "--data-urlencode "+shellQuote("variables="+compact.String()))
		if operation != "" {
			parts = append(parts, "--data-urlencode "+shellQuote("operationName="+operation))
		}
	} else {
		var body bytes.Buffer
		encoder := json.NewEncoder(&body)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(struct {
			Query     string          `json:"query"`
			Variables json.RawMessage `json:"variables"`
			Operation string          `json:"operationName,omitempty"`
		}{query, compact.Bytes(), operation}); err != nil {
			return "", err
		}
		parts = append(parts, "--data-raw "+shellQuote(strings.TrimSuffix(body.String(), "\n")))
	}
	return strings.Join(parts, " \\\n  "), nil
}

// shellWords splits text as a POSIX shell would for the quoting a cURL
// command uses: single and double quotes and backslashes. A backslash before
// a line break continues the line; a backslash and a space that start a word
// are a line break that a one-line paste turned into a space.
func shellWords(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	flush := func() {
		if inWord {
			words = append(words, word.String())
		}
		word.Reset()
		inWord = false
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
		case c == '\\':
			if i+1 >= len(text) {
				word.WriteByte(c)
				inWord = true
				continue
			}
			next := text[i+1]
			i++
			if next == '\n' || (!inWord && (next == ' ' || next == '\t')) {
				flush()
				continue
			}
			word.WriteByte(next)
			inWord = true
		case c == '$' && i+1 < len(text) && text[i+1] == '\'':
			// Bash's $'...' quoting, which browsers use for bodies with
			// special characters.
			n, err := ansiCQuoted(text[i+2:], &word)
			if err != nil {
				return nil, err
			}
			i += 1 + n
			inWord = true
		case c == '\'':
			end := strings.IndexByte(text[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("A quote is not closed")
			}
			word.WriteString(text[i+1 : i+1+end])
			i += end + 1
			inWord = true
		case c == '"':
			inWord = true
			closed := false
			for i++; i < len(text); i++ {
				if text[i] == '"' {
					closed = true
					break
				}
				if text[i] == '\\' && i+1 < len(text) && strings.IndexByte("$`\"\\\n", text[i+1]) >= 0 {
					i++
					if text[i] == '\n' {
						continue
					}
				}
				word.WriteByte(text[i])
			}
			if !closed {
				return nil, errors.New("A quote is not closed")
			}
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	flush()
	return words, nil
}

// parseCurl reads a cURL command for import.
// ansiCQuoted decodes the body of a $'...' word (text starts after the
// opening quote) into word and returns how many bytes it used, closing quote
// included. Escapes follow Bash; an unknown one keeps its backslash.
func ansiCQuoted(text string, word *strings.Builder) (int, error) {
	hex := func(s string, max int) (rune, int) {
		n, v := 0, rune(0)
		for n < max && n < len(s) {
			d := strings.IndexByte("0123456789abcdef", byte(unicode.ToLower(rune(s[n]))))
			if d < 0 {
				break
			}
			v, n = v*16+rune(d), n+1
		}
		return v, n
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '\'' {
			return i + 1, nil
		}
		if c != '\\' || i+1 >= len(text) {
			word.WriteByte(c)
			continue
		}
		i++
		switch e := text[i]; e {
		case 'n':
			word.WriteByte('\n')
		case 'r':
			word.WriteByte('\r')
		case 't':
			word.WriteByte('\t')
		case 'a':
			word.WriteByte('\a')
		case 'b':
			word.WriteByte('\b')
		case 'f':
			word.WriteByte('\f')
		case 'v':
			word.WriteByte('\v')
		case 'e', 'E':
			word.WriteByte(0x1b)
		case '\\', '\'', '"', '?':
			word.WriteByte(e)
		case 'x', 'u', 'U':
			max := map[byte]int{'x': 2, 'u': 4, 'U': 8}[e]
			v, n := hex(text[i+1:], max)
			if n == 0 {
				word.WriteByte('\\')
				word.WriteByte(e)
				continue
			}
			if e == 'x' {
				word.WriteByte(byte(v))
			} else {
				word.WriteRune(v)
			}
			i += n
		default:
			if e >= '0' && e <= '7' {
				v, n := 0, 0
				for n < 3 && i+n < len(text) && text[i+n] >= '0' && text[i+n] <= '7' {
					v, n = v*8+int(text[i+n]-'0'), n+1
				}
				word.WriteByte(byte(v))
				i += n - 1
				continue
			}
			word.WriteByte('\\')
			word.WriteByte(e)
		}
	}
	return 0, errors.New("A quote is not closed")
}

func parseCurl(text string) (curlRequest, error) {
	words, err := shellWords(text)
	if err != nil {
		return curlRequest{}, err
	}
	if len(words) == 0 || words[0] != "curl" {
		return curlRequest{}, errors.New("The command must start with curl")
	}
	req := curlRequest{method: "POST", variables: "{}"}
	body, hasBody := "", false
	get := false                   // -G: the request goes in the URL
	encoded := map[string]string{} // --data-urlencode name=value
	for i := 1; i < len(words); i++ {
		word := words[i]
		value := func() (string, error) {
			if i+1 >= len(words) {
				return "", fmt.Errorf("%s needs a value", word)
			}
			i++
			return words[i], nil
		}
		switch word {
		case "-X":
			method, err := value()
			if err != nil {
				return curlRequest{}, err
			}
			if method = strings.ToUpper(method); !slices.Contains(requestMethods[:], method) {
				return curlRequest{}, fmt.Errorf("Method %s is not supported; use POST or GET", method)
			}
			req.method = method
		case "-H":
			header, err := value()
			if err != nil {
				return curlRequest{}, err
			}
			name, val, ok := strings.Cut(header, ":")
			if name = strings.TrimSpace(name); !ok || name == "" {
				return curlRequest{}, fmt.Errorf("Header %q must be \"Name: value\"", header)
			}
			if req.headers == nil {
				req.headers = map[string]string{}
			}
			req.headers[name] = strings.TrimSpace(val)
		case "--compressed":
			// Asks for a compressed response; the request is the same.
		case "-G", "--get":
			get = true
		case "--data-urlencode":
			field, err := value()
			if err != nil {
				return curlRequest{}, err
			}
			name, val, ok := strings.Cut(field, "=")
			if !ok || !slices.Contains([]string{"query", "variables", "operationName"}, name) {
				return curlRequest{}, fmt.Errorf("--data-urlencode %q: use query=, variables= or operationName=", field)
			}
			if _, dup := encoded[name]; dup {
				return curlRequest{}, fmt.Errorf("--data-urlencode sets %s twice", name)
			}
			encoded[name] = val
		case "-d", "--data", "--data-raw":
			if hasBody {
				return curlRequest{}, errors.New("The command has more than one body")
			}
			if body, err = value(); err != nil {
				return curlRequest{}, err
			}
			hasBody = true
		default:
			if strings.HasPrefix(word, "-") {
				return curlRequest{}, fmt.Errorf("Unsupported option %s", word)
			}
			if req.url != "" {
				return curlRequest{}, errors.New("The command has more than one URL")
			}
			if !strings.HasPrefix(word, "http://") && !strings.HasPrefix(word, "https://") {
				return curlRequest{}, errors.New("The URL must start with http:// or https://")
			}
			req.url = word
		}
	}
	if req.url == "" {
		return curlRequest{}, errors.New("The command has no URL")
	}
	if len(encoded) > 0 || get {
		// A GET export: -G with --data-urlencode fields, no JSON body.
		if !get {
			return curlRequest{}, errors.New("--data-urlencode needs -G")
		}
		if hasBody {
			return curlRequest{}, errors.New("-G takes --data-urlencode fields, not a JSON body")
		}
		query, ok := encoded["query"]
		if !ok {
			return curlRequest{}, errors.New("-G needs --data-urlencode query=")
		}
		fields := map[string]interface{}{"query": query}
		if v, ok := encoded["variables"]; ok {
			fields["variables"] = json.RawMessage(v)
		}
		if v, ok := encoded["operationName"]; ok {
			fields["operationName"] = v
		}
		data, err := json.Marshal(fields)
		if err != nil {
			return curlRequest{}, errors.New(`"variables" must be a JSON object`)
		}
		body, hasBody = string(data), true
		req.method = "GET"
	}
	if !hasBody {
		return curlRequest{}, errors.New("The command has no body")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		return curlRequest{}, errors.New("The body must be JSON")
	}
	if err := json.Unmarshal(fields["query"], &req.query); err != nil || fields["query"] == nil {
		return curlRequest{}, errors.New(`The body needs a "query" string`)
	}
	if raw := fields["variables"]; raw != nil && string(raw) != "null" {
		var compact bytes.Buffer
		if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) || json.Compact(&compact, raw) != nil {
			return curlRequest{}, errors.New(`"variables" must be a JSON object`)
		}
		req.variables = compact.String()
	}
	if raw := fields["operationName"]; raw != nil && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req.operation); err != nil {
			return curlRequest{}, errors.New(`"operationName" must be a string`)
		}
	}
	return req, nil
}

// importCurl writes req's documents for a new tab, then adds the tab to the
// current workspace and selects it. A write failure adds no tab.
func (m *Model) importCurl(req curlRequest) error {
	p := m.neovimEditor
	if p == nil || p.root == "" {
		return errors.New("The editor is not ready")
	}
	w := m.current()
	workspaceID, tabID := w.ID, ""
	var err error
	if workspaceID == "" {
		if workspaceID, err = duplicateID(); err != nil {
			return err
		}
	}
	if tabID, err = duplicateID(); err != nil {
		return err
	}
	dir := filepath.Join(p.root, "workspaces", workspaceID, tabID)
	var variables bytes.Buffer
	if err := json.Indent(&variables, []byte(req.variables), "", "  "); err != nil {
		return err
	}
	headers, err := json.MarshalIndent(req.headers, "", "  ")
	if err != nil {
		return err
	}
	if req.headers == nil {
		headers = []byte("{}")
	}
	query := req.query
	if !strings.HasSuffix(query, "\n") {
		query += "\n"
	}
	err = os.MkdirAll(dir, 0o700)
	for name, text := range map[string]string{"query.graphql": query, "variables.json": variables.String() + "\n", "headers.json": string(headers) + "\n"} {
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir) // only the new tab's own directory
		return err
	}
	w.ID = workspaceID
	name := req.operation
	if name == "" {
		name = "Imported request"
	}
	m.State.Apply(core.Action{Kind: core.Create, Region: tabs, Name: name})
	w.Tabs[w.Active].ID = tabID
	r := m.request()
	r.url.SetValue(req.url)
	r.method = slices.Index(requestMethods[:], req.method)
	m.focus = tabs
	m.MarkSessionDirty()
	m.reveal()
	return nil
}

// startImportCurl opens the import prompt.
func (m *Model) startImportCurl() tea.Cmd {
	cmd := m.startNameTarget("import-curl", contextMenu{kind: tabs, index: m.current().Active, workspace: m.State.Active})
	if p := m.namePrompt(); p != nil {
		p.input.CharLimit = 0 // a command and its body
		p.input.Placeholder = "Paste a cURL command"
	}
	return cmd
}

// commitImportCurl imports the prompt's command, or shows why it cannot.
func (m *Model) commitImportCurl(p *namePrompt) {
	req, err := parseCurl(p.input.Value())
	if err == nil {
		err = m.importCurl(req)
	}
	if err != nil {
		p.err = err.Error()
		p.focus = 0
		p.input.Focus()
		return
	}
	m.closeOverlay(p)
	m.status = "Imported as a new tab"
}

// copyAsCurl copies the current request as a cURL command, its
// {{templates}} unresolved.
func (m *Model) copyAsCurl() {
	p, r := m.neovimEditor, m.request()
	if p == nil || p.client == nil || r.disposed {
		m.status = "Request editor unavailable"
		return
	}
	if err := m.ensureEditorFile(); err != nil {
		m.status = err.Error()
		return
	}
	if m.refuseEditorEdit("Copy as cURL") {
		return
	}
	documents, err := p.readSendDocuments(r.queryPath)
	if err != nil {
		m.status = err.Error()
		return
	}
	r.updateOperations(documents["query"])
	operation := ""
	if r.operation >= 0 && r.operation < len(r.operations) {
		operation = r.operations[r.operation]
	}
	command, err := curlCommand(requestMethods[r.method], r.url.Value(), documents["query"], documents["variables"], operation, documents["headers"])
	if err != nil {
		m.status = err.Error()
		return
	}
	var system bool
	if err := p.client.Call(ed.FnCopyText, &system, command+"\n"); err != nil {
		m.status = err.Error()
		return
	}
	m.status = "Copied as cURL"
	if !system {
		m.status = "Copied as cURL to the editor register; no system clipboard"
	}
}

// openRequestHistory shows the tab's request history.
func (m *Model) openRequestHistory() {
	r := m.request()
	s := &sheet{}
	s.add(sheetSpan{"No requests sent from this tab yet.", ""})
	if r.queryPath != "" && m.neovimEditor != nil {
		// The documents as they are now tell which sends used them.
		documents, err := m.neovimEditor.readRequestDocuments(r.queryPath)
		if err != nil {
			m.status = err.Error()
			return
		}
		s = requestHistorySheet(filepath.Dir(r.queryPath), hashText(documents["query"]), hashText(documents["variables"]), time.Now())
	}
	m.openSheet("request-history.txt", "Request history · "+cleanName(m.current().Tabs[m.current().Active].Name), s)
}
