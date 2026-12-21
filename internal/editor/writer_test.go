package editor

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neovim/go-client/nvim"
)

// fakeWire plays Neovim's side of the connection for the writer. Requests
// run one at a time in the order they arrive, and only while no command is
// pending (blocked), as Neovim runs them between commands. Input is read at
// once; a key in ends finishes the pending command. nvim_get_mode answers from
// mode when it is set, else from the state. log records what Neovim did, in
// order: "key:x", "run:name".
type fakeWire struct {
	mu      sync.Mutex
	cond    *sync.Cond
	blocked bool
	ends    map[string]bool
	mode    func() (*nvim.Mode, error)
	input   func(keys string)
	log     []string
	runs    []func()
}

func newFakeWire() *fakeWire {
	f := &fakeWire{ends: map[string]bool{}}
	f.cond = sync.NewCond(&f.mu)
	go f.serve()
	return f
}

func (f *fakeWire) serve() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for {
		for len(f.runs) == 0 || f.blocked {
			f.cond.Wait()
		}
		run := f.runs[0]
		f.runs = f.runs[1:]
		f.mu.Unlock()
		run()
		f.mu.Lock()
	}
}

func (f *fakeWire) wire() editorWire {
	return editorWire{call: func(method string, result interface{}, args []interface{}, done func(error)) {
		switch method {
		case "nvim_get_mode":
			go func() {
				f.mu.Lock()
				probe := f.mode
				answer := &nvim.Mode{Mode: "n", Blocking: f.blocked}
				f.mu.Unlock()
				var err error
				if probe != nil {
					answer, err = probe()
				}
				if err == nil {
					*result.(*nvim.Mode) = *answer
				}
				done(err)
			}()
		case "nvim_input":
			key := args[0].(string)
			f.mu.Lock()
			hook := f.input
			f.log = append(f.log, "key:"+key)
			if f.ends[key] {
				f.blocked = false
				f.cond.Broadcast()
			}
			f.mu.Unlock()
			if hook != nil {
				hook(key)
			}
			go done(nil)
		case "test_run":
			name, run := args[0].(string), args[1].(func() error)
			f.mu.Lock()
			f.runs = append(f.runs, func() {
				err := run()
				f.mu.Lock()
				f.log = append(f.log, "run:"+name)
				f.mu.Unlock()
				done(err)
			})
			f.cond.Broadcast()
			f.mu.Unlock()
		default:
			panic("fakeWire: " + method)
		}
	}}
}

// request is a host request that runs run in the fake Neovim.
func (f *fakeWire) request(q *editorCalls, name string, run func() error) func(func(error)) {
	return q.request("test_run", nil, name, run)
}

func (f *fakeWire) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func testEditorCalls(t *testing.T, blocking func() (bool, error), deadline time.Duration) (*editorCalls, *fakeWire) {
	f := newFakeWire()
	if blocking != nil {
		f.mode = func() (*nvim.Mode, error) {
			b, err := blocking()
			return &nvim.Mode{Mode: "n", Blocking: b}, err
		}
	}
	q := newEditorCalls(f.wire(), 5*time.Millisecond, 5*time.Millisecond, deadline)
	t.Cleanup(q.close)
	return q, f
}

func waitSettled(t *testing.T, q *editorCalls) {
	t.Helper()
	select {
	case <-q.settled:
	case <-time.After(2 * time.Second):
		t.Fatal("the abandoned request never reported settling")
	}
	if q.pending() {
		t.Fatal("settled while a request was still pending")
	}
	if !q.resync.Swap(false) {
		t.Fatal("settled without asking the host to resync")
	}
}

