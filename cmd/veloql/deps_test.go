package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The default build links no profiler: runtime/pprof brings compress/flate
// and runtime/trace with it, about 0.4 MB of binary. Profiling builds use the
// veloql_profile tag (profile_on.go).
func TestDefaultBuildLinksNoProfiler(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	deps := map[string]bool{}
	for _, d := range strings.Fields(string(out)) {
		deps[d] = true
	}
	for _, p := range []string{"runtime/pprof", "runtime/trace"} {
		if deps[p] {
			t.Errorf("the default build links %s", p)
		}
	}
}
