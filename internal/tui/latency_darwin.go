package tui

import "golang.org/x/sys/unix"

// uptimeNanos is mach_absolute_time in nanoseconds: the clock of
// CACurrentMediaTime and of Python's time.monotonic on macOS.
func uptimeNanos() int64 {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &ts) != nil {
		return 0
	}
	return ts.Nano()
}
