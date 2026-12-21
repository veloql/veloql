package tui

import (
	"fmt"
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// These benchmarks are the per-operation rows of the budget table. They run
// through cmd/veloql-perf (go test -bench ^BenchmarkPerf), never in make t.

func perfModel(tabs int) *Model {
	w := Workspace{Name: "Perf"}
	for i := 0; i < tabs; i++ {
		w.Tabs = append(w.Tabs, Tab{Name: fmt.Sprintf("Request %04d", i)})
	}
	m := New(State{Workspaces: []Workspace{w}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m
}

// Full host layout with no editor cells: 200 tabs at 100x30.
func BenchmarkPerfLayout(b *testing.B) {
	m := perfModel(200)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.frameCells() // what the program paints; layout() adds text for tests
	}
}

// One pointer motion message: the hit test against the retained hit list. This
// is the path a steady pointer takes; BenchmarkPerfHitTestRecompute is the cost
// of building the list again.
func BenchmarkPerfHitTest(b *testing.B) {
	m := perfModel(200)
	var motion tea.Msg = tea.MouseMotionMsg{X: 60, Y: 5}
	m.Update(motion)
	m.Update(motion)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Update(motion)
	}
}

// Rebuilding the hit list from scratch, as after any layout change.
func BenchmarkPerfHitTestRecompute(b *testing.B) {
	m := perfModel(200)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.layoutFor(true)
	}
}

// Snapshot of one changed 70x38 editor grid, which the host then takes as
// the program does.
func BenchmarkPerfSnapshot(b *testing.B) {
	p := newReplayEditor()
	p.redrawGeneric([][]interface{}{{"grid_resize", []interface{}{2, 70, 38}}, {"flush"}})
	line := decodeRedraw([][]interface{}{{"grid_line", []interface{}{2, 0, 0, []interface{}{[]interface{}{"x", 0}}}}, {"flush"}})
	// Warm up: the first frames allocate the grid's second buffer. The perf
	// driver runs a fixed 500 iterations, so setup left in the timed loop would
	// be counted as part of every snapshot.
	for i := 0; i < 2; i++ {
		p.redraw(line)
		<-p.redrawReady
		p.takeFrame(p.snapshotFrame())
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.redraw(line)
		<-p.redrawReady
		p.takeFrame(p.snapshotFrame())
	}
}

// The pane comparison done on a message that changes nothing.
func BenchmarkPerfPaneSignature(b *testing.B) {
	m, _ := fakeEditorModel(b)
	m.syncEditorPanes()
	m.syncEditorPanes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.syncEditorPanes()
	}
}

// Jump between the first and last of 2,000 tabs.
func BenchmarkPerfJump2000(b *testing.B) {
	m := perfModel(2000)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.selectIndex(1999 * (i % 2)) // each iteration is one first-to-last or last-to-first jump
	}
}

// Full host layout of a large session (64 workspaces, about 2,700
// tabs) at the size of a full-screen terminal, 180x51: the frame a real
// session composes. VELOQL_BENCH_STATE names the session file;
// the benchmark skips without one.
func BenchmarkPerfLayoutPlayground(b *testing.B) {
	path := os.Getenv("VELOQL_BENCH_STATE")
	if path == "" {
		b.Skip("VELOQL_BENCH_STATE is not set")
	}
	state, err := Load(path)
	if err != nil {
		b.Fatal(err)
	}
	m := New(state)
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 51})
	m.frameCells()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.frameCells()
	}
}

// BenchmarkPerfRegionPatches is the cost of the patch a tab key writes ahead
// of its frame (regionPatches), on the playground.
func BenchmarkPerfRegionPatches(b *testing.B) {
	path := os.Getenv("VELOQL_BENCH_STATE")
	if path == "" {
		b.Skip("VELOQL_BENCH_STATE is not set")
	}
	state, err := Load(path)
	if err != nil {
		b.Fatal(err)
	}
	verify := verifyRegions
	verifyRegions = false
	defer func() { verifyRegions = verify }()
	for _, kind := range []string{"tab"} {
		b.Run(kind, func(b *testing.B) {
			m := New(state)
			m.Update(tea.WindowSizeMsg{Width: 180, Height: 51})
			m.frameCells()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if kind == "tab" {
					w := m.current()
					w.Active = (w.Active + 1) % len(w.Tabs)
				} else {
					m.State.Active = (m.State.Active + 1) % len(m.State.Workspaces)
				}
				if len(m.regionPatches()) == 0 {
					b.Fatal("no patch")
				}
			}
		})
	}
}

// BenchmarkPerfPaletteFrame is a playground frame with the palette open,
// against the same frame without it (BenchmarkPerfLayoutPlayground).
func BenchmarkPerfPaletteFrame(b *testing.B) {
	path := os.Getenv("VELOQL_BENCH_STATE")
	if path == "" {
		b.Skip("VELOQL_BENCH_STATE is not set")
	}
	state, err := Load(path)
	if err != nil {
		b.Fatal(err)
	}
	verify := verifyRegions
	verifyRegions = false
	defer func() { verifyRegions = verify }()
	for _, open := range []bool{false, true} {
		name := "closed"
		if open {
			name = "open"
		}
		b.Run(name, func(b *testing.B) {
			m := New(state)
			m.Update(tea.WindowSizeMsg{Width: 180, Height: 51})
			if open {
				m.openPalette(false)
			}
			m.frameCells()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				m.frameCells()
			}
		})
	}
}
