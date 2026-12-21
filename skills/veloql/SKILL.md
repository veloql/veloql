---
name: veloql
description: Explore and call GraphQL APIs through the user's VeloQL workspaces with the `veloql` CLI — list saved requests, read an endpoint's schema, validate a query, and send it with the user's environments and headers. Use when a task needs to query or inspect a GraphQL API the user has set up in VeloQL, or when they mention VeloQL, a VeloQL workspace or tab, or "my GraphQL client".
---

# VeloQL CLI

VeloQL is a terminal GraphQL client. Its CLI uses the same saved requests,
global environments and schema cache as the TUI, but needs no terminal
and starts no editor. Use the CLI. Never launch bare `veloql`: that opens the
interactive TUI, which an agent cannot drive.

## The loop

1. **Find the target**: `veloql list --json`. Each tab has a `target`
   (`Workspace/Tab`), its `method`, `url` (may contain `{{name}}` references)
   and its workspace's `environment`. `"active": true` marks what the user has
   open.
2. **Read the request**: `veloql show TARGET --json` prints the tab's Query,
   Variables and Headers as saved. Add `--resolved` only when you need the
   values after environment substitution. It prints the real headers sent,
   tokens included, so don't echo it back to the user.
3. **Learn the schema before writing a query**:
   - `veloql schema TARGET --type Query`: the root fields with their arguments
     and descriptions.
   - `veloql schema TARGET --type SomeType`: each type you need to select into.
   - `veloql schema TARGET`: the whole SDL. It can be large, so filter it
     (`| grep -n -i user`) rather than reading all of it.

   The schema is cached per endpoint and headers. Pass `--refresh` after the
   API changes.
4. **Validate**: `veloql check TARGET --query-file q.graphql --variables '{"id": 1}'`.
   This checks syntax, validates against the schema (fields, arguments,
   fragments), checks Variables against the operation's declared variables,
   and checks that environment references resolve. Fix every problem before
   sending.
5. **Send**: `veloql send TARGET [same flags] --json`.

## Commands

| Command | Use |
| --- | --- |
| `veloql list [--json]` | workspaces, tabs, environment names (never values) |
| `veloql show TARGET [--resolved] [--json]` | a tab's request |
| `veloql schema [TARGET] [--type NAME] [--refresh] [--json]` | SDL, or one type; `--json` gives the introspection type |
| `veloql check [TARGET] [request flags] [--offline] [--json]` | validate without sending |
| `veloql send [TARGET] [request flags] [-i] [--json]` | send and print the response |
| `veloql fmt [FILE...] [--lang graphql\|json\|jsonc] [-w]` | format; reads stdin without FILE |
| `veloql help [COMMAND]` | flags of a command |
| `veloql version` | the installed version, for bug reports |

**TARGET** is `Workspace/Tab`, by the names or the ids that `list --json`
prints. A tab name that only one workspace has also works. Quote it when it
contains spaces: `veloql send "Shop API/List orders"`. If a target is
ambiguous, the error lists the ids to use instead.

**Request flags** apply on top of the tab for this one run. They never change
what the tab saved:

- `--query TEXT` or `--query-file PATH|-`: replaces Query.
- `--variables JSON` or `--variables-file PATH|-`: replaces Variables, which
  must be a JSON object.
- `-H 'Name: value'`: adds or replaces one header. Repeat it for more.
- `--operation NAME`: picks one operation when the document has several. The
  default is the tab's operation, or the first one.
- `--env NAME` or `--no-env`: the environment for `{{name}}`. The default is
  the workspace's.
- `--method POST|GET`, `--url URL`, `--timeout SECONDS`.

**Ad hoc requests** need no tab: `veloql send --url https://api.example.com/graphql --query '{ __typename }'`.
`--env NAME` still applies, so `--url '{{endpoint}}'` works.

Environment values may use `{{name}}` in the URL, Variables and Headers. A
whole-string `"{{limit}}"` in Variables keeps the value's JSON type. Prefer
referencing secrets this way over pasting them into commands.

## Output and exit codes

- **Exit codes:** `0` means OK. `1` means the request failed (transport error,
  non-2xx status, or a response with GraphQL `errors`) or `check` found
  problems. `2` means a usage or input problem: a bad flag, an unknown target
  or environment, invalid JSON, or an unresolved `{{name}}`. The message for a
  `2` says what to fix.
- **`send`** prints the response body to stdout as received, and a one-line
  summary (`200 OK in 84 ms`, plus any GraphQL error count) to stderr. `-i`
  also prints the status line and headers.
- **`send --json`** prints one object:
  `{ok, status, status_code, duration_ms, headers, graphql_errors, body, request: {method, url, operation, environment, target}}`.
  `body` is the parsed JSON response, or `body_text` when the response isn't
  JSON. On a transport error it has `error` and no `status`.
- **`check`** prints `document:line:column: message`, one per problem.
  `document` is one of `query`, `variables` or `request`. `--json` gives
  `{ok, problems: [...], schema_checked, schema_error?}`. When the schema
  can't be loaded, check still checks syntax and says so. `schema_checked` is
  then `false`, so don't treat a pass as validated.

HTTP 200 with GraphQL `errors` is a failure (exit 1). Read the `errors`
messages: they usually name the bad field or argument.

## Things to know

- **The binary has to be installed.** If `veloql` isn't on PATH, tell the
  user rather than trying to install it. `veloql help` checks that it works.
- **The CLI never edits workspaces.** It reads the documents as the TUI last
  saved them, so edits the user is typing right now may be a moment behind.
  To change a request for a run, use the flags. To keep a change, ask the
  user to make it in VeloQL.
- **Only VeloQL's schema cache is written.** `schema` and `check` store
  introspection results there, exactly as the TUI does. `fmt -w` writes only
  the files you name.
- **The session isn't the default one.** If `list` says there is no session
  yet, the user may keep it elsewhere. Pass `--state PATH/session.json` to
  every command.
- **Don't guess field names.** Run `schema --type` for each type you select
  into, then `check`. It's faster than reading GraphQL errors from the server.
- **Mutations change real data.** Before sending a mutation, confirm with the
  user unless they asked for exactly that.
