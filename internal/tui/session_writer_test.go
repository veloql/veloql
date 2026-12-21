package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func awaitSessionWrite(t *testing.T, started <-chan uint64) uint64 {
	t.Helper()
	select {
	case revision := <-started:
		return revision
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not start")
		return 0
	}
}
func TestSessionWriterOrdersAndReplacesPending(t *testing.T) {
	t.Parallel()
	started := make(chan uint64, 4)
	release := make(chan struct{})
	var mu sync.Mutex
	var writes []uint64
	w := newSessionWriter(func(s *sessionSnapshot) error {
		started <- s.revision
		if s.revision == 1 {
			<-release
		}
		mu.Lock()
		writes = append(writes, s.revision)
		mu.Unlock()
		return nil
	})
	w.submit(&sessionSnapshot{revision: 1})
	if got := awaitSessionWrite(t, started); got != 1 {
		t.Fatal(got)
	}
	w.submit(&sessionSnapshot{revision: 2})
	latest := &sessionSnapshot{revision: 3}
	w.submit(latest)
	// Out-of-order submissions cannot replace the latest snapshot.
	w.submit(&sessionSnapshot{revision: 2})
	close(release)
	if got := awaitSessionWrite(t, started); got != 3 {
		t.Fatal(got)
	}
	if rev, err := w.flush(latest); rev != 3 || err != nil {
		t.Fatalf("flush: %d %v", rev, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(writes, []uint64{1, 3}) {
		t.Fatal(writes)
	}
}
func TestSessionWriterFailureRemainsDirtyAndFlushRetries(t *testing.T) {
	t.Parallel()
	failure := errors.New("disk full")
	calls := 0
	w := newSessionWriter(func(*sessionSnapshot) error {
		calls++
		if calls == 1 {
			return failure
		}
		return nil
	})
	s := &sessionSnapshot{revision: 1}
	w.submit(s)
	ack := w.waitAck()().(sessionAck)
	if ack.Err != failure {
		t.Fatal(ack)
	}
	// Wait for the failed drain, without submitting a retry.
	w.mu.Lock()
	done := w.done
	w.mu.Unlock()
	<-done
	if w.committed != 0 || calls != 1 {
		t.Fatalf("failed revision saved: %d (%d calls)", w.committed, calls)
	}
	if rev, err := w.flush(s); rev != 1 || err != nil {
		t.Fatalf("retry: %d %v", rev, err)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}
func TestSessionWriterFinalFailure(t *testing.T) {
	t.Parallel()
	failure := errors.New("permission denied")
	w := newSessionWriter(func(*sessionSnapshot) error { return failure })
	if rev, err := w.flush(&sessionSnapshot{revision: 5}); rev != 0 || err != failure {
		t.Fatalf("flush: %d %v", rev, err)
	}
}

func TestSessionWriterCheckpointFailureRetriesWithoutAnotherRevision(t *testing.T) {
	t.Parallel()
	writes, syncs := 0, 0
	w := newSessionWriter(func(*sessionSnapshot) error { writes++; return nil })
	failure := errors.New("checkpoint failed")
	w.sync = func() error {
		syncs++
		if syncs == 1 {
			return failure
		}
		return nil
	}
	s := &sessionSnapshot{revision: 1}
	if _, err := w.flush(s); err != failure {
		t.Fatalf("missing checkpoint failure: %v", err)
	}
	if _, err := w.flush(s); err != nil || writes != 1 || syncs != 2 {
		t.Fatalf("retry: err=%v writes=%d syncs=%d", err, writes, syncs)
	}
}
func TestSessionWriterFailureKeepsNewerPending(t *testing.T) {
	t.Parallel()
	started := make(chan uint64, 2)
	release := make(chan struct{})
	w := newSessionWriter(func(s *sessionSnapshot) error {
		started <- s.revision
		if s.revision == 1 {
			<-release
			return errors.New("first failed")
		}
		return nil
	})
	w.submit(&sessionSnapshot{revision: 1})
	awaitSessionWrite(t, started)
	s := &sessionSnapshot{revision: 2}
	w.submit(s)
	close(release)
	if rev, err := w.flush(s); rev != 2 || err != nil {
		t.Fatalf("new pending: %d %v", rev, err)
	}
}
func TestSessionPersistenceSlowWriteDoesNotBlockCapture(t *testing.T) {
	m := New(DefaultState())
	started := make(chan uint64, 2)
	release := make(chan struct{})
	m.sessionWriter = newSessionWriter(func(s *sessionSnapshot) error {
		started <- s.revision
		if s.revision == 1 {
			<-release
		}
		return nil
	})
	m.captureSession(false)
	m.submitSession()
	awaitSessionWrite(t, started)
	finished := make(chan struct{})
	go func() { m.tabOffset = 1; m.captureSession(false); m.submitSession(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("capture blocked behind disk write")
	}
	close(release)
	if err := m.flushSessionMetadata(); err != nil {
		t.Fatal(err)
	}
	if m.sessionAcknowledged != m.sessionDirty {
		t.Fatal("shutdown returned before latest revision")
	}
}
func TestSessionPersistenceSnapshotsAreImmutableAndShared(t *testing.T) {
	t.Parallel()
	m := New(DefaultState())
	m.current().Tabs = make([]Tab, 4096)
	for i := range m.current().Tabs {
		m.current().Tabs[i] = Tab{Name: "Query"}
	}
	m.sessionWriter = newSessionWriter(func(*sessionSnapshot) error { return nil })
	m.captureSession(false)
	before := m.sessionSnapshot
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	revision := m.sessionDirty
	for range 100 {
		m.captureSession(false)
	}
	if m.sessionSnapshot != before || m.sessionDirty != revision {
		t.Fatal("unchanged events dirtied metadata")
	}
	m.tabOffset = 3
	m.captureSession(false)
	offset := m.sessionSnapshot
	if offset.Workspaces[0].Tabs != before.Workspaces[0].Tabs {
		t.Fatal("offset copied request records")
	}
	m.request().url.SetValue("https://example.test/")
	m.captureSession(false)
	after := m.sessionSnapshot
	if after.Workspaces[0].Tabs.right != before.Workspaces[0].Tabs.right {
		t.Fatal("request update copied unchanged subtree")
	}
	if before.Workspaces[0].Tabs.at(0).Request != nil || offset.UI.TabOffset != 3 || before.UI.TabOffset != 0 {
		t.Fatal("snapshot was mutated after publication")
	}
	if after.Workspaces[0].Tabs.at(0).Request.URL != "https://example.test/" {
		t.Fatal("request change missing")
	}
	afterJSON, err := json.Marshal(after)
	if err != nil || !strings.Contains(string(afterJSON), "https://example.test/") || strings.Contains(string(beforeJSON), "https://example.test/") {
		t.Fatal("cached metadata encoding was stale", err)
	}
}
func TestSessionPersistenceMetadataRoundTripAndInterrupted(t *testing.T) {
	t.Parallel()
	m := New(DefaultState())
	r := m.request()
	r.url.SetValue("https://example.test/graphql")
	r.url.SetCursor(8)
	r.responsePhase = attemptInstalling
	r.responseGeneration = 9
	r.responsePending = true
	path := filepath.Join(t.TempDir(), "session.json")
	if err := m.EnableSessionPersistence(path); err != nil {
		t.Fatal(err)
	}
	m.resizingSidebar = true
	m.sidebarSize = 41
	r.queryWidth = 37
	m.resizingRequest = actRequestHorizontal
	if err := m.flushSessionMetadata(); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	next := layoutOf(s.Workspaces[0].Tabs[0].Host)
	if next.responsePhase != attemptFailed || next.responseErr != "Request interrupted" || next.responsePending || next.responseGeneration != 9 {
		t.Fatalf("restored interrupted attempt: %#v", next)
	}
	if next.url.Value() != r.url.Value() || next.url.Position() != 8 || next.queryWidth != 37 || s.UI.SidebarSize != 41 {
		t.Fatal("metadata not restored")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	if _, ok := value["revision"]; ok {
		t.Fatal("runtime revision persisted")
	}
}
func TestSessionPersistenceErrorAcknowledgementAndRetry(t *testing.T) {
	t.Parallel()
	m := New(DefaultState())
	failure := errors.New("disk full")
	m.sessionWriter = newSessionWriter(func(*sessionSnapshot) error { return failure })
	m.captureSession(false)
	m.submitSession()
	ack := m.sessionWriter.waitAck()().(sessionAck)
	m.updateSessionPersistence(ack)
	if m.sessionAcknowledged != 0 || m.status != "Save session: disk full" {
		t.Fatalf("error acknowledgement: %d %s", m.sessionAcknowledged, m.status)
	}
	if err := m.flushSessionMetadata(); err != failure {
		t.Fatalf("shutdown hid failure: %v", err)
	}
}
func BenchmarkSessionUnchangedCapture(b *testing.B) {
	for _, n := range []int{1, 200, 2000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			m := New(DefaultState())
			m.current().Tabs = make([]Tab, n)
			for i := range m.current().Tabs {
				m.current().Tabs[i] = Tab{Name: "Query", Host: newRequestLayout()}
				layoutOf(m.current().Tabs[i].Host).url.SetValue("{{endpoint}}")
			}
			m.sessionWriter = newSessionWriter(func(*sessionSnapshot) error { return nil })
			m.captureSession(false)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				m.captureSession(false)
			}
		})
	}
}

func BenchmarkSessionRequestMutation(b *testing.B) {
	tabs := make([]Tab, 2000)
	for i := range tabs {
		tabs[i] = Tab{Name: fmt.Sprintf("Request %04d", i), Host: newRequestLayout()}
		layoutOf(tabs[i].Host).url.SetValue("https://example.test/graphql")
	}
	tree := buildSessionTabs(tabs)
	if _, err := tree.MarshalJSON(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		record := *tree.at(0)
		request := *record.Request
		request.Operation += "x"
		if len(request.Operation) > 10 {
			request.Operation = "Audit"
		}
		record.Request = &request
		tree = tree.replace(0, &record)
		if _, err := json.Marshal(tree); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSessionTabsEncodingMatchesFlatRecords(t *testing.T) {
	t.Parallel()
	for _, count := range []int{1, 3, 2000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			tabs := make([]Tab, count)
			for i := range tabs {
				tabs[i] = Tab{Name: fmt.Sprintf("日本語 [%d] \"<>&\"\n", i)}
				if i%2 == 0 {
					tabs[i].Host = newRequestLayout()
					layoutOf(tabs[i].Host).url.SetValue("https://example.test/?q=\"nested\"")
				}
			}
			tree := buildSessionTabs(tabs)
			var trees []*sessionTabs
			var expected [][]byte
			for _, index := range []int{-1, 0, count / 2, count - 1} {
				if index >= 0 {
					record := *tree.at(index)
					record.Name += " renamed"
					tree = tree.replace(index, &record)
				}
				flat := make([]*sessionTab, count)
				for i := range flat {
					flat[i] = tree.at(i)
				}
				want, err := json.Marshal(flat)
				if err != nil {
					t.Fatal(err)
				}
				trees, expected = append(trees, tree), append(expected, want)
			}
			// Concurrent encoders may share unchanged immutable records. Older
			// revisions must retain both their bytes and their original ordering.
			var wg sync.WaitGroup
			for i, snapshot := range trees {
				wg.Go(func() {
					for range 3 {
						got, err := json.Marshal(snapshot)
						if err != nil || string(got) != string(expected[i]) {
							t.Errorf("snapshot %d differs from flat encoding: %v", i, err)
						}
					}
				})
			}
			wg.Wait()
		})
	}
}

func TestSessionPersistenceInactiveResponseMessages(t *testing.T) {
	t.Parallel()
	for _, committed := range []bool{false, true} {
		m := New(DefaultState())
		m.current().Tabs = append(m.current().Tabs, Tab{Name: "Inactive"})
		r := newRequestLayout()
		r.queryPath = "/inactive/query.graphql"
		m.current().Tabs[1].Host = r
		m.requestPaths = map[string]*requestLayout{r.queryPath: r}
		m.sessionWriter = newSessionWriter(func(*sessionSnapshot) error { return nil })
		m.captureSession(false)
		r.responsePhase = attemptFailed
		r.responseErr = "network failed"
		r.responseGeneration = 17
		var msg any = editorHTTPResult{queryPath: r.queryPath, generation: 17}
		if committed {
			msg = editorHTTPCommitted{queryPath: r.queryPath, generation: 17}
		}
		m.updateSessionPersistence(msg)
		saved := m.sessionSnapshot.Workspaces[0].Tabs.at(1).Request
		if saved.ResponseErr != "network failed" || saved.ResponseGeneration != 17 || saved.ResponsePhase != "failed" {
			t.Fatalf("inactive response lost: %#v", saved)
		}
		if err := m.flushSessionMetadata(); err != nil {
			t.Fatal(err)
		}
	}
}
