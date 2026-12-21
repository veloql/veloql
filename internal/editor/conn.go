package editor

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/neovim/go-client/msgpack"
	"github.com/neovim/go-client/msgpack/rpc"
	"github.com/neovim/go-client/nvim"
)

// Conn is the msgpack-RPC connection to the embedded Neovim, built on
// go-client's public rpc.Endpoint. The host writes to it only through its
// editorCalls writer (see editor_guard.go); tests use it directly as the raw
// connection that reads and sets up Neovim outside the host's queue.
type Conn struct {
	ep    *rpc.Endpoint
	cmd   *exec.Cmd
	serve chan error

	channelMu sync.Mutex
	channelID int
	// closing is set when Close starts: replies still in the pipe then
	// belong to calls the endpoint already failed with ErrClosed.
	closing atomic.Bool
}

// Start starts binary as an embedded child and serves its replies,
// notifications and requests on a goroutine.
func Start(binary string, args []string, dir string, env []string) (*Conn, error) {
	cmd := exec.Command(binary, args...)
	cmd.Env, cmd.Dir = env, dir
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	n, err := newConn(out, in, in)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	n.cmd = cmd
	return n, nil
}

// newConn serves an Endpoint over r and w; closing c ends the session.
func newConn(r io.Reader, w io.Writer, c io.Closer) (*Conn, error) {
	n := &Conn{serve: make(chan error, 1)}
	ep, err := rpc.NewEndpoint(r, w, c, rpc.WithLogf(n.logf), rpc.WithExtensions(nvimExtensions))
	if err != nil {
		return nil, err
	}
	n.ep = ep
	go func() { n.serve <- ep.Serve(); close(n.serve) }()
	return n, nil
}

// logf is the endpoint's log. A reply that arrives once Close has started is
// for a call the endpoint already ended with ErrClosed (the pending table is
// gone), so "no pending call for reply" is expected then and not logged.
// Every other line, and that one at any other time, is logged.
func (n *Conn) logf(format string, args ...interface{}) {
	if n.closing.Load() && strings.HasPrefix(format, "msgpack/rpc: no pending call for reply") {
		return
	}
	log.Printf(format, args...)
}

// nvimExtensions decodes Neovim's handle types, as go-client's own client does.
var nvimExtensions = msgpack.ExtensionMap{
	0: func(p []byte) (interface{}, error) { x, err := decodeNvimHandle(p); return nvim.Buffer(x), err },
	1: func(p []byte) (interface{}, error) { x, err := decodeNvimHandle(p); return nvim.Window(x), err },
	2: func(p []byte) (interface{}, error) { x, err := decodeNvimHandle(p); return nvim.Tabpage(x), err },
}

func decodeNvimHandle(p []byte) (int, error) {
	switch {
	case len(p) == 1 && p[0] <= 0x7f:
		return int(p[0]), nil
	case len(p) == 2 && p[0] == 0xcc:
		return int(p[1]), nil
	case len(p) == 3 && p[0] == 0xcd:
		return int(uint16(p[2]) | uint16(p[1])<<8), nil
	case len(p) == 5 && p[0] == 0xce:
		return int(uint32(p[4]) | uint32(p[3])<<8 | uint32(p[2])<<16 | uint32(p[1])<<24), nil
	case len(p) == 2 && p[0] == 0xd0:
		return int(int8(p[1])), nil
	case len(p) == 3 && p[0] == 0xd1:
		return int(int16(uint16(p[2]) | uint16(p[1])<<8)), nil
	case len(p) == 5 && p[0] == 0xd2:
		return int(int32(uint32(p[4]) | uint32(p[3])<<8 | uint32(p[2])<<16 | uint32(p[1])<<24)), nil
	case len(p) == 1 && p[0] >= 0xe0:
		return int(int8(p[0])), nil
	}
	return 0, fmt.Errorf("nvim: error decoding extension bytes %x", p)
}

// nvimError gives an API error the wording go-client's client gave it, which
// statuses and tests read.
func nvimError(method string, err error) error {
	var e rpc.Error
	if errors.As(err, &e) {
		if a, ok := e.Value.([]interface{}); ok && len(a) == 2 {
			switch a[0] {
			case int64(0), uint64(0):
				return fmt.Errorf("nvim:%s exception: %v", method, a[1])
			case int64(1), uint64(1):
				return fmt.Errorf("nvim:%s validation: %v", method, a[1])
			}
		}
	}
	return err
}

// Call sends a request and waits for its answer.
func (n *Conn) Call(method string, result interface{}, args ...interface{}) error {
	if args == nil {
		args = []interface{}{}
	}
	return nvimError(method, n.ep.Call(method, result, args...))
}

// Go sends a request without waiting; done receives its answer once, on
// another goroutine.
func (n *Conn) Go(method string, result interface{}, args []interface{}, done func(error)) {
	if args == nil {
		args = []interface{}{}
	}
	call := n.ep.Go(method, make(chan *rpc.Call, 1), result, args...)
	go func() { c := <-call.Done; done(nvimError(method, c.Err)) }()
}

// Notify sends a notification: Neovim runs it in order with requests and
// never answers.
func (n *Conn) Notify(method string, args ...interface{}) error {
	return n.ep.Notify(method, args...)
}

func (n *Conn) ExecLua(code string, result interface{}, args ...interface{}) error {
	if args == nil {
		args = []interface{}{}
	}
	return n.Call("nvim_exec_lua", result, code, args)
}

func (n *Conn) Input(keys string) (int, error) {
	var written int
	err := n.Call("nvim_input", &written, keys)
	return written, err
}

func (n *Conn) InputMouse(button, action, modifier string, grid, row, col int) error {
	return n.Call("nvim_input_mouse", nil, button, action, modifier, grid, row, col)
}

