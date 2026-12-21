# Architecture

How VeloQL is put together. Behavior rules are in [spec.md](spec.md); why
things are this way is in [decisions.md](decisions.md).

## Processes

One Go process (`cmd/veloql`) and one embedded Neovim (`nvim --embed`) that it
starts and owns. There is no other process: the GraphQL language service,
formatter and introspection are Go. Release builds carry Neovim inside the
binary and unpack it once into the user cache.
`veloql COMMAND` (`internal/cli`) is the same binary without the TUI: one
process, no Neovim, exiting when the command is done.

## Packages

| Package | Role |
| --- | --- |
| `cmd/veloql` | Flags, session path, starting the program, `Model.Shutdown`; a command name as the first argument runs `internal/cli` instead |
| `internal/cli` | The command line (`veloql list`, `send`, `schema`, `check`, ...): reads the session, documents, environments and schema cache; no terminal, no Neovim |
| `internal/environment` | Parses `environments.jsonc` and resolves `{{name}}` in endpoint, Variables and Headers, for the TUI and the CLI |
| `skills` | Agent skills in the Agent Skills layout (`skills/<name>/SKILL.md`, which `npx skills add` discovers), embedded for `veloql skill` |
| `internal/core` | Domain state and reducers: workspaces, tabs, actions. No terminal, Neovim or disk |
| `internal/store` | The session file: read, atomic write |
| `internal/client` | HTTP execution of GraphQL requests; variable and header validation |
| `internal/editor` | The Neovim side: msgpack-RPC client with its FIFO writer, named editor functions (`editor.Fn`), the profile (`neovim/`), the trimmed runtime and the release bundle |
| `internal/tui` | The Bubble Tea model: layout, painting, input routing, panes, dialogs, Composer, request execution, persistence of documents and metadata |
| `internal/composer` | Introspection metadata to source-preserving GraphQL edits; schema loading and cache |
| `internal/gql` | Language service (completion, diagnostics, hover) and formatting for GraphQL, JSON and JSONC |
| `internal/viewer` | Scans and pretty-prints a response body once for the Response buffer |
| `schema` | Introspection JSON and HTTP endpoints to a schema model |
| `internal/ptytest` | Pseudo-terminal harness and screen model for tests |
| `cmd/veloql-perf`, `scripts/` | The performance driver (`make perf`), the Neovim bundle builder, the license notices and Neovim source archive (`scripts/legal`), editor setup and the release check |
| `site/`, `install.sh` | The website (veloql.github.io, copied there by the Site workflow) and the installer it serves |
| `third_party/bubbletea`, `third_party/ultraviolet` | Patched copies (`replace` in `go.mod`); each `VELOQL_PATCH.md` lists the changes |

`internal/tui/boundaries_test.go` enforces the dependency rules: `core` uses no
terminal, Neovim or disk package; `store` no terminal, Neovim or `client`;
`client` no terminal package; `editor` nothing from `tui`, `store` or `client`;
`environment` no terminal, Neovim or disk package; `cli` no terminal or Neovim
package.

## Event loop and painting

1. Ultraviolet reads the terminal and normalizes keys, mouse (SGR and X10) and
   paste. Each read ends with `InputBatchEndMsg`.
2. Bubble Tea runs `Model.Update` for each message, in order, on one goroutine.
   Routing goes overlay → Anywhere keys → a text pane (URL field or Neovim) →
   pane-local keys → global pane keys.
3. After the messages of a read are applied, the model paints once onto its
   retained canvas, and `terminalScreen` hands it to Ultraviolet's
   `TerminalScreen`, which writes only the changed cells. Bubble Tea's own
   renderer is off.

Work that can block runs off the loop and returns a message: HTTP requests
(`requestJob`), formatting, schema loads, Query parsing, session writes (one
ordered writer). Workers get immutable inputs and never touch the live model.

## Neovim

- All writes to Neovim go through one FIFO writer per client: requests, keys,
  mouse input, mode probes. Update enqueues; only callers that need an answer
  wait. A request that Neovim cannot run because the user is mid-command is
  handed back and the host resyncs once everything has run.
- Neovim draws through the external UI protocol with multigrid. Redraw events
  decode into typed structs (`redraw_decode.go`, checked against
  `redrawSchema`), update per-grid cell buffers and are painted into each
  pane's rectangle.
- The profile (`internal/editor/neovim`): `init.lua` wires options and
  autocmds; modules in `lua/veloql/` handle keys, documents, panes, formatting,
  the language-service bridge, highlighting, Composer edits, the request
  lifecycle and the Response viewer. The host calls only `veloql_` functions
  through `call.lua`; Neovim reaches the host only with `rpcnotify`
  (`veloql_lsp`, `veloql_format`, `veloql_capture`, state publications), never
  `rpcrequest`.

## Storage

Beside the session file (default `<user config>/veloql/session.json`):

```
session.json            workspaces, tabs, request metadata, layout, focus
editor-settings.json    vim_mode, mouse, bindings.nonmodal, bindings.vim
environments.jsonc      global environments
schema-cache/           introspection per endpoint and headers (hashed names)
workspaces/<ws>/<tab>/
  query.graphql         the Query document
  variables.json        Variables
  headers.json          Headers
  response.bin          one metadata line, then the formatted body
  history.jsonl         the newest 50 sends: hashes and outcomes
```

Documents are written by Neovim's autosave and checkpoints; the session and
settings are replaced atomically by the host. Close deletes nothing; a clean
quit deletes the directories of items closed in the session once the session
has saved (`deleteClosedFiles`).

## Tests and gates

- Fast tier (`make check`): `go test -short` with a fake editor
  (`fake_editor_test.go`) plus vet.
- `make integration`: tests that need real Neovim state, sharded across
  processes that each share one Neovim (`INTEGRATION_n` in the Makefile).
- `make e2e`: user journeys (`TestJourney*`) on one shared Neovim through the
  real program.
- `make race`, `make perf`; `TestEveryNeovimTestHasAGate` keeps every real-Neovim
  test in a gate.

## Terms

**Workspace**:
A named group of request tabs with its own active tab and selected environment.

**Environment**:
A globally available named set of values that describe a request context, such as a server, credentials, or test inputs. Multiple workspaces can select the same environment.
_Avoid_: Profile, label (when referring to the complete set of values)

**Environment selection**:
A workspace's choice of one environment or None, shared by all its tabs.

**Environment reference**:
A placeholder for a named value from the workspace's selected environment.

**GraphQL variables**:
The input values supplied to a GraphQL operation, distinct from the environment values that may populate them.
_Avoid_: Environment variables (when referring to GraphQL operation inputs)
