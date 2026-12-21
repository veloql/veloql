package editor

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/neovim/go-client/nvim"
)

// Neovim answers a synchronous request only between commands. While it waits
// for the rest of a half-typed command (a count, a pending g or [, an
// operator, Insert Ctrl-V or Ctrl-K, a prompt) it reports blocking in
// nvim_get_mode and leaves the request queued. Only the user's next key ends
// that wait.
//
// The host must never end, alter or add to what the user typed: it does not
// send Escape to release a request. A request that Neovim cannot run yet is
// handed back to a caller that waits for it unfinished (deferred). It stays
// queued and runs once the user's next key completes the command. A request
// that is not answered by the deadline (a busy or stopped Neovim) is handed
// back the same way. Either way the request may still run, so the client
// reports when every such request has finished (settled), and the host
// resyncs from Neovim's real state then.
//
// Every write to Neovim goes through one FIFO writer goroutine per client
// (editorCalls.serve), in the order the host made it: requests, keys
// (nvim_input), mouse input (nvim_input_mouse) and mode probes. The host only
// enqueues; nothing on the Update goroutine waits for keys, mouse input or the
// calls it posts. The writer keeps the order Neovim sees:
//   - Requests are sent as soon as they reach the head of the queue. Neovim
//     runs them in the order they arrive.
//   - Input is a fast call: Neovim reads it into typeahead at once, and runs
//     typeahead before any queued request. So input never goes out while a
//     request sent before it is unanswered, unless Neovim reports that it is
//     blocking: then the requests wait for a key to end a command, and the
//     writer sends one input, waits for its answer, and probes again. A probe
//     sent after an input's answer reports the mode after Neovim read it, so
//     once the key that ends the command has gone, the next input waits for
//     the requests before it to run (a deferred focus or paste is not
//     overtaken by keys typed after it).
const (
	callGrace    = 20 * time.Millisecond
	CallDeadline = 5 * time.Second
	callPoll     = 20 * time.Millisecond
)

var (
	ErrNotAnswering = errors.New("the editor did not answer; VeloQL resyncs when it does")
	ErrDeferred     = errors.New("the editor is finishing a command; this runs after it")
	ErrClosed       = errors.New("the editor is closed")
)

// editorWire sends one msgpack-RPC request without waiting for it: done
// receives the answer once, on any goroutine. Only the writer calls it.
type editorWire struct {
	call func(method string, result interface{}, args []interface{}, done func(error))
}

type editorCallKind uint8

const (
	// editorRequest runs between commands in Neovim (nvim_exec_lua, a batch).
	editorRequest editorCallKind = iota
	// editorInput is nvim_input or nvim_input_mouse: read into typeahead at once.
	editorInput
	// editorProbe is nvim_get_mode after every input queued before it.
	editorProbe
)

type editorCall struct {
	kind  editorCallKind
	start func(done func(error))
	// waits: a caller waits on done (and, for a request, handback).
	waits    bool
	done     chan error
	handback chan error
	// abandoned: handed back to its caller unfinished, or posted behind (or
	// found blocked behind) a pending command; guarded by editorCalls.mu.
	abandoned bool
	// later receives the answer of a request handed back to its caller, once
	// it has run.
	later func(error)
}

type editorAnswer struct {
	call *editorCall
	err  error
	mode *nvim.Mode // the writer's own probe
}

// editorCalls is a client's FIFO writer and its request bookkeeping.
type editorCalls struct {
	wire                  editorWire
	grace, poll, deadline time.Duration

	mu     sync.Mutex
	queue  []*editorCall
	closed bool
	// failed receives the failure of a call nobody waits for.
	failed func(error)
	// abandoned counts requests handed back unfinished (or posted behind a
	// pending command) that have not run yet.
	abandoned int
	// unanswered is set when a request reached the deadline. Until every
	// abandoned request has run, a new request is deferred at once rather
	// than waiting another deadline behind it; so it is behind a deferred one.
	unanswered bool
	// resync is set when the last abandoned request has run: the host's view
	// of the editor may be stale. settled wakes the host to take it.
	resync  atomic.Bool
	settled chan struct{}

	wake    chan struct{}
	answers chan editorAnswer
	stopped chan struct{}
}

func newEditorCalls(wire editorWire, grace, poll, deadline time.Duration) *editorCalls {
	q := &editorCalls{wire: wire, grace: grace, poll: poll, deadline: deadline, settled: make(chan struct{}, 1),
		wake: make(chan struct{}, 1), answers: make(chan editorAnswer), stopped: make(chan struct{})}
	go q.serve()
	return q
}

