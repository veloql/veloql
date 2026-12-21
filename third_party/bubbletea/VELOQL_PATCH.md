# VeloQL patches

This is the unmodified source of Charm Bubble Tea `v2.1.0`, except for the
changes below. Its original MIT license is retained. `go.mod` here also
points Ultraviolet at `../ultraviolet` so this package's own tests use the
patched reader; the workspace's replace does the same for VeloQL.

VeloQL runs Bubble Tea `WithoutRenderer` and writes the terminal itself with
Ultraviolet's `TerminalScreen` (Phase 3, P2). Bubble Tea still owns the event
loop, input decoding, signals, suspend and resume. These changes make that
mode suit a program that paints itself:

- No frame ticker without a renderer (`startRenderer`, `stopRenderer`).
  Upstream still ticks at least once a second (`WithFPS` clamps to 1) only to
  flush its own output buffer, so an idle program never reaches zero wakeups.
  `render` now flushes that buffer after each message instead.
- `InputBatchEndMsg` follows the input decoded from each terminal read
  (`tty.go` sets `ReportBatchEnd` on Ultraviolet's reader; `input.go`
  translates the event). A program can apply every event of a burst exactly
  once and paint once after the batch, instead of after every event. The
  read loop also sends one when it starts, before any input: the program
  knows from the first event that batch ends will come, and a reader
  restarted after a resume ends any batch the previous one left open.

`without_renderer_test.go` covers all three behaviours; each failed before
its change. Remove this replacement when upstream offers a tickerless
no-renderer mode and an end-of-input signal.
