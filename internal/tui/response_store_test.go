package tui

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func stagedEditorResponse(t *testing.T, r *requestLayout, status, body string) editorHTTPResult {
	t.Helper()
	dir := filepath.Dir(r.queryPath)
	snapshot, err := stageResponse(dir, r.responseGeneration, status, "HTTP/1.1 "+status+"\n", strings.NewReader(body), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return editorHTTPResult{queryPath: r.queryPath, generation: r.responseGeneration, dir: dir, snapshot: snapshot}
}

// failResponseStage makes staging the buffer name fail until
// restoreResponseStage. A committed response reuses the buffer its stage
// loaded, so a failure after the commit is one of the stage call itself.
func failResponseStage(t *testing.T, m *Model, name, message string) {
	t.Helper()
	editorLua(t, m, `local name,message=...;_G.restore_stage_response=_G.veloql_stage_response;_G.veloql_stage_response=function(n,p) if n==name then error(message,0) end;return _G.restore_stage_response(n,p) end`, nil, name, message)
}

func restoreResponseStage(t *testing.T, m *Model) {
	t.Helper()
	editorLua(t, m, `_G.veloql_stage_response=_G.restore_stage_response`, nil)
}

// storeResponse commits body as a tab directory's stored response.
func storeResponse(t *testing.T, dir, body string) *responseSnapshot {
	t.Helper()
	snapshot, err := stageResponse(dir, 1, "200 OK", "HTTP/1.1 200 OK\n", strings.NewReader(body), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := commitResponse(dir, *snapshot, os.Rename); err != nil {
		t.Fatal(err)
	}
	snapshot.stage = ""
	return snapshot
}

func finishEditorResponse(t *testing.T, m *Model, result editorHTTPResult) {
	t.Helper()
	cmd := m.receiveEditorResponse(result)
	if cmd == nil {
		t.Fatal("response not authorized:", m.status)
	}
	committed, ok := cmd().(editorHTTPCommitted)
	if !ok {
		t.Fatal("response discarded", m.status)
	}
	if committed.err != nil {
		t.Fatal(committed.err)
	}
	if cleanup := m.receiveCommittedResponse(committed); cleanup != nil {
		cleanup()
	}
}

// A tab keeps one response file: a commit replaces it whole or not at all,
// deletes the files of earlier versions once and never the request
// documents, and the file holds the metadata line and the body only.
func TestResponseFileCommitAndLegacyCleanup(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	first, err := stageResponse(root, 1, "200 OK", "HTTP/1.1 200 OK\n", strings.NewReader(`{"data":1}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := commitResponse(root, *first, os.Rename); err != nil {
		t.Fatal(err)
	}
	second, err := stageResponse(root, 2, "400 Bad Request", "HTTP/1.1 400 Bad Request\nX-Test: a\n", strings.NewReader(`{"errors":[{}]}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	broken := errors.New("disk unavailable")
	if _, failure := commitResponse(root, *second, func(string, string) error { return broken }); !errors.Is(failure, broken) {
		t.Fatal(failure)
	}
	if loaded, err := loadResponse(root); err != nil || loaded.ID != first.ID {
		t.Fatalf("failed commit replaced the previous response: %+v %v", loaded, err)
	}
	documents := map[string]string{"query.graphql": "query { a }\n", "variables.json": "{}\n", "headers.json": "{}\n"}
	for name, text := range documents {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"response-generations/0123/response.json", "response-manifest.json", "response.json", "response.http"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if warning, failure := commitResponse(root, *second, os.Rename); warning != nil || failure != nil {
		t.Fatal(warning, failure)
	}
	loaded, err := loadResponse(root)
	if err != nil || loaded.ID != second.ID || !loaded.GraphQLErrors || loaded.BodyBytes != 15 || loaded.Raw ||
		strings.Join(loaded.Head, "|") != "HTTP/1.1 400 Bad Request|X-Test: a" {
		t.Fatalf("committed response: %+v %v", loaded, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, " ") != "headers.json query.graphql response.bin variables.json" {
		t.Fatalf("files after the first commit: %v", names)
	}
	for name, text := range documents {
		if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(data) != text {
			t.Fatalf("%s changed: %q %v", name, data, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(root, responseFile))
	if err != nil {
		t.Fatal(err)
	}
	meta, body, _ := strings.Cut(string(data), "\n")
	if !strings.HasPrefix(meta, "{") || body != "{\n  \"errors\": [\n    {}\n  ]\n}" {
		t.Fatalf("response.bin: %q", data)
	}
	copyRoot := t.TempDir()
	if err := cloneResponse(root, copyRoot); err != nil {
		t.Fatal(err)
	}
	if copy, err := loadResponse(copyRoot); err != nil || copy.ID != second.ID {
		t.Fatalf("bad duplicate: %+v %v", copy, err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// Files of earlier versions are not a response; damaged metadata is an error;
// stopped stages and a failed body leave nothing behind.
func TestResponseMetadataAndStageRecovery(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := atomicWriteFile(filepath.Join(root, "response.http"), []byte("legacy")); err != nil {
		t.Fatal(err)
	}
	if s, e := loadResponse(root); s != nil || e != nil {
		t.Fatalf("legacy file mistaken for a response: %v %v", s, e)
	}
	for _, meta := range []string{`{"version":1,"id":"../../escape"}`, `{"version":2,"id":"abc"}`, `not json`, `{"version":1,"id":"abc"}`} {
		if err := atomicWriteFile(filepath.Join(root, responseFile), []byte(meta)); err != nil {
			t.Fatal(err)
		}
		if _, err := loadResponse(root); err == nil {
			t.Fatalf("accepted %q", meta)
		}
	}
	if _, err := stageResponse(root, 1, "200 OK", "HTTP/1.1 200 OK\n", failingReader{errors.New("Response exceeds 16 MiB")}, time.Now()); err == nil {
		t.Fatal("staged a body that failed")
	}
	for _, name := range []string{responseFile + ".abc.tmp", responseFile + ".abc.body"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cleanupOrphanResponses(root)
	matches, _ := filepath.Glob(filepath.Join(root, responseFile+"*"))
	if len(matches) != 1 || filepath.Base(matches[0]) != responseFile {
		t.Fatalf("stage files left: %v", matches)
	}
}

func TestRequestCancellationAndLateResults(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	r.responseAvailable = false
	editorLua(t, m, `local b=vim.api.nvim_win_get_buf(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{}'})`, nil, m.neovimEditor.windows["variables"])
	r.url.SetValue("https://example.test/graphql")
	r.responseClient = &http.Client{Transport: editorTransport(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	cmd := m.sendEditorRequest()
	if cmd == nil {
		t.Fatal(m.status)
	}
	finished := make(chan editorHTTPResult, 1)
	go func() { finished <- cmd().(editorHTTPResult) }()
	m.cancelRequest(r)
	select {
	case result := <-finished:
		if !errors.Is(result.err, context.Canceled) {
			t.Fatal(result.err)
		}
		if cleanup := m.receiveEditorResponse(result); cleanup != nil {
			cleanup()
		}
	case <-time.After(time.Second):
		t.Fatal("request context not cancelled")
	}
	if r.responsePending || r.responsePhase != attemptCancelled || r.responseAvailable {
		t.Fatalf("incorrect cancelled state %+v", r)
	}
	if !strings.Contains(r.responseDetailsSheet().text(), "cancelled") {
		t.Fatal(r.responseDetailsSheet().text())
	}
}

func TestResponseAttemptKeepsPreviousPairOnFailure(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", "{}"))
	old := r.responseSnapshot.ID
	m.failRequest(r, errors.New("connection refused with full diagnostic"))
	if r.responseSnapshot.ID != old || !r.responseAvailable || r.responseSummary() != "Failed — previous response" {
		t.Fatal(r.responseSummary())
	}
	m.openResponseDetails()
	if m.environmentEditorOpen() == nil {
		t.Fatal(m.status)
	}
	var text string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_get_current_buf(),0,-1,false),'\n')`, &text)
	if !strings.Contains(text, "connection refused with full diagnostic") {
		t.Fatal(text)
	}
}

func TestCloseWaitsForAuthorizedResponseCommit(t *testing.T) {
	m := hostFixture(t)
	r := m.request()
	root := filepath.Dir(r.queryPath)
	r.responseGeneration = 1
	r.responsePending = true
	snapshot, err := stageResponse(root, 1, "200 OK", "HTTP/1.1 200 OK\n", strings.NewReader("{}"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	commit := m.receiveEditorResponse(editorHTTPResult{queryPath: r.queryPath, dir: root, generation: 1, snapshot: snapshot})
	if commit == nil || !r.responseCommit {
		t.Fatal("missing commit authorization")
	}
	m.cancelRequest(r)
	if !r.responseCommit || !r.responsePending {
		t.Fatal("Cancel invalidated authorized commit")
	}
	m.removeTarget(contextMenu{kind: tabs, index: 0, workspace: 0})
	if r.disposed || !r.closing {
		t.Fatal("Close raced authorized commit")
	}
	if cleanup := m.receiveCommittedResponse(commit().(editorHTTPCommitted)); cleanup != nil {
		cleanup()
	}
	if !r.disposed || len(m.current().Tabs) != 1 {
		t.Fatal("Close did not resume after commit")
	}
	if loaded, err := loadResponse(root); err != nil || loaded.ID != snapshot.ID {
		t.Fatalf("closed commit lost: %+v %v", loaded, err)
	}
}

func TestResponseNativeStagingFailureKeepsCommittedPair(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	root := filepath.Dir(r.queryPath)
	finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", "{}"))
	previous := r.responseSnapshot.ID
	r.responseGeneration++
	r.responsePending = true
	snapshot, err := stageResponse(root, r.responseGeneration, "201 Created", "HTTP/1.1 201 Created\n", strings.NewReader("{}"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	editorLua(t, m, `local suffix=...;local original=vim.fn.bufload;_G.restore_bufload=original;vim.fn.bufload=function(b) if vim.api.nvim_buf_get_name(b):sub(-#suffix)==suffix then error('injected native staging error') end;return original(b) end`, nil, "response.bin."+snapshot.ID)
	cleanup := m.receiveEditorResponse(editorHTTPResult{queryPath: r.queryPath, generation: r.responseGeneration, dir: root, snapshot: snapshot})
	editorLua(t, m, `vim.fn.bufload=_G.restore_bufload`, nil)
	if cleanup != nil {
		cleanup()
	}
	if r.responseSnapshot.ID != previous || r.responsePhase != attemptFailed {
		t.Fatal("partial native pair published")
	}
	loaded, err := loadResponse(root)
	if err != nil || loaded.ID != previous {
		t.Fatal("native failure committed disk pair", err)
	}
	var count int
	editorLua(t, m, `local name=...;local n=0;for _,b in ipairs(vim.api.nvim_list_bufs()) do if vim.api.nvim_buf_get_name(b)==name then n=n+1 end end;return n`, &count, snapshot.bufferName(root))
	if count != 0 {
		t.Fatal("failed stage retained native buffers", count)
	}
}

func TestResponseLoadFailureAfterCommitRecoversOnRestart(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	root := filepath.Dir(r.queryPath)
	session := filepath.Join(m.neovimEditor.root, "session.json")
	if err := m.EnableSessionPersistence(session); err != nil {
		t.Fatal(err)
	}
	finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", "{\"data\":\"old\"}"))
	previous := r.responseSnapshot.ID
	r.responseGeneration++
	r.responsePending = true
	result := stagedEditorResponse(t, r, "201 Created", "{\"data\":\"new\"}")
	commit := m.receiveEditorResponse(result)
	if commit == nil {
		t.Fatal("response was not prepared before commit")
	}
	committed := commit().(editorHTTPCommitted)
	if committed.err != nil {
		t.Fatal(committed.err)
	}
	// Fail display preparation only after the durable manifest is published.
	failResponseStage(t, m, result.snapshot.bufferName(root), "injected committed display failure")
	cleanup := m.receiveCommittedResponse(committed)
	restoreResponseStage(t, m)
	if cleanup != nil {
		cleanup()
	}
	if r.responseSnapshot.ID != previous || r.responsePhase != attemptFailed || !strings.Contains(r.responseErr, "Load response:") {
		t.Fatal("post-commit load failure replaced the displayed snapshot or hid the error")
	}
	m.syncEditorPanes()
	// Both views show the one response buffer.
	var text string
	editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.fn.bufnr(...),0,-1,false),'\n')`, &text, r.responseSnapshot.bufferName(root))
	if !strings.Contains(text, `"old"`) || strings.Contains(text, `"new"`) {
		t.Fatalf("the previous response's buffer changed: %q", text)
	}
	if loaded, err := loadResponse(root); err != nil || loaded.ID != result.snapshot.ID {
		t.Fatal("display failure lost the durable response", loaded, err)
	}
	if err := m.FlushSession(); err != nil {
		t.Fatal(err)
	}
	m.CloseNeovimEditor()
	state, err := Load(session)
	if err != nil {
		t.Fatal(err)
	}
	next := New(state)
	next.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("VELOQL_EDITOR_RUNTIME", editorRuntimeCache(repo))
	if err := next.EnableEditors(filepath.Dir(session)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.CloseNeovimEditor)
	next.syncEditorPanes()
	if snapshot := next.request().responseSnapshot; snapshot == nil || snapshot.ID != result.snapshot.ID {
		t.Fatal("restart did not recover the committed response", snapshot)
	}
	if next.request().responsePhase != attemptSucceeded || next.request().responseErr != "" {
		t.Fatalf("successful recovery retained the old load failure: phase=%s error=%s", next.request().responsePhase, next.request().responseErr)
	}
	for _, view := range []int{0, 1} {
		next.request().responseView = view
		next.syncEditorPanes()
		var text string
		editorLua(t, next, `return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false),'\n')`, &text, next.neovimEditor.windows["response"])
		if !strings.Contains(text, `"new"`) || strings.Contains(text, `"old"`) {
			t.Fatalf("recovered view %d mixed generations: %q", view, text)
		}
	}
}

func TestResponseLateSuccessCannotReplaceNewerOrClosedOwner(t *testing.T) {
	for _, closeOwner := range []bool{false, true} {
		m := hostFixture(t)
		r := m.request()
		r.responseGeneration = 1
		late := stagedEditorResponse(t, r, "200 OK", "{\"data\":\"late\"}")
		r.responseGeneration = 2
		current := stagedEditorResponse(t, r, "201 Created", "{\"data\":\"current\"}")
		finishEditorResponse(t, m, current)
		if closeOwner {
			m.removeTarget(contextMenu{kind: tabs, workspace: 0, index: 0})
			m.syncEditorPanes()
		}
		cleanup := m.receiveEditorResponse(late)
		if cleanup == nil {
			t.Fatal("late success did not schedule stage cleanup")
		}
		cleanup()
		if loaded, err := loadResponse(late.dir); err != nil || loaded.ID != current.snapshot.ID {
			t.Fatal("late success replaced the committed response", loaded, err)
		}
		if _, err := os.Stat(late.snapshot.stage); !os.IsNotExist(err) {
			t.Fatal("late stage survived cleanup", err)
		}
		if r.responseSnapshot.ID != current.snapshot.ID || closeOwner && m.findRequestByPath(r.queryPath) != nil {
			t.Fatal("late success changed or recreated its owner")
		}
	}
}

func TestInactiveResponsePreparesBothViewsBeforeDisplay(t *testing.T) {
	m := editorUsabilityFixture(t)
	owner := m.request()
	m.current().Active = 1
	m.syncEditorPanes()
	owner.responseGeneration = 1
	owner.responsePending = true
	result := stagedEditorResponse(t, owner, "200 OK", "{\"data\":\"complete\"}")
	finishEditorResponse(t, m, result)
	var count int
	editorLua(t, m, `local name=...;local n=0;for _,b in ipairs(vim.api.nvim_list_bufs()) do if vim.api.nvim_buf_get_name(b)==name then n=n+1 end end;return n`, &count, result.snapshot.bufferName(result.dir))
	if count != 0 {
		t.Fatal("inactive response eagerly allocated native buffers")
	}
	editorLua(t, m, `local suffix=...;local original=vim.fn.bufload;_G.inactive_load_attempts=0;_G.restore_inactive_bufload=original;vim.fn.bufload=function(b) if vim.api.nvim_buf_get_name(b):sub(-#suffix)==suffix then _G.inactive_load_attempts=_G.inactive_load_attempts+1;error('injected inactive HTTP load failure') end;return original(b) end`, nil, "response.bin."+result.snapshot.ID)
	m.current().Active = 0
	m.syncEditorPanes()
	if owner.responseAvailable || owner.responsePhase != attemptFailed || !strings.Contains(owner.responseErr, "Load response:") {
		t.Fatal("published response before both views were prepared")
	}
	if m.neovimEditor.windows["response"] != 0 {
		t.Fatal("failed activation retained another request's response window")
	}
	var queryPath string
	editorLua(t, m, `return vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(...))`, &queryPath, m.neovimEditor.windows["query"])
	if queryPath != canonicalDocumentPath(owner.queryPath) {
		t.Fatal("response load failure prevented switching to the owning query")
	}
	m.contentFocus = actEditorQuery
	pane, ok := m.editorPane("response")
	if !ok {
		t.Fatal("missing response placeholder geometry")
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: pane.x + 1, Y: pane.y + 1})
	if m.contentFocus != actEditorResponse {
		t.Fatal("clicking the unavailable response did not focus its placeholder")
	}
	var before, after string
	const queryText = `return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false),'\n')`
	editorLua(t, m, queryText, &before, m.neovimEditor.windows["query"])
	for _, modal := range []bool{false, true} {
		m.State.VimMode = modal
		editorLua(t, m, `_G.veloql_set_vim_mode(...)`, nil, modal)
		m.contentFocus = actEditorResponse
		m.Update(tea.KeyPressMsg{Code: '_', Mod: tea.ModCtrl})
		m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"}) // typing; x would be the Close pane key
		m.Update(tea.PasteMsg{Content: "must not reach Query"})
	}
	editorLua(t, m, queryText, &after, m.neovimEditor.windows["query"])
	if before != after {
		t.Fatal("input to an unavailable response mutated the fallback query window")
	}
	var attempts int
	editorLua(t, m, `return _G.inactive_load_attempts`, &attempts)
	if attempts != 1 {
		t.Fatalf("ordinary input retried the failing response load %d times", attempts)
	}
	editorLua(t, m, `vim.fn.bufload=_G.restore_inactive_bufload`, nil)
	// Changing the response view is an explicit retry; unchanged redraw/input
	// must not repeatedly hit the failing filesystem/native load path.
	owner.responseView = 1
	m.syncEditorPanes()
	if !owner.responseAvailable || owner.responsePhase != attemptSucceeded || owner.responseErr != "" {
		t.Fatal("successful pair retry did not recover response state")
	}
	if strings.Contains(m.status, responseLoadErrorPrefix) {
		t.Fatal("successful retry left the old load error in the footer")
	}
	// Both views show the one response buffer.
	var guarded bool
	editorLua(t, m, `local b=vim.fn.bufnr(...);return b>=0 and vim.api.nvim_buf_is_loaded(b) and vim.bo[b].readonly and not vim.bo[b].modifiable`, &guarded, result.snapshot.bufferName(result.dir))
	if !guarded {
		t.Fatal("retry did not prepare the guarded response buffer")
	}
}

func TestCommittedResponseCanRetryDisplay(t *testing.T) {
	for _, previous := range []bool{false, true} {
		t.Run(map[bool]string{false: "first", true: "previous"}[previous], func(t *testing.T) {
			m := editorUsabilityFixture(t)
			r := m.request()
			r.responseAvailable = false
			if previous {
				finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", "{\"data\":\"old\"}"))
				m.syncEditorPanes()
			}
			old := r.responseSnapshot
			r.responseGeneration = 1
			r.responsePending = true
			result := stagedEditorResponse(t, r, "200 OK", "{\"data\":\"new\"}")
			commit := m.receiveEditorResponse(result)
			if commit == nil {
				t.Fatal("missing commit observer")
			}
			committed := commit().(editorHTTPCommitted)
			if committed.err != nil {
				t.Fatal(committed.err)
			}
			failResponseStage(t, m, result.snapshot.bufferName(result.dir), "injected display failure")
			m.receiveCommittedResponse(committed)
			restoreResponseStage(t, m)
			m.syncEditorPanes()
			if r.responseAvailable != previous || r.responseSnapshot != old || r.responsePhase != attemptFailed {
				t.Fatal("load failure replaced the displayed response")
			}
			r.responseView = 1
			m.syncEditorPanes()
			if !r.responseAvailable || r.responseSnapshot == nil || r.responseSnapshot.ID != result.snapshot.ID || r.responsePhase != attemptSucceeded || r.responseErr != "" || strings.Contains(m.status, responseLoadErrorPrefix) {
				t.Fatal("response retry did not recover its durable pair")
			}
			var text string
			editorLua(t, m, `return table.concat(vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(...),0,-1,false),'\n')`, &text, m.neovimEditor.windows["response"])
			if !strings.Contains(text, `"new"`) || strings.Contains(text, `"old"`) {
				t.Fatal("retry showed an older native generation", text)
			}
		})
	}
}

func TestPreviousResponseLoadFailureDoesNotCancelNewAttempt(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	m.current().Active = 1
	m.syncEditorPanes()
	r.responseGeneration = 1
	finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", "{\"data\":\"previous\"}"))
	cancelled := false
	r.responseGeneration++
	r.responsePending, r.responsePhase = true, attemptRunning
	r.responseCancel = func() { cancelled = true }
	editorLua(t, m, `local suffix=...;local original=vim.fn.bufload;_G.restore_previous_bufload=original;vim.fn.bufload=function(b) if vim.api.nvim_buf_get_name(b):sub(-#suffix)==suffix then error('injected previous display failure') end;return original(b) end`, nil, "response.bin."+r.responseSnapshot.ID)
	m.current().Active = 0
	m.syncEditorPanes()
	editorLua(t, m, `vim.fn.bufload=_G.restore_previous_bufload`, nil)
	if cancelled || !r.responsePending || r.responsePhase != attemptRunning || r.responseAvailable {
		t.Fatal("previous snapshot load failure cancelled or replaced the current attempt")
	}
	r.responseView = 1
	m.syncEditorPanes()
	if cancelled || !r.responsePending || r.responsePhase != attemptRunning || !r.responseAvailable || r.responseErr != "" {
		t.Fatal("previous snapshot retry changed the current attempt")
	}
}

func TestPreviousResponseLoadFailurePreservesAttemptOutcome(t *testing.T) {
	for _, phase := range []attemptPhase{attemptCancelled, attemptFailed} {
		t.Run(string(phase), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			r := m.request()
			m.current().Active = 1
			m.syncEditorPanes()
			r.responseGeneration = 1
			finishEditorResponse(t, m, stagedEditorResponse(t, r, "200 OK", "{\"data\":\"previous\"}"))
			r.responseGeneration++
			r.responsePhase, r.responseErr = phase, "latest attempt outcome"
			editorLua(t, m, `local suffix=...;local original=vim.fn.bufload;_G.restore_outcome_bufload=original;vim.fn.bufload=function(b) if vim.api.nvim_buf_get_name(b):sub(-#suffix)==suffix then error('injected previous load failure') end;return original(b) end`, nil, "response.bin."+r.responseSnapshot.ID)
			m.current().Active = 0
			m.syncEditorPanes()
			editorLua(t, m, `vim.fn.bufload=_G.restore_outcome_bufload`, nil)
			if r.responsePhase != phase || r.responseErr != "latest attempt outcome" {
				t.Fatal("previous response load overwrote the latest attempt outcome")
			}
			r.responseView = 1
			m.syncEditorPanes()
			if !r.responseAvailable || r.responsePhase != phase || r.responseErr != "latest attempt outcome" {
				t.Fatal("previous response recovery overwrote the latest attempt outcome")
			}
		})
	}
}

// Responses stored by earlier versions are regenerable: a tab with only
// those shows no response, and its first commit deletes them while a failed
// display of that commit still recovers on the next pane change.
func TestFirstResponseReplacesLegacyFilesAndRecovers(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	root := filepath.Dir(r.queryPath)
	for _, name := range []string{"response.json", "response.http", "response-manifest.json"} {
		if err := atomicWriteFile(filepath.Join(root, name), []byte(`{"data":"legacy"}`)); err != nil {
			t.Fatal(err)
		}
	}
	r.responseSnapshot, r.responseAvailable, r.responsePreparedID = nil, false, ""
	m.neovimEditor.paneConfig = paneSignature{}
	m.syncEditorPanes()
	if r.responseAvailable {
		t.Fatal("legacy files shown as a response")
	}
	r.responseGeneration, r.responsePending = 1, true
	result := stagedEditorResponse(t, r, "201 Created", "{\"data\":\"new\"}")
	commit := m.receiveEditorResponse(result)
	if commit == nil {
		t.Fatal("missing first response commit")
	}
	committed := commit().(editorHTTPCommitted)
	if committed.err != nil {
		t.Fatal(committed.err)
	}
	failResponseStage(t, m, result.snapshot.bufferName(root), "injected first committed load failure")
	m.receiveCommittedResponse(committed)
	restoreResponseStage(t, m)
	for _, name := range []string{"response.json", "response.http", "response-manifest.json"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("%s survived the first commit: %v", name, err)
		}
	}
	m.syncEditorPanes()
	if r.responseAvailable || r.responsePhase != attemptFailed {
		t.Fatal("a failed display published the response")
	}
	r.responseView = 1
	m.syncEditorPanes()
	if r.responseSnapshot == nil || r.responseSnapshot.ID != result.snapshot.ID || r.responsePhase != attemptSucceeded || r.responseErr != "" {
		t.Fatal("the retry did not select the committed response")
	}
}

func TestShutdownDrainsAuthorizedCommitWithoutCommandDispatch(t *testing.T) {
	m := hostFixture(t)
	r := m.request()
	root := filepath.Dir(r.queryPath)
	r.responsePending = true
	r.responseGeneration = 1
	snapshot, err := stageResponse(root, 1, "200 OK", "HTTP/1.1 200 OK\n", strings.NewReader("{}"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	observer := m.receiveEditorResponse(editorHTTPResult{queryPath: r.queryPath, dir: root, generation: 1, snapshot: snapshot})
	if observer == nil {
		t.Fatal("missing commit observer")
	}
	if err := m.FlushSession(); err != nil {
		t.Fatal(err)
	}
	if r.responseCommitWork != nil || r.responsePending || r.responseSnapshot == nil || r.responseSnapshot.ID != snapshot.ID {
		t.Fatal("shutdown lost authorized commit")
	}
	if observer().(editorHTTPCommitted).snapshot.ID != snapshot.ID {
		t.Fatal("observer could not read already-drained result")
	}
}

func TestShutdownCancelsAndDrainsRequestWorkers(t *testing.T) {
	m := editorUsabilityFixture(t)
	r := m.request()
	editorLua(t, m, `local b=vim.fn.bufnr(...);vim.api.nvim_buf_set_lines(b,0,-1,false,{'{}'})`, nil, requestDocumentPath(r.queryPath, "variables.json"))
	r.url.SetValue("https://example.test/graphql")
	entered := make(chan struct{})
	r.responseClient = &http.Client{Transport: editorTransport(func(req *http.Request) (*http.Response, error) {
		close(entered)
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	observer := m.sendEditorRequest()
	if observer == nil {
		t.Fatal(m.status)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	if err := m.FlushSession(); err != nil {
		t.Fatal(err)
	}
	if len(m.requestWorkers) != 0 || r.responsePending || r.responsePhase != attemptCancelled {
		t.Fatal("shutdown retained request work")
	}
	if !errors.Is(observer().(editorHTTPResult).err, context.Canceled) {
		t.Fatal("request was not cancelled")
	}
}