// signal wakes the writer; callers hold mu or not, it never blocks.
func (q *editorCalls) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// editorWriter is the writer goroutine's own state.
type editorWriter struct {
	inflight []*editorCall // requests sent and not answered, oldest first
	inputs   int           // inputs sent and not answered
	// sent counts inputs sent; a probe started at the same count describes
	// the editor after all of them.
	sent       uint64
	probing    bool
	probeAfter uint64
	// fresh: the last probe's answer still describes the editor (no input
	// sent and no request answered since); blocked is that answer.
	fresh, blocked bool
	// due: a request has been unanswered for the grace (or a poll interval)
	// and its deferral is to be decided by a probe.
	due   bool
	armed bool
}

// ready reports whether c may be written now without overtaking a request.
func (w *editorWriter) ready(c *editorCall) bool {
	switch c.kind {
	case editorInput:
		return len(w.inflight) == 0 || (w.fresh && w.blocked && w.inputs == 0)
	case editorProbe:
		return w.inputs == 0
	}
	return true
}

func (q *editorCalls) serve() {
	var w editorWriter
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	arm := func(d time.Duration) {
		if !w.armed {
			timer.Reset(d)
			w.armed = true
		}
	}
	for {
		q.mu.Lock()
		if q.closed {
			q.stop(&w)
			q.mu.Unlock()
			return
		}
		var send []*editorCall
		for len(q.queue) > 0 && w.ready(q.queue[0]) {
			c := q.queue[0]
			q.queue[0] = nil
			q.queue = q.queue[1:]
			switch c.kind {
			case editorRequest:
				w.inflight = append(w.inflight, c)
				arm(q.grace)
			case editorInput:
				w.inputs++
				w.sent++
				w.fresh = false
			}
			send = append(send, c)
		}
		inputWaits := len(q.queue) > 0 && q.queue[0].kind == editorInput
		undecided := false
		for _, c := range w.inflight {
			undecided = undecided || !c.abandoned
		}
		q.mu.Unlock()
		for _, c := range send {
			c.start(q.answerer(c))
		}
		if !w.probing && w.inputs == 0 && ((inputWaits && !w.fresh) || (w.due && undecided)) {
			w.due = false
			w.probing, w.probeAfter = true, w.sent
			mode := new(nvim.Mode)
			q.wire.call("nvim_get_mode", mode, nil, func(err error) {
				if err != nil {
					mode = nil
				}
				select {
				case q.answers <- editorAnswer{mode: mode}:
				case <-q.stopped:
				}
			})
		}
		select {
		case <-q.wake:
		case <-timer.C:
			w.armed = false
			if len(w.inflight) > 0 || inputWaits {
				w.due, w.fresh = true, false
			}
		case a := <-q.answers:
			if a.call == nil {
				q.probed(&w, a.mode, arm)
			} else {
				q.answered(&w, a)
			}
		}
	}
}

func (q *editorCalls) answerer(c *editorCall) func(error) {
	return func(err error) {
		select {
		case q.answers <- editorAnswer{call: c, err: err}:
		case <-q.stopped:
		}
	}
}

