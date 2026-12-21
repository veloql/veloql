package tui

import (
	"context"
	"fmt"
	ed "github.com/veloql/veloql/internal/editor"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/veloql/veloql/internal/composer"
	"github.com/veloql/veloql/schema"
)

type composerState struct {
	activationHeaders             *string
	schemaCancel                  context.CancelFunc
	collapsed, infoCollapsed      bool
	infoSplit                     int
	width                         int
	schema                        *schema.Schema
	key, endpoint, err, editError string
	environmentKey                string
	loading                       bool
	headersDirty                  bool
	generation                    uint64
	syntax                        *composer.Syntax
	document                      *composer.Document
	tree                          *composerList
	treeWidth, treeHeight         int
	expanded                      map[string]bool
	selected                      string
	info                          viewport.Model
	infoText                      string
	text                          string
	line, column                  int
}
type composerSchemaResult struct {
	queryPath     string
	key, endpoint string
	generation    uint64
	schema        *schema.Schema
	cached        bool
	err           error
}
type composerDocuments struct {
	Query, Variables string
	Line, Column     int
}
type composerLabel struct {
	row  *composer.Row
	open bool
}

func (l composerLabel) String() string {
	text := l.row.String()
	// The permanent root heading has no disclosure gutter. Child indentation
	// is supplied separately by the tree and remains unchanged.
	if l.row.Parent == nil {
		return text
	}
	if l.row.Expandable() {
		icon := "› "
		if l.open {
			icon = "⌄ "
		}
		return surface(colors.secondary, colors.background).Render(icon) + text
	}
	// Reserve the same two-cell disclosure slot on leaves as on branches.
	// Otherwise a child's square can line up with its parent's square.
	return "  " + text
}
func composerRow(node *composerNode) *composer.Row {
	if node == nil {
		return nil
	}
	return node.row
}
func newComposerState() *composerState {
	c := &composerState{expanded: map[string]bool{}, info: viewport.New()}
	c.info.KeyMap = viewport.KeyMap{}
	c.info.MouseWheelEnabled = false
	return c
}
func (m *Model) composer() *composerState {
	r := m.request()
	if r.composer == nil {
		r.composer = newComposerState()
	}
	return r.composer
}
func (m *Model) composerWidth() int {
	if !m.composerEnabled {
		return 0
	}
	available := m.width - m.sidebarWidth()
	if available < 54 || m.request().composer != nil && m.request().composer.collapsed {
		return collapsedRequestWidth
	}
	width := min(36, max(24, (available-2)/3))
	if c := m.request().composer; c != nil && c.width > 0 {
		width = c.width
	}
	return min(max(20, width), available-29)
}
func (m *Model) composerSplit() int {
	c := m.composer()
	height := m.height - tabBarHeight - requestToolbarHeight - 2
	if c.infoCollapsed {
		return height - 1
	}
	split := c.infoSplit
	if split == 0 {
		split = height * 3 / 4
	}
	return min(max(4, split), max(4, height-3))
}
func (m *Model) composerAction(action uiAction, index int) tea.Cmd {
	c := m.composer()
	switch action {
	case actRequestComposerToggle:
		c.collapsed = m.composerWidth() > collapsedRequestWidth
		if !c.collapsed && m.width-m.sidebarWidth() < 54 && !m.sidebarCollapsed() {
			m.toggleSidebar()
		}
		return m.setContentFocus(action)
	case actRequestComposer:
		c.collapsed = false
		if m.width-m.sidebarWidth() < 54 && !m.sidebarCollapsed() {
			m.toggleSidebar()
		}
		m.refreshComposerDocument(false)
	case actRequestComposerRefresh:
		m.setContentFocus(action)
		return m.environmentActionCmd("schema")
	case actRequestComposerInfoToggle:
		c.infoCollapsed = !c.infoCollapsed
		c.infoSplit = 0
	}
	return m.setContentFocus(action)
}
func (m *Model) syncComposerSchema(force bool) tea.Cmd {
	if m.quitting {
		return nil
	}
	if p := m.neovimEditor; p != nil && (p.activation.pending || p.active != m.request().queryPath) {
		return nil
	}

	if !m.composerEnabled || m.neovimEditor == nil || m.neovimEditor.client == nil || m.environmentEditorOpen() != nil || m.environmentPickerOpen() != nil {
		return nil
	}
	r, c := m.request(), m.composer()
	// The activation snapshot is valid for this immediate synchronization only.
	// A blank endpoint or focused editor must not retain it across later edits.
	activationHeaders := c.activationHeaders
	c.activationHeaders = nil
	if force || c.headersDirty {
		activationHeaders = nil
	}
	if !force && (m.contentFocus == actRequestUrl || m.focusedEditorPane() == "headers") {
		return nil
	}
	previousKey := c.key
	defer func() {
		if previousKey != "" && (c.key != previousKey || c.schema == nil) {
			m.releaseSchema(previousKey)
		}
	}()
	var endpoint string
	values, err := m.environmentValues()
	if err == nil {
		endpoint, err = resolveComposerEndpoint(r.url.Value(), values)
	}
	if err != nil {
		c.generation++
		c.loading = false
		c.schema = nil
		c.tree = nil
		c.key = ""
		c.err = err.Error()
		if force {
			m.status = c.err
		}
		return nil
	}
	if endpoint == "" {
		if c.endpoint != "" {
			c.schema = nil
			c.tree = nil
			c.endpoint = ""
			c.key = ""
			c.err = ""
			c.generation++
			c.loading = false
		}
		return nil
	}
	environmentKey := ""
	// None has no environment dependency. File revisions must not invalidate an
	// unrelated schema or trigger redundant native header reads.
	if name := m.current().Environment; name != "" {
		environmentKey = fmt.Sprintf("%s:%d:%s", m.environmentsPath(), m.environmentCache.revision, name)
	}
	if !force && c.environmentKey == environmentKey && c.endpoint == endpoint && c.key != "" && !c.headersDirty {
		return nil
	}
	c.headersDirty = false
	var documents map[string]string
	if activationHeaders != nil {
		documents = map[string]string{"headers": *activationHeaders}
	} else {
		documents, err = m.neovimEditor.readRequestDocuments(r.queryPath)
	}
	if err != nil {
		c.err = err.Error()
		return nil
	}
	if _, err := parseEditorHeaders(documents["headers"]); err != nil {
		m.rejectComposerInputs(c, err, force)
		return nil
	}
	resolvedHeaders, err := resolveEnvironmentJSON(documents["headers"], values, false)
	if err != nil {
		m.rejectComposerInputs(c, fmt.Errorf("Headers: %w", err), force)
		return nil
	}
	headers, err := parseEditorHeaders(resolvedHeaders)
	if err != nil {
		m.rejectComposerInputs(c, err, force)
		return nil
	}
	timeout := requestTimeout(values)
	effective := defaultRequestHeaders("POST")
	for name, values := range headers {
		effective[name] = values
	}
	headers = effective
	key, err := composer.CacheKey(endpoint, headers)
	if err != nil {
		if force {
			c.err = err.Error()
			m.status = c.err
		}
		return nil
	}
	// An equivalent spelling shares this key; keep the spelling current so the
	// unchanged check above holds without another native document read.
	c.environmentKey, c.endpoint = environmentKey, endpoint
	if !force && c.key == key {
		return nil
	}
	if c.key != key {
		c.schema = nil
		c.tree = nil
		c.document = nil
		c.selected = ""
		c.expanded = map[string]bool{}
		c.infoText = ""
		c.info.SetContent("")
	}
	c.key, c.err = key, ""
	c.loading = true
	if force {
		m.status = "Refreshing schema…"
	}
	c.generation++
	generation := c.generation
	root := m.neovimEditor.root
	if c.schemaCancel != nil {
		c.schemaCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	c.schemaCancel = cancel
	queryPath := r.queryPath
	shared := m.schemas[key]
	return func() tea.Msg {
		defer cancel()
		if shared != nil && !force {
			return composerSchemaResult{queryPath: queryPath, key: key, endpoint: endpoint, generation: generation, schema: shared, cached: true}
		}
		s, cached, err := composer.LoadSchema(ctx, filepath.Join(root, "schema-cache"), endpoint, headers, force, nil)
		return composerSchemaResult{queryPath: queryPath, key: key, endpoint: endpoint, generation: generation, schema: s, cached: cached, err: err}
	}
}

// resolveComposerEndpoint produces the endpoint schema loading stores. The URL
// source may remain an environment template; compare results with SameEndpoint.
func resolveComposerEndpoint(source string, values map[string]any) (string, error) {
	endpoint, err := resolveEnvironmentText(strings.TrimSpace(source), values)
	if err != nil {
		return "", fmt.Errorf("Endpoint: %w", err)
	}
	return endpoint, nil
}
func (m *Model) composerEndpointMatches(r *requestLayout, endpoint string) bool {
	values, err := m.requestEnvironmentValues(r)
	if err != nil {
		return false
	}
	current, err := resolveComposerEndpoint(r.url.Value(), values)
	return err == nil && composer.SameEndpoint(current, endpoint)
}
func (m *Model) rejectComposerInputs(c *composerState, err error, force bool) {
	c.err = err.Error()
	c.generation++
	c.loading = false
	c.key = ""
	c.schema = nil
	c.tree = nil
	c.document = nil
	if force {
		m.status = c.err
	}
}

func (m *Model) receiveComposerSchema(result composerSchemaResult) {
	owner := m.findRequestByPath(result.queryPath)
	if owner == nil {
		return
	}
	c := owner.composer
	if owner.disposed || c == nil || c.key != result.key || c.generation != result.generation {
		return
	}
	c.loading = false
	if !m.composerEndpointMatches(owner, result.endpoint) {
		// Nothing is resident for this key, so the next sync must load it even if
		// the URL returns to the same endpoint.
		if c.schema == nil {
			c.key = ""
		}
		return
	}
	if result.err != nil {
		c.err = "Schema: " + result.err.Error()
		if m.request() == owner {
			m.status = c.err
		}
		return
	}
	if m.schemas == nil {
		m.schemas = residentSchemas{}
	}
	if shared := m.schemas[result.key]; shared != nil && result.cached {
		result.schema = shared
	}
	m.schemas[result.key] = result.schema
	c.schema = result.schema
	c.err = ""
	c.tree = nil
	dir := filepath.Dir(owner.queryPath)
	if err := atomicWriteFile(filepath.Join(dir, "schema.graphql"), []byte(result.schema.SDL())); err != nil {
		c.err = err.Error()
		return
	}
	if err := createEditorDocument(filepath.Join(dir, ".graphqlrc.json"), `{"schema":"schema.graphql","documents":"query.graphql"}`); err != nil {
		c.err = err.Error()
		return
	}
	if m.neovimEditor != nil && m.neovimEditor.client != nil {
		if err := m.neovimEditor.client.Call(ed.FnSchemaUpdated, nil, owner.queryPath); err != nil {
			c.err = err.Error()
		}
	}
	if m.request() == owner {
		m.refreshComposerDocument(false)
		m.status = "Schema refreshed"
		if result.cached {
			m.status = "Cached schema loaded"
		}
	}
}
func (m *Model) readComposerDocuments() (composerDocuments, error) {
	var docs composerDocuments
	r := m.request()
	if m.neovimEditor == nil || m.neovimEditor.client == nil {
		return docs, fmt.Errorf("Query editor is unavailable")
	}
	err := m.neovimEditor.client.Call(ed.FnComposerDocuments, &docs, r.queryPath, filepath.Join(filepath.Dir(r.queryPath), "variables.json"))
	return docs, err
}
func (m *Model) refreshComposerDocument(follow bool) {
	c := m.composer()
	if c.schema == nil {
		return
	}
	docs, err := m.readComposerDocuments()
	if err != nil {
		c.editError = err.Error()
		return
	}
	m.composerDocument(docs.Query, docs.Line, docs.Column, follow)
}

func (m *Model) composerDocument(text string, line, column int, follow bool) {
	c := m.composer()
	if c.schema == nil {
		return
	}
	syntax := m.request().querySyntax(text)
	c.syntax = syntax
	offset := composer.CursorOffset(text, line, column)
	selected := m.request().savedOperation
	if ops := m.request().operations; len(ops) > 0 && m.request().operation < len(ops) {
		selected = ops[m.request().operation]
	}
	contextOffset := offset
	// A native wheel can displace the caret to keep it visible. When Query does
	// not own focus, preserve its established operation through refresh/formatting.
	if !follow && c.document != nil {
		if selected == "" && c.document.Operation != nil {
			selected = c.document.Operation.Name
		}
		if selected != "" {
			contextOffset = -1
		}
		if c.document.Fragment != nil && syntax.AST != nil {
			for _, fragment := range syntax.AST.Fragments {
				if fragment.Name == c.document.Fragment.Name {
					contextOffset = fragment.Position.Start
					break
				}
			}
		}
	}
	doc, err := syntax.Select(c.schema, contextOffset, selected)
	c.text, c.line, c.column = text, line, column
	if err != nil {
		c.document = nil // A previous valid document must never permit stale mutation.
		c.tree = nil
		c.editError = err.Error()
		return
	}
	changed := c.document == nil || c.document.AST != doc.AST || c.document.Schema != doc.Schema || c.document.Operation != doc.Operation || c.document.Fragment != doc.Fragment || c.tree == nil
	if !changed {
		doc = c.document
	}
	c.document = doc
	c.editError = ""
	c.expanded[doc.Root.Key] = true
	if follow {
		path := doc.CursorPath(offset)
		row := doc.Root
		for _, part := range path {
			if !c.expanded[row.Key] {
				c.expanded[row.Key] = true
				changed = true
			}
			found := false
			for _, child := range doc.Rows(row) {
				if len(child.Path) > 0 && child.Path[len(child.Path)-1] == part {
					row = child
					found = true
					break
				}
			}
			if !found {
				break
			}
		}
		c.selected = row.Key
	}
	if m.composerWidth() == collapsedRequestWidth {
		// Keep analysis and source context current without rendering an invisible
		// tree. A source/context change invalidates its previous presentation.
		if changed || follow {
			c.tree = nil
		}
		return
	}
	if changed {
		m.rebuildComposerTree(true)
	} else if follow {
		for _, node := range c.tree.AllNodes() {
			if row := composerRow(node); row != nil && row.Key == c.selected {
				c.tree.SetYOffset(node.YOffset())
				break
			}
		}
		m.updateComposerInfo()
	}
}

// composerRows are the visible rows of the expanded schema, with full
// labels; pane clipping happens only on visible rows. Past 24 levels or 2,000
// expanded rows a row shows closed: expand nearer the root to browse deeper.
func (m *Model) composerRows() []*composerNode {
	c := m.composer()
	guide := func(last bool) string {
		if last {
			return "  "
		}
		return "│ "
	}
	indenter := surface(colors.divider, colors.background)
	root := c.document.Root
	rows := []*composerNode{{row: root, label: composerLabel{root, c.expanded[root.Key]}.String()}}
	count := 0
	var walk func(*composer.Row, int, string)
	walk = func(row *composer.Row, depth int, ancestors string) {
		if depth >= 24 || count >= 2000 {
			return
		}
		count++
		if !c.expanded[row.Key] {
			return
		}
		children := c.document.Rows(row)
		for i, child := range children {
			last := i == len(children)-1
			rows = append(rows, &composerNode{row: child, label: composerLabel{child, child.Expandable() && c.expanded[child.Key]}.String(), ancestors: ancestors, enumerator: guide(last)})
			if child.Expandable() {
				walk(child, depth+1, ancestors+indenter.Render(guide(last)))
			}
		}
	}
	walk(root, 0, "")
	return rows
}

func (m *Model) rebuildComposerTree(reveal bool) {
	c := m.composer()
	if c.document == nil {
		return
	}
	c.expanded[c.document.Root.Key] = true
	width := max(4, m.composerWidth()-1)
	height := max(1, m.composerSplit()-3)
	oldTop := 0
	if c.tree != nil {
		oldTop = c.tree.ViewportYOffset()
	}
	rows := m.composerRows()
	// Give every full row its cells, independent of pane width. This keeps
	// row offsets stable and avoids restyling during a divider drag.
	renderWidth := 4
	for _, node := range rows {
		depth := 0
		for p := node.row.Parent; p != nil; p = p.Parent {
			depth++
		}
		renderWidth = max(renderWidth, ansi.StringWidth(node.row.String())+depth*2+4)
	}
	text := surface(colors.foreground, colors.background)
	list := newComposerList(rows, renderWidth, height, composerListStyles{
		node: text, root: text.Bold(true), selected: surface(colors.blue, colors.selection),
		enumerator: surface(colors.divider, colors.background), indenter: surface(colors.divider, colors.background),
	})
	for _, node := range rows {
		if node.row.Key == c.selected {
			if node.YOffset() != list.YOffset() {
				list.SetYOffset(node.YOffset())
			}
			break
		}
	}
	if !reveal {
		list.SetViewportYOffset(oldTop)
	}
	c.tree = list
	c.treeWidth, c.treeHeight = width, height
	m.updateComposerInfo()
}

// Resizing changes geometry, not the document or expansion state. Retain the
// list so a divider drag does not rebuild and restyle every schema row.
func (m *Model) resizeComposerTree(width, height int) {
	c := m.composer()
	width = max(4, width)
	top := c.tree.ViewportYOffset()
	c.tree.SetHeight(height)
	c.tree.SetViewportYOffset(top)
	c.treeWidth, c.treeHeight = width, height
}

// Clip the visible viewport, preserving the list's styles, guides and hit rows.
// Resizing now scales with visible cells rather than all expanded schema rows.
func (m *Model) composerTreeView() string {
	c := m.composer()
	lines := strings.Split(c.tree.View(), "\n")
	for i, line := range lines {
		width := c.treeWidth
		if c.tree.ViewportYOffset()+i == 0 {
			width = max(2, width-2)
		}
		contentWidth := ansi.StringWidth(strings.TrimRight(ansi.Strip(line), " "))
		if contentWidth > width {
			lines[i] = ansi.Truncate(line, width, "…")
		} else {
			lines[i] = ansi.Cut(line, 0, width)
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) selectedComposerRow() *composer.Row {
	c := m.composer()
	if c.tree == nil {
		return nil
	}
	return composerRow(c.tree.NodeAtCurrentOffset())
}
func (m *Model) updateComposerInfo() {
	c := m.composer()
	row := m.selectedComposerRow()
	if row == nil {
		return
	}
	c.selected = row.Key
	text := composerInfo(row, c.schema)
	if c.infoText != text {
		c.infoText = text
		c.info.SetContent(text)
		c.info.GotoTop()
	}
}
func (m *Model) editComposerSelection(argument bool) {
	c := m.composer()
	if m.refuseEditorEdit("Composer edit") {
		return
	}
	var pending bool
	if m.neovimEditor != nil {
		if err := m.neovimEditor.client.Call(ed.FnComposerPending, &pending, m.request().queryPath); err != nil {
			m.status = err.Error()
			return
		}
	}
	if pending {
		m.status = "Query edit pending"
		return
	}
	// Schema loading stores the resolved endpoint. Compare the same identity
	// here: the source may still be an environment template such as {{endpoint}}.
	values, err := m.environmentValues()
	if err != nil {
		m.status = err.Error()
		return
	}
	endpoint, err := resolveComposerEndpoint(m.request().url.Value(), values)
	if err != nil {
		m.status = err.Error()
		return
	}
	if c.schema == nil || !composer.SameEndpoint(endpoint, c.endpoint) {
		m.status = "Load the schema for the current endpoint before composing"
		return
	}
	row := m.selectedComposerRow()
	if row == nil {
		return
	}
	docs, err := m.readComposerDocuments()
	if err != nil {
		m.status = err.Error()
		return
	}
	// Re-resolve the selection against live text; asynchronous editor events may
	// still be queued when a pointer press arrives.
	doc, err := m.request().querySyntax(docs.Query).Select(c.schema, composer.CursorOffset(docs.Query, docs.Line, docs.Column), m.request().savedOperation)
	if err != nil {
		m.status = err.Error()
		return
	}
	target := findComposerRow(doc, doc.Root, row.Path)
	if target == nil {
		m.status = "Query changed; select the field again"
		m.refreshComposerDocument(false)
		return
	}
	query, variables := docs.Query, docs.Variables
	if argument {
		if target.Argument == nil {
			return
		}
		if target.Parent.Selection == nil {
			m.status = "Select the field before editing arguments"
			return
		}
		found := false
		for _, a := range target.Parent.Selection.Arguments {
			if a.Name == target.Argument.Name {
				found = true
			}
		}
		if !found {
			value := "null"
			if target.Argument.DefaultValue != nil {
				value = *target.Argument.DefaultValue
			}
			query, err = doc.SetArgument(target, value)
		}
	} else {
		query, variables, err = doc.Toggle(target, variables)
	}
	if err != nil {
		m.status = err.Error()
		return
	}
	var transaction int
	if err = m.neovimEditor.client.Call(ed.FnComposerApply, &transaction, m.request().queryPath, filepath.Join(filepath.Dir(m.request().queryPath), "variables.json"), docs.Query, docs.Variables, query, variables); err != nil {
		m.status = err.Error()
		return
	}
	if transaction == 0 {
		m.status = "Query changed; try again"
		m.refreshComposerDocument(false)
		return
	}
	owner := m.request()
	generation, schema, operation := c.generation, c.schema, owner.savedOperation
	m.status = "Updating query…"
	if m.neovimEditor.composerOwners == nil {
		m.neovimEditor.composerOwners = map[int]string{}
	}
	m.neovimEditor.composerOwners[transaction] = owner.queryPath
	m.neovimEditor.composerCallbacks[transaction] = func() {
		// False for a closed owner as well as a changed endpoint or environment.
		authorized := c.generation == generation && c.schema == schema && owner.savedOperation == operation && m.composerEndpointMatches(owner, endpoint)
		var failure string
		finish := func(m *Model, err error) {
			// Completion for a hidden/closed owner must never reveal or focus another tab.
			if m.request() != owner {
				return
			}
			if err != nil {
				m.status = err.Error()
				return
			}
			if failure != "" {
				m.status = failure
				return
			}
			c.text = ""
			c.expanded[row.Key] = true
			m.refreshComposerDocument(false)
			m.status = "Selection updated"
			if variables != docs.Variables {
				m.status = "Selection added · fill required values in Variables"
			}
			if argument {
				// Reveal the value without taking focus: the keys that follow
				// are still Composer's, never typed into Query. e edits it.
				m.showComposerSource(row.Path, target.Argument.Name, false)
				m.status = "Argument " + target.Argument.Name + " in Query · e edits its value"
			} else if query != docs.Query && !m.showComposerSource(row.Path, "", false) {
				// Removed selections no longer have a new AST position. Reveal the nearest
				// changed line in the formatted document instead of jumping to its root.
				line := docs.Line
				if target.Selection != nil {
					line = target.Selection.Position.Line
				} else if target.Spread != nil {
					line = target.Spread.Position.Line
				}
				if err := m.neovimEditor.client.Call(ed.FnComposerRevealChange, nil, docs.Query, c.document.Text, line, owner.queryPath); err != nil {
					m.status = err.Error()
				}
			}
		}
		p := m.neovimEditor
		err := p.client.CallOrLater(ed.FnComposerCommit, &failure, func(err error) {
			// Handed back behind a pending command, the commit runs after the
			// user's next key: the Composer follows when it has.
			p.reply(func(m *Model) { finish(m, err) })
		}, transaction, authorized)
		if editorHandedBack(err) && m.request() == owner {
			m.status = err.Error()
			return
		}
		finish(m, err)
	}
}

func findComposerRow(doc *composer.Document, row *composer.Row, path []string) *composer.Row {
	for _, part := range path {
		found := false
		for _, child := range doc.Rows(row) {
			if len(child.Path) > 0 && child.Path[len(child.Path)-1] == part {
				row = child
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return row
}
func (m *Model) focusComposerSource(path []string, argument string) {
	m.showComposerSource(path, argument, true)
}

func (m *Model) showComposerSource(path []string, argument string, focus bool) bool {
	c := m.composer()
	if c.document == nil {
		return false
	}
	row := findComposerRow(c.document, c.document.Root, path)
	if row == nil {
		return false
	}
	var pos *ast.Position
	if !focus && row.Fragment != "" && row.Parent != nil && row.Spread == nil {
		return false
	}
	if !focus && row.Spread != nil {
		pos = row.Spread.Position
	} else if row.Fragment != "" && c.document.AST != nil {
		if frag := c.document.AST.Fragments.ForName(row.Fragment); frag != nil {
			pos = frag.Position
		}
	}
	field := row.Selection
	if row.Argument != nil && row.Parent != nil {
		field = row.Parent.Selection
	}
	if field != nil {
		pos = field.Position
	}
	if pos == nil {
		return false
	}
	if argument != "" && field != nil {
		for _, a := range field.Arguments {
			if a.Name == argument {
				pos = a.Value.Position
				break
			}
		}
	}
	if pos == nil {
		return false
	}
	lines := strings.Split(c.document.Text, "\n")
	line := min(max(1, pos.Line), len(lines))
	runes := []rune(lines[line-1])
	col := len(string(runes[:min(max(0, pos.Column-1), len(runes))]))
	if focus {
		m.setContentFocus(actEditorQuery)
	}
	if err := m.neovimEditor.client.Call(ed.FnComposerJump, nil, line, col, focus, m.request().queryPath); err != nil {
		m.status = err.Error()
		return false
	}
	return true
}
func (m *Model) updateComposer(msg tea.Msg) (bool, tea.Cmd) {
	if result, ok := msg.(composerSchemaResult); ok {
		m.receiveComposerSchema(result)
		return true, nil
	}
	if !m.composerEnabled || m.overlayOpen() {
		return false, nil
	}
	c := m.composer()
	g := m.requestGeometry()
	x, width := m.sidebarWidth(), m.composerWidth()
	split := m.composerSplit()
	if mouse, ok := msg.(tea.MouseMsg); ok {
		point := mouse.Mouse()
		if m.resizingRequest != actNone || m.resizingSidebar || m.variablesHeaderPress != nil {
			return false, nil
		}
		if point.X < x || point.X >= x+width || point.Y <= g.y || point.Y >= g.y+g.height {
			return false, nil
		}
		if width == collapsedRequestWidth {
			if _, ok := msg.(tea.MouseClickMsg); ok && point.Button == tea.MouseLeft {
				return true, m.composerAction(actRequestComposerToggle, 0)
			}
			return true, nil
		}
		if wheel, ok := msg.(tea.MouseWheelMsg); ok {
			m.configureComposerViewports()
			delta := 1
			if wheel.Button == tea.MouseWheelUp {
				delta = -1
			}
			if wheel.Button != tea.MouseWheelUp && wheel.Button != tea.MouseWheelDown {
				return true, nil
			}
			if point.Y >= g.y+split+1 {
				c.info.SetYOffset(c.info.YOffset() + delta)
			} else if point.Y >= g.y+1 && point.Y < g.y+split-2 && c.tree != nil {
				c.tree.SetViewportYOffset(c.tree.ViewportYOffset() + delta)
			}
			return true, nil
		}
		if _, ok := msg.(tea.MouseClickMsg); ok && point.Button == tea.MouseLeft {
			if point.Y >= g.y+1 && point.Y < g.y+split-2 {
				m.setContentFocus(actRequestComposer)
				if c.tree == nil {
					return true, nil
				}
				offset := point.Y - g.y - 1 + c.tree.ViewportYOffset()
				for _, node := range c.tree.AllNodes() {
					if node.LineOffset() != offset {
						continue
					}
					row := composerRow(node)
					if row == nil {
						break
					}
					viewLines := strings.Split(m.composerTreeView(), "\n")
					local := point.Y - g.y - 1
					if local >= len(viewLines) {
						break
					}
					plain := ansi.Strip(viewLines[local])
					trim := strings.TrimRight(plain, " ")
					if point.X-x >= ansi.StringWidth(trim) {
						return true, nil
					}
					c.tree.SetYOffset(node.YOffset())
					m.updateComposerInfo()
					runes := []rune(plain)
					col := point.X - x
					if col < len(runes) {
						char := runes[col]
						if row.Parent != nil && row.Expandable() && (char == '›' || char == '⌄') {
							c.expanded[row.Key] = !c.expanded[row.Key]
							m.rebuildComposerTree(true)
						} else if char == '□' || char == '◧' || char == '■' {
							m.editComposerSelection(false)
						}
					}
					break
				}
				return true, nil
			}
			if point.Y >= g.y+split+1 {
				return true, m.setContentFocus(actRequestComposerInfo)
			}
		}
	}
	return false, nil
}

// configureComposerViewports sizes the tree and Info viewports to the current
// Composer geometry; wheel input then changes only their offsets.
func (m *Model) configureComposerViewports() {
	if !m.composerEnabled || m.composerWidth() == collapsedRequestWidth {
		return
	}
	c, g, width, split := m.composer(), m.requestGeometry(), m.composerWidth(), m.composerSplit()
	if c.tree != nil && (c.treeWidth != width-1 || c.treeHeight != max(1, split-3)) {
		m.resizeComposerTree(width-1, max(1, split-3))
	}
	if c.infoCollapsed {
		return
	}
	c.info.SetWidth(width - 2)
	c.info.SetHeight(max(1, g.height-split-1))
	c.info.SoftWrap = true
	text := c.infoText
	if text == "" {
		text = "Select a field to read its schema documentation."
	}
	if c.err != "" {
		text = c.err + "\n\n" + text
	}
	if c.editError != "" {
		text = c.editError + "\n\n" + text
	}
	// Wrap between words; the viewport's soft wrap would cut a word at the
	// edge. A word longer than the row still breaks.
	text = ansi.Wrap(text, max(1, width-2), "")
	if c.info.GetContent() != text {
		offset := c.info.YOffset()
		c.info.SetContent(text)
		c.info.SetYOffset(offset)
	}
}

func (m *Model) paintComposer(s *scene) {
	if !m.composerEnabled {
		return
	}
	c := m.composer()
	g := m.requestGeometry()
	x, width := m.sidebarWidth(), m.composerWidth()
	border := surface(colors.divider, colors.background)
	if width == collapsedRequestWidth {
		m.paintCollapsedPane(s, x, g.y, g.height, "C", actRequestComposerToggle)
		for y := g.y; y < g.y+g.height; y++ {
			s.paint(x+width, y, "▕", border, actRequestComposerDivider, 0)
		}
		return
	}
	if c.tree == nil && c.schema != nil && c.document != nil && c.document.Schema == c.schema {
		m.rebuildComposerTree(true)
	}
	m.configureComposerViewports()
	s.paint(x, g.y, padded("  Composer", max(1, width-7)), surface(colors.foreground, colors.background).Bold(true), actRequestComposer, 0)
	m.paintPaneNumber(s, x, g.y, paneComposer, colors.background, actRequestComposer)
	m.requestControl(s, x+width-7, g.y, 3, " ↻ ", actRequestComposerRefresh, false)
	m.requestControl(s, x+width-3, g.y, 3, " « ", actRequestComposerToggle, false)
	for y := g.y + 1; y < g.y+g.height; y++ {
		s.paint(x, y, strings.Repeat(" ", width), surface(colors.foreground, colors.background), actRequestComposer, 0)
	}
	split := m.composerSplit()
	treeHeight := max(1, split-3)
	if c.tree != nil {
		selected := -1
		if node := c.tree.NodeAtCurrentOffset(); node != nil {
			selected = node.LineOffset() - c.tree.ViewportYOffset()
		}
		m.paintComposerCells(s, x, g.y+1, width, treeHeight, m.composerTreeView(), selected)
	} else {
		label := "Set an endpoint, then refresh."
		if c.loading {
			label = "Loading schema…"
		}
		if c.err != "" {
			label = c.err
		} else if c.schema != nil && c.editError != "" {
			// The schema is loaded; the tree waits for Query to parse again.
			label = "Query does not parse, so the tree is hidden until it does: " + c.editError
		}
		text := lipgloss.NewStyle().Width(max(1, width-2)).Render(label)
		m.paintComposerCells(s, x+1, g.y+2, width-2, max(1, treeHeight-1), text, -1)
	}
	if !c.infoCollapsed {
		s.paint(x, g.y+split-2, strings.Repeat("▁", width), border, actRequestComposerInfoDivider, 0)
	}
	headerY := g.y + split - 1
	if c.infoCollapsed {
		headerY = g.y + g.height - 1
	}
	// Info's heading carries focus the way pane numbers do, so i shows where
	// the keys went.
	infoHeading := surface(colors.foreground, colors.background).Bold(true)
	if m.contentFocus == actRequestComposerInfo && !m.overlayOpen() {
		infoHeading = surface(colors.blue, colors.background).Bold(true)
	}
	s.paint(x, headerY, padded("Info", max(1, width-4)), infoHeading, actRequestComposerInfoToggle, 0)
	icon := " ︾ "
	if c.infoCollapsed {
		icon = " ︽ "
	}
	m.requestControl(s, x+width-4, headerY, 4, icon, actRequestComposerInfoToggle, false)
	if !c.infoCollapsed {
		m.paintComposerCells(s, x+1, g.y+split+1, width-2, max(1, g.height-split-1), c.info.View(), -1)
	}
	for y := g.y; y < g.y+g.height; y++ {
		s.paint(x+width, y, "▏", border, actRequestComposerDivider, 0)
	}
}
func (m *Model) paintComposerCells(s *scene, x, y, width, height int, text string, selected int) {
	if s.geometryOnly {
		return
	}
	cells := uv.NewScreenBuffer(width, height)
	uv.NewStyledString(text).Draw(cells, cells.Bounds())
	for row := 0; row < height; row++ {
		for col := 0; col < width; col++ {
			cell := cells.CellAt(col, row)
			if cell != nil && cell.Width == 0 && cell.Content == "" {
				continue
			}
			if cell == nil {
				cell = &uv.Cell{Content: " ", Width: 1}
			} else {
				cell = cell.Clone()
			}
			if row == selected {
				cell.Style.Bg = paletteColor(colors.selection)
				cell.Style.Fg = paletteColor(colors.blue)
			} else if cell.Style.Bg == nil {
				cell.Style.Bg = paletteColor(colors.background)
			}
			if cell.Style.Fg == nil {
				cell.Style.Fg = paletteColor(colors.foreground)
			}
			cells.SetCell(col, row, cell)
		}
	}
	s.draw(x, y, cells.Render())
}

// composerLocalKey runs key if it is local to the Composer pane: browse,
// toggle, open source, refresh, and i between the tree and Info.
func (m *Model) composerLocalKey(key tea.KeyPressMsg) (bool, tea.Cmd) {
	c := m.composer()
	switch key.String() {
	case "up", "down", "left", "right", "h", "j", "k", "l", "enter", "space", " ", "e", "pgup", "pgdown", "home", "end":
	case "r":
		return true, m.environmentActionCmd("schema")
	case "i":
		if m.contentFocus == actRequestComposerInfo {
			return true, m.composerAction(actRequestComposer, 0)
		}
		// A collapsed Info opens, so i always shows where the keys went.
		c.infoCollapsed = false
		return true, m.composerAction(actRequestComposerInfo, 0)
	default:
		return false, nil
	}
	// Buttons and dividers are not focus stops; keys act on the tree.
	if m.contentFocus != actRequestComposerInfo {
		m.contentFocus = actRequestComposer
	}
	if m.contentFocus == actRequestComposerInfo {
		switch key.String() {
		case "up", "k":
			c.info.SetYOffset(c.info.YOffset() - 1)
		case "down", "j":
			c.info.SetYOffset(c.info.YOffset() + 1)
		case "pgup":
			c.info.PageUp()
		case "pgdown":
			c.info.PageDown()
		case "home":
			c.info.GotoTop()
		case "end":
			c.info.GotoBottom()
		}
		return true, nil
	}
	if c.tree == nil {
		return true, nil
	}
	row := m.selectedComposerRow()
	switch key.String() {
	case "enter", "space", " ":
		if row != nil && row.Argument != nil {
			m.editComposerSelection(true)
		} else if row != nil && (row.Field != nil || row.Fragment != "" && row.Parent != nil) {
			m.editComposerSelection(false)
		} else if row != nil && row.Parent != nil {
			c.expanded[row.Key] = !c.expanded[row.Key]
			m.rebuildComposerTree(true)
		}
	case "e":
		if row != nil {
			m.focusComposerSource(row.Path, "")
		}
	case "right", "l":
		if row != nil && row.Expandable() {
			if c.expanded[row.Key] {
				c.tree.Down()
				m.updateComposerInfo()
			} else {
				c.expanded[row.Key] = true
				m.rebuildComposerTree(true)
			}
		}
	case "left", "h":
		if row != nil {
			if row.Parent != nil && c.expanded[row.Key] && row.Expandable() {
				delete(c.expanded, row.Key)
				m.rebuildComposerTree(true)
			} else if row.Parent != nil {
				c.selected = row.Parent.Key
				m.rebuildComposerTree(true)
			}
		}
	default:
		c.tree.Update(key)
		m.updateComposerInfo()
	}
	return true, nil
}
