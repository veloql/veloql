# VeloQL patches

This is the unmodified source of Charm Ultraviolet
`v0.0.0-20261008173134-6b8d4baf91b4`, except for three changes in
`terminal_reader.go` and one in `terminal_screen.go`. Its original MIT license
is retained.

- Hold incomplete X10 mouse packets across input reads. A 700-wheel burst
  splits a packet at the 4096-byte read boundary; upstream reports its CSI M
  header separately and turns its remaining binary coordinates into keyboard
  events. All event decoding and normalization still uses Charm's decoder.
- Start the escape timeout after dispatching the events already read.
  Application backpressure must not expire an incomplete packet whose next
  bytes are already waiting in the input channel.
- `TerminalScreen.Flush` flushes the renderer after moving the cursor.
  `MoveTo` writes into the renderer's own buffer, which only the next
  `Render` handed on, so each frame's cursor position reached the terminal
  one frame late (after a resume, the editor's cursor stayed at the end of
  the repainted text). Bubble Tea's renderer drives `TerminalRenderer`
  directly and never used this path; VeloQL's `terminalScreen` does since
  Phase 3. `TestTerminalScreenFlushWritesTheCursorMove` covers it.
- A read of exactly one ESC is the Esc key at once, and ESC before a byte
  that cannot open a sequence (anything but `[`, `O`, `P`, `]`, `X`, `^`, `_`,
  `N`) is a whole Alt key. Upstream waited `EscTimeout` (50 ms) for both, so
  Esc and Alt keys arrived 50 ms late on terminals without the Kitty keyboard
  protocol (Terminal.app: 53.8 ms from key to input, now 3.0 ms). An ESC at
  the end of a longer read and ESC before an introducer still wait, so a
  sequence cut across reads decodes whole. `TestALoneEscIsTheEscKeyAtOnce`
  covers it.
- `TerminalReader.ReportBatchEnd` (off by default) sends
  `InputBatchEndEvent` after the events decoded from each read. VeloQL's
  patched Bubble Tea turns it on without a renderer so painting can wait for
  the end of a burst. `terminal_reader_batch_test.go` covers it.

The workspace uses a Go module replacement to make the fix reproducible without
modifying the module cache or maintaining a separate terminal decoder.
`go test ./internal/tui -run TestTerminalLongMouseBurstAcrossReadBoundary`
exercises the actual Charm reader, both protocols, and the 4096-byte boundary.
`python3 scripts/query-editor-audit/host.py --scroll` tests the complete host
with 500-event swipes, reversal and idle stability.

Remove this replacement when a published upstream revision has equivalent
packet-boundary and dispatch-timeout fixes and these regression checks pass.