// probed takes the writer's own mode probe. Blocking means every request sent
// and not answered waits for the user's next key: each is handed back to a
// caller that waits for it, and input may go out one at a time.
func (q *editorCalls) probed(w *editorWriter, mode *nvim.Mode, arm func(time.Duration)) {
	w.probing = false
	if mode == nil || w.sent != w.probeAfter {
		arm(q.poll)
		return
	}
	w.fresh, w.blocked = true, mode.Blocking
	if !mode.Blocking {
		// Neovim is running them (or busy): ask again after a poll interval.
		if len(w.inflight) > 0 {
			arm(q.poll)
		}
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, c := range w.inflight {
		if c.abandoned {
			continue
		}
		c.abandoned = true
		q.abandoned++
		if c.waits {
			c.handback <- ErrDeferred
		}
	}
}

func (q *editorCalls) answered(w *editorWriter, a editorAnswer) {
	c := a.call
	switch c.kind {
	case editorInput:
		w.inputs--
	case editorRequest:
		w.inflight = slices.DeleteFunc(w.inflight, func(x *editorCall) bool { return x == c })
		w.fresh = false // the editor may have moved on
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if c.kind == editorRequest && c.abandoned {
		// Whatever it returned, the abandoned request ran (or failed) on
		// Neovim's side: the host's view of the editor is stale until resync.
		q.abandoned--
		if q.abandoned == 0 {
			q.unanswered = false
			q.resync.Store(true)
			select {
			case q.settled <- struct{}{}:
			default:
			}
		}
		if c.waits {
			if c.later != nil {
				go c.later(a.err)
			}
			return
		}
	}
	if c.waits {
		c.done <- a.err
		return
	}
	if a.err != nil && q.failed != nil && !q.closed {
		q.failed(a.err)
	}
}

// stop ends the writer: callers waiting on a call that will not be answered
// now are told the editor closed.
func (q *editorCalls) stop(w *editorWriter) {
	close(q.stopped)
	for _, c := range append(w.inflight, q.queue...) {
		if c.waits && !c.abandoned {
			select {
			case c.done <- ErrClosed:
			default:
			}
		}
	}
	q.queue = nil
}

// do queues a request and waits for it, at most until the writer finds Neovim
// waiting for input with the request unanswered, or the deadline passes.
func (q *editorCalls) do(start func(done func(error))) error { return q.doLater(start, nil) }

// doLater is do; when the request is handed back, later receives its answer
// once it has run.
func (q *editorCalls) doLater(start func(done func(error)), later func(error)) error {
	call := &editorCall{kind: editorRequest, start: start, waits: true, done: make(chan error, 1), handback: make(chan error, 1), later: later}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return ErrClosed
	}
	q.queue = append(q.queue, call)
	q.signal()
	// Behind a request handed back unfinished this one cannot run before it
	// (FIFO), so it is handed back at once: no grace, no mode probe.
	if q.unanswered || q.abandoned > 0 {
		call.abandoned = true
		q.abandoned++
		q.mu.Unlock()
		return ErrDeferred
	}
	q.mu.Unlock()
	timeout := time.NewTimer(q.deadline)
	defer timeout.Stop()
	select {
	case err := <-call.done:
		return err
	case err := <-call.handback:
		return err
	case <-timeout.C:
		return q.abandon(call, ErrNotAnswering)
	}
}

// post queues a call nobody waits for. Its failure goes to failed.
func (q *editorCalls) post(kind editorCallKind, start func(done func(error))) {
	call := &editorCall{kind: kind, start: start}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	if kind == editorRequest && (q.unanswered || q.abandoned > 0) {
		// It runs after the pending request, so after the user's next key.
		call.abandoned = true
		q.abandoned++
	}
	q.queue = append(q.queue, call)
	q.signal()
}

// abandon hands call back unfinished, unless it finished in the meantime.
func (q *editorCalls) abandon(call *editorCall, reason error) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	select {
	case err := <-call.done:
		return err
	default:
	}
	select {
	case err := <-call.handback:
		return err
	default:
	}
	call.abandoned = true
	q.abandoned++
	if reason == ErrNotAnswering {
		q.unanswered = true
	}
	return reason
}

// waitInOrder queues a fast call behind everything queued before it and waits
// for its answer, at most bound. It reports whether the answer came.
func (q *editorCalls) waitInOrder(kind editorCallKind, method string, result interface{}, args []interface{}, bound time.Duration) bool {
	call := &editorCall{kind: kind, waits: true, done: make(chan error, 1)}
	call.start = func(done func(error)) { q.wire.call(method, result, args, done) }
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return false
	}
	q.queue = append(q.queue, call)
	q.signal()
	q.mu.Unlock()
	select {
	case err := <-call.done:
		return err == nil
	case <-time.After(bound):
		return false
	}
}

// probeMode is nvim_get_mode after every input queued so far has reached
// Neovim, or nil when it is not answered within bound: a busy or stopped
// Neovim answers nothing.
func (q *editorCalls) probeMode(bound time.Duration) *nvim.Mode {
	mode := new(nvim.Mode)
	if !q.waitInOrder(editorProbe, "nvim_get_mode", mode, nil, bound) {
		return nil
	}
	return mode
}

// pending reports whether a request handed back unfinished has yet to run.
func (q *editorCalls) pending() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.abandoned > 0
}

// waitRan waits until no request handed back unfinished is pending, at most
// bound. It reports whether they all ran.
func (q *editorCalls) waitRan(bound time.Duration) bool {
	deadline := time.Now().Add(bound)
	for q.pending() {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(q.poll)
	}
	return true
}

func (q *editorCalls) close() {
	q.mu.Lock()
	q.closed = true
	q.signal()
	q.mu.Unlock()
}

// guardResult gives the call its own copy of result and returns a function that
// copies a finished answer back, so an abandoned call cannot write into the
// caller's variable later.
func guardResult(result interface{}) (target interface{}, commit func()) {
	v := reflect.ValueOf(result)
	if result == nil || v.Kind() != reflect.Ptr || v.IsNil() {
		return result, func() {}
	}
	scratch := reflect.New(v.Elem().Type())
	return scratch.Interface(), func() { v.Elem().Set(scratch.Elem()) }
}

