# Contributing to VeloQL

Thanks for helping. Bug reports, fixes and focused improvements are welcome.
For a large change or a new feature, open an issue first so we can agree on
the behavior before you write the code.

## Reporting a bug

Please include:

- your platform, terminal and multiplexer (for example macOS Terminal, Ghostty,
  tmux), and whether you run a release binary or a source build;
- the keys or clicks that reproduce the problem, starting from a fresh
  `veloql --state /tmp/s.json` session if you can;
- what you expected, and what you saw. A screenshot helps for anything visual.

Report security problems privately, as [SECURITY.md](SECURITY.md) describes.

## Making a change

1. Read [docs/spec.md](docs/spec.md) first. It is the accepted behavior: keys,
   scrolling, layout, colors and dialogs. Treat it as settled; a change to a
   rule needs a discussion first. [docs/decisions.md](docs/decisions.md) says
   why each rule exists, and [docs/architecture.md](docs/architecture.md) says
   where the code lives.
2. Run `make setup-editor` once. It downloads the pinned Neovim the tests use
   into `.cache/`.
3. Make the change, with a test that fails without it. UI tests assert rendered
   cells (characters, colors, attributes), not just text.
4. When the change alters a rule, update `docs/spec.md` in the same commit and
   add a line to `docs/decisions.md` saying why.
5. Run the gates:

   ```sh
   make check        # fast tests and go vet; run this often
   make integration  # tests that need a real Neovim
   make e2e          # user journeys through the real program
   make race         # fast tests under the race detector
   ```

   CI runs all four on Linux and `make check` on macOS.
6. Keep the change focused. Don't change the palette, proportions or other
   accepted visuals as a side effect of a fix.

Terminal behavior must keep working in basic terminals, including the default
macOS Terminal: keyboard and plain mouse input first, with hover, pointer
shapes and other extras optional. A PTY test is not a physical terminal test;
when a change depends on how a real terminal behaves, say which terminal you
tried.

`AGENTS.md` holds the same rules in a form coding agents read.

## Dependencies and licenses

VeloQL prefers the Charm ecosystem (Bubble Tea, Bubbles, Lip Gloss,
Ultraviolet) to new dependencies; propose any other dependency in an issue.
When a dependency changes, run `make notices` and commit the updated
`THIRD_PARTY_NOTICES`. `make check` fails until you do.

By contributing, you agree that your contribution is licensed under the
[Apache License, Version 2.0](LICENSE), the project's license (section 5).
