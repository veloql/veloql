// Command veloql-perf measures the budget table in one run and checks it
// against the recorded baseline.
//
//	veloql-perf            measure, print the table, exit 1 when a metric is
//	                       worse than docs/perf-baseline.json allows
//	veloql-perf -baseline  measure and write docs/perf-baseline.json, with each
//	                       metric's tolerance
//
// The budget targets are printed as information: a target not yet met does not
// fail the run. Only a regression against the baseline does.
//
// Method: a PTY at 100x30, 200 tabs, a 1 MiB response, 300 samples per metric,
// median of 3 runs, nothing else running. A latency sample ends when the screen
// shows the change the input should cause, read from a model of the terminal,
// not at the first output byte. The reference machine is the Intel Mac.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type metric struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	// Tolerance and Slack say how much worse than the baseline is acceptable:
	// a run regresses when value > baseline*(1+Tolerance)+Slack. Every metric
	// here is a cost, so lower is better.
	Tolerance float64 `json:"tolerance"`
	Slack     float64 `json:"slack,omitempty"`
	Budget    float64 `json:"budget,omitempty"` // the target: information only, never fails a run
	Now       float64 `json:"now,omitempty"`    // the value measured before the budget was set
	Note      string  `json:"note,omitempty"`
}

// Tolerances by kind of metric. PTY latencies move with machine load, timings
// less, and counts of bytes and allocations hardly at all.
const (
	tolLatency = 0.5
	tolTiming  = 0.35
	tolCount   = 0.1
	tolSize    = 0.1
	tolSuite   = 0.3
)

func main() {
	baseline := flag.Bool("baseline", false, "write docs/perf-baseline.json and compare with the value measured before the budgets were set")
	runs := flag.Int("runs", 3, "runs per PTY metric; the median is reported")
	samples := flag.Int("samples", 300, "samples per latency metric")
	full := flag.Bool("full-tests", false, "also time go test -count=1 ./... (about 2 minutes)")
	flag.Parse()
	root, err := repoRoot()
	if err != nil {
		fatal(err)
	}
	m, err := measure(root, *runs, *samples, *full)
	if err != nil {
		fatal(err)
	}
	if *baseline {
		report(m, nil)
		data, _ := json.MarshalIndent(map[string]interface{}{"method": "PTY 100x30, 200 tabs, 1 MiB response, 300 samples, median of 3, Intel Mac", "recorded": time.Now().Format("2006-01-02"), "metrics": m}, "", "  ")
		if err := os.WriteFile(filepath.Join(root, "docs/perf-baseline.json"), append(data, '\n'), 0o644); err != nil {
			fatal(err)
		}
		fmt.Println("\nwrote docs/perf-baseline.json")
		return
	}
	base, err := readBaseline(filepath.Join(root, "docs/perf-baseline.json"))
	if err != nil {
		fatal(err)
	}
	if regressed := report(m, base); regressed > 0 {
		fmt.Printf("\n%d metric(s) regressed against docs/perf-baseline.json\n", regressed)
		os.Exit(1)
	}
	fmt.Println("\nno metric regressed against docs/perf-baseline.json")
}