// Client is the Neovim connection behind its FIFO writer. Conn is the
// raw connection: the host never writes to it directly, and it is a named
// field so none of its methods stand in for the client's.
type Client struct {
	Conn  *Conn
	calls *editorCalls
}

func NewClient(n *Conn) Client {
	c := Client{Conn: n}
	c.calls = newEditorCalls(editorWire{call: n.Go}, callGrace, callPoll, CallDeadline)
	return c
}

func (q *editorCalls) request(method string, result interface{}, args ...interface{}) func(func(error)) {
	return func(done func(error)) { q.wire.call(method, result, args, done) }
}

func luaArgs(args []interface{}) []interface{} {
	if args == nil {
		return []interface{}{}
	}
	return args
}

// reportFailures sends the failure of every call nobody waits for (posted
// Lua, keys, mouse input) to report, which shows it in the status line.
func (c Client) ReportFailures(report func(string)) {
	c.calls.mu.Lock()
	defer c.calls.mu.Unlock()
	c.calls.failed = func(err error) { report(err.Error()) }
}

// call is a request through the writer, with the same deferral as ExecLua.
func (c Client) call(method string, result interface{}, args ...interface{}) error {
	target, commit := guardResult(result)
	err := c.calls.do(c.calls.request(method, target, args...))
	if err == nil {
		commit()
	}
	return err
}

// Call is the synchronous request: the caller needs its answer.
func (c Client) Call(fn Fn, result interface{}, args ...interface{}) error {
	return c.call("nvim_exec_lua", result, callArgs(fn, args)...)
}

// execLua runs Lua source through the writer. Only tests use it, on a Neovim
// started without the profile; the host calls editor functions.
func (c Client) ExecLua(code string, result interface{}, args ...interface{}) error {
	return c.call("nvim_exec_lua", result, code, luaArgs(args))
}

// CallOrLater is Call; when the call is handed back unfinished, later
// receives its answer (result filled in) on another goroutine once it has run.
func (c Client) CallOrLater(fn Fn, result interface{}, later func(error), args ...interface{}) error {
	target, commit := guardResult(result)
	err := c.calls.doLater(c.calls.request("nvim_exec_lua", target, callArgs(fn, args)...), func(err error) {
		if err == nil {
			commit()
		}
		later(err)
	})
	if err == nil {
		commit()
	}
	return err
}

// Post queues a Lua call and returns at once. A failure, or a non-empty
// string the Lua returns (a refusal), reaches the status line.
func (c Client) Post(fn Fn, args ...interface{}) {
	c.calls.post(editorRequest, func(done func(error)) {
		var answer interface{}
		c.calls.wire.call("nvim_exec_lua", &answer, callArgs(fn, args), func(err error) {
			if s, ok := answer.(string); ok && s != "" && err == nil {
				err = errors.New(s)
			}
			done(err)
		})
	})
}

// Input queues keys behind everything the host sent before them.
func (c Client) Input(keys string) (int, error) {
	c.calls.post(editorInput, c.calls.request("nvim_input", nil, keys))
	return len(keys), nil
}

// InputMouse queues mouse input behind everything the host sent before it.
func (c Client) InputMouse(button, action, modifier string, grid, row, col int) error {
	c.calls.post(editorInput, c.calls.request("nvim_input_mouse", nil, button, action, modifier, grid, row, col))
	return nil
}

// NewBatch returns a batch that executes as one request through the writer,
// with the same deferral as ExecLua. Each result reaches the caller only if
// the batch finished; an abandoned batch writes into its own copies.
func (c Client) NewBatch() Batcher { return &Batch{c: c} }

// Batcher queues calls that run together in one round trip.
type Batcher interface {
	Call(fn Fn, result interface{}, args ...interface{})
	TryResizeUI(width, height int)
	Execute() error
}

type Batch struct {
	c       Client
	b       nvimBatch
	commits []func()
}

func (g *Batch) Call(fn Fn, result interface{}, args ...interface{}) {
	target, commit := guardResult(result)
	g.b.call("nvim_exec_lua", target, callArgs(fn, args)...)
	g.commits = append(g.commits, commit)
}

// execLua adds Lua source to the batch; only tests use it.
func (g *Batch) ExecLua(code string, result interface{}, args ...interface{}) {
	target, commit := guardResult(result)
	g.b.ExecLua(code, target, args...)
	g.commits = append(g.commits, commit)
}

