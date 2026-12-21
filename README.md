# VeloQL

VeloQL is a GraphQL client for the terminal. You write queries in a real
Neovim editor with built-in GraphQL completion, diagnostics and formatting,
and build them from the schema in a clickable tree. Requests are organized
into workspaces and tabs, and environments fill in endpoints, tokens and
variables. The same workspaces work from a command line built for scripts and
coding agents. See [veloql.github.io](https://veloql.github.io).

- **One binary.** Release builds embed a pinned, trimmed Neovim and need no
  setup. VeloQL never loads your personal Neovim config.
- **Schema-aware editing.** Completion, diagnostics, hover docs and formatting
  come from the endpoint's introspected schema, cached on disk.
- **Composer.** Browse the schema as a tree and tick fields to add or remove
  them from the query. Required arguments become typed variables.
- **Workspaces, tabs and environments.** Each workspace has its own tabs and
  selected environment. `{{token}}` references resolve at send time, and
  values in Variables keep their JSON type.
- **Basic terminals first.** Keyboard and plain mouse input work in the
  default macOS Terminal. Hover, pointer shapes and the rest are optional
  extras.
- **A CLI for scripts and agents.** `veloql send`, `check`, `schema` and more
  run against the same workspaces without opening the UI. An
  [agent skill](skills/veloql/SKILL.md) teaches coding agents to use it.

## Install

```sh
curl -fsSL https://veloql.github.io/install.sh | sh
```

This installs the latest release for macOS or Linux (Intel or ARM) to
`~/.local/bin`, after checking it against the release's checksums. It needs no
`sudo` and nothing else installed: Neovim is built in. To pick a version or a
directory, run `curl -fsSL …/install.sh | VELOQL_VERSION=v0.1.0
VELOQL_INSTALL_DIR=/usr/local/bin sh`.

Or with [Homebrew](https://brew.sh), on macOS or Linux:

```sh
brew install veloql/tap/veloql
```

On macOS both work without notarization, because macOS only quarantines files
downloaded by apps such as browsers, not by `curl` or Homebrew. If you download an archive
from the [releases page](https://github.com/veloql/veloql/releases) in a
browser instead, clear the flag once with `xattr -d com.apple.quarantine
veloql`.

On Linux, the built-in Neovim needs glibc 2.34 or newer (Ubuntu 22.04, Debian
12, RHEL 9 and later). On musl systems such as Alpine, build from source and
set `VELOQL_NVIM` to a Neovim 0.12+ built for them.

To build from source, see [Develop](#develop).

## Quick start

Run `veloql`, then press **F1** and choose **Start**. It walks you through
setting an endpoint, writing a query and sending it.

| To | Press |
| --- | --- |
| Move between panes | **F6** / **Shift+F6**, or a pane's number: 1 Workspaces, 2 Request, 3 Composer, 4 Query, 5 Inputs, 6 Response |
| Edit the URL | **u**, or Down from the tab row |
| Send / cancel | **Ctrl+J** or **F5** / **c** |
| Keys for the focused pane | **?** |
| Command palette | **:** or **Ctrl+K** |
| Task layouts (Compose, Inspect, Explore) | **F1** → Layouts |
| Customize shortcuts | **F9** |
| Quit | **q** or **Ctrl+Q** |

Query, Inputs and the URL take typing as soon as they have focus. Elsewhere,
single letters are commands, and **Ctrl+O** runs one from inside an editor.
Editors start in default mode, with desktop-style keys; **F7** switches every
editor to Vim mode. The footer
always shows the keys for where you are, and each one is clickable. The
[product spec](docs/spec.md) lists every key and rule.

The session is saved to `veloql/session.json` in your user config directory.
Each request's documents autosave beside it. `veloql --state FILE` runs a
separate session.

In macOS Terminal, check **View → Allow Mouse Reporting** so clicks and the
wheel reach VeloQL. The keyboard works either way.

## Environments

All workspaces share one `environments.jsonc` beside the session file. Edit it
with **E**, or from the environment chip beside the URL. Comments and
trailing commas are allowed.

```jsonc
{
  "payments-test": {
    "endpoint": "https://test.example.com/graphql",
    "token": "test-token",
    "limit": 25,
    "filter": { "status": "ACTIVE" },
    "$timeoutSeconds": 60,
  },
}
```

Each workspace selects one environment (**e**), shared by all its tabs. Use
`{{endpoint}}` in the URL, `Bearer {{token}}` in a header, and `"{{limit}}"`
in Variables. A whole-value reference keeps its JSON type (`25`, not `"25"`).
Dot paths such as `{{filter.status}}` reach nested values. Keys starting with
`$` are settings: `$timeoutSeconds` (1–600, default 30) bounds requests and
schema loads. **p** shows the resolved values beside each reference.
Credentials stay in this local file.

## Command line and agents

`veloql COMMAND` runs without the UI. It reads the same workspaces,
environments and schema cache, starts no Neovim, and never changes your
session, so it is safe to use while the UI is open.

```sh
veloql list                                         # workspaces, tabs and environments
veloql show "Shop/Orders"                           # a tab's endpoint, Query, Variables, Headers
veloql schema "Shop/Orders" --type Query            # one type as SDL; omit --type for all
veloql check "Shop/Orders" --query-file q.graphql   # syntax, schema and Variables, without sending
veloql send "Shop/Orders" --variables '{"first": 5}' --json
veloql send --url https://api.example.com/graphql --query '{ __typename }'
veloql fmt query.graphql                            # format; -w writes back
veloql version                                      # the installed version
```

Request flags (`--query`, `--variables`, `-H 'Name: value'`, `--operation`,
`--env`, `--url`, `--method`, `--timeout`) change one run, never the tab.
`--json` prints a single JSON value. Exit codes are 0 for success, 1 when the
request fails (including GraphQL `errors`) or `check` finds problems, and 2 for
usage or input errors. `veloql help COMMAND` lists a command's flags.

The [agent skill](skills/veloql/SKILL.md) follows the
[Agent Skills](https://agentskills.io) format. The standard installer puts it
where each agent looks (Claude Code, Codex, Cursor, Gemini CLI, GitHub Copilot,
OpenCode, Windsurf and others):

```sh
npx skills add veloql/veloql --skill veloql                                 # this project; asks which agents
npx skills add veloql/veloql --skill veloql -g -a claude-code -a codex -y   # every project, no prompts
```

Pin a release (`veloql/veloql@v0.1.0`) to match the skill to your binary.
`veloql skill` prints the copy built into the binary.

## Introspection library

The `github.com/veloql/veloql/schema` package fetches and parses GraphQL
introspection results. It uses only the Go standard library.

```go
model, err := schema.Fetch(ctx, "https://example.com/graphql", &schema.Options{
	Headers: http.Header{"Authorization": {"Bearer " + token}},
})
if err != nil {
	return err
}
for _, field := range model.Type(model.QueryType.Name).Fields {
	fmt.Println(field.Name, field.Type.String()) // e.g. orders [Order!]!
}
```

`schema.Parse` accepts a saved introspection response, an `__schema`
envelope, or a bare schema object. The model keeps descriptions, arguments,
defaults, deprecations, directives, interfaces, unions, specified-by URLs and
`@oneOf`. `Fetch` probes which introspection fields the server supports. It
requests deprecated members too, and follows deeply wrapped types. A fetch
times out after 30 seconds, and responses are capped at 8 MiB.
`Options.Client` accepts any client with a `Do` method. See the
[package docs](https://pkg.go.dev/github.com/veloql/veloql/schema).

## Develop

Building needs the Go version in `go.mod` and, for the UI, Neovim 0.12. Run
`make setup-editor` once to download the pinned Neovim into `.cache/`.

```sh
make setup-editor   # once: the pinned Neovim for development
make run            # build and start the UI
make check          # fast tests (no Neovim) and go vet
make integration    # tests that need a real Neovim, sharded
make e2e            # user journeys through the real program
make race           # fast tests under the race detector
make release        # archives for every platform in dist/
```

[CONTRIBUTING.md](CONTRIBUTING.md) explains how changes are made and tested.
The docs cover the rest:

- [docs/spec.md](docs/spec.md): accepted behavior, every key and rule.
- [docs/decisions.md](docs/decisions.md): why each rule exists.
- [docs/architecture.md](docs/architecture.md): how the code is arranged.

Pushing a version tag (`v0.1.0`) runs the release workflow. It runs the
tests, builds every archive and publishes a GitHub release.

## License

VeloQL is licensed under the [Apache License, Version 2.0](LICENSE). Release
binaries also contain Neovim (Apache-2.0, with parts under the Vim license),
the libraries linked into Neovim (two of them LGPL: unibilium and LibXDiff),
the Go runtime and third-party Go modules. Every license is in
[THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES), and each release publishes the
corresponding source of the embedded Neovim beside its binaries.
