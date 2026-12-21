package main

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type benchResult struct{ ns, bytes, allocs float64 }

// goBench runs the BenchmarkPerf* functions and returns the median of each.
func goBench(root string, runs int) (map[string]benchResult, error) {
	cmd := exec.Command("go", "test", "-run", "^$", "-bench", "^BenchmarkPerf", "-benchmem", "-benchtime", "500x", "-count", strconv.Itoa(runs), "./internal/tui")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("benchmarks: %v\n%s", err, out)
	}
	samples := map[string][]benchResult{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 8 || !strings.HasPrefix(f[0], "BenchmarkPerf") {
			continue
		}
		name := strings.TrimPrefix(f[0], "Benchmark")
		if i := strings.LastIndex(name, "-"); i > 0 {
			name = name[:i]
		}
		ns, _ := strconv.ParseFloat(f[2], 64)
		bytes, _ := strconv.ParseFloat(f[4], 64)
		allocs, _ := strconv.ParseFloat(f[6], 64)
		samples[name] = append(samples[name], benchResult{ns, bytes, allocs})
	}
	result := map[string]benchResult{}
	for name, s := range samples {
		var ns, by, al []float64
		for _, r := range s {
			ns, by, al = append(ns, r.ns), append(by, r.bytes), append(al, r.allocs)
		}
		result[name] = benchResult{median(ns), median(by), median(al)}
	}
	for _, want := range []string{"PerfLayout", "PerfHitTest", "PerfHitTestRecompute", "PerfSnapshot", "PerfPaneSignature", "PerfJump2000"} {
		if _, ok := result[want]; !ok {
			return nil, fmt.Errorf("benchmark %s produced no result:\n%s", want, out)
		}
	}
	return result, nil
}
