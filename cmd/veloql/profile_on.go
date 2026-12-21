//go:build veloql_profile

package main

import (
	"os"
	"runtime/pprof"
	"runtime/trace"
)

// profile starts the diagnostics the environment asks for: VELOQL_CPUPROFILE
// writes a CPU profile and VELOQL_TRACE an execution trace (time blocked on
// the terminal or Neovim shows only there). The returned stop ends both.
func profile() (stop func(), err error) {
	var stops []func()
	stop = func() {
		for _, s := range stops {
			s()
		}
	}
	if path := os.Getenv("VELOQL_CPUPROFILE"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			return stop, err
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			return stop, err
		}
		stops = append(stops, func() { pprof.StopCPUProfile(); f.Close() })
	}
	if path := os.Getenv("VELOQL_TRACE"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			return stop, err
		}
		if err := trace.Start(f); err != nil {
			return stop, err
		}
		stops = append(stops, func() { trace.Stop(); f.Close() })
	}
	return stop, nil
}
