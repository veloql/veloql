package tui

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// guardNeovim starts a bare Neovim (no VeloQL profile) for the guard's own
// tests. The cleanup kills the process: a test may leave it busy or held.
func guardNeovim(t *testing.T) *nvimConn {
	t.Helper()
	requireRealEditor(t)
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := os.Getenv("VELOQL_NVIM")
	if binary == "" {
		matches, _ := filepath.Glob(filepath.Join(repo, ".cache/neovim/nvim-*/bin/nvim"))
		if len(matches) == 0 {
			if os.Getenv("VELOQL_REQUIRE_EDITOR") == "1" {
				t.Fatal("required editor runtime missing: run make setup-editor or set VELOQL_NVIM")
			}
			t.Skip("provision editor Neovim to run the guard tests")
		}
		binary = matches[0]
	}
	n, err := startNvimConn(binary, []string{"--embed", "--headless", "-u", "NONE", "-i", "NONE", "-n", "--noplugin"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := n.ExecLua("return vim.fn.getpid()", &pid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Kill(pid, syscall.SIGKILL)
		n.Close()
	})
	return n
}

// heldEditors are the Lua-side holds still in force. Every hold is released by
// its test's cleanup, by its own watchdog, and by TestMain after the run, so a
// failed or panicking test cannot leave a Neovim stopped.
var heldEditors = struct {
	sync.Mutex
	release []func()
}{}

func releaseHeldEditors() {
	heldEditors.Lock()
	release := heldEditors.release
	heldEditors.release = nil
	heldEditors.Unlock()
	for _, r := range release {
		r()
	}
}

// holdEditor stops Neovim's main loop from Lua: it blocks in a read of a FIFO,
// so it answers no request, not even nvim_get_mode, until released. This is a
// stopped editor without SIGSTOP. The hold runs on the raw connection, outside
// any host guard. It returns once Neovim is inside the hold.
func holdEditor(t *testing.T, n *nvimConn) (release func()) {
	t.Helper()
	dir := t.TempDir()
	fifo, marker := filepath.Join(dir, "hold"), filepath.Join(dir, "entered")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			if f, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
				f.WriteString("go\n")
				f.Close()
			}
		})
	}
	heldEditors.Lock()
	heldEditors.release = append(heldEditors.release, release)
	heldEditors.Unlock()
	watchdog := time.AfterFunc(60*time.Second, release)
	t.Cleanup(func() { watchdog.Stop(); release() })
	go n.ExecLua(`local fifo,marker=...;io.open(marker,'w'):close();local f=io.open(fifo,'r');f:read('*l');f:close()`, nil, fifo, marker)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(marker); err == nil {
			return release
		}
		if time.Now().After(deadline) {
			t.Fatal("Neovim never entered the hold")
		}
	}
}

// A host call to a busy Neovim (a long Lua call) returns at the deadline. The
// mode probe cannot answer either, so it must not hold the call past it.
func TestGuardedCallReturnsAtTheDeadlineWhenNeovimIsBusy(t *testing.T) {
	n := guardNeovim(t)
	c := newNvimClient(n)
	go n.ExecLua("vim.uv.sleep(9000)", nil)
	time.Sleep(100 * time.Millisecond)
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- c.ExecLua("return 1", nil) }()
	select {
	case err := <-done:
		if !errors.Is(err, errEditorNotAnswering) {
			t.Fatalf("err=%v, want errEditorNotAnswering", err)
		}
		if elapsed := time.Since(started); elapsed > editorCallDeadline+time.Second {
			t.Fatalf("the call returned after %s, past the %s deadline", elapsed, editorCallDeadline)
		}
	case <-time.After(editorCallDeadline + 2*time.Second):
		t.Fatalf("the host call to a busy Neovim was still waiting after %s; the deadline is %s", time.Since(started), editorCallDeadline)
	}
}

// A host call to a stopped Neovim (held from Lua) returns at the deadline.
func TestGuardedCallReturnsAtTheDeadlineWhenNeovimIsStopped(t *testing.T) {
	n := guardNeovim(t)
	c := newNvimClient(n)
	holdEditor(t, n)
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- c.ExecLua("return 1", nil) }()
	select {
	case err := <-done:
		if !errors.Is(err, errEditorNotAnswering) {
			t.Fatalf("err=%v, want errEditorNotAnswering", err)
		}
		if elapsed := time.Since(started); elapsed > editorCallDeadline+time.Second {
			t.Fatalf("the call returned after %s, past the %s deadline", elapsed, editorCallDeadline)
		}
	case <-time.After(editorCallDeadline + 5*time.Second):
		t.Fatalf("the host call to a stopped Neovim was still waiting after %s; the deadline is %s", time.Since(started), editorCallDeadline)
	}
}