func (n *Conn) Paste(data string, crlf bool, phase int) (bool, error) {
	var ok bool
	err := n.Call("nvim_paste", &ok, data, crlf, phase)
	return ok, err
}

func (n *Conn) Mode() (*nvim.Mode, error) {
	var mode nvim.Mode
	if err := n.Call("nvim_get_mode", &mode); err != nil {
		return nil, err
	}
	return &mode, nil
}

func (n *Conn) AttachUI(width, height int, options map[string]interface{}) error {
	return n.Call("nvim_ui_attach", nil, width, height, options)
}

func (n *Conn) DetachUI() error { return n.Call("nvim_ui_detach", nil) }

func (n *Conn) TryResizeUI(width, height int) error {
	return n.Call("nvim_ui_try_resize", nil, width, height)
}

// RegisterHandler serves a notification or request Neovim sends with
// rpcnotify or rpcrequest.
func (n *Conn) RegisterHandler(method string, fn interface{}) error {
	return n.ep.Register(method, fn)
}

// ChannelID is Neovim's channel id for this connection.
func (n *Conn) ChannelID() int {
	n.channelMu.Lock()
	defer n.channelMu.Unlock()
	if n.channelID == 0 {
		var info struct {
			ChannelID int         `msgpack:",array"`
			Info      interface{} `msgpack:"-"`
		}
		if err := n.Call("nvim_get_api_info", &info); err == nil {
			n.channelID = info.ChannelID
		}
	}
	return n.channelID
}

// Close ends the session and waits for the child to exit (killing it after
// 10 s) and for the reader to stop.
func (n *Conn) Close() error {
	n.closing.Store(true)
	if n.cmd != nil && n.cmd.Process != nil {
		t := time.AfterFunc(10*time.Second, func() { n.cmd.Process.Kill() })
		defer t.Stop()
	}
	err := n.ep.Close()
	var serveErr error
	select {
	case serveErr = <-n.serve:
	case <-time.After(10 * time.Second):
		serveErr = errors.New("nvim: the connection reader did not stop")
	}
	if n.cmd != nil {
		if waitErr := n.cmd.Wait(); err == nil {
			err = waitErr
		}
	}
	if err == nil {
		err = serveErr
	}
	return err
}

// nvimBatch collects API calls that run atomically in one nvim_call_atomic.
type nvimBatch struct {
	methods []string
	calls   []interface{}
	results []interface{}
}

func (b *nvimBatch) call(method string, result interface{}, args ...interface{}) {
	if args == nil {
		args = []interface{}{}
	}
	b.methods = append(b.methods, method)
	b.calls = append(b.calls, []interface{}{method, args})
	b.results = append(b.results, result)
}

func (b *nvimBatch) ExecLua(code string, result interface{}, args ...interface{}) {
	if args == nil {
		args = []interface{}{}
	}
	b.call("nvim_exec_lua", result, code, args)
}

func (b *nvimBatch) TryResizeUI(width, height int) { b.call("nvim_ui_try_resize", nil, width, height) }

// atomicResult is nvim_call_atomic's answer; Results holds the callers'
// result pointers, so each answer decodes into its own.
type atomicResult struct {
	Results []interface{} `msgpack:",array"`
	Error   *struct {
		Index   int `msgpack:",array"`
		Type    int
		Message string
	}
}

// request is the batch as one nvim_call_atomic: its method, result and args.
func (b *nvimBatch) request() (string, *atomicResult, []interface{}) {
	return "nvim_call_atomic", &atomicResult{Results: b.results}, []interface{}{b.calls}
}

// failure turns nvim_call_atomic's error entry into an error, as go-client's
// batch did.
func (b *nvimBatch) failure(r *atomicResult) error {
	e := r.Error
	if e == nil {
		return nil
	}
	if e.Index < 0 || e.Index >= len(b.methods) || (e.Type != 0 && e.Type != 1) {
		return fmt.Errorf("nvim:nvim_call_atomic %d %d %s", e.Index, e.Type, e.Message)
	}
	kind := "exception"
	if e.Type == 1 {
		kind = "validation"
	}
	return fmt.Errorf("nvim:%s %s: %s", b.methods[e.Index], kind, e.Message)
}

// NewBatch returns a batch to Execute on this connection directly.
func (n *Conn) NewBatch() *rawBatch { return &rawBatch{n: n} }

// rawBatch is a batch run on the raw connection, outside the host's queue.
type rawBatch struct {
	nvimBatch
	n *Conn
}

func (b *rawBatch) Execute() error {
	method, result, args := b.request()
	if err := b.n.Call(method, result, args...); err != nil {
		return err
	}
	return b.failure(result)
}

// startSession tells the profile its channel and attaches the multigrid UI,
// through the writer like every later call.
func (c Client) StartSession(composer bool) error {
	var info struct {
		ChannelID int         `msgpack:",array"`
		Info      interface{} `msgpack:"-"`
	}
	if err := c.call("nvim_get_api_info", &info); err != nil {
		return err
	}
	c.Conn.channelMu.Lock()
	c.Conn.channelID = info.ChannelID
	c.Conn.channelMu.Unlock()
	// With --embed Neovim sources the profile only once a UI attaches, so
	// these are plain variables the profile reads, not a profile function.
	if err := c.call("nvim_set_var", nil, "veloql_channel", info.ChannelID); err != nil {
		return err
	}
	if err := c.call("nvim_set_var", nil, "veloql_composer_enabled", composer); err != nil {
		return err
	}
	return c.call("nvim_ui_attach", nil, 40, 12, map[string]interface{}{"rgb": true, "ext_linegrid": true, "ext_multigrid": true})
}
