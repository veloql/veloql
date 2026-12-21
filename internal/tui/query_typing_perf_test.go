package tui

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The review's P10 gate: typing is unaffected by a 1 MiB Query. Each key's
// echo is timed from the key to the drawn row, with every editor state the
// key causes going through the Update loop first, as in the program. A timing
// gate: make perf runs it.
func TestTypingIsUnaffectedByAOneMiBQuery(t *testing.T) {
	if os.Getenv("VELOQL_TIMING") == "" || raceEnabled {
		t.Skip("timing gate: make perf runs it")
	}
	m := editorUsabilityFixture(t)
	p := m.neovimEditor
	m.focusEditorPane("query")
	m.syncEditorPanes()
	small := []string{"# ", "query Small {", "  a", "}"}
	big := []string{"# ", "query Big {"}
	for size := 0; size < 1<<20; size += 16 {
		big = append(big, fmt.Sprintf("  field%07d", len(big)))
	}
	big = append(big, "}")
	echo := func(lines []string) (p50, p95 time.Duration) {
		t.Helper()
		editorLua(t, m, `local w,lines=...;local b=vim.api.nvim_win_get_buf(w)
 vim.api.nvim_buf_set_lines(b,0,-1,false,lines);_G.veloql_save_buffer(b)
 vim.api.nvim_win_set_cursor(w,{1,2});vim.api.nvim_win_call(w,function() vim.fn.winrestview({topline=1,leftcol=0}) end)
 _G.veloql_publish()`, nil, p.windows["query"], lines)
		row := func() string {
			for _, g := range p.snapshotFrame().grids {
				if g.win == p.windows["query"] && g.cells != nil {
					return rowText(g, 0)
				}
			}
			return ""
		}
		editorWait(t, m, func() bool {
			select {
			case s := <-p.states:
				m.Update(s)
			default:
			}
			return strings.TrimSpace(row()) == "1 #"
		})
		var samples []time.Duration
		for k := 1; k <= 40; k++ {
			start := time.Now()
			m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			for strings.Count(row(), "x") < k {
				if time.Since(start) > 3*time.Second {
					t.Fatalf("key %d not echoed: %q", k, row())
				}
				select {
				case s := <-p.states:
					m.Update(s)
				case <-p.redrawReady:
					p.frame = p.snapshotFrame()
				case <-time.After(time.Millisecond):
				}
			}
			samples = append(samples, time.Since(start))
		}
		slices.Sort(samples)
		return samples[len(samples)/2], samples[len(samples)*95/100]
	}
	smallP50, smallP95 := echo(small)
	bigP50, bigP95 := echo(big)
	t.Logf("key echo: %d-line Query p50 %s p95 %s; 1 MiB (%d lines) p50 %s p95 %s",
		len(small), smallP50, smallP95, len(big), bigP50, bigP95)
	// N4's memory gate: Neovim's RSS holding the 1 MiB Query, as found and
	// after a full Lua collection (loading the text leaves garbage behind).
	var pid int
	editorLua(t, m, `return vim.fn.getpid()`, &pid)
	rss := func() float64 {
		t.Helper()
		out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
		kib, perr := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || perr != nil {
			t.Fatalf("Neovim RSS: %v %v %q", err, perr, out)
		}
		return float64(kib) / 1024
	}
	found := rss()
	editorLua(t, m, `collectgarbage();collectgarbage()`, nil)
	t.Logf("Neovim RSS with the 1 MiB Query: %.1f MiB, %.1f MiB after a Lua collection (target 22)", found, rss())
	if bigP95 > smallP95+2*time.Millisecond {
		t.Errorf("a 1 MiB Query slows typing: p95 %s against %s", bigP95, smallP95)
	}
}
