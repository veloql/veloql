package tui

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// make integration runs each shard in one process with VELOQL_SHARE_NEOVIM=1: the
// tests of a shard share one real Neovim, the way the journeys of make e2e do,
// and each starts from a reset editor (no buffers, one window, the profile's
// globals, options and g: variables as loaded, an empty root, a fresh
// host model). Starting a Neovim with the profile costs about 0.35 s of CPU, which
// was most of those tests' time. Without the variable (make test, go test
// ./...) every test starts its own, as before.
//
// A test that needs its own process is named in freshNeovimTests with the reason.
// A failed test discards the shared Neovim, because it may have left anything.
func shareNeovim() bool { return os.Getenv("VELOQL_SHARE_NEOVIM") == "1" }

var freshNeovimTests = map[string]string{
	"TestEditorDividerGeometryDoesNotReinitializeOrSave": "adds a global autocmd the profile's own lazily created ones cannot be told from",
}

// sharedNeovim is one shared Neovim: one profile, one formatter, one root.
type sharedNeovim struct {
	n         *nvimConn
	root      string
	formatter string
	cur       atomic.Pointer[neovimEditor]
}

var sharedNeovims = struct {
	sync.Mutex
	byFormatter map[string]*sharedNeovim
}{byFormatter: map[string]*sharedNeovim{}}

func stopSharedNeovims() {
	sharedNeovims.Lock()
	defer sharedNeovims.Unlock()
	for key, ln := range sharedNeovims.byFormatter {
		ln.stop()
		delete(sharedNeovims.byFormatter, key)
	}
}

func (ln *sharedNeovim) stop() {
	ln.n.Close()
	os.RemoveAll(ln.root)
}

// sharedBaselineLua records what the profile loaded (once, before any test) and
// resets to it. It is not a general Neovim reset: it covers what the profile and
// the tests touch.
const sharedBaselineLua = `
	-- An empty dictionary comes back as vim.empty_dict(), which pairs cannot walk.
	_G.__veloql_test_dict = function(d) if type(d) == 'table' then return d end return {} end
	-- The shared Neovim does not flush the disk: libuv's fsync is F_FULLFSYNC on
	-- macOS, about 20 ms each, serialized across the shards, and the shards ran
	-- over a thousand of them. The profile still opens, stats, fsyncs and closes
	-- every checkpoint path and checks every result; only the physical flush
	-- inside the call is skipped. The real function stays in
	-- _G.__veloql_test_real_fsync (part of the baseline, so every reset keeps it):
	-- the checkpoint probe wraps that one, so the tests that count or fail the
	-- sync observe libuv's real flush.
	_G.__veloql_test_real_fsync = _G.__veloql_test_real_fsync or vim.uv.fs_fsync
	vim.uv.fs_fsync = function() return true end
	local function raw(t) local s = {} for k, v in pairs(t) do s[k] = v end return s end
	local base = { tables = {}, options = {}, g = _G.__veloql_test_dict(vim.api.nvim_eval('g:')) }
	local named = { _G = _G, fn = vim.fn, api = vim.api, lsp = vim.lsp, diagnostic = vim.diagnostic, ui = vim.ui, uv = vim.uv, vimtable = vim, json = vim.json }
	for name, t in pairs(named) do base.tables[name] = raw(t) end
	for _, info in ipairs(vim.tbl_values(_G.__veloql_test_dict(vim.api.nvim_get_all_options_info()))) do
		if info.scope == 'global' then
			local ok, value = pcall(vim.api.nvim_get_option_value, info.name, { scope = 'global' })
			if ok then base.options[info.name] = value end
		end
	end
	_G.__veloql_test_base, _G.__veloql_test_named = base, named
`

// sharedRecordLua adds what the profile has defined since the baseline (functions
// it creates on first use) to the baseline. The fixture calls it when its setup is
// done and the test body has not started, so a function a test wraps is recorded
// before the wrapper.
const sharedRecordLua = `
	local base, named = _G.__veloql_test_base, _G.__veloql_test_named
	for name, t in pairs(named) do
		for k, v in pairs(t) do if base.tables[name][k] == nil then base.tables[name][k] = v end end
	end
`

const sharedResetLua = `
	local base, named = _G.__veloql_test_base, _G.__veloql_test_named
	vim.cmd('stopinsert')
	pcall(vim.cmd, 'silent! tabonly!')
	for _, b in ipairs(vim.api.nvim_list_bufs()) do pcall(vim.api.nvim_buf_delete, b, { force = true }) end
	for name, t in pairs(named) do
		for k, v in pairs(base.tables[name]) do if rawget(t, k) ~= v then pcall(rawset, t, k, v) end end
	end
	for k in pairs(_G.__veloql_test_dict(vim.api.nvim_eval('g:'))) do
		if base.g[k] == nil then pcall(vim.api.nvim_del_var, k) end
	end
	for k, v in pairs(base.g) do pcall(vim.api.nvim_set_var, k, v) end
	for name, v in pairs(base.options) do
		local ok, cur = pcall(vim.api.nvim_get_option_value, name, { scope = 'global' })
		if ok and not vim.deep_equal(cur, v) then pcall(vim.api.nvim_set_option_value, name, v, { scope = 'global' }) end
	end
`