// A request queued behind a half-typed command is handed back unfinished. The
// guard sends nothing to Neovim but the request and a mode probe, the request
// still runs once the command ends, and the client reports that it settled.
func TestEditorCallsDeferARequestWhileNeovimWaitsForInput(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var ran atomic.Bool
	q, f := testEditorCalls(t, func() (bool, error) { return true, nil }, 2*time.Second)
	started := time.Now()
	err := q.do(f.request(q, "held", func() error { <-release; ran.Store(true); return nil }))
	if !errors.Is(err, ErrDeferred) || time.Since(started) > time.Second {
		t.Fatalf("err=%v after %s, want ErrDeferred at once", err, time.Since(started))
	}
	if !q.pending() {
		t.Fatal("the deferred request is not pending")
	}
	close(release)
	waitSettled(t, q)
	if !ran.Load() {
		t.Fatal("the deferred request never ran")
	}
}

// Nothing may block the host forever, even if the editor never answers. Behind
// the unanswered request the next one is handed back at once: it is queued as
// abandoned, and no mode probe runs for it (a structural check, not a time
// limit; the 1 s bounds are hang detectors for a 100 ms deadline).
func TestEditorCallsGiveUpWhenTheEditorNeverAnswers(t *testing.T) {
	t.Parallel()
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	var mu sync.Mutex
	probes := 0
	q, f := testEditorCalls(t, func() (bool, error) {
		mu.Lock()
		probes++
		mu.Unlock()
		return false, nil
	}, 100*time.Millisecond)
	first := make(chan error, 1)
	go func() { first <- q.do(f.request(q, "never", func() error { <-never; return nil })) }()
	select {
	case err := <-first:
		if !errors.Is(err, ErrNotAnswering) {
			t.Fatalf("err=%v, want ErrNotAnswering at the deadline", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a request the editor never answered held its caller past 1 s (deadline 100 ms)")
	}
	// The writer stops probing once nothing it sent is undecided.
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	asked := probes
	mu.Unlock()
	second := make(chan error, 1)
	go func() { second <- q.do(f.request(q, "second", func() error { return nil })) }()
	select {
	case err := <-second:
		if !errors.Is(err, ErrDeferred) {
			t.Fatalf("err=%v, want ErrDeferred behind an unanswered request", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the request behind an unanswered one held its caller past 1 s")
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if probes != asked {
		t.Fatalf("the request behind an unanswered one probed the mode %d times; it must be handed back without waiting", probes-asked)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.abandoned != 2 {
		t.Fatalf("abandoned=%d; want both requests abandoned, the second behind the first", q.abandoned)
	}
}

// A request that answers in time costs nothing: no mode query.
func TestEditorCallsLeaveAFastRequestAlone(t *testing.T) {
	t.Parallel()
	f := newFakeWire()
	f.mode = func() (*nvim.Mode, error) {
		t.Error("asked the mode of a request that had answered")
		return &nvim.Mode{}, nil
	}
	q := newEditorCalls(f.wire(), time.Second, time.Second, 2*time.Second)
	t.Cleanup(q.close)
	if err := q.do(f.request(q, "fast", func() error { return nil })); err != nil {
		t.Fatal(err)
	}
}

// The mode probe is itself a request. A busy or stopped Neovim answers no
// request at all, so the probe must not hold the caller past the deadline.
func TestGuardedCallBoundsAModeProbeThatNeverAnswers(t *testing.T) {
	t.Parallel()
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	q, f := testEditorCalls(t, func() (bool, error) { <-never; return false, nil }, 100*time.Millisecond)
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- q.do(f.request(q, "never", func() error { <-never; return nil })) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotAnswering) || time.Since(started) > time.Second {
			t.Fatalf("err=%v after %s, want ErrNotAnswering within the deadline", err, time.Since(started))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("guardedCall waited in a mode probe that never answered, past its 100 ms deadline")
	}
}

// Requests reach Neovim in the order the host made them, deferred or not.
func TestEditorCallsRunInOrder(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var mu sync.Mutex
	var order []int
	record := func(i int) func() error {
		return func() error { mu.Lock(); order = append(order, i); mu.Unlock(); return nil }
	}
	q, f := testEditorCalls(t, func() (bool, error) { return true, nil }, 2*time.Second)
	first := func() error { <-release; return record(0)() }
	if err := q.do(f.request(q, "0", first)); !errors.Is(err, ErrDeferred) {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := q.do(f.request(q, fmt.Sprint(i), record(i))); !errors.Is(err, ErrDeferred) {
			t.Fatalf("request %d: %v, want deferred behind the first", i, err)
		}
	}
	close(release)
	waitSettled(t, q)
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 4 || order[0] != 0 || order[1] != 1 || order[2] != 2 || order[3] != 3 {
		t.Fatalf("requests ran in order %v, want [0 1 2 3]", order)
	}
}

func TestGuardResultCopiesBackOnlyWhenCommitted(t *testing.T) {
	t.Parallel()
	var got int
	target, commit := guardResult(&got)
	*(target.(*int)) = 7
	if got != 0 {
		t.Fatal("the caller's variable changed before the commit")
	}
	commit()
	if got != 7 {
		t.Fatalf("got %d after commit, want 7", got)
	}
	if target, commit := guardResult(nil); target != nil {
		t.Fatal("nil result must stay nil")
	} else {
		commit()
	}
}

func TestSettleSendsEscapeOnlyInNormalAndVisualModes(t *testing.T) {
	t.Parallel()
	for mode, want := range map[string]bool{"n": true, "no": true, "niI": true, "v": true, "V": true, "\x16": true, "s": true,
		"i": false, "ic": false, "R": false, "c": false, "cv": false, "r": false, "": false} {
		if got := settlesWithEscape(mode); got != want {
			t.Errorf("settlesWithEscape(%q) = %t, want %t", mode, got, want)
		}
	}
}

// slowModeCalls is a writer whose editor answers the mode probe after delay,
// as Neovim does under load, and records the keys sent.
func slowModeCalls(t *testing.T, delay time.Duration, mode string, blocking bool) (*editorCalls, func() []string) {
	f := newFakeWire()
	f.mode = func() (*nvim.Mode, error) {
		time.Sleep(delay)
		return &nvim.Mode{Mode: mode, Blocking: blocking}, nil
	}
	var mu sync.Mutex
	var sent []string
	f.input = func(keys string) {
		mu.Lock()
		sent = append(sent, keys)
		mu.Unlock()
	}
	q := newEditorCalls(f.wire(), 5*time.Millisecond, 5*time.Millisecond, 2*time.Second)
	t.Cleanup(q.close)
	return q, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), sent...) }
}

// Quit and F7 with a pending count: the Escape has reached Neovim when settle
// returns, so the request after it (the final save, the toggle) is not queued
// behind the count. Under load the mode probe answers after 100 ms; settle
// still waits for it.
func TestSettleWaitsForASlowProbeAndSendsEscapeBeforeReturning(t *testing.T) {
	t.Parallel()
	for _, delay := range []time.Duration{0, 100 * time.Millisecond} {
		q, sent := slowModeCalls(t, delay, "n", true)
		q.settle(ProbeBound, false)
		if got := sent(); len(got) != 1 || got[0] != "<Esc>" {
			t.Fatalf("probe answering after %s: settle returned having sent %q, want the Escape sent before it returns", delay, got)
		}
	}
}

// Quit with Insert Ctrl-V pending under load: the probe answers after 100 ms,
// and the final save is still known to be deferred.
func TestFinalSaveDeferredWaitsForASlowProbe(t *testing.T) {
	t.Parallel()
	q, sent := slowModeCalls(t, 100*time.Millisecond, "i", true)
	if !q.finalSaveDeferred(ProbeBound, false) {
		t.Fatal("a slow probe was taken as an editor that is not waiting for a key")
	}
	q.settle(ProbeBound, false)
	if got := sent(); len(got) != 0 {
		t.Fatalf("settle sent %q in Insert mode", got)
	}
}

// Both probes are bounded: an editor that never answers holds neither.
func TestSettleProbesAreBounded(t *testing.T) {
	t.Parallel()
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	f := newFakeWire()
	f.mode = func() (*nvim.Mode, error) { <-never; return nil, ErrClosed }
	f.input = func(string) { t.Error("sent a key to an editor that never answered") }
	q := newEditorCalls(f.wire(), 5*time.Millisecond, 5*time.Millisecond, 2*time.Second)
	t.Cleanup(q.close)
	done := make(chan bool, 1)
	go func() {
		q.settle(50*time.Millisecond, false)
		done <- q.finalSaveDeferred(50*time.Millisecond, false)
	}()
	select {
	case deferred := <-done:
		if deferred {
			t.Fatal("an editor that answers nothing was taken as waiting for a key")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a probe that never answered held the caller")
	}
}

// While a request handed back is still pending, a new one is queued behind it
// and cannot run before the user's next key either: it is deferred at once,
// without the grace and the mode probe (each wheel event paid both).
func TestEditorCallsDeferAtOnceBehindAPendingDeferral(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var probes atomic.Int32
	q, f := testEditorCalls(t, func() (bool, error) { probes.Add(1); return true, nil }, 2*time.Second)
	if err := q.do(f.request(q, "held", func() error { <-release; return nil })); !errors.Is(err, ErrDeferred) {
		t.Fatal(err)
	}
	asked := probes.Load()
	if err := q.do(f.request(q, "next", func() error { return nil })); !errors.Is(err, ErrDeferred) {
		t.Fatalf("err=%v, want ErrDeferred behind the pending request", err)
	}
	if got := probes.Load(); got != asked {
		t.Fatalf("the second request probed the mode %d more times; behind a pending deferral it is deferred at once", got-asked)
	}
	close(release)
	waitSettled(t, q)
}

// P1: keys and mouse input are queued, never written on the caller's
// goroutine. Behind a request Neovim is still running (a stall the test
// controls), each post returns while the request is still running, and no
// input reaches Neovim before the request has run: Neovim reads input into
// typeahead at once and runs typeahead before queued requests, so input sent
// early would overtake it.
func TestEditorWriterHoldsInputBehindAStalledRequest(t *testing.T) {
	t.Parallel()
	q, f := testEditorCalls(t, nil, 2*time.Second)
	stall := make(chan struct{})
	q.post(editorRequest, f.request(q, "stall", func() error { <-stall; return nil }))
	for _, k := range []string{"a", "b", "c"} {
		q.post(editorInput, q.request("nvim_input", nil, k))
	}
	if got := f.events(); len(got) != 0 {
		t.Fatalf("Neovim saw %q while the request before them was still running", got)
	}
	close(stall)
	waitEvents(t, f, "run:stall", "key:a", "key:b", "key:c")
}

// L4 in the writer: a request is stuck behind a pending command (blocking).
// The writer sends one key at a time, probing after each, until a key ends the
// command; the keys after it wait until the request has run.
func TestEditorWriterSendsKeysAfterTheEndOfACommandBehindTheRequest(t *testing.T) {
	t.Parallel()
	q, f := testEditorCalls(t, nil, 2*time.Second)
	f.mu.Lock()
	f.blocked = true // a count is pending
	f.ends["x"] = true
	f.mu.Unlock()
	q.post(editorRequest, f.request(q, "focus", func() error { return nil }))
	for _, k := range []string{"x", "O", "z", "<Esc>"} {
		q.post(editorInput, q.request("nvim_input", nil, k))
	}
	waitEvents(t, f, "key:x", "run:focus", "key:O", "key:z", "key:<Esc>")
	waitSettledOrPending(t, q)
}

func waitEvents(t *testing.T, f *fakeWire, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got = f.events(); strings.Join(got, " ") == strings.Join(want, " ") {
			return
		}
	}
	t.Fatalf("Neovim saw %q, want %q", got, want)
}

// waitSettledOrPending: a request the writer found blocked settles once it ran.
func waitSettledOrPending(t *testing.T, q *editorCalls) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); q.pending(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a request that ran is still pending")
		}
	}
}
