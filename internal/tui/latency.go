package tui

import (
	"bufio"
	"fmt"
	"os"
)

// latencyLog records when input moves through VeloQL, for a real-terminal
// harness: VELOQL_LATENCY names a file that receives one
// line per event, "<uptime ns> <event>", on the clock the harness posts input
// and times frames with (mach_absolute_time on macOS). Writes go through a
// buffered channel to one writer goroutine and are dropped when it is full, so
// logging never delays the event loop.
var latencyLog = startLatencyLog(os.Getenv("VELOQL_LATENCY"))

func startLatencyLog(path string) chan string {
	if path == "" {
		return nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil
	}
	ch := make(chan string, 4096)
	go func() {
		w := bufio.NewWriter(f)
		for line := range ch {
			w.WriteString(line)
			if len(ch) == 0 {
				w.Flush()
			}
		}
	}()
	return ch
}

// markLatency records event now when VELOQL_LATENCY is set.
func markLatency(event string) {
	if latencyLog == nil {
		return
	}
	select {
	case latencyLog <- fmt.Sprintf("%d %s\n", uptimeNanos(), event):
	default:
	}
}

// latencyWriter records each terminal write and its size. It embeds the file
// so the screen still finds its descriptor.
type latencyWriter struct{ *os.File }

func (w latencyWriter) Write(p []byte) (int, error) {
	n, err := w.File.Write(p)
	if n > 0 {
		markLatency(fmt.Sprintf("write %d", n))
	}
	return n, err
}
