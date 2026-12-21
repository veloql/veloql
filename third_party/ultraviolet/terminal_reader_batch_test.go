package uv

// VeloQL patch test: with ReportBatchEnd set, the reader follows the events
// decoded from each read with InputBatchEndEvent, so a self-painting program
// knows when the input already read has been delivered.

import (
	"strings"
	"testing"
)

func readAllEvents(t *testing.T, input string, batchEnd bool) []Event {
	t.Helper()
	r := NewTerminalReader(strings.NewReader(input), "xterm-256color")
	r.ReportBatchEnd = batchEnd
	ch := make(chan Event, 16)
	if err := r.StreamEvents(t.Context(), ch); err != nil {
		t.Fatalf("stream: %v", err)
	}
	close(ch)
	var events []Event
	for e := range ch {
		events = append(events, e)
	}
	return events
}

func TestTerminalReaderReportsTheEndOfEachRead(t *testing.T) {
	events := readAllEvents(t, "ab", true)
	if len(events) != 3 {
		t.Fatalf("events = %#v, want a, b, batch end", events)
	}
	if _, ok := events[2].(InputBatchEndEvent); !ok {
		t.Fatalf("last event = %#v, want InputBatchEndEvent", events[2])
	}
}

func TestTerminalReaderReportsNoBatchEndByDefault(t *testing.T) {
	for _, e := range readAllEvents(t, "ab", false) {
		if _, ok := e.(InputBatchEndEvent); ok {
			t.Fatal("reader sent InputBatchEndEvent without ReportBatchEnd")
		}
	}
}
