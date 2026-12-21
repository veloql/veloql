# Repository guidance

- Try to use the Charm ecosystem as much as possible. Prefer its existing components and APIs for terminal UI, styling, input, and animation before adding custom implementations or other dependencies.
- VeloQL should be simple enough to run in the most fundamental terminals, including the default macOS Terminal app. Core navigation and scrolling must work with basic keyboard and standard mouse input; richer hover, cursor, and rendering features must be optional enhancements, never prerequisites.

## Product spec

Read [docs/spec.md](docs/spec.md) before changing input, scrolling, layout, colors, or dialogs. It records the accepted behavior; [docs/decisions.md](docs/decisions.md) says why, and [docs/architecture.md](docs/architecture.md) how the code is arranged.

Treat the accepted decisions in the spec as the starting point, not as suggestions to re-experiment with. Read its **Borders and collapsed rails** section before touching dividers or collapsed panes. New user instructions supersede earlier preferences; update the document in the same change so future agents see the final decision, not an intermediate experiment. Scoped instructions in `internal/tui/AGENTS.md` repeat this required entry point for agents working directly in the UI package.

- Keep scrolling immediate and deterministic: one wheel event moves one tab index; workspace scrolling moves one row. Do not reintroduce animation, inertia, timers, velocity, or gesture accumulation without a new user request.
- Route tab scrolling over the entire container, including gaps and padding. Wheel input must preserve selection and keyboard focus. Clicking pane padding must change focus without selecting a different item.
- Start with basic mouse reporting and retain keyboard navigation. Hover and cursor shape support are optional; absent capability replies must never block core behavior. Use Bubble Tea/Ultraviolet's input normalization instead of writing another terminal event decoder.
- Terminal layout uses cells, not pixels. Individual font sizes and half-cell positioning are unavailable in the baseline terminals. Use display width rather than byte or rune counts, regular initials, and practical layout changes instead of font or Unicode glyph substitutions.
- Paint every visible background cell explicitly, including padding, column gaps, clipped content, and borders. ANSI resets and unstyled component padding can otherwise expose the terminal's default background. Assert actual rendered cell colors when fixing such bugs; text-only snapshots cannot detect them.
- Preserve active workspace/tab highlights, divider colors, and selection when opening dialogs. Do not strip ANSI styling from the underlying frame to dim it.
- Keep changes within the requested visual scope. Do not change the palette, tab size, collapsed width, or other accepted proportions incidentally while fixing a border or alignment problem.
- Distinguish content columns, shared divider cells, and outer spacing. Center against visible stroke edges as well as cell coordinates. Do not add outer borders to solve centering, reuse a full-cell junction on the wrong side of a pane, or change collapsed label case/weight without a request.
- Verify terminal behavior with many tabs, both SGR and X10 input, both wheel directions, immediate reversals, burst input, gaps, padding, and no capability replies. A PTY test is not a physical macOS Terminal/trackpad test; report that distinction honestly.
