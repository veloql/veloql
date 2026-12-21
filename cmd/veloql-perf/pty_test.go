package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/veloql/veloql/internal/ptytest"
)

// The PTY run on a handful of samples: the screen model understands everything
// the renderer emits, the wheel coordinates land in their panes, and each
// latency sample ends on the expected cell change.
func TestPTYRunSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the app on a PTY")
	}
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "veloql")
	if out, err := exec.Command("go", "build", "-o", binary, "../../cmd/veloql").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	res, err := ptyRun(root, binary, t.TempDir(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if res.launch <= 0 || res.typing.p50 <= 0 || res.wheelQuery.p50 <= 0 || res.wheelResponse.p50 <= 0 || res.burst < 0 {
		t.Fatalf("missing measurement: %+v", res)
	}
	t.Logf("%+v", res)
}

// L2: until reports when the chunk that made the predicate true arrived, not
// when the latest chunk did. The predicate is slow (as one over a full screen
// can be) and another chunk arrives before it looks again.
func TestUntilReportsTheChunkThatSatisfiedThePredicate(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	tm := &term{master: r, wake: make(chan struct{}, 1), screen: ptytest.NewScreen(20, 3)}
	go tm.read()
	slow := func(s *ptytest.Screen) bool {
		time.Sleep(40 * time.Millisecond)
		return s.Contains("TARGET")
	}
	type result struct {
		at  time.Time
		err error
	}
	got := make(chan result, 1)
	go func() {
		at, err := tm.until(slow, 5*time.Second)
		got <- result{at, err}
	}()
	time.Sleep(10 * time.Millisecond) // until is waiting
	satisfied := time.Now()
	w.WriteString("TARGET")
	time.Sleep(20 * time.Millisecond)
	w.WriteString(" more") // arrives before the predicate looks again
	res := <-got
	if res.err != nil {
		t.Fatal(res.err)
	}
	if late := res.at.Sub(satisfied); late > 10*time.Millisecond || late < 0 {
		t.Fatalf("until returned %s after the chunk that satisfied it; the following chunk arrived 20ms later", late)
	}
}
