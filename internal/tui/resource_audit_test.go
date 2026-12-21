package tui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// waitReleased waits until exactly one language client is left and it is
// initialized (the active service, in the same state at every checkpoint).
// Every cycle closes the only tab and opens a new Query buffer, which starts a
// new client, and the replaced one is stopped: a client still starting is
// stopped at once (Client:stop terminates its RPC when it is not initialized,
// runtime lua/vim/lsp/client.lua), an initialized one after its shutdown
// request. Measured: one client per cycle, no surplus when switching
// rapidly. A starting client can be stopped, so the cycle
// check below counts clients that are not stopping, at most one. Here the
// wait is for the active client to initialize (the service start, seconds):
// it continues while a client is starting, and a surplus that does not go
// away fails after 3 s. The overall limit is generous and fails with the
// counts.
func waitReleased(t *testing.T, m *Model) {
	t.Helper()
	const query = `local clients=vim.lsp.get_clients({name='veloql-graphql',_uninitialized=true});local pending=0;for _,c in ipairs(clients) do if not c.initialized and not c:is_stopped() then pending=pending+1 end end;return {clients=#clients,pending_clients=pending}`
	var counts map[string]int
	surplus := time.Time{}
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		editorLua(t, m, query, &counts)
		if counts["clients"] == 1 && counts["pending_clients"] == 0 {
			return
		}
		if counts["pending_clients"] > 0 {
			surplus = time.Time{} // progress is still possible: a client is starting
			continue
		}
		if surplus.IsZero() {
			surplus = time.Now()
		} else if time.Since(surplus) > 3*time.Second {
			break
		}
	}
	var details map[string]string
	editorLua(t, m, `return {server=vim.env.VELOQL_EDITOR_LSP or '',log=vim.lsp.log.get_filename()}`, &details)
	log, _ := os.ReadFile(details["log"])
	t.Fatalf("replaced language clients were not released: %v\n%v\n%s", counts, details, log)
}