func (g *Batch) TryResizeUI(width, height int) { g.b.TryResizeUI(width, height) }

func (g *Batch) Execute() error {
	method, result, args := g.b.request()
	err := g.c.calls.do(func(done func(error)) {
		g.c.calls.wire.call(method, result, args, func(err error) {
			if err == nil {
				err = g.b.failure(result)
			}
			done(err)
		})
	})
	if err == nil {
		for _, commit := range g.commits {
			commit()
		}
	}
	return err
}

func (c Client) Close() error {
	c.calls.close()
	return c.Conn.Close()
}

// Settled delivers a value each time every request handed back unfinished has
// run; the host then resyncs from Neovim's state.
func (c Client) Settled() <-chan struct{} { return c.calls.settled }

// requestsPending reports whether a request handed back unfinished may still run.
func (c Client) RequestsPending() bool { return c.calls.pending() }

// waitDeferredRequests waits up to CallDeadline for every request
// handed back unfinished to run. Shutdown calls it after settle: the final
// save queued behind such a request would be handed back at once and never
// run before Neovim closes.
func (c Client) WaitDeferredRequests() bool { return c.calls.waitRan(c.calls.deadline) }

// takeResync reports, once, that every abandoned request has run since the
// last resync.
func (c Client) TakeResync() bool { return c.calls.resync.Swap(false) }

// ProbeBound bounds the mode probe of an explicit quit or F7, and the
// Escape it may send. A probe that answers in the 20 ms grace of an ordinary
// request is not enough for these: under load it can take longer, and a quit
// that missed it lost the pending count's Escape and with it the final save.
const ProbeBound = time.Second

// settle ends a half-typed Normal or Visual mode command before a host command
// whose meaning includes leaving the current mode: the F7 Vim toggle and
// quitting. In those modes Escape only abandons the pending count, prefix or
// operator, which is what the user asked for. It is never sent in Insert,
// Replace or Command-line mode, where a pending Ctrl-V, Ctrl-K or Ctrl-R would
// take Escape as text; the host request then waits for the user's next key
// like any other. literal (see literalReplacePending) marks a Normal or
// Visual replace that takes its next key literally: no Escape there either.
func (c Client) Settle(literal bool) bool { return c.calls.settle(ProbeBound, literal) }

// settle probes the mode behind every key queued before it and, when the
// pending command takes Escape as a cancel, queues the Escape and waits for it
// to reach Neovim, so it is in Neovim before the request that follows. Both
// waits are bounded: a stopped editor answers nothing. It reports whether the
// editor answered the probe.
func (q *editorCalls) settle(bound time.Duration, literal bool) bool {
	mode := q.probeMode(bound)
	if mode == nil {
		return false
	}
	if mode.Blocking && settlesWithEscape(mode.Mode) && !literal {
		q.waitInOrder(editorInput, "nvim_input", nil, []interface{}{"<Esc>"}, bound)
	}
	return true
}

// settlesWithEscape: Normal, operator-pending, Insert Ctrl-O and Visual/Select.
func settlesWithEscape(mode string) bool {
	if mode == "" {
		return false
	}
	switch mode[0] {
	case 'n', 'v', 'V', 's', 'S', 0x16, 0x13:
		return true
	}
	return false
}

// finalSaveDeferred reports whether a request made now would wait for the
// user's next key and settle cannot end that wait (see settlesWithEscape): the
// final save at quit would then never run before Neovim closes. The probe is
// bounded by ProbeBound; an editor that answers nothing is not waiting
// for a key.
func (c Client) FinalSaveDeferred(literal bool) bool {
	return c.calls.finalSaveDeferred(ProbeBound, literal)
}

func (q *editorCalls) finalSaveDeferred(bound time.Duration, literal bool) bool {
	mode := q.probeMode(bound)
	return mode != nil && mode.Blocking && (!settlesWithEscape(mode.Mode) || literal)
}

// drain waits, at most bound, until everything queued before it has reached
// Neovim and Neovim has read every input (a mode probe behind them answered).
// It reports whether that happened.
func (c Client) Drain(bound time.Duration) bool { return c.calls.probeMode(bound) != nil }

// SetDeadline changes how long a caller waits for an answer; tests use it
// to hand a request back sooner than the 5 s CallDeadline.
func (c Client) SetDeadline(d time.Duration) {
	c.calls.mu.Lock()
	defer c.calls.mu.Unlock()
	c.calls.deadline = d
}

// CloseQueue ends the writer and leaves the connection open: a client on a
// connection it does not own (tests that share one Neovim) closes this way.
func (c Client) CloseQueue() { c.calls.close() }
