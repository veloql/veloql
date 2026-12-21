package tui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Budget: a 16 MiB response opens in under 175 ms (decision 2026-11-22:
// 100 ms is below Neovim's own load of the
// stored 1.7 M lines, 155-166 ms in a clean Neovim), scrolls with
// a p99 under 4 ms, Neovim grows by under twice the stored file it loads
// (decision 2026-11-22: the formatted file, not the 16 MiB body, is
// what Neovim holds) and Go by under 2 MiB. Budgets are recorded, not chased.
func TestResponseViewerOpensASixteenMiBResponse(t *testing.T) {
	if os.Getenv("VELOQL_TIMING") == "" || raceEnabled {
		t.Skip("timing gate: make perf runs it")
	}
	m := editorUsabilityFixture(t)
	r := m.request()
	var body bytes.Buffer
	body.WriteString(`{"data":{"countries":[`)
	for i := 0; body.Len() < 16<<20-200; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"id":%d,"name":"Country %d","code":"C%05d","tags":["a","b\"c"],"population":%d.5,"ok":%t,"none":null}`, i, i, i, i*3, i%2 == 0)
	}
	body.WriteString(`]}}`)
	r.responseGeneration++
	r.responsePending = true
	result := stagedEditorResponse(t, r, "200 OK", body.String())
	var before struct{ RSS int }
	editorLua(t, m, `collectgarbage();return {RSS=vim.uv.resident_set_memory()}`, &before)
	var goBefore, goAfter runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&goBefore)
	// Opening is loading the stored file into Neovim and drawing it; writing
	// the stored files is the request's work (P11 and Q7 own it).
	started := time.Now()
	cmd := m.receiveEditorResponse(result)
	load := time.Since(started)
	commitStarted := time.Now()
	committed := cmd().(editorHTTPCommitted)
	commit := time.Since(commitStarted)
	started = time.Now()
	m.receiveCommittedResponse(committed)
	r.responseView = 0
	m.syncEditorPanes()
	p := m.neovimEditor
	editorWait(t, m, func() bool {
		for _, g := range p.snapshotFrame().grids {
			if g.win == p.windows["response"] && g.cells != nil && strings.TrimSpace(rowText(g, 1)) == `2   "data": {` {
				return true
			}
		}
		return false
	})
	open := load + time.Since(started)
	runtime.GC()
	runtime.ReadMemStats(&goAfter)
	var after struct {
		RSS, Lines int
		P50, P99   float64
	}
	editorLua(t, m, `local win=...
 local samples={}
 local function scroll(n,direction)
  for _=1,n do
   local t=vim.uv.hrtime()
   _G.veloql_scroll(win,direction)
   vim.cmd('redraw')
   samples[#samples+1]=(vim.uv.hrtime()-t)/1e6
  end
 end
 scroll(300,'down')
 vim.api.nvim_win_call(win,function() vim.cmd('normal! 50%') end)
 scroll(300,'down');scroll(100,'up')
 vim.api.nvim_win_call(win,function() vim.cmd('normal! G') end)
 scroll(300,'up')
 table.sort(samples)
 local b=vim.api.nvim_win_get_buf(win)
 return {RSS=vim.uv.resident_set_memory(),Lines=vim.api.nvim_buf_line_count(b),
  P50=samples[math.ceil(#samples*0.5)],P99=samples[math.ceil(#samples*0.99)]}`, &after, p.windows["response"])
	size := body.Len()
	grew := after.RSS - before.RSS
	goGrew := int64(goAfter.HeapAlloc) - int64(goBefore.HeapAlloc)
	stored, err := os.Stat(filepath.Join(filepath.Dir(r.queryPath), responseFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%.1f MiB body stored as %.1f MiB, %d lines: commit %s, open %s (load %s), scroll p50 %.2f ms p99 %.2f ms, Neovim +%.1f MiB, Go heap %+.2f MiB",
		float64(size)/(1<<20), float64(stored.Size())/(1<<20), after.Lines, commit.Round(time.Millisecond), open.Round(time.Millisecond), load.Round(time.Millisecond), after.P50, after.P99, float64(grew)/(1<<20), float64(goGrew)/(1<<20))
	if open > 175*time.Millisecond {
		t.Errorf("open took %s, budget 175ms", open)
	}
	if after.P99 > 4 {
		t.Errorf("scroll p99 %.2f ms, budget 4 ms", after.P99)
	}
	if grew > 2*int(stored.Size()) {
		t.Errorf("Neovim grew %d bytes, budget twice the %d-byte stored response", grew, stored.Size())
	}
	if goGrew > 2<<20 {
		t.Errorf("Go heap grew %d bytes, budget 2 MiB", goGrew)
	}
}