// sharedNeovimFor returns the shared Neovim for a formatter, started on first
// use, reset for the test that asks.
func sharedNeovimFor(t *testing.T, binary, profile, formatter string) *sharedNeovim {
	t.Helper()
	sharedNeovims.Lock()
	defer sharedNeovims.Unlock()
	ln := sharedNeovims.byFormatter[formatter]
	if ln != nil {
		if mode, err := ln.n.Mode(); err == nil && mode.Blocking {
			ln.n.Input(`<C-\><C-n>`)
		}
		if mode, err := ln.n.Mode(); err != nil || mode.Blocking {
			// A command still waiting for a key, or no answer: not reusable.
			ln.stop()
			delete(sharedNeovims.byFormatter, formatter)
			ln = nil
		}
	}
	if ln == nil {
		root, err := os.MkdirTemp("", "veloql-shared-")
		if err != nil {
			t.Fatal(err)
		}
		env := []string{"VELOQL_EDITOR_ROOT=" + root, "VELOQL_EDITOR_LSP=off",
			"VELOQL_EDITING=nonmodal"}
		n, err := startNeovimProcess(binary, profile, root, env)
		if err != nil {
			os.RemoveAll(root)
			t.Fatal(err)
		}
		ln = &sharedNeovim{n: n, root: root, formatter: formatter}
		route := func(name string, f interface{}) {
			if err == nil {
				err = n.RegisterHandler(name, f)
			}
		}
		route("redraw", func(events ...redrawEvent) {
			if p := ln.cur.Load(); p != nil {
				p.redraw(events)
			}
		})
		route("veloql_error", func(message string) {
			if p := ln.cur.Load(); p != nil {
				p.receiveFailure(message)
			}
		})
		route("veloql_format", func(id int, path, text string) {
			if p := ln.cur.Load(); p != nil {
				p.receiveFormat(id, path, text)
			}
		})
		route("veloql_composer_ready", func(id int) {
			if p := ln.cur.Load(); p != nil {
				p.receiveComposerReady(id)
			}
		})
		route("veloql_state", func(path, text, mode string, lsp bool, errors int, queryPath, queryText string, queryLine, queryColumn int, queryChanged bool, queryRevision int, full bool, base, version int, edits []queryEdit) {
			if p := ln.cur.Load(); p != nil {
				p.receiveState(path, text, mode, lsp, errors, queryPath, queryText, queryLine, queryColumn, queryChanged, queryRevision, full, base, version, edits)
			}
		})
		if err == nil {
			err = n.ExecLua(sharedBaselineLua, nil)
		}
		if err != nil {
			ln.stop()
			t.Fatal(err)
		}
		sharedNeovims.byFormatter[formatter] = ln
	}
	if err := ln.n.ExecLua(sharedResetLua, nil); err != nil {
		t.Fatal(err)
	}
	// An empty root with the files the fixture promises.
	entries, _ := os.ReadDir(ln.root)
	for _, e := range entries {
		if e.Name() == "xdg" { // Neovim's own state (the LSP log) lives here
			continue
		}
		os.RemoveAll(filepath.Join(ln.root, e.Name()))
	}
	return ln
}

// sharedEditorModel is the host model of the usability fixture attached to the
// shared Neovim: the same steps as enableNeovim, on a connection the test does
// not own (Close ends the host's request queue only).
func sharedEditorModel(t *testing.T, ln *sharedNeovim, m *Model) {
	t.Helper()
	p := newNeovimEditor(ln.root)
	p.client = sharedClient{newNvimClient(ln.n)}
	ln.cur.Store(p)
	t.Cleanup(func() {
		m.CloseNeovimEditor()
		ln.cur.Store(nil)
		if t.Failed() {
			sharedNeovims.Lock()
			if sharedNeovims.byFormatter[ln.formatter] == ln {
				delete(sharedNeovims.byFormatter, ln.formatter)
			}
			sharedNeovims.Unlock()
			ln.stop()
		}
	})
	if err := ln.n.ExecLua("local channel,composer=...;vim.g.veloql_channel=channel;_G.veloql_composer_enabled=composer", nil, ln.n.ChannelID(), m.composerEnabled); err != nil {
		t.Fatal(err)
	}
	ln.n.DetachUI()
	if err := ln.n.AttachUI(40, 12, map[string]interface{}{"rgb": true, "ext_linegrid": true, "ext_multigrid": true}); err != nil {
		t.Fatal(err)
	}
	if err := m.attachEditor(p); err != nil {
		t.Fatal(err)
	}
}

// underlyingClient is the host's Neovim client whether the test owns the process
// or shares it.
func underlyingClient(c editor) nvimClient {
	switch c := c.(type) {
	case nvimClient:
		return c
	case sharedClient:
		return c.nvimClient
	case *releaseRaceClient:
		return c.nvimClient
	}
	panic("the test needs the Neovim client")
}
