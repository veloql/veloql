# Neovim editors

Neovim is VeloQL's editor engine. Query, Variables, Headers and read-only JSON/HTTP
responses share one controlled process with separate native windows and buffers.
VeloQL renders its external grids through Charm Ultraviolet and Lip Gloss; it
never loads your personal Neovim configuration or a plugin manager.

From the repository root:

```sh
make setup-editor
make run
```

`make build` produces `bin/veloql`. Startup uses the saved workspace beside
the session file and starts Query blank.

Release builds (`make release`, into `dist/`) embed a trimmed Neovim v0.12.6
for their OS and architecture and unpack it once into the user cache
(`veloql/nvim-<hash>`), so a release binary needs no setup; `veloql -licenses`
prints Neovim's license notices. `make check-release` runs this machine's
release binary alone in an empty directory with an empty HOME and sends a
request. For development, the setup script installs Neovim under
`.cache/neovim`; curl and tar are required. `VELOQL_NVIM` selects another
executable (a development override, also over an embedded Neovim) and
`VELOQL_EDITOR_RUNTIME` locates the setup directory elsewhere. Formatting and the GraphQL language service are built
in (`internal/gql`), so nothing else is installed. The language
service enhances the editor but does not block basic editing.

F4 focuses Query; clicking focuses any editor. F6 returns to request controls,
where Tab/Shift+Tab and Enter reach pane controls and Send. Ctrl+J or F5 sends the
request (Ctrl+Enter also works where the terminal reports it); clicking Send is the basic-terminal alternative. Ctrl+Q exits VeloQL.
Neovim's quit, suspend and managed-window closing commands are guarded because
VeloQL owns the editor process and pane layout.

F7 toggles the global Vim preference. Desktop mode uses Neovim's shipped
`mswin.vim` mappings for selection and familiar clipboard/undo shortcuts.
Vim mode retains native modes, motions and operators. Both modes share schema
completion, diagnostics, snippets and formatting. F2 opens documentation, F3
shows diagnostics, and Ctrl+Space (Ctrl+E in desktop mode) requests suggestions. Long lines do not
wrap: horizontal wheel input or keyboard navigation reveals offscreen text.

Documents autosave without changing incomplete syntax. Blur formatting runs in
the host (`internal/gql`): it keeps every comment, string and number as written
and leaves text that does not parse unchanged. Composer-generated queries
format before publication in the same update.
Each tab retains its query, variables, headers, responses, cursor, viewport and
undo history. Closing a tab retains its files. Session metadata preserves pane
geometry, request settings, workspace order and editing mode. Schema refresh
uses the live endpoint and Headers document and updates editor assistance.

Automated tests and PTY audits cover input, rendering and persistence. They do
not establish physical macOS Terminal rendering or trackpad behavior.