// This test guards "Release disposed buffers, clients, ..." in docs/spec.md.
// Under VELOQL_RESOURCE_AUDIT=1 (go test -run TestEditorResourceChurn, on an idle
// machine) it is the 110-cycle process audit with an RSS plateau target; under
// VELOQL_E2E=1 (make e2e, its own serial step) it runs a short churn (eight cycles) that keeps
// every release assertion at one checkpoint at the end and drops the RSS
// target, which a dozen cycles cannot measure (each checkpoint waits several
// seconds for the language service to start). It uses the actual provisioned LSP.
func TestEditorResourceChurn(t *testing.T) {
	warmup, measured := 10, 100
	switch {
	case os.Getenv("VELOQL_RESOURCE_AUDIT") == "1":
	case os.Getenv("VELOQL_E2E") == "1":
		warmup, measured = 2, 6
	default:
		t.Skip("runs in make e2e (short) and make performance-resources (the 100-cycle process audit)")
	}
	audit := measured == 100
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "schema.graphql"), []byte("type Query { hello: String }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VELOQL_EDITOR_RUNTIME", editorRuntimeCache(repo))
	m := New(DefaultState())
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})
	if err := m.EnableEditors(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.CloseNeovimEditor)
	m.syncEditorPanes()
	// This is a real service lifecycle test with the host's language service
	// (VELOQL_EDITOR_LSP=builtin), not a disabled one: the first client
	// starts with the first cycle, and waitReleased below waits for the service to
	// initialize (with the LSP log when it never does), so no separate wait for
	// the first client is needed.
	editorLua(t, m, `vim.uv.fs_fsync = function() return true end`, nil) // the churn checks release, not the disk flush
	text := "{\n\"data\":\"" + strings.Repeat("x", 1<<20) + "\"\n}"
	var baselineRSS, finalRSS int64
	var checkpoints []map[string]any
	for cycle := 0; cycle < warmup+measured; cycle++ {
		r := m.request()
		r.url.SetValue("https://example.test/graphql")
		r.responseClient = editorTestClient(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, text) })
		command := m.sendEditorRequest()
		if command == nil {
			t.Fatal(m.status)
		}
		result := command().(editorHTTPResult)
		if result.err != nil {
			t.Fatal(result.err)
		}
		finishEditorResponse(t, m, result)
		m.removeTarget(contextMenu{kind: tabs, index: m.current().Active, workspace: m.State.Active})
		m.syncEditorPanes()
		if !r.disposed || len(m.neovimEditor.lifecycle.owners) != 1 || len(m.requestPaths) > 10 {
			t.Fatalf("closed resource retained at cycle %d", cycle)
		}
		m.neovimEditor.queryMu.Lock()
		queryCacheEntries := len(m.neovimEditor.queryTexts)
		m.neovimEditor.queryMu.Unlock()
		if queryCacheEntries > 10 {
			t.Fatalf("closed query text retained at cycle %d: %d entries", cycle, queryCacheEntries)
		}
		var counts map[string]int
		editorWait(t, m, func() bool {
			editorLua(t, m, `local loaded=0;for _,b in ipairs(vim.api.nvim_list_bufs()) do if vim.api.nvim_buf_is_loaded(b) then loaded=loaded+1 end end;local clients=vim.lsp.get_clients({name='veloql-graphql',_uninitialized=true});local pending,active=0,0;for _,c in ipairs(clients) do if not c:is_stopped() then active=active+1;if not c.initialized then pending=pending+1 end end end;return {buffers=loaded,clients=#clients,active_clients=active,pending_clients=pending}`, &counts)
			// At most one client that is not stopping, starting or not: a
			// replaced client is stopped at once even while it starts. A
			// stopping one may still be listed until its process exits; the
			// checkpoints wait for it to be gone.
			return counts["active_clients"] <= 1 && counts["buffers"] <= 5
		})
		if cycle == warmup+measured-1 || (audit && (cycle == warmup-1 || cycle == warmup+measured/2-1)) {
			// Compare the same active-service state, rather than sampling a
			// different point in its asynchronous startup at each checkpoint.
			waitReleased(t, m)
			counts["clients"], counts["active_clients"], counts["pending_clients"] = 1, 1, 0
			runtime.GC()
			editorLua(t, m, `collectgarbage('collect')`, nil)
			var heap runtime.MemStats
			runtime.ReadMemStats(&heap)
			var nativeLuaKB float64
			editorLua(t, m, `return collectgarbage('count')`, &nativeLuaKB)
			rss, processes, rssErr := processTreeRSS(os.Getpid())
			checkpoint := map[string]any{
				"cycles": cycle + 1, "buffers": counts["buffers"],
				"clients": counts["clients"], "active_clients": counts["active_clients"], "pending_clients": counts["pending_clients"],
				"owners": len(m.neovimEditor.lifecycle.owners), "paths": len(m.requestPaths),
				"query_cache_entries": queryCacheEntries,
				"rss_bytes":           rss, "processes": len(processes), "process_details": processes,
				"go_heap_alloc": heap.HeapAlloc, "go_heap_inuse": heap.HeapInuse,
				"go_heap_idle": heap.HeapIdle, "go_heap_released": heap.HeapReleased,
				"native_lua_kib": nativeLuaKB,
			}
			if rssErr != nil {
				checkpoint["rss_error"] = rssErr.Error()
			}
			checkpoints = append(checkpoints, checkpoint)
			if cycle == warmup-1 {
				baselineRSS = rss
			}
			if cycle == warmup+measured-1 {
				finalRSS = rss
			}
		}
	}
	report := map[string]any{"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "warmup_cycles": warmup, "measured_cycles": measured, "checkpoints": checkpoints, "rss_target_bytes": max(baselineRSS/10, 16<<20), "rss_target_met": baselineRSS > 0 && finalRSS-baselineRSS <= max(baselineRSS/10, 16<<20)}
	data, _ := json.MarshalIndent(report, "", "  ")
	if output := os.Getenv("VELOQL_RESOURCE_REPORT"); output != "" {
		if err := atomicWriteFile(output, append(data, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	t.Log(string(data))
	if audit && baselineRSS > 0 && finalRSS-baselineRSS > max(baselineRSS/10, 16<<20) {
		t.Errorf("RSS growth %d exceeds plateau target %d", finalRSS-baselineRSS, max(baselineRSS/10, 16<<20))
	}
}

type rssProcess struct {
	PID        int    `json:"pid"`
	Parent     int    `json:"parent"`
	RSS        int64  `json:"rss_bytes"`
	Executable string `json:"executable"`
}

func processTreeRSS(rootPID int) (int64, []rssProcess, error) {
	output, err := exec.Command("ps", "-axo", "pid=,ppid=,rss=,comm=").Output()
	if err != nil {
		return 0, nil, err
	}
	var processes []rssProcess
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		pid, e1 := strconv.Atoi(fields[0])
		parent, e2 := strconv.Atoi(fields[1])
		rss, e3 := strconv.ParseInt(fields[2], 10, 64)
		if e1 == nil && e2 == nil && e3 == nil {
			processes = append(processes, rssProcess{pid, parent, rss * 1024, strings.Join(fields[3:], " ")})
		}
	}
	owned := map[int]bool{rootPID: true}
	for changed := true; changed; {
		changed = false
		for _, p := range processes {
			if owned[p.Parent] && !owned[p.PID] {
				owned[p.PID] = true
				changed = true
			}
		}
	}
	var rss int64
	var details []rssProcess
	for _, p := range processes {
		if owned[p.PID] {
			rss += p.RSS
			details = append(details, p)
		}
	}
	if len(details) == 0 {
		return 0, nil, fmt.Errorf("process tree unavailable at %s", time.Now().Format(time.RFC3339))
	}
	return rss, details, nil
}
