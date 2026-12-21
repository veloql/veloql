package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/veloql/veloql/internal/composer"

	tea "charm.land/bubbletea/v2"
)

func refreshEnvironmentCache(t *testing.T, m *Model) environmentFreshnessResult {
	t.Helper()
	result := m.environmentFreshnessCmd()().(environmentFreshnessResult)
	if !m.receiveEnvironmentFreshness(result) {
		t.Fatal("freshness unexpectedly stale")
	}
	return result
}

func TestEnvironmentSnapshotNoEventReadsAndExplicitFreshness(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.sessionPath = filepath.Join(t.TempDir(), "session.json")
	m.current().Environment = "test"
	path := m.environmentsPath()
	if err := os.WriteFile(path, []byte(`{"test":{"limit":9007199254740993}}`), 0600); err != nil {
		t.Fatal(err)
	}
	first := refreshEnvironmentCache(t, m)
	if first.snapshot == nil {
		t.Fatal("first revision was not parsed")
	}
	revision := m.environmentCache.revision
	if again := refreshEnvironmentCache(t, m); again.snapshot != nil {
		t.Fatal("unchanged source reparsed")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// Normal event processing/redraw/preview consumers must retain the cached
	// source even when the filesystem changes underneath them.
	for i := 0; i < 20; i++ {
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 30, Y: 0})
		m.layout()
		values, err := m.environmentValues()
		if err != nil || values["limit"] != json.Number("9007199254740993") {
			t.Fatalf("event reread environment: %v %v", values, err)
		}
	}
	if m.environmentCache.revision != revision {
		t.Fatal("ordinary events changed revision")
	}
	refreshEnvironmentCache(t, m)
	if _, err := m.environmentValues(); err == nil {
		t.Fatal("explicit freshness ignored deleted environment")
	}
}

func TestEnvironmentSnapshotInvalidRevisionsAndStaleWorkers(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.sessionPath = filepath.Join(t.TempDir(), "session.json")
	m.current().Environment = "test"
	path := m.environmentsPath()
	m.publishEnvironmentSource(path, `{"test":{"limit":25}}`, nil)
	pending := m.environmentFreshnessCmd()
	m.publishEnvironmentSource(path, `{ invalid`, nil)
	if m.receiveEnvironmentFreshness(pending().(environmentFreshnessResult)) {
		t.Fatal("worker overwrote newer native edit")
	}
	if _, err := m.environmentValues(); err == nil {
		t.Fatal("invalid edit reused last good values")
	}
	revision, problem := m.environmentCache.revision, m.environmentCache.err
	m.publishEnvironmentSource(path, `{ invalid`, nil)
	if m.environmentCache.revision != revision || m.environmentCache.err != problem {
		t.Fatal("unchanged invalid source reparsed")
	}
	m.current().Environment = ""
	if _, _, _, err := m.resolvedRequestInputs("https://example.com", `{}`, `{}`); err != nil {
		t.Fatalf("None blocked by invalid environment: %v", err)
	}
	m.publishEnvironmentSource(path, `{"test":{"limit":26}}`, nil)
	m.current().Environment = "test"
	values, err := m.environmentValues()
	if err != nil || values["limit"] != json.Number("26") {
		t.Fatal(values, err)
	}
}

