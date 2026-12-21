//go:build !veloql_profile

package main

import (
	"errors"
	"os"
)

// profile refuses the diagnostics variables in a default build, which links
// no profiler (0.4 MB): build with -tags veloql_profile for VELOQL_CPUPROFILE
// and VELOQL_TRACE (profile_on.go).
func profile() (stop func(), err error) {
	stop = func() {}
	for _, name := range []string{"VELOQL_CPUPROFILE", "VELOQL_TRACE"} {
		if os.Getenv(name) != "" {
			return stop, errors.New(name + " needs a profiling build: go build -tags veloql_profile ./cmd/veloql")
		}
	}
	return stop, nil
}
