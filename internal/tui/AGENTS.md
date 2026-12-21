# Terminal UI changes

Before changing this package's layout, styles, input, scrolling, or dialogs, read [the product spec](../../docs/spec.md). For dividers or collapsed sections, also read its **Borders and collapsed rails** section. These are accepted product decisions from actual user feedback, not an invitation to repeat rejected experiments.

Preserve the final requested proportions, label case and weight, and border placement. Keep rendering and mouse targets consistent. Use rendered Ultraviolet cells to check backgrounds, attributes, and glyph placement; text snapshots alone miss these regressions. Record new accepted rules in the spec, and the decision with its reason in [decisions.md](../../docs/decisions.md), in the same change.

Follow the root [AGENTS.md](../../AGENTS.md) for Charm usage and baseline-terminal compatibility. Automated PTY and cell tests do not establish physical macOS Terminal appearance.