func TestEnvironmentColdConsumersNeverRead(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.sessionPath = filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(m.environmentsPath(), []byte(`{"test":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.current().Environment = "test"
	if _, err := m.environmentValues(); err == nil {
		t.Fatal("cold consumer performed implicit disk read")
	}
	if m.environmentCache.ready {
		t.Fatal("cold consumer populated cache")
	}
	refreshEnvironmentCache(t, m)
	if _, err := m.environmentValues(); err != nil {
		t.Fatal(err)
	}
}

func TestComposerCursorReusesSyntaxAndTree(t *testing.T) {
	t.Parallel()
	m := fixture()
	m.width, m.height = 140, 42
	loadComposerSchema(t, m)
	text := `query A { first: user(id:"1") { name id } } query B { second: user(id:"2") { name } }`
	m.composerDocument(text, 1, 32, true)
	c := m.composer()
	syntax, ast, tree := c.syntax, c.document.AST, c.tree
	for _, column := range []int{31, 33, 34, 35, 31} {
		m.composerDocument(text, 1, column, true)
		if c.syntax != syntax || c.document.AST != ast || c.tree != tree {
			t.Fatal("cursor-only movement reparsed/rebuilt unchanged context")
		}
	}
	m.composerDocument(text, 1, len(text)-4, true)
	if c.syntax != syntax || c.document.AST != ast || c.tree == tree || c.document.Operation.Name != "B" {
		t.Fatal("operation context failed to rebuild using shared syntax")
	}
	m.composerDocument(`query A {`, 1, 9, true)
	if c.document != nil || c.tree != nil || c.editError == "" {
		t.Fatal("incomplete syntax left stale mutation target")
	}
	invalid := c.syntax
	m.composerDocument(`query A {`, 1, 3, true)
	if c.syntax != invalid {
		t.Fatal("cursor movement reparsed incomplete syntax")
	}
}

func TestComposerNoneIgnoresEnvironmentRevision(t *testing.T) {
	m := hostFixture(t)
	loadComposerSchema(t, m)
	c := m.composer()
	m.publishEnvironmentSource(m.environmentsPath(), `{ invalid`, nil)
	before := c.schema
	if cmd := m.syncComposerSchema(false); cmd != nil {
		t.Fatal("None triggered schema fetch for unrelated environment revision")
	}
	if c.schema != before || c.key != "fixture" {
		t.Fatal("None lost schema after environment revision")
	}
}

func TestRevisionWorkCallBudgets(t *testing.T) {
	m := hostFixture(t)
	loadComposerSchema(t, m)
	m.contentFocus = actRequestUrl // Keep this fixture's schema, without HTTP.
	m.current().Environment = "test"
	const marker = "revisionBudgetMarker"
	const environment = `{"test":{"limit":25,"` + marker + `":true}}`
	if err := os.WriteFile(m.environmentsPath(), []byte(environment), 0600); err != nil {
		t.Fatal(err)
	}
	var reads, parses, queryParses atomic.Int64
	probeEnvironmentRead(t, m.environmentsPath(), func(path string) ([]byte, error) { reads.Add(1); return os.ReadFile(path) })
	probeEnvironmentParse(t, marker, func(data []byte) (map[string]map[string]any, error) { parses.Add(1); return parseEnvironments(data) })
	probeQuerySyntax(t, "RevisionBudgetMarker", func(text string) *composer.Syntax { queryParses.Add(1); return composer.ParseSyntax(text) })
	refreshEnvironmentCache(t, m)
	query := `query RevisionBudgetMarkerExample { user(id:"1") { name id } }`
	m.receiveEditorOperations(m.request().queryPath, query)
	m.composerDocument(query, 1, 30, true)
	if reads.Load() != 1 || parses.Load() != 1 || queryParses.Load() != 1 {
		t.Fatalf("initial revisions: reads=%d environment parses=%d Query parses=%d", reads.Load(), parses.Load(), queryParses.Load())
	}
	for i := 0; i < 50; i++ {
		m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelDown})
		m.layout()
		m.receiveEditorOperations(m.request().queryPath, query)
		m.composerDocument(query, 1, 30+i%3, true)
	}
	if reads.Load() != 1 || parses.Load() != 1 || queryParses.Load() != 1 {
		t.Fatalf("unchanged wheel/redraw/cursor work: reads=%d environment parses=%d Query parses=%d", reads.Load(), parses.Load(), queryParses.Load())
	}
	refreshEnvironmentCache(t, m)
	if reads.Load() != 2 || parses.Load() != 1 {
		t.Fatal("unchanged explicit freshness reparsed source")
	}
	m.publishEnvironmentSource(m.environmentsPath(), `{ invalid `+marker, nil)
	m.publishEnvironmentSource(m.environmentsPath(), `{ invalid `+marker, nil)
	if parses.Load() != 2 {
		t.Fatal("invalid native source did not have exactly one parse per revision")
	}
	query = `query RevisionBudgetMarkerExample {`
	m.receiveEditorOperations(m.request().queryPath, query)
	m.composerDocument(query, 1, 4, true)
	m.composerDocument(query, 1, 8, true)
	if queryParses.Load() != 2 {
		t.Fatalf("invalid Query revision parsed %d times instead of once", queryParses.Load()-1)
	}
}

// environmentFreshnessWheel blocks the freshness read and returns the function
// that sends a wheel and reports whether the viewport moved.
func environmentFreshnessWheel(t *testing.T) (wheel func() bool) {
	t.Helper()
	m := hostFixture(t)
	for i := 0; i < 20; i++ {
		m.current().Tabs = append(m.current().Tabs, Tab{Name: "Extra request"})
	}
	m.MarkSessionDirty()
	m.layout()
	started, release := make(chan struct{}), make(chan struct{})
	probeEnvironmentRead(t, m.environmentsPath(), func(string) ([]byte, error) {
		close(started)
		<-release
		return []byte(`{"test":{"limit":25}}`), nil
	})
	command := m.environmentActionCmd("refresh")
	finished := make(chan tea.Msg, 1)
	go func() { finished <- command() }()
	t.Cleanup(func() { close(release); <-finished })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("freshness read did not start")
	}
	return func() bool {
		before := m.tabOffset
		// The read is held until the test ends: an Update that waited for it
		// could never return, so returning at all is the property; the hang
		// bound is not a speed limit.
		done := make(chan struct{})
		go func() {
			m.Update(tea.MouseWheelMsg{X: 40, Y: 0, Button: tea.MouseWheelDown})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the wheel is waiting for the freshness read")
		}
		return m.tabOffset != before
	}
}

func TestEnvironmentFreshnessReadDoesNotBlockInput(t *testing.T) {
	if !environmentFreshnessWheel(t)() {
		t.Fatal("wheel did not change its viewport while freshness was blocked")
	}
}

// The speed limit of the same property, serial and alone in make e2e: a wheel
// during a blocked freshness read costs the viewport move and nothing else.
func TestEnvironmentFreshnessReadDelaysInputByLessThanAFrame(t *testing.T) {
	skipTimedUnderShort(t)
	wheel := environmentFreshnessWheel(t)
	start := time.Now()
	wheel()
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("wheel waited for the freshness read: %s", elapsed)
	}
}

// The worker must retain the read dependency it captured when the command was
// built, even after the package variable is restored. This test swaps the
// package variable, so it is serial (it never calls t.Parallel, and serial tests
// finish before any parallel test resumes); the parallel tests use the probe
// registry instead.
func TestEnvironmentFreshnessWorkerRetainsItsCapturedRead(t *testing.T) {
	m, _ := fakeEditorModel(t)
	started, release := make(chan struct{}), make(chan struct{})
	original := readEnvironmentFile
	readEnvironmentFile = func(string) ([]byte, error) {
		close(started)
		<-release
		return []byte(`{"test":{"limit":25}}`), nil
	}
	command := m.environmentActionCmd("refresh")
	readEnvironmentFile = original // the worker must keep the captured function
	finished := make(chan tea.Msg, 1)
	go func() { finished <- command() }()
	t.Cleanup(func() { close(release); <-finished })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("the worker did not use the read it captured")
	}
}
