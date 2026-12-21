package tui

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/veloql/veloql/internal/composer"
)

// The environment reader and the two parsers are package variables so tests can
// count their calls or hold a read. Swapping them per test is a data race
// between parallel tests, and counts from one test include its neighbours'
// calls. They are installed once, here, as wrappers that consult a registry;
// a test registers a probe for the inputs only it uses: its own environment
// file, and text carrying a marker no other test writes.
var workProbes struct {
	sync.RWMutex
	reads  map[string]func(path string) ([]byte, error)
	parses map[string]func(data []byte) (map[string]map[string]any, error)
	syntax map[string]func(text string) *composer.Syntax
}

func init() {
	workProbes.reads = map[string]func(string) ([]byte, error){}
	workProbes.parses = map[string]func([]byte) (map[string]map[string]any, error){}
	workProbes.syntax = map[string]func(string) *composer.Syntax{}
	readEnvironmentFile = func(path string) ([]byte, error) {
		workProbes.RLock()
		probe := workProbes.reads[path]
		workProbes.RUnlock()
		if probe != nil {
			return probe(path)
		}
		return os.ReadFile(path)
	}
	parseEnvironmentDocument = func(data []byte) (map[string]map[string]any, error) {
		workProbes.RLock()
		var probe func([]byte) (map[string]map[string]any, error)
		for marker, p := range workProbes.parses {
			if strings.Contains(string(data), marker) {
				probe = p
			}
		}
		workProbes.RUnlock()
		if probe != nil {
			return probe(data)
		}
		return parseEnvironments(data)
	}
	parseQuerySyntax = func(text string) *composer.Syntax {
		workProbes.RLock()
		var probe func(string) *composer.Syntax
		for marker, p := range workProbes.syntax {
			if strings.Contains(text, marker) {
				probe = p
			}
		}
		workProbes.RUnlock()
		if probe != nil {
			return probe(text)
		}
		return composer.ParseSyntax(text)
	}
}

// probeEnvironmentRead calls probe instead of reading path, until the test ends.
func probeEnvironmentRead(t *testing.T, path string, probe func(string) ([]byte, error)) {
	t.Helper()
	workProbes.Lock()
	workProbes.reads[path] = probe
	workProbes.Unlock()
	t.Cleanup(func() {
		workProbes.Lock()
		delete(workProbes.reads, path)
		workProbes.Unlock()
	})
}

// probeEnvironmentParse calls probe for documents containing marker.
func probeEnvironmentParse(t *testing.T, marker string, probe func([]byte) (map[string]map[string]any, error)) {
	t.Helper()
	workProbes.Lock()
	workProbes.parses[marker] = probe
	workProbes.Unlock()
	t.Cleanup(func() {
		workProbes.Lock()
		delete(workProbes.parses, marker)
		workProbes.Unlock()
	})
}

// probeQuerySyntax calls probe for query text containing marker.
func probeQuerySyntax(t *testing.T, marker string, probe func(string) *composer.Syntax) {
	t.Helper()
	workProbes.Lock()
	workProbes.syntax[marker] = probe
	workProbes.Unlock()
	t.Cleanup(func() {
		workProbes.Lock()
		delete(workProbes.syntax, marker)
		workProbes.Unlock()
	})
}