func readBaseline(path string) (map[string]metric, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("no baseline to compare with (record one with -baseline): %w", err)
	}
	var file struct {
		Metrics []metric `json:"metrics"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]metric{}
	for _, m := range file.Metrics {
		out[m.Name] = m
	}
	return out, nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "veloql-perf:", err)
	os.Exit(2)
}

func repoRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	return strings.TrimSpace(string(out)), err
}

func measure(root string, runs, samples int, full bool) ([]metric, error) {
	var out []metric
	add := func(ms ...metric) { out = append(out, ms...) }

	tmp, err := os.MkdirTemp("", "veloql-perf-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	binary := filepath.Join(tmp, "veloql")
	if err := run(root, "go", "build", "-o", binary, "./cmd/veloql"); err != nil {
		return nil, err
	}

	// PTY latencies: runs fresh processes; each metric's median across runs.
	var runsOut []ptyResult
	for i := 0; i < runs; i++ {
		r, err := ptyRun(root, binary, filepath.Join(tmp, fmt.Sprintf("run%d", i)), samples)
		if err != nil {
			return nil, fmt.Errorf("PTY run %d: %w", i+1, err)
		}
		runsOut = append(runsOut, r)
	}
	med := func(f func(ptyResult) float64) float64 {
		v := make([]float64, len(runsOut))
		for i, r := range runsOut {
			v[i] = f(r)
		}
		return median(v)
	}
	add(
		metric{Name: "launch to first frame", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.launch }), Tolerance: tolLatency, Budget: 60, Now: 110},
		metric{Name: "typing echo p50", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.typing.p50 }), Tolerance: tolLatency, Now: 21},
		metric{Name: "typing echo p95", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.typing.p95 }), Tolerance: tolLatency, Budget: 12, Now: 29},
		metric{Name: "wheel in Query p50", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelQuery.p50 }), Tolerance: tolLatency, Now: 19},
		metric{Name: "wheel in Query p95", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelQuery.p95 }), Tolerance: tolLatency, Budget: 12, Now: 22},
		metric{Name: "wheel in Response p50", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelResponse.p50 }), Tolerance: tolLatency, Now: 15},
		metric{Name: "wheel in Response p95", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelResponse.p95 }), Tolerance: tolLatency, Budget: 8, Now: 22},
		// P12's gate is no GC spikes in the wheel test: they show in the tail.
		metric{Name: "wheel in Query p99", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelQuery.p99 }), Tolerance: tolLatency},
		metric{Name: "wheel in Query max", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelQuery.max }), Tolerance: tolLatency},
		metric{Name: "wheel in Response p99", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelResponse.p99 }), Tolerance: tolLatency},
		metric{Name: "wheel in Response max", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.wheelResponse.max }), Tolerance: tolLatency},
		metric{Name: "300-event wheel burst, drain", Unit: "ms", Value: med(func(r ptyResult) float64 { return r.burst }), Tolerance: tolLatency, Budget: 100, Now: 216, Note: "time from the last input write of 300 wheel events to the screen showing their final state"},
	)

	// Per-operation costs from Go benchmarks.
	bench, err := goBench(root, runs)
	if err != nil {
		return nil, err
	}
	b := func(name string) benchResult { return bench[name] }
	add(
		metric{Name: "full host layout, no editor cells: time", Unit: "ms", Value: b("PerfLayout").ns / 1e6, Tolerance: tolTiming, Budget: 0.5, Now: 3.1},
		metric{Name: "full host layout, no editor cells: bytes", Unit: "KB", Value: b("PerfLayout").bytes / 1e3, Tolerance: tolCount, Now: 1000, Note: "no target (decision 2026-11-22: 5 KB would need painting without lipgloss); must not regress"},
		metric{Name: "full host layout, no editor cells: allocs", Unit: "allocs", Value: b("PerfLayout").allocs, Tolerance: tolCount, Now: 5022},
		metric{Name: "mouse hit test, retained hits: time", Unit: "us", Value: b("PerfHitTest").ns / 1e3, Tolerance: tolTiming, Slack: 0.2, Budget: 5, Now: 182, Note: "one pointer message against the cached hit list; the earlier value was a recompute"},
		metric{Name: "mouse hit test, retained hits: allocs", Unit: "allocs", Value: b("PerfHitTest").allocs, Slack: 0.5, Budget: 0.5, Note: "budget: no allocation"},
		metric{Name: "mouse hit test, full recompute: time", Unit: "us", Value: b("PerfHitTestRecompute").ns / 1e3, Tolerance: tolTiming, Note: "rebuilding the hit list, as after any layout change"},
		metric{Name: "mouse hit test, full recompute: allocs", Unit: "allocs", Value: b("PerfHitTestRecompute").allocs, Tolerance: tolCount},
		metric{Name: "snapshot of one changed grid (70x38): time", Unit: "us", Value: b("PerfSnapshot").ns / 1e3, Tolerance: tolTiming, Now: 143},
		metric{Name: "snapshot of one changed grid (70x38): bytes", Unit: "KB", Value: b("PerfSnapshot").bytes / 1e3, Tolerance: tolCount, Budget: 1, Now: 314, Note: "budget: no copy"},
		metric{Name: "pane signature on a repeated message: allocs", Unit: "allocs", Value: b("PerfPaneSignature").allocs, Slack: 0.5, Budget: 0.5, Now: 41, Note: "budget: removed"},
		metric{Name: "jump first to last of 2,000 tabs", Unit: "ms", Value: b("PerfJump2000").ns / 1e6, Tolerance: tolTiming, Slack: 0.005, Budget: 1, Now: 2500},
	)

	// Sizes.
	stripped := filepath.Join(tmp, "veloql-stripped")
	if err := run(root, "go", "build", "-ldflags=-s -w", "-o", stripped, "./cmd/veloql"); err != nil {
		return nil, err
	}
	add(
		metric{Name: "binary, default", Unit: "MB", Value: fileMB(binary), Tolerance: tolSize, Now: 15.2, Note: "without Neovim; budget about 25 MB including Neovim"},
		metric{Name: "binary, stripped", Unit: "MB", Value: fileMB(stripped), Tolerance: tolSize, Now: 10.7, Note: "without Neovim; budget about 25 MB including Neovim"},
	)
	cache := filepath.Join(root, ".cache/neovim")
	// The LSP (146 MB) and Biome (58 MB) payloads are gone: both run in
	// VeloQL and setup installs only Neovim.
	add(metric{Name: "runtime payload: Neovim", Unit: "MB", Value: dirMB(cache, "nvim-*"), Tolerance: tolSize, Now: 36})
	disk, rss, err := diskUse(root, binary, filepath.Join(tmp, "disk"))
	if err != nil {
		return nil, err
	}
	add(
		metric{Name: "disk use of a 1.3 MB response", Unit: "MiB", Value: disk, Tolerance: tolSize, Budget: 1.5, Now: 7.6},
		metric{Name: "Go RSS after a 1.3 MB response", Unit: "MiB", Value: rss, Tolerance: tolSize, Budget: 35, Note: "the veloql process, without Neovim"},
	)

	// The default test loop, with a cold test cache. Only the test cache is
	// cleared: compiled packages stay, as they do between two saves.
	if err := run(root, "go", "clean", "-testcache"); err != nil {
		return nil, err
	}
	start := time.Now()
	if err := run(root, "make", "check"); err != nil {
		return nil, fmt.Errorf("make check: %w", err)
	}
	add(metric{Name: "make check, cold test cache", Unit: "s", Value: time.Since(start).Seconds(), Tolerance: tolSuite, Budget: 10})
	if full {
		start = time.Now()
		if err := run(root, "go", "test", "-count=1", "./..."); err != nil {
			return nil, err
		}
		add(metric{Name: "go test ./...", Unit: "s", Value: time.Since(start).Seconds(), Tolerance: tolSuite, Now: 157})
	}
	return out, nil
}

// report prints every metric with its target and, when a baseline is given, how
// it compares. It returns the number of regressions. A target is information:
// "target met" or "target not met" never changes the result.
func report(ms []metric, base map[string]metric) (regressed int) {
	fmt.Printf("%-52s %12s %-7s %12s  %-12s %s\n", "metric", "measured", "unit", "baseline", "vs baseline", "target (information)")
	for _, m := range ms {
		target := "-"
		if m.Budget > 0 {
			target = "< " + strconv.FormatFloat(m.Budget, 'g', 4, 64)
			if m.Value < m.Budget {
				target += " met"
			} else {
				target += " not met"
			}
		}
		baseline, verdict := "-", ""
		if b, ok := base[m.Name]; ok {
			baseline = strconv.FormatFloat(b.Value, 'f', 3, 64)
			limit := b.Value*(1+b.Tolerance) + b.Slack
			change := "same"
			if b.Value != 0 {
				change = fmt.Sprintf("%+.0f%%", (m.Value-b.Value)/b.Value*100)
			}
			verdict = change
			if m.Value > limit {
				verdict = fmt.Sprintf("REGRESSED (%s, limit %.3f)", change, limit)
				regressed++
			}
		} else if base != nil {
			verdict = "no baseline"
		}
		fmt.Printf("%-52s %12.3f %-7s %12s  %-12s %s\n", m.Name, m.Value, m.Unit, baseline, verdict, target)
	}
	for name := range base {
		found := false
		for _, m := range ms {
			found = found || m.Name == name
		}
		if !found {
			fmt.Printf("%-52s not measured in this run (baseline %.3f)\n", name, base[name].Value)
		}
	}
	return regressed
}

func run(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return nil
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

func percentile(v []float64, p float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := int(float64(len(s)-1) * p)
	return s[i]
}

func fileMB(path string) float64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return float64(st.Size()) / 1e6
}

func dirMB(parent, pattern string) float64 {
	matches, _ := filepath.Glob(filepath.Join(parent, pattern))
	var total int64
	for _, m := range matches {
		filepath.Walk(m, func(_ string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				total += info.Size()
			}
			return nil
		})
	}
	return float64(total) / 1e6
}
