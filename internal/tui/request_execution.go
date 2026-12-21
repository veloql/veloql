package tui

import (
	"context"
	"errors"
	"fmt"
	"github.com/veloql/veloql/internal/core"
	ed "github.com/veloql/veloql/internal/editor"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type attemptPhase = core.AttemptPhase

const responseLoadErrorPrefix = "Load response: "
const responseUnavailableMessage = "Response is unavailable; switch JSON/HTTP to retry"

const (
	attemptRunning    = core.AttemptRunning
	attemptInstalling = core.AttemptInstalling
	attemptSucceeded  = core.AttemptSucceeded
	attemptFailed     = core.AttemptFailed
	attemptCancelled  = core.AttemptCancelled
)

type resolvedRequest struct {
	method, endpoint, query, variables, operation string
	headers                                       http.Header
}

type editorHTTPResult struct {
	queryPath   string
	generation  uint64
	dir         string
	snapshot    *responseSnapshot
	environment *environmentFreshnessResult
	work        *editorRequestWork
	err         error
}

type editorHTTPCommitted struct {
	queryPath    string
	generation   uint64
	snapshot     responseSnapshot
	err, warning error
}

type responseCommitWork struct {
	done   chan struct{}
	result editorHTTPCommitted
}

type editorRequestWork struct {
	done   chan struct{}
	cancel context.CancelFunc
	result editorHTTPResult
}

type requestJob struct {
	request             resolvedRequest
	documents           map[string]string
	environment         string
	previousEnvironment environmentCache
	freshness           tea.Cmd
	path                string
	generation          uint64
	client              *http.Client
}

// requestHTTPClient has no timeout of its own: each request's context carries
// its environment's timeout.
var requestHTTPClient = &http.Client{}

func resolveRequest(documents map[string]string, method, endpoint, operation string, values map[string]any) (resolvedRequest, error) {
	endpoint, variables, headerText, err := resolveRequestInputs(endpoint, documents["variables"], documents["headers"], values)
	if err != nil {
		return resolvedRequest{}, err
	}
	headers, err := parseEditorHeaders(headerText)
	if err != nil {
		return resolvedRequest{}, err
	}
	return resolvedRequest{method: method, endpoint: endpoint, query: documents["query"], variables: variables, operation: operation, headers: headers}, nil
}

func (m *Model) resolveRequestSnapshot(documents map[string]string) (resolvedRequest, error) {
	r := m.request()
	values, err := m.environmentValues()
	if err != nil {
		return resolvedRequest{}, err
	}
	r.updateOperations(documents["query"])
	operation := ""
	if r.operation >= 0 && r.operation < len(r.operations) {
		operation = r.operations[r.operation]
	}
	return resolveRequest(documents, requestMethods[r.method], r.url.Value(), operation, values)
}

func (m *Model) sendEditorRequest() tea.Cmd {
	p, r := m.neovimEditor, m.request()
	if p == nil || p.client == nil || r.disposed || r.closing {
		return nil
	}
	if r.responsePending {
		m.status = "Request already in progress"
		return nil
	}
	if err := m.ensureEditorFile(); err != nil {
		m.status = err.Error()
		return nil
	}
	// While a document is held or a request handed back may still run, the
	// documents cannot be read now. Nothing is sent, so the request does not
	// fail: Send is refused like an edit.
	if m.refuseEditorEdit("Send") {
		return nil
	}
	documents, err := p.readSendDocuments(r.queryPath)
	if editorHandedBack(err) {
		m.status = "Send " + editorEditRefusedSuffix
		return nil
	}
	if err != nil {
		m.failRequest(r, err)
		return nil
	}
	if _, err := parseEditorVariables(documents["variables"]); err != nil {
		m.failRequest(r, err)
		return nil
	}
	if _, err := parseEditorHeaders(documents["headers"]); err != nil {
		m.failRequest(r, err)
		return nil
	}
	// None can be validated immediately. Named environments are resolved after
	// an external freshness read in the worker, using only captured inputs.
	environment, endpoint := m.current().Environment, r.url.Value()
	if environment == "" {
		if _, _, _, err := resolveRequestInputs(endpoint, documents["variables"], documents["headers"], map[string]any{}); err != nil {
			m.failRequest(r, err)
			return nil
		}
	}
	r.updateOperations(documents["query"])
	request := resolvedRequest{method: requestMethods[r.method], endpoint: endpoint, query: documents["query"], variables: documents["variables"]}
	if r.operation >= 0 && r.operation < len(r.operations) {
		request.operation = r.operations[r.operation]
	}
	freshness, previousEnvironment := m.environmentFreshnessCmd(), m.environmentCache
	r.responseGeneration++
	generation, path := r.responseGeneration, r.queryPath
	// The worker adds the environment's timeout once it has the fresh values.
	ctx, cancel := context.WithCancel(context.Background())
	r.responseCancel = cancel
	r.responsePhase, r.responsePending, r.responseCommit, r.responseErr = attemptRunning, true, false, ""
	m.status = "Sending request…"
	client := r.responseClient
	if client == nil {
		client = requestHTTPClient
	}
	work := &editorRequestWork{done: make(chan struct{}), cancel: cancel}
	if m.requestWorkers == nil {
		m.requestWorkers = map[*editorRequestWork]struct{}{}
	}
	m.requestWorkers[work] = struct{}{}
	job := requestJob{
		request: request, documents: documents, environment: environment,
		previousEnvironment: previousEnvironment, freshness: freshness,
		path: path, generation: generation, client: client,
	}
	go func() {
		work.result = job.run(ctx, work)
		close(work.done)
	}()
	return func() tea.Msg { <-work.done; return work.result }
}

// Captured values and the client are the worker's complete inputs. Completion
// publishes one immutable result without accessing any live model state.
func (j requestJob) run(ctx context.Context, work *editorRequestWork) editorHTTPResult {
	defer work.cancel()
	if err := ctx.Err(); err != nil {
		return editorHTTPResult{queryPath: j.path, generation: j.generation, dir: filepath.Dir(j.path), work: work, err: err}
	}
	request, documents, environment := j.request, j.documents, j.environment
	started := time.Now()
	fresh := j.freshness().(environmentFreshnessResult)
	cache := j.previousEnvironment
	if fresh.snapshot != nil {
		cache = *fresh.snapshot
	}
	values := map[string]any{}
	var err error
	if environment != "" {
		err = cache.err
		if err == nil {
			var exists bool
			values, exists = cache.values[environment]
			if !exists {
				err = fmt.Errorf("Environment %q no longer exists; select an environment", environment)
			}
		}
	}
	if err == nil {
		request, err = resolveRequest(documents, request.method, request.endpoint, request.operation, values)
	}
	ctx, stop := context.WithTimeout(ctx, requestTimeout(values))
	defer stop()
	result := editorHTTPResult{queryPath: j.path, generation: j.generation, dir: filepath.Dir(j.path), environment: &fresh, work: work, err: err}
	if err != nil {
		return result
	}
	status, head, body, err := performEditorRequest(ctx, j.client, request.method, request.endpoint, request.query, request.variables, request.operation, request.headers)
	result.err = err
	// U13: the tab's history records this send. It is best effort: a send
	// never fails because its history could not be written.
	defer func() {
		_ = appendHistory(result.dir, historyEntry{
			Time: started.UTC(), Operation: request.operation,
			QueryHash: hashText(documents["query"]), VariablesHash: hashText(documents["variables"]),
			Status: historyStatus(status, result.err), ElapsedMS: time.Since(started).Milliseconds(),
		})
	}()
	if err == nil {
		// The worker streams the body to its stage file and formats it there
		//; the Update loop never holds the body.
		if ctx.Err() == nil {
			result.snapshot, result.err = stageResponse(result.dir, j.generation, status, head, body, started)
		}
		body.Close()
	}
	if result.err == nil {
		result.err = ctx.Err()
	}
	return result
}

func (m *Model) failRequest(r *requestLayout, err error) {
	r.responsePending, r.responseCommit = false, false
	r.responsePhase, r.responseErr = attemptFailed, err.Error()
	if r.responseCancel != nil {
		r.responseCancel()
		r.responseCancel = nil
	}
	if m.request() == r {
		m.status = err.Error()
	}
}

func (m *Model) cancelRequest(r *requestLayout) {
	if r.responseCommit {
		m.status = "Finishing response"
		return
	}
	if !r.responsePending {
		m.status = "Request already completed"
		return
	}
	if r.responseCancel != nil {
		r.responseCancel()
		r.responseCancel = nil
	}
	r.responseGeneration++
	r.responsePending, r.responsePhase, r.responseErr = false, attemptCancelled, "Request cancelled"
	if m.request() == r {
		m.status = "Request cancelled"
	}
}

func (m *Model) disposeRequest(r *requestLayout) {
	if r == nil {
		return
	}
	if r.responseCancel != nil {
		r.responseCancel()
		r.responseCancel = nil
	}
	r.disposed, r.responsePending = true, false
	r.responseGeneration++
}

func (m *Model) cleanupResponseStage(dir string, snapshot *responseSnapshot) tea.Cmd {
	if snapshot == nil {
		return nil
	}
	if p := m.neovimEditor; p != nil && !p.closed {
		_ = p.client.Call(ed.FnReleaseResponse, nil, snapshot.bufferName(dir))
	}
	stage := *snapshot
	return func() tea.Msg { discardResponse(&stage); return nil }
}

func (m *Model) receiveEditorResponse(result editorHTTPResult) tea.Cmd {
	if result.work != nil {
		delete(m.requestWorkers, result.work)
	}
	if result.environment != nil {
		m.receiveEnvironmentFreshness(*result.environment)
	}
	r := m.findRequestByPath(result.queryPath)
	if r == nil || r.disposed || result.generation != r.responseGeneration {
		return m.cleanupResponseStage(result.dir, result.snapshot)
	}
	if result.err != nil {
		m.failRequest(r, result.err)
		return m.cleanupResponseStage(result.dir, result.snapshot)
	}
	if result.snapshot == nil {
		m.failRequest(r, errors.New("Response was not staged"))
		return nil
	}
	r.responsePhase = attemptInstalling
	snapshot := *result.snapshot
	if m.request() == r {
		if err := m.prepareResponseBuffers(result.dir, snapshot); err != nil {
			m.failRequest(r, err)
			return m.cleanupResponseStage(result.dir, result.snapshot)
		}
	}
	// This UI transition is the authorization point: Cancel may invalidate a
	// generation before it, but cannot race the rename that commits it.
	r.responseCommit = true
	work := &responseCommitWork{done: make(chan struct{})}
	r.responseCommitWork = work
	path, generation, dir := r.queryPath, r.responseGeneration, result.dir
	go func() {
		warning, err := commitResponse(dir, snapshot, os.Rename)
		committed := snapshot
		if err == nil {
			committed.stage = ""
		}
		work.result = editorHTTPCommitted{path, generation, committed, err, warning}
		close(work.done)
	}()
	return func() tea.Msg { <-work.done; return work.result }
}

// prepareResponseBuffers loads a snapshot's file as its hidden read-only
// Response buffer. Both views show it; it is not visible until the committed
// snapshot is selected by editorPanes.
func (m *Model) prepareResponseBuffers(root string, snapshot responseSnapshot) error {
	if m.neovimEditor == nil {
		return nil
	}
	return m.neovimEditor.client.Call(ed.FnStageResponse, nil, snapshot.bufferName(root), snapshot.source(root))
}

func displayedResponseID(snapshot *responseSnapshot) string {
	if snapshot == nil {
		return ""
	}
	return snapshot.ID
}

func (m *Model) recordResponseLoadFailure(r *requestLayout, snapshot *responseSnapshot, err error) {
	r.responseLoadErr = responseLoadErrorPrefix + err.Error()
	r.responseFailureView = r.responseView
	// A failed load of previous output must not replace the outcome of a
	// newer running, cancelled or failed attempt. The display error is transient;
	// the newer attempt's provenance remains the persisted source of truth.
	generation := uint64(0)
	if snapshot != nil {
		generation = snapshot.Generation
	}
	if !r.responsePending && generation >= r.responseGeneration {
		r.responsePhase, r.responseErr = attemptFailed, r.responseLoadErr
	}
	m.status = r.responseLoadErr
}

// Activation/retry prepares the committed response's buffer before either
// view is displayed. Failed native loads must not publish success or show another
// request's old window. A later explicit pane transition can retry; unchanged
// input/redraw is stopped by the pane configuration cache before reaching here.
func (m *Model) prepareDisplayedResponse() bool {
	r := m.request()
	snapshot := r.responseSnapshot
	recovering := r.responseLoadErr != "" || strings.HasPrefix(r.responseErr, responseLoadErrorPrefix)
	if recovering && m.neovimEditor.active == r.queryPath && r.responseView == r.responseFailureView {
		return r.responseAvailable && r.responsePreparedID == displayedResponseID(snapshot)
	}
	if recovering && (snapshot == nil || snapshot.Generation < r.responseGeneration) && !r.responsePending {
		// A display failure can leave a newer committed response than the last
		// displayed snapshot. Retry it, keeping the old buffer until the new
		// one is ready.
		latest, err := loadResponse(filepath.Dir(r.queryPath))
		if err != nil {
			m.recordResponseLoadFailure(r, snapshot, err)
			return r.responseAvailable && r.responsePreparedID == displayedResponseID(snapshot)
		}
		if latest != nil && latest.Generation >= r.responseGeneration {
			snapshot = latest
		}
	}
	if snapshot == nil {
		// Nothing is stored, so there is no buffer to prepare. Responses of
		// earlier versions are not shown: they are regenerable, and the first
		// send deletes them.
		return true
	}
	identity := displayedResponseID(snapshot)
	if r.responsePreparedID == identity {
		return true
	}
	root, generation := filepath.Dir(r.queryPath), snapshot.Generation
	if err := m.prepareResponseBuffers(root, *snapshot); err != nil {
		m.recordResponseLoadFailure(r, snapshot, err)
		// A preexisting prepared pair can remain visible after a failed retry.
		ready := r.responsePreparedID == displayedResponseID(r.responseSnapshot)
		r.responseAvailable = ready
		return ready
	}
	r.responseSnapshot, r.responsePreparedID = snapshot, identity
	r.responseAvailable = true
	r.responseStatus = snapshot.Status
	r.responseLoadErr = ""
	if recovering && strings.HasPrefix(r.responseErr, responseLoadErrorPrefix) && generation >= r.responseGeneration && !r.responsePending {
		r.responsePhase, r.responseErr = attemptSucceeded, ""
		m.status = r.responseStatus
	} else if recovering {
		m.status = r.responseSummary()
	}
	return true
}

func (m *Model) receiveCommittedResponse(result editorHTTPCommitted) tea.Cmd {
	r := m.findRequestByPath(result.queryPath)
	if r == nil || r.disposed || result.generation != r.responseGeneration {
		return nil
	}
	r.responseCommitWork = nil
	defer m.resumePendingCloses()
	r.responseCommit, r.responsePending, r.responseCancel = false, false, nil
	if result.err != nil {
		m.failRequest(r, result.err)
		return m.cleanupResponseStage(filepath.Dir(result.queryPath), &result.snapshot)
	}
	if m.request() == r {
		if err := m.prepareResponseBuffers(filepath.Dir(result.queryPath), result.snapshot); err != nil {
			m.recordResponseLoadFailure(r, &result.snapshot, err)
			return nil
		}
		r.responsePreparedID = result.snapshot.ID
	}
	previous := displayedResponseID(r.responseSnapshot)
	r.responseSnapshot, r.responseAvailable, r.responsePhase = &result.snapshot, true, attemptSucceeded
	r.responseStatus, r.responseErr, r.responseLoadErr = result.snapshot.Status, "", ""
	if result.warning != nil {
		r.responseErr = result.warning.Error()
	}
	if m.neovimEditor != nil {
		// Release the buffers of older responses that are not on screen.
		prefix := responseBufferName(filepath.Dir(result.queryPath), "")
		prefix = strings.TrimSuffix(prefix, "none")
		if err := m.neovimEditor.client.Call(ed.FnReleaseOldResponses, nil, prefix, result.snapshot.ID, previous); err != nil {
			r.responseErr = "Release old response: " + err.Error()
		}
	}
	if m.request() == r {
		m.status = r.responseStatus
		if result.warning != nil {
			m.status = result.warning.Error()
		}
	}
	return nil
}

func (r *requestLayout) responseSummary() string {
	var status string
	switch r.responsePhase {
	case attemptRunning:
		status = "Sending"
	case attemptInstalling:
		status = "Saving"
	case attemptCancelled:
		status = "Cancelled"
	case attemptFailed:
		status = "Failed"
	}
	if status != "" {
		if r.responseAvailable {
			status += " — previous response"
		}
		return status
	}
	if r.responseStatus != "" {
		return r.responseStatus
	}
	return "Not sent"
}

// responseHeader is the Response header line, such as
// "200 · 412 ms · 1.3 MB · 2 errors", fitted to width. The time goes first,
// then the size, then the error count; the status is cut only when it alone
// does not fit.
func (r *requestLayout) responseHeader(width int) string {
	parts := r.responseHeaderParts()
	for drop := 0; drop < len(parts); drop++ {
		// Keep the status, and of the rest the last len(parts)-1-drop in
		// priority order: errors, size, time.
		kept := []string{parts[0]}
		for i := 1; i < len(parts); i++ {
			if i > drop {
				kept = append(kept, parts[i])
			}
		}
		if line := strings.Join(kept, " · "); lipgloss.Width(line) <= width {
			return line
		}
	}
	return ansi.Truncate(parts[0], width, "…")
}

func (r *requestLayout) responseHeaderParts() []string {
	phase := ""
	switch r.responsePhase {
	case attemptRunning:
		phase = "Sending"
	case attemptInstalling:
		phase = "Saving"
	case attemptCancelled:
		phase = "Cancelled"
	case attemptFailed:
		phase = "Failed"
	}
	s := r.responseSnapshot
	if !r.responseAvailable || s == nil {
		if phase != "" {
			return []string{phase}
		}
		if r.responseStatus != "" {
			return []string{statusCode(r.responseStatus)}
		}
		return []string{"Not sent"}
	}
	status := statusCode(s.Status)
	if phase != "" {
		status = phase + " — previous " + status
	}
	parts := []string{status, formatElapsed(s.Duration), formatBytes(s.BodyBytes)}
	switch {
	case s.GraphQLErrorCount == 1:
		parts = append(parts, "1 error")
	case s.GraphQLErrorCount > 1:
		parts = append(parts, strconv.Itoa(s.GraphQLErrorCount)+" errors")
	case s.GraphQLErrors:
		parts = append(parts, "errors")
	}
	return parts
}

// statusCode is the code of an HTTP status such as "200 OK".
func statusCode(status string) string {
	if code, _, ok := strings.Cut(status, " "); ok && len(code) == 3 {
		return code
	}
	return status
}

func formatElapsed(d time.Duration) string {
	if d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
}

// formatBytes uses decimal units, as "1.3 MB".
func formatBytes(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10) + " B"
	case n < 1_000_000:
		return strconv.FormatFloat(float64(n)/1e3, 'f', 1, 64) + " kB"
	case n < 1_000_000_000:
		return strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64) + " MB"
	}
	return strconv.FormatFloat(float64(n)/1e9, 'f', 1, 64) + " GB"
}

func (m *Model) openResponseDetails() {
	m.openSheet("response-details.txt", "Response details", m.request().responseDetailsSheet())
}

// openSheet shows a sheet read-only in the preview dialog.
func (m *Model) openSheet(file, title string, s *sheet) {
	p := m.neovimEditor
	if p == nil || m.environmentEditorOpen() != nil {
		return
	}
	path := filepath.Join(p.root, file)
	m.pushOverlay(&environmentEditorDialog{m: m, backdrop: m.backdropCells(), focus: m.contentFocus, preview: true, title: title, documentPath: path, lines: len(s.lines)})
	m.contentFocus = actEditorEnvironments
	if err := p.client.Call(ed.FnSetSheet, nil, path, s.text(), s.marks, s.regions); err != nil {
		m.contentFocus = m.environmentEditorOpen().focus
		m.closeOverlay(m.environmentEditorOpen())
		m.status = err.Error()
		return
	}
	m.syncEditorPanes()
}

// footerResponseWidth is the cells the status bar gives the response header:
// a third of the bar right of the sidebar, 18 to 32 cells.
func (m *Model) footerResponseWidth() int {
	return min(32, max(18, (m.width-m.sidebarWidth())/3))
}
