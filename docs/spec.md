# VeloQL product spec

This is the accepted behavior of VeloQL and the rules for changing it. Why a
rule exists, and when it was decided, is in [decisions.md](decisions.md); how
the code is arranged is in [architecture.md](architecture.md). A change that
alters a rule here updates this file in the same commit, so it always states
the final decision rather than an intermediate experiment.

## 1. Principles

- VeloQL runs in the most basic terminals, including the default macOS Terminal.
  Core navigation and scrolling work with basic keyboard and standard mouse
  input. Hover, cursor shape, focus reports and other enhancements are optional
  and never prerequisites; an absent capability reply never blocks anything.
- Use the Charm ecosystem (Bubble Tea, Bubbles, Lip Gloss, Ultraviolet) before
  custom code or other dependencies. A new dependency needs a maintainer's
  agreement.
- Layout uses whole terminal cells. There is no pixel padding, local font size
  or half-cell placement. Measure display width, never bytes or runes.
- Keep changes inside the requested visual scope. Do not change the palette, tab
  size, collapsed widths or other proportions while fixing something else.
- Input is applied immediately and deterministically. No animation, inertia,
  timers, velocity or gesture accumulation, and no dropped or reordered events.

## 2. Layout

### Sidebar, tabs and status

- The tab bar is one row at the very top, with no blank row above and no bottom
  divider. The request toolbar starts on the next row.
- The sidebar divider is draggable. The default width is 24 columns; resizing to
  10 or fewer snaps to an 8-column collapsed rail. Below 100 columns the
  sidebar starts collapsed without changing its saved width, and widening the
  window brings it back; `b`, `»` or a drag expands it for the session, and
  collapsing it is the saved choice at any width. The header has `«`/`»`, and
  `b` outside a text pane toggles it. Expanding restores the width it had before it
  collapsed, by its control, `b` or a drag (the default when it started
  collapsed).
- Collapsed workspaces show a regular uppercase initial in a box, centered in
  the interior width; never full-width Latin substitutes. The initial is the
  name's first letter, so `01 Playground` shows `P`; a name with no letter
  shows its first character. Active boxes have
  their background across the whole box, border cells included. Collapsed boxes
  have no menu dots and no hover replacement; left-click selects and right-click
  opens the item menu.
- The collapsed footer stacks `vel` over `oql`; expanded shows `veloql` on one
  line. Status text is centered in the usable width, excluding the divider.
- The sidebar's title is `1 Workspaces`, capitalized like every other pane
  title.
- Expanded workspace entries are one row: name and menu. The environment is
  chosen in the request bar, not the sidebar, and a click anywhere on an entry
  activates the workspace. Collapsed boxes keep their three-row height.
  Clipping, scroll limits, reveal, drag bounds and hit targets use the row
  height of the mode. Dragging over a one-row entry drops into its place (after
  it moving down, before it moving up); collapsed boxes use their halves.
- Menu dots on tabs and expanded workspaces appear only on hover, in reserved
  space, so labels never move. Scrolling hides hover decorations until the
  pointer moves. There is no sidebar actions menu and no active-workspace dot.
- The focused pane, any of 1–6, has a faint tint (`focusedRegionBackground`)
  over its whole surface, gaps, unused space and editor text included; only
  that pane has it. Fields, buttons and selection keep their own colors, so
  the request bar's tint shows in its gaps. Selection is a separate highlight.
- The item menu shows each row's effective key, right-aligned one cell inside
  the border (Rename F2, Move `{`/`}`, Close Ctrl+W, or `x` where Ctrl+W is
  Vim's); a disabled row dims its key too.
- Menus say **Close**. Closing an inactive item keeps the active one; closing
  the active one selects a neighbor; closing the last leaves a valid shell.
- The status bar is one row under a top divider: the response header (or
  "Not sent") on the left, help and status on the right; the response status
  appears only on the left. The sidebar footer keeps
  its wordmark, and the sidebar divider runs through the footer to the last row.

### Request area

- No outer padding. A POST/GET dropdown precedes the URL input (placeholder
  `https://api.example.com/graphql`, no label). Method, URL, environment chip
  and Send fill three rows straight after the tab bar, text on the middle row;
  the body starts on the next row. URL text has one cell of left padding inside
  its box, and the whole box is clickable.
- The environment chip sits just before Send, one cell apart: `env`, the active
  workspace's environment (or `No environment`) and `▾`, as wide as its name
  within 14 to 32 cells and a quarter of the bar, truncated with `…`. The `env`
  prefix tells it from the Operation selector. It is a request-bar stop after
  the URL; a click or Enter opens the environment picker under it,
  right-aligned with it.
- The Operation selector belongs to the query document, so it sits in Query's
  heading after the title (`5 Query   Character ▾`), up to 20 cells, only
  while the document has two or more operations and Query is wide enough. It
  is a button in pane 4, not a request-bar stop: a click, `o` (a pane key, so
  Ctrl+O `o` from an editor) or Enter on it opens its list under it; `i` goes
  back to the editor.
- Dropdowns and their options share one style: blue text for focus, blue on the
  selection background for the active option, no underlines. Focused toolbar
  buttons match.
- Composer, Query and Response keep pane-local bold headings at the left of
  their content and their own controls: `«` at the right of Composer and Query,
  `»` at the right of Response, Composer's refresh beside its collapse control.
  JSON/HTTP stays inside Response, on a second row when narrow.
- Drag the Query/Response divider or the Variables header to resize at once.
  Each pane's header control collapses and restores it; restoring Query or
  Response returns the split it had before the collapse, including one
  collapsed by dragging the divider to an edge. One main section collapses at a
  time. Clamp the Query/Variables split so both editors keep a text row plus
  command padding; dragging to an edge never removes a pane.
- Variables and Headers share one lower pane. Their tabs match the JSON/HTTP
  tabs (one-cell inner padding, one-cell gap, same colors, bold labels), plain
  **Headers** with no badge, `Vars` when narrow. Selecting a tab opens the pane
  on that document; the right chevron (`︾`/`︽`) and the unused header padding
  toggle it; dragging that padding or the divider resizes. While open, the
  divider uses `▁` in the row above with a `🭼` sidebar junction, the tabs sit
  just below it and a blank row precedes the editor. Collapsed is one header row
  with no rule. Do not underline these tabs.
- Before a response exists, the Response body shows **No response yet** and
  **Send a request to see the response.**, painted over the whole body so native
  line numbers and tildes never show.

### Terminal constraints

- Centering needs display width and parity: six cells cannot center in seven.
  Prefer changing the content's layout (the stacked wordmark) over widening a
  rail or using special-width glyphs.
- Border glyphs fill whole cells however thin their strokes. Edge-aligned
  strokes are the accepted compromise; do not cycle border styles or promise
  pixel-perfect joins across fonts.
- VeloQL paints every row and column the terminal reports. Window gutters,
  rounded corners and fractional space outside that grid belong to the terminal.

## 3. Borders and collapsed rails

Read this section before touching dividers or collapsed panes.

- **Pane identity stays local.** No shared fixed headings or tabs; panes keep
  their own headings, icons and interactions.
- **Rail proportions and icons stay.** A collapsed rail has three interior
  columns (blank, label, blank) plus its shared divider and a whole-rail click
  target. Composer and Query collapse with `«` in their expanded headers and
  restore with `»` at the top of the rail; Response uses the opposite
  directions. The label is one regular uppercase **C**, **Q** or **R** centered
  in the body below the chevron. Pane numbers restore a collapsed pane.
  Documents, selection and the widths to restore are preserved.
- **Visible strokes and outer spacing.** Collapsed Composer and Query use `▕` at
  their right edge; expanded boundaries use `▏`. Response keeps its blank
  outer-edge cell and no right outer border.
- **Dividers.** Vertical dividers are `▏`, their unused background matching the
  pane to the right; horizontal rules are `▔` (and `▁` above the raised lower
  tabs). Dividers run through pane headings and bodies; horizontal dividers use
  the former bottom-padding row.
- **Junctions depend on the side joined.** At the sidebar the rule starts in the
  next cell and `🭽` fills the sidebar divider cell. At Query's right edge the
  rule ends at the `▏` stroke: keep `▏` there, the horizontal stroke in the cell
  before and blank Response content after. Reusing `🭽` there spills into
  Response. Test both a missing join and a spill.
- **Match backgrounds, do not invent dividers.** A divider's unused cell takes
  the adjacent pane's background, toolbar and tab rows included, except that
  the lower Variables/Headers tabs keep their left divider cell on the ordinary
  pane background. Apply this after divider composition, in fresh and resized
  frames, and only on the rows the divider spans (the sidebar spans the
  terminal, Composer the request body). The compact underline style was
  rejected; do not reintroduce it.
- **Typography.** Expanded headings bold; collapsed initials regular uppercase.
  No stacked words, lowercase initials or incidental palette changes.
- **Vertical alignment comes from layout.** A two-row field cannot center one-row
  text; use the one-row tab strip and three-row toolbar instead of font tricks.
- **Check the complaint itself.** Assert rendered glyphs, bold, backgrounds,
  heading and icon positions, centered initials, rail padding, clipping and rule
  endpoints, on both collapsed sides, expanded, Variables collapsed, and small
  and large sizes. Emitted-cell tests do not prove physical font rendering.
- Before finishing a border change, compare the diff with this section, remove
  rejected preview code, fix outdated comments and report what was verified.

## 4. Rendering

- Paint every visible cell explicitly: padding, gaps, clipped content, borders,
  dialog borders and component padding after ANSI resets. Fill missing colors in
  component output by display-cell width; writing a wide glyph's continuation
  cell erases it.
- A frame is cells. Assert rendered cell colors and attributes; text snapshots
  cannot see a background defect. Remove an inherited `NO_COLOR` from PTY tests.
- Rendering agrees with hit testing and display width, clipped Unicode included.
  Virtualized views are compared with a fully composed reference.
- Dialogs paint over the styled scene they open on and never strip its styling;
  active highlights and divider colors stay. A dialog that keeps its backdrop
  holds it as cells and keeps processing editor redraws and resizes.
- The palette is fixed. Every color goes through `paletteColor` or `surface`. On
  256-color terminals each palette color comes from the explicit ramp in
  `palette.go`, which keeps the luminance order; a new color needs a ramp entry.
  Monochrome uses reverse video for focus; 16 colors is untouched. Terminal.app
  (`TERM_PROGRAM=Apple_Terminal`) gets at most the 256-color ramp, even when an
  inherited `COLORTERM=truecolor` claims more.
- Input decoding does not wait for more bytes after a key press that is
  complete: a read of one ESC is Esc, and ESC before a byte that cannot open a
  sequence is an Alt key. Only a sequence that may be cut across reads waits
  for the escape timeout (patched Ultraviolet, its `VELOQL_PATCH.md`).
- Render pipeline: Bubble Tea runs the loop and input decoding with its renderer
  off; `terminalScreen` writes through Ultraviolet's `TerminalScreen`, which
  writes only changed cells. There is one painter, on the event loop, onto one
  retained canvas. Every message is applied once, in order; painting happens
  after the input already read and the messages already waiting are applied,
  so a burst paints once per read and a key's follow-up messages paint once.
  Input held back while a request's documents install is applied, in order,
  in the update that ends the installation, and paints with it.
  Two exceptions write ahead of the frame: the typing echo's row patch below,
  and the tab strip's patch: a key or click that changes the tab strip and
  not the sidebar, with no dialog, drop-down or drag open, writes the strip
  at once and the full frame follows (`regionPatches`). Test binaries fail
  when the finished frame differs from the patch there.
  On a terminal that reports synchronized output, a switch to another request
  holds the screen (`switchHold`): no frame is presented until Neovim's first
  redraw after the installation (by its redraw count, so an earlier redraw
  delivered late does not count), the installation fails or is handed back,
  or 150 ms after the first switch of a run. The tab strip's patch still
  shows the selection at once. That cap is the one timer in the pipeline.
  Never drop, merge or reorder input to save paints, add any other timer, a
  compositor or a frame string. A region of the frame (the sidebar, the tab strip) may
  keep its last cells and targets under a key of everything it paints from,
  and copy them back while the key is equal (`region_cache.go`); every test
  binary repaints each reused region and fails on any difference. A program fed only through `Send` paints after
  each message, so burst tests go through an input reader.
- No input handler may depend on a paint having run since the previous event of
  the same read. `View` still clamps the operation selection and sizes
  Composer's viewports.
- `paint` writes text-only styles cell by cell; underline, strikethrough,
  padding, borders and other transforms go through `paintRendered`.
- Editor grids: `grid_resize` keeps overlapping cells and is not a clear; keep
  the last complete grid visible, clipped, while a resize redraw is pending.
  `win_hide` keeps a grid for a later show; only `grid_destroy` and `win_close`
  delete it. A redraw split across messages never shows half-applied cells.
  Snapshots share unchanged rows; assign the host frame only through
  `takeFrame`.
- Highlight attributes map to the terminal: undercurl and the other underline
  styles keep their style, strikethrough stays, `special` is the underline
  color. A highlight with only a foreground is rebuilt when default colors
  change.
- The editor cursor follows Neovim's mode: a bar in Insert and on the command
  line, an underline in Replace, a block otherwise. It is steady; blinking is
  the terminal's setting, never forced.
- Typing echo. A terminal shows the reply to a key quickly only when it comes
  within about 1 ms of the key; Neovim's frame for a typed character takes 2 to
  3 ms. So a plain character (letters, digits, space and `_.,-=$@!:&|`) typed
  in Insert mode (`i`, `ic`) in an editable pane is drawn at once where Neovim
  will put it: the rest of the row moves right and the cursor follows, written
  as one row patch (`terminalScreen.patch`) only over the cells the screen is
  expected to show, and painted frames keep it until Neovim's frame shows it.
  A frame showing the echoed characters in place confirms them; any other frame
  ends the echo, and after any other key, a click, a paste or a resize nothing
  is echoed until Neovim's next state. Rows with wide characters and the last
  columns before sideways scrolling are not echoed. The echo takes the style of
  the cell before it, a blank included (inside a comment or a string Neovim
  colors blanks too), and plain text right after the number gutter; Neovim's
  frame sets the final color. The key goes to
  Neovim unchanged.
- Each editor footer is one bounded row with explicitly colored padding. Long
  prompts scroll inside it; the native ruler is re-anchored to the pane's right
  edge. Floats compose inside the text viewport only.
- Pointer motion without a capture allocates nothing (`alloc_budget_test.go`).
  Tab geometry is cached and validated against live names, widths and workspace
  on every use.

## 5. Input

### Text panes

Query, Inputs and the URL are **text panes**: they take typing as soon as they
have focus, however focus arrives (a number key, F6, Tab, a click or the
palette), with the cursor where it was. There is no separate step to start
typing and no level to leave: as in a desktop editor, keys in a text pane are
text, and moving on is F6, Shift+F6, Ctrl+PgUp/PgDn, a click or another
Anywhere key. Single-letter commands work only in the other panes (Workspaces,
the Request pane's tab row and bar buttons, Composer and default-mode
Response), or after
the leader: Ctrl+O (`pane_key`, default mode) runs the next key once as a pane
key from any pane, a text pane included, as Vim Normal Space does. While it
waits, the footer lists the pane keys and every pane number turns blue; Esc,
another Ctrl+O or an unbound key cancels, and an overlay opening cancels it.

| In | Key | Result |
| --- | --- | --- |
| An editor, default mode | Esc with a popup, float or snippet | Close it and stay |
| An editor, default mode | Esc with a selection | Clear it and stay |
| An editor, default mode | Esc otherwise | Nothing; the editor keeps focus and does not save |
| The environment editor, default mode | Esc otherwise | Close it, as a dialog |
| The URL | Esc | Nothing; the field keeps focus |
| Vim mode, Insert or Visual | Esc | Vim Normal |
| Vim mode, Normal | Esc | Native Vim; never leaves the pane |

### Routing

The first match wins: (1) the open overlay; (2) the key after Ctrl+O, as a
pane key; (3) Anywhere keys: Ctrl+J, Ctrl+K, Ctrl+O (default mode), F1, F5,
F6, Shift+F6, F7, F9 and Ctrl+Enter (a Send alias), handled before
Neovim; (4) in
a text pane, the field or Neovim; (5) keys local to the focused pane; (6) global
pane keys; (7) nothing. The other aliases (Ctrl+Q, Ctrl+W, Ctrl+T, Ctrl+N, F2,
Shift+F10, Ctrl+PgUp, Ctrl+PgDn) are pane keys. In default mode all but F2 also
act in a text pane, ahead of the text, since they mean nothing to the editor
there; F2 stays the editor's and Ctrl+C is copy. In Vim mode they reach Neovim. Ctrl+J and Ctrl+K replace Vim's native meanings and can be reassigned.

### Panes

There are six panes. Request (2) is the tab row and the request bar below it,
one pane: they share one number, one tint and one place in F6's order (merged
2026-12-09; they had no divider between them and read as one block). Every
pane shows its number in its top-left cell: in the titles of 1 and 3–6 and in
the tab strip's first cell (2); the bar has no number of its own. The
focused pane's number is a chip, `onAccent` on blue like the active tab
(reverse in monochrome); the others are muted on their own background. The
focused pane also has the faint tint over its whole surface (Sidebar, tabs
and status); chip and tint are the focus marks every pane shares, the same
way in each, and a dialog keeps them under it (the chip turns muted, as focus
is in the dialog). Dividers are never colored for focus. A divider takes the
background of the pane to its right (beyond the chip, not the chip's), so it
joins a tinted pane; Query and Inputs split at the stroke above Inputs' tabs.
F6 and Shift+F6 follow the order and skip hidden or collapsed panes; so do Tab
and Shift+Tab outside editors (in an editor Tab is text). A
number jumps to its pane and restores it if collapsed. Dividers are not focus
stops and resize only by dragging.

| No. | Pane | Local keys |
| --- | --- | --- |
| 1 | Workspaces | Up/Down or j/k select, Home/End, PgUp/PgDn scroll |
| 2 | Request | Focus rests on the tab row, which is not a text field: Left/Right or h/l select a request, Home/End, PgUp/PgDn scroll; Down, j or Enter go into the bar at the URL, typing (`u` reaches the URL from any pane). In the bar, Left at the URL's start and Right at its end move to the method, environment or Send, and back into the URL; on a button h/l move too and Enter activates; Up (k on a button) goes back to the tab row. In the URL, Tab is the next pane |
| 3 | Composer | Arrows or h/j/k/l browse, Enter or Space toggle, `e` open source, `r` refresh, `i` tree or Info (opening a collapsed Info; its heading turns blue and the footer lists its keys); arrows scroll Info one row |
| 4 | Query | Text pane: the editor keys below. On the Operation selector in its heading: Enter, Space or Down open the list, `i` edits |
| 5 | Inputs | Text pane: the editor keys below; click the Variables or Headers title, or use the palette, to choose the document |
| 6 | Response | Arrows or j/k move, PgUp/PgDn, Home/End, Shift with arrows or Home/End selects, `/` find, `n`/`N` next and previous match, `y` copy, Ctrl+C copy a selection (Quit with none), `t` JSON or HTTP, `d` details; Esc clears search and selection |

Default-mode Response is not a text pane. `3` with Composer unavailable shows a status only.

### Global pane keys

Local keys win (`n` in Response is next match, `r` in Composer is refresh).

| Action | Command ID | Pane key | Alias |
| --- | --- | --- | --- |
| Send | `send` | `s` | Ctrl+J, F5, Ctrl+Enter |
| Cancel | `cancel_request` | `c` | |
| Palette | `palette` | `:` | Ctrl+K |
| Tab switcher | `switcher` | `/` in panes 1–3 | |
| Keys for this pane (Help's Keys page) | `help` | `?` | F1 opens Help on its last page |
| Leader: the next key as a pane key | `pane_key` | | Ctrl+O (Anywhere, default mode) |
| Next, previous pane | `pane_next`, `pane_prev` | Tab, Shift+Tab | F6, Shift+F6 (Anywhere) |
| Jump to pane | `pane_1` … `pane_6` | `1` … `6` | |
| URL | `focus_url` | `u` | |
| New | `new_item` | `n` | Ctrl+T, Ctrl+N (default mode) |
| Close | `close_item` | `x` | Ctrl+W (default mode) |
| Reopen closed | `reopen_item` | `z` | |
| Rename | `rename_item` | `r` | F2 |
| Item menu | `item_menu` | `m` | Shift+F10 |
| Previous, next request | `prev_tab`, `next_tab` | `[`, `]` | Ctrl+PgUp, Ctrl+PgDn |
| Reorder | `move_earlier`, `move_later` | `{`, `}` | |
| Choose operation | `operation` | `o` | |
| Select environment | `environment` | `e` | |
| Edit environments | `environments` | `E` | |
| Resolved values | `request_preview` | `p` | |
| Sidebar | `sidebar` | `b` | |
| Layout | `layout_next`, `layout_prev` | `+`, `_` | |
| Vim mode | `vim` | | F7 |
| Keybindings | `keys` | | F9 |
| Quit | `quit` | `q` | Ctrl+Q; Ctrl+C outside a text pane (cancels a running request first; in Response with a selection it copies) |

Palette-only commands: `focus_variables`, `focus_headers`, `focus_response`,
`request_inspect`, `response_details`, `task_layouts`, `request_history`,
`copy_curl`, `import_curl`, `tour`. Every command has a printable pane key or a palette
entry (`TestInputSpecEveryCommandHasAPrintableOrPalettePath`).

Editor keys are unchanged: Ctrl+S, F, H, G, Z, Y, A, C, X, V and `/` with their
selection and line commands; default-mode hover is F12, `complete_alt` is
Ctrl+E, and Ctrl+C is copy in an editor. Ctrl+K never clears the URL.

### Vim mode

Panes 1–3 behave as above. In Query, Inputs and Response Neovim keeps every key
except the Anywhere keys.

- **Space in Normal mode** shows the pane keys in the footer, runs the next key
  once, and cancels on an unbound key or Esc. No timeout. Vim mode has no
  Ctrl+O leader: Insert Ctrl-O keeps its Vim meaning.
- **Ctrl+W in Normal mode**: `w` next pane, `W` previous, h/j/k/l the nearest
  pane that way by painted rectangle, `q` closes the environment editor; other
  Ctrl+W keys do nothing. In Insert mode both keep their native meaning.
- Space, Ctrl+W and default-mode Esc are profile mappings that
  `rpcnotify('veloql_capture')` and hold keys with `vim.on_key`. Go never
  guesses Neovim's mode. Until the target key is known, terminal keys still go
  to Neovim, which bounces every key back in typed order; the first bounced key
  is the target. After the target, and during a leave hold, terminal keys wait.
  After "end" the host replays bounced keys, then direct ones.

### Overlays, palette and footer

- Hints and close labels put the key first, as the footer does: `F6 Close` on
  native editor dialogs, `Enter create · Esc cancel` in the name dialog,
  `↑/↓ select · Enter run · Esc close` in the palette.
- Esc closes the top overlay; clicking outside closes it where it did before.
  Anywhere keys do nothing under an overlay, except F1 when help is the overlay.
  The environment editor is a text pane in a dialog: Esc follows the Text
  panes table (it closes when there is nothing to dismiss), F6 or Close exits. Read-only previews close on Esc.
- The palette (`:` or Ctrl+K) opens empty, listing commands in table order with
  their keys; typing fuzzy-matches commands and tab names together (Bubbles
  list, sahilm/fuzzy); `/` scopes it to tabs. Enter runs, Esc closes, Up/Down
  move, a click runs, one wheel event moves one row. It filters 2,000 tabs in
  under 5 ms.
- The footer is one line for the focused pane, built from the command table,
  as many items as fit in order. Other panes: pane-local keys, Send, `?` Keys,
  Actions. A text pane: Send, F6 Next pane (Esc Close in the environment
  editor), Ctrl+O Pane keys, Actions. Vim Normal: Send, Space Keys, Actions.
  After Ctrl+O or Normal Space: `1-6` Panes and the pane keys, then Esc
  Cancel. Send shows Ctrl+J; Actions opens the palette. Each item is its own
  click target and presses the key it shows. The status text and separators
  open help. Help names only existing commands.
- A confirmation status (a note, such as "Explore layout · changes
  remembered for this request") gives way to the level's own keys: it is
  shortened with `…`, never below a third of the line. Errors, results and a
  held editor's status (why a tab has not opened yet) keep their room, as
  before, and push keys out instead.
- F1 help has Start (the endpoint → query → send workflow), Keys and Layouts.
  `?` opens it on Keys, which lists, with effective keys, the focused pane's
  keys under `N Name (focused)`, then the keys that work anywhere, then the
  pane keys; the dialog grows to fit and ends with "… F9 lists every key" when
  the terminal is too short. Left/Right switch pages;
  Tab/Shift+Tab and Up/Down move between actions; Enter applies; Esc/F1 close.
  Start ends in `Go to` and two buttons, Endpoint and Query, then `or` and
  **Take the tour**, on the input background, with only the focused one
  highlighted, so they never read as a second row of page tabs; the Layouts
  page tab is the only way to Layouts.

### Tour

- The tour (`tour`, palette **Take the tour**, Help › Start) builds a
  workspace, `VeloQL tour` (numbered when taken), with two requests to the
  public Rick and Morty API (`https://rickandmortyapi.com/graphql`), chosen
  because its schema documents its fields, so Info has text to show:
  **Character** (operations `Character` and `Episodes`) and **Search**. It
  adds the environment `VeloQL tour` (`endpoint`, `characterId`) to
  `environments.jsonc` and selects it, so the URL is `{{endpoint}}` and
  Variables `"{{characterId}}"`. An existing `VeloQL tour` environment is
  reused only when it holds exactly those two values; one an older tour or
  the user changed stays as it is, and the tour adds `VeloQL tour 2` (the
  next free number) instead. A file that does not parse is left alone and
  the requests use literal values.
- It shows one step at a time on a card in the request area's lower right
  corner (lower left on the Response step), above the status bar and under
  every dialog: Welcome, Workspaces, Requests, Endpoint and environment,
  Query, Variables and headers, Send, Response, Composer, Task layouts,
  Command palette, Keys and help, Finish. Each step lists its effective keys
  as rows (the key in a blue column, then what it does), never as prose,
  brings back the tour's workspace and request, and sets its scene once that
  request is installed (focus a pane, send, Explore then Manual layout). A
  step that lists letter keys leaves focus where they act, never in a text
  pane: the request bar step focuses the environment chip, Send focuses
  Response, Task layouts, the palette and Keys rest on Request's tab row.
- The card is not modal. While it has focus (blue border) Tab/Shift+Tab and
  Left/Right move between its buttons (Back, Next, End tour), Enter or Space
  presses one, Esc hands the keys back, and F1 opens help. Any other key
  hands the keys back and goes on to the panes, as does a click outside the
  card; F1 returns to the card. Clicks on the card stay on it. The typing
  echo never writes over the card, and the editor cursor hides under it.
- End tour goes to Finish, which asks whether to **Delete** the workspace
  and the environment or **Keep** them as ordinary items. Delete closes the
  workspace (its files go at the next clean quit) and removes the
  environment's member by structure, with its note, so the user's own text
  stays byte for byte even after the environment editor formatted the file;
  a file the tour created and that holds nothing else is deleted.
- When the session file does not exist yet, the launcher offers the tour on
  the same card: **Start tour** or **Not now**. Nothing records the offer; the
  next start finds the saved session.
- Short terminals drop the card's blank lines, then its hint row, then end
  the text with `…`; from 80×24 every step shows whole.

### Mouse

- Start with basic click, drag and wheel reporting (1002). All-motion hover
  (1003) is an optional upgrade after a positive capability reply. Do not
  require hover, focus reports, OSC cursor support or synchronized-output
  probes. Terminal.app withholds mouse events when **View › Allow Mouse
  Reporting** is off; keyboard navigation remains. Do not infer support from
  `TERM_PROGRAM`.
- Bubble Tea and Ultraviolet normalize SGR and X10; never add another decoder.
  Partial X10 packets wait in the reader across a read boundary (the patched
  copy in `third_party/ultraviolet`).
- Left-click anywhere in a pane, blank space and padding included, focuses it
  without selecting a different item; text panes take typing at once.
  Right-click on a workspace, tab or row opens its `m` menu.
- `"mouse": false` in `editor-settings.json` turns mouse reporting off even when
  the hover probe answered; every key path still works.
- Cursor shape is optional: default, pointer for controls, text for the name
  field, resize for dividers; reset on exit.
- Captured drags (sidebar, request dividers, Composer) apply each motion at once
  without rebuilding the hit map; release saves the final geometry.
- A duplicate `WindowSizeMsg` with unchanged size is not a resize and keeps any
  captured gesture.

### Saved bindings

Saved overrides keep priority over defaults. A preferences file without
`pane_numbers` was saved under seven panes: at load its `pane_3` override
(which went to the URL) becomes `focus_url` and `pane_4`–`pane_7` become
`pane_3`–`pane_6`, so each key keeps its target; saves write `pane_numbers: 6`.
Unknown command IDs (old `nav:*`,
`controls_*`, `focus`) are dropped at load and on the next save. A non-native
default yields to a saved override of the same key. New defaults never steal a
saved key or a native Vim prefix.

## 6. Scrolling

- One tab wheel event moves one tab index; workspace, editor, Composer, Info,
  list and dialog wheels move one row; horizontal editor wheels move one column.
  This is the conventional step, by measurement: terminals already scale a gesture into reports, one per row their
  own scrollback moves (Ghostty: 3 reports and 3 rows a notch; Terminal.app: 1
  and 1; a swipe: as many reports as rows in both). A multiplier would scroll
  farther than the terminal itself, three times as far for Neovim's default.
  Reversals and boundary events apply on the next event, with no boundary debt.
- The whole tab container takes wheel input, gaps and padding included; vertical
  wheels scroll it horizontally. The leftmost visible tab starts whole; only the
  rightmost may be clipped, and the last position shows the final tab whole.
  Manual scrolling never activates a tab, moves focus, changes weight or snaps
  back; explicit selection reveals the selected item.
- Wheel input preserves selection and keyboard focus everywhere, and modal or
  wheel input never changes background focus.
- Editor wheels are synchronous: resolve the pane's window ID and run exactly
  one native scroll (`Ctrl+E`/`Ctrl+Y`, `zh`/`zl`) with `win_execute`, scroll
  autocommands suppressed. Never pass wheels through `nvim_input_mouse`. A wheel
  does not move Composer's selection or publish Query state.
- Editors do not wrap (`wrap` and `smoothscroll` off). Preserve each pane's full
  `winsaveview` across tab switches and collapse.
- Ordering barriers: a deferred native wheel fences actions that can change its
  target, but not sidebar or tab viewport wheels. Layout- or focus-changing input
  is a separate viewport barrier. Clicks, releases, drags, keys and paste keep
  arrival order; a queued size report fences viewport hit geometry, not keyboard
  selection. An edit is in the document when its call returns: a paste over a
  selection completes within the call, so Send or Close right behind it reads
  it. A native wheel while work is pending runs only when the installed
  request is the selected one, activation is complete and no earlier barrier
  exists.
- Dropdown capture precedes every background handler, Composer included; modal
  precedence stays with the dialog.
- Editor text prompts (Find, Replace, Go to line, Rename symbol) are compact
  forms styled like the name dialog: each field on the input background with an
  underline in focus blue while it has focus, Replace's two fields labelled
  directly above, and a key-first hint (`Enter apply · Esc cancel`). In a short
  terminal Replace drops its blank rows and an error takes the hint's row.
- The read-only dialogs (Response details, Resolved request, Request history)
  are sheets: a Neovim document with no line numbers, sign column or ruler, on
  the dialog's panel background, as tall as its text (10 to 32 rows). Find,
  selection and copy work as in any read-only pane; the hint names the Find
  and Copy keys of the current mode, then `Esc close`. The environment editor
  keeps the editor's chrome.
- A sheet's text is built in Go with highlight marks (`veloql_set_sheet`):
  headings bold in the foreground, labels in the secondary color, outcomes in
  the groups the editors already use (`String` for success, `DiagnosticError`
  for failures and 4xx/5xx, `DiagnosticWarn` for GraphQL errors). Embedded
  GraphQL and JSON are colored by the documents' tokenizer. No palette roles.
- **Response details** opens with the outcome as the status bar shows it, with
  the full status (`200 OK · 3 ms · 7.1 kB · No GraphQL errors`), then
  Completed in local time (`Today 14:35:58`), Body (`7,110 bytes, JSON`) and the
  stored response headers, secrets redacted. A failed or cancelled attempt and
  its message come first, above **Last complete response**.
- **Resolved request** (titled with the environment) reads in the request's
  order: method and URL, the effective headers by name, the variables as
  indented JSON, then `Query · Operation` and the query as GraphQL text, both
  colored by the documents' tokenizer. Values are resolved only here; Copy as
  cURL still keeps `{{templates}}`.
- Native editor dialogs (environments, resolved request, details, history) apply
  wheels to their own document at once; wheels outside the dialog stay captured.
  Dialogs edit from 41 columns; the main workspace needs 72.
- Choice lists (Method, Operation, environments, palette) share viewport rules:
  opening or resizing reveals the selection, a wheel moves only the viewport,
  Home/End select the ends, PgUp/PgDn move by the visible capacity, hit indices
  include the offset.
- The keybindings dialog keeps a Charm table inside a separate viewport; one
  wheel event moves one row and keeps selection and input focus. It names keys
  as the palette, help and footer do (`Ctrl+A`); its search still matches the
  raw binding in any case.

## 7. Editor

### Engine and editing modes

- Rows past a document's end are blank in every editor window and dialog,
  not Neovim's `~`.
- One embedded Neovim (the controlled profile in `internal/editor/neovim`) runs
  every document in externally positioned windows: Query, Variables, Headers,
  Response and the environment editor. Never load the user's Neovim config.
- `VELOQL_EDITING=nonmodal` is the default; modal keeps native Normal, Insert,
  Visual, motions, operators and Escape. F7 toggles Vim mode globally, at once,
  for every tab and workspace, and the status says "Vim mode on" or "Vim mode
  off", restoring native mappings without restarting
  Neovim or losing text or undo. `vim_mode` is saved at the top level. Only
  nonmodal mode uses `mswin.vim`, desktop clipboard and selection overrides and
  automatic Insert re-entry. Click and `i` do not force modal users into Insert.
- Nonmodal command keys follow VS Code's terminal conventions (clipboard,
  undo/redo, find/replace/go-to-line, save, comment, line move/copy, F2 rename,
  F3 search, F8 diagnostics). Native Vim defaults stay unless customized.
  Ctrl+_ is normalized to Ctrl+/. Rename without server support says so.
- Brackets `{}`, `[]`, `()` pair in Query and Variables in both modes; typing
  the closing character steps over it; Backspace in an empty pair removes both.
  Strings and comments stay literal (asked of the tokenizer, never `synID`);
  Paste bypasses the mappings.
- Leaving an editor saves its document and never formats it. Only the Format
  command formats (Alt+Shift+F, F10, Ctrl+Shift+I or the palette), whether or
  not the document changed. Incomplete syntax is kept literally; diagnostics
  show while typing.
- The language service and formatter are the host's (`internal/gql`); Neovim's
  `vim.lsp` client talks to it through notifications (`veloql_lsp`), answered
  with `veloql_lsp_reply` through the host's ordered writer. Neovim never
  waits on the host: Neovim needs nested requests answered innermost first,
  and the host answers requests concurrently. No external language
  server, Node fallback or gqlparser `formatter` package. Positions are UTF-16
  and sync is incremental. Formatting keeps every comment and literal spelling,
  returns unparsable text unchanged, and drops a result whose tokens differ.
  Formatting is asynchronous with a 2 s deadline.
- Completion triggers on letters, digits and `_` with Neovim's adaptive
  debounce; no `.` trigger. Completion replaces only the unchanged identifier
  suffix. Stale results (another tab, revision, cursor or generation) are
  rejected. Nonmodal Escape dismisses pending suggestions and cancels their
  requests. `shortmess` includes `c`. Hover is plain text; nothing may need a
  tree-sitter parser.
- A buffer that goes away detaches every language client first. Scheduled
  callbacks must not raise on buffers or windows that may be gone.
- VeloQL owns Neovim's lifetime: quit, suspend, buffer deletion and managed
  window commands (abbreviations, chains, ZZ/ZQ) are guarded and reported in the
  host status, never as a native prompt.

### Keybindings dialog (F9)

- F9 opens it from anywhere; it is also in the palette. Sections App, Panes,
  Nonmodal and Vim are always visible; both modes are editable without
  switching the live mode. Search sits above the tabs, owns focus on open,
  searches all sections and both profiles, and jumps to the match (F5/Shift+F5
  cycle). Enter records a key, `c` a two-key chord, F9 cancels recording,
  Backspace unassigns, `r` resets a command, Ctrl+R the profile, Ctrl+S applies
  and saves both drafts, Escape discards. Duplicate and ambiguous prefixes are
  rejected; native operator prefixes are protected.
- The tester: F3 chooses its context, F4 enters, F9 exits; every other key is
  tested, not run, through the dispatch resolver. It reports native
  pass-through honestly.
- Settings are `editor-settings.json`, replaced atomically:
  `bindings.nonmodal`, `bindings.vim`, `vim_mode`, `mouse`. Invalid or
  conflicting files are rejected at load. A pending chord clears on focus loss,
  mouse or paste input, or a buffer change.

### Talking to Neovim

- Every write goes through one FIFO writer per client, in host order: requests,
  keys, mouse input and mode probes. Update only enqueues keys, mouse input and
  calls it needs no answer from (`Post`); a caller that needs an answer
  (`Call`, a batch) waits. Batches are requests.
- The host never ends, alters or adds to what the user typed. When a request is
  unanswered for 20 ms the writer probes `nvim_get_mode`; if Neovim is blocking
  on a half-typed command, the request is handed back (`errEditorDeferred`) and
  runs after the user's next key. Behind an unanswered request, input goes only
  while Neovim reports blocking, one input at a time. A request unanswered for
  5 s is handed back with `errEditorNotAnswering`.
- A handed-back request may still run. When all have run the client sends
  `editorSettled` and the host resyncs: it adopts Neovim's Vim mode and resends
  geometry, windows, focus and environment context, retries a failed response
  display, rolls back an unknown Composer transaction.
- The profile notifies the host only through `S.notify`, which drops the
  message once the host has closed the channel (quitting). A Lua error raised
  there while Neovim's exit waits for its language clients opens a More
  prompt, and Neovim never exits until the host kills it 10 s later.
- Escape is sent only by `settle` (F7 and quit), bounded by 1 s, and only in
  Normal, operator-pending, Insert Ctrl-O and Visual/Select, never in Insert,
  Replace or Command-line, and never after `r` followed by a literal-next or
  digraph prefix (`literalReplacePending`). Quitting with Insert Ctrl-V, Ctrl-K
  or Ctrl-R pending names the key; a second quit within 3 s quits without the
  final save.
- A tab switch handed back keeps the old document installed and taking keys,
  with a status that names the pending key, until the resync. Host commands
  that edit a document name it; while a document is held they are refused with
  a status (Send too), but keys, mouse input and desktop key commands still
  reach the document shown. A close handed back finishes when the editor
  settles, checkpointing first.
- The host sends no Lua source; every call names a `veloql_` function through
  `neovim/call.lua` (`TestNoLuaSourceInGoFiles`).
- Neovim's redraw decodes straight into typed events against `redrawSchema`;
  a mismatch is reported, never guessed at. Re-record the redraw corpora and
  `redrawSchema` on every Neovim bump.
- Tests read Neovim only through the raw connection from the test goroutine,
  after draining the host writer and while Neovim is between commands.

### Profile and runtime

- `init.lua` stays under 400 lines (`TestProfileInitStaysSmall`); the rest is
  modules in `lua/veloql/` sharing state through `veloql.state`. Rare host
  functions are lazy stubs that call `require(module)[name]`; modules never
  assign `_G`, and code calls host functions through `_G`.
- `vim.loader` caches bytecode; the profile is rewritten only when it changes.
- Neovim runs on a trimmed runtime (`internal/editor/runtime.go`, under 1.5 MB,
  `TestTrimmedRuntimeIsSmall`); a newly needed runtime file goes on the
  allowlist in the same change. `runtimepath` is `$VIMRUNTIME` plus the profile.
- Filetype detection, plugins, indent scripts and regex syntax are off. A
  document's filetype comes from its extension; a `FileType` autocmd sets
  comments, `iskeyword`, `formatoptions` and `veloql_indent`.
- Colors come from `lua/veloql/highlight.lua`, a line tokenizer painted by a
  decoration provider on drawn lines only. Its colors equal the stock syntax
  files' (JSONC without the trailing-comma error);
  `TestEditorTokensMatchStockSyntax` compares every byte.

## 8. Documents and persistence

- Each tab owns `query.graphql`, `variables.json`, `headers.json`,
  `response.bin` and `history.jsonl` under
  `workspaces/<workspace ID>/<tab ID>/` beside the session. IDs are stable;
  only missing files get initial content (`\n`, `{}`, the default headers).
  Rename, reorder, restart and new tabs never overwrite documents.
- Autosave writes on every native text change, immediately and OS-buffered,
  including incomplete text. A document of 256 KiB or more saves after a 300 ms
  typing pause instead; leaving Insert or the buffer, Send, Save, Close,
  eviction and exit save it at once. Autosave never formats or moves the
  cursor.
- Live native Undo/Redo stays; the undo file is written and synchronized only at
  checkpoints: explicit Save, native `:write`, Close, eviction and exit. Never
  toggle `undofile` around writes. A crash can lose recent unsynchronized
  source or reject an older undo file; that trade-off is accepted.
- Session metadata (URL and cursor, method, operation by name, views, pane
  geometry, task layouts, order, selection, sidebar and focus) is an immutable
  revisioned snapshot written in order by one background writer with atomic
  replacement and no timer. Unchanged events do not serialize. Failures stay
  dirty and are retried by Save and shutdown, which drains the final geometry.
- Shutdown has one path, `Model.Shutdown`: join owned work, save once, close
  the editor.
- Close flushes source, undo and views first; a failure keeps the owner. An
  authorized response commit finishes before Close. Close itself deletes no
  files. A clean quit deletes the directories (and undo files) of items closed
  in the session, after the session saved and Neovim closed, unless the item
  was reopened; a failed save or a crash deletes nothing. `z` reopens the last closed tab or workspace where it was, one level,
  this session only, with its IDs and saved request state.
- At most three inactive native requests and 32 MiB of inactive text stay
  loaded; eviction checkpoints first, and a failed release keeps ownership. A
  document unchanged since it was loaded or last checkpointed is already
  checkpointed: nothing is written or synchronized for it. Eviction leaves
  the released request's views in memory for the next save.
- Duplicate inserts the copy after its source with a unique "copy" name and
  fresh IDs, copying metadata, documents and `response.bin`; it never shares
  layouts or paths, and a failure inserts nothing.
- Expensive tab or workspace activation has at most one operation in flight and
  always targets the latest selection; every navigation key is applied to
  selection on the event loop at once. Other actions queue in arrival order for
  the selected document.
- The launcher draws its first frame before Neovim is ready; the editor panes
  say **Starting editor…** and every message waits in order until the start
  finishes. A failed start ends the program with the error.

## 9. Requests and responses

### Sending

- Send reads the live buffers as they are, never waiting for a Format in
  flight, and runs on a worker with immutable inputs. Results belong to their
  tab and generation.
- Variables is a strict JSON object, Headers a strict JSON object of HTTP names
  and string values (case-insensitive duplicates rejected, with line and column
  locations). Both validate before Send even when hidden; invalid input starts
  no request. Default Accept and POST Content-Type apply unless overridden.
  Saved requests get missing default header rows on open.
- Each Send is a cancellable attempt; the last complete response is kept
  separately. Cancel invalidates late results; pending, cancelled and failed
  attempts label the shown output as the previous response.
- The operation selector comes from the live Query's parse, appears for two or
  more operations, and keeps the selection by name.

### Environments

- Environments are one global `environments.jsonc` beside the session: named
  JSON objects, comments and trailing commas allowed. Each workspace selects a
  name or None. Keys starting with `$` are settings, never variables:
  `$timeoutSeconds` (whole seconds, 1–600, default 30) bounds requests and
  schema loads.
- `{{name}}` references: a quoted whole value in Variables takes the source JSON
  type; embedded references stay strings; URL and headers are text. Missing
  keys, composite values in text and invalid files block Send. Introspection and
  Send use the same resolved endpoint and headers.
- `E` opens the whole file in the native editor modal, titled
  `Environments · environments.jsonc`; invalid edits stay on disk with errors.
  Never rewrite the user's file to change a value. The tour alone inserts
  and removes its own member as text (Tour). The row under the editor
  says `✓ N environments` while the file is valid, or names its error in the
  error color, and the current workspace's environment key is marked
  `◀ this workspace` (virtual text that moves with the line).
- `p` toggles resolved-value previews everywhere: the URL's below its input,
  inline virtual text after the whole quoted value in Variables and Headers,
  hidden in the focused input. The full resolved request is a separate command.

### Response

- `response.bin` holds one JSON metadata line (status, head, timing, size,
  GraphQL errors, raw) and the body. The body streams to a temporary file (at
  most 16 MiB), is scanned and pretty-printed once, and is committed by rename;
  Go never holds it in memory. A failed rename keeps the old response.
- Secret response headers (`Authorization`, `Proxy-Authorization`, `Cookie`,
  `Set-Cookie`, `X-Api-Key`, `X-Auth-Token`, any case) are stored as
  `[redacted]`.
- Response is read-only in both modes, enforced in Neovim. JSON and HTTP are one
  buffer; the HTTP view draws the status and headers as virtual lines above
  line 1. Search, copy and yank reach only the body. Neovim loads the file with
  no undo, swap, filetype or syntax; a decoration provider colors drawn lines.
- The response header (`200 · 412 ms · 1.3 MB · 2 errors`) is shown once, at
  the left end of the status bar, in a third of the bar right of the sidebar
  (18 to 32 cells). When it does not fit, time goes first, then size, then the
  error count. The Response title row keeps `read-only` and does not repeat it,
  and the status on the right is not repeated when it is the response status.
- Search is Neovim's: `/` sets the register and hlsearch, `n`/`N` search it,
  Esc clears. `y` copies the selection, or the whole response when there is
  none; Vim mode keeps native `y`. `d`, the status text and the palette open
  read-only details.
- Each send appends to `history.jsonl`: time, operation, SHA-256 of the query
  and of the variables document as written, status (HTTP, else `Failed`,
  `Timed out`, `Cancelled`) and elapsed ms; never bodies or header values. The
  newest 50 are kept. **Request history** (titled with the tab) shows them as a
  table, newest first: When (local, `Today 14:35:58`), Operation, Status
  (colored), Time, and Query and Variables as `current` or `earlier edit`,
  compared by hash with the documents as they are now; no text is stored.
- **Copy as cURL** copies the request as a send makes it, `{{templates}}`
  unresolved, to the unnamed register and the system clipboard when Neovim has
  a provider; the status says which. **Import cURL** accepts `-X` (POST or GET),
  `-H`, `-d`, `--data` and `--data-raw` with a JSON body holding a `query`
  string, or `-G` with `--data-urlencode` `query=`, `variables=` and
  `operationName=` (a GET export imports as itself). `--compressed` is
  ignored and Bash `$'...'` quoting is decoded, so a browser's Copy as cURL
  imports. Anything else is an error in the dialog and makes no tab.

## 10. Composer

- A collapsible pane before Query (pane 3) with a schema browser over a
  read-only, independently scrollable and resizable Info viewport. Its divider
  is draggable horizontally, Info's vertically; both are saved per request.
- The browser is a flat list of the visible rows in a Bubbles viewport
  (`composer_list.go`), styled only on screen, with two rows of scroll-off.
  Rows are built at full width and only visible rows are clipped; a divider
  drag never rebuilds them. Past 24 levels or 2,000 expanded rows a row shows
  closed.
- It shows one root at a time: the operation or fragment at the cursor, named
  by its operation name (else `Query`, `Mutation`, `Subscription`), always
  expanded, with no disclosure arrow, aligned with the heading. Left/h,
  Enter/Space and clicks never collapse it.
- Disclosure is `›`/`⌄`, one space before the inclusion square `□` (absent),
  `◧` (partial) or `■` (full); leaves reserve the disclosure slot. Guides are
  vertical-only `│ ` in a two-cell gutter, with no junction arms and no cursor
  gutter. Disclosure clicks only expand or collapse; square clicks edit.
- New composites start with `__typename`; partial activation removes the
  occurrence; required arguments get typed variable placeholders. Edits are
  targeted token and AST edits, formatted off the loop and applied once in a
  guarded native transaction (undo includes the formatting), then revealed in
  Query without taking focus. Shared fragments are never mutated from an
  operation.
- Enter or Space on an argument row adds the argument (its default, else
  `null`) and reveals it in Query, also without taking focus, so the keys
  that follow stay Composer's; the status says `e` edits the value, and `e`
  is the one way into Query.
- While Query does not parse, the tree is hidden and Composer says so with
  the parse error, instead of asking for an endpoint.
- Introspection is cached per endpoint and effective headers (hashed names) in
  `schema-cache/`. Refresh uses the live Headers; a failed refresh keeps the
  last good schema. Endpoint identity is the resolved URL compared with
  `composer.SameEndpoint` everywhere.
- Info shows schema-authored documentation, signatures such as `user(id: ID!)`,
  defaults, deprecations and enum meanings; otherwise "No schema documentation
  provided." The root shows root documentation or short browsing instructions.
- A hidden Composer keeps its source context current but builds no rows until
  shown.

## 11. Dialogs and task layouts

- A modal's outer rectangle and content rectangle differ (Lip Gloss widths
  include borders). All text and targets are clipped to the interior; native
  editor panes sit two cells inside. Never grow a dialog or hide its border to
  fit text.
- Help, naming, keybindings, find/replace/go-to/rename prompts, menus,
  environment selection, the environment editor and previews are checked at
  72×14, medium and large sizes.
- Task layouts (F1 › Layouts, `+`/`_`). Choosing one in Help focuses its pane;
  the cycle keys, which act only outside text panes, keep focus where it was,
  or move it to Request's tab row when that pane is hidden, so the next press is never
  typed. Manual restores the arrangement before
  the first task; Compose opens Query and inputs; Inspect opens Response;
  Explore opens Composer, Info and Query. Each request remembers each task's
  geometry and view choices across restart; sidebar, documents and editor state
  are independent of the task.

## 12. Command line

`veloql COMMAND` runs one command for scripts and agents and exits; `veloql`
with no command (flags such as `--state` included) opens the TUI. The CLI is
`internal/cli`. `skills/veloql/SKILL.md` teaches agents to use it, in the
Agent Skills format (agentskills.io) at the path the standard installer
discovers; `npx skills add veloql/veloql --skill veloql` installs it for any
agent. VeloQL has no installer of its own; `veloql skill` prints the embedded
copy.

- Commands: `list`, `show TARGET`, `send [TARGET]`, `schema [TARGET]`,
  `check [TARGET]`, `fmt [FILE...]`, `skill`, `version` (also `--version`),
  `help`. Each takes
  `--state` like the TUI; session commands take `--json`, which prints one
  JSON value.
- TARGET is `Workspace/Tab` by names or ids (a name may contain `/`), or a
  tab name only one workspace has. An ambiguous target is an error that lists
  the ids.
- A request resolves exactly as Send does: the tab's documents as saved, its
  method, URL and chosen operation (else the first named one), the
  workspace's environment, `$timeoutSeconds`, and the same default headers.
  `internal/environment` is the one resolver for both. Flags (`--url`,
  `--method`, `--operation`, `--query[-file]`, `--variables[-file]`, `-H`,
  `--env`, `--no-env`, `--timeout`) change one run; without TARGET, `--url`
  and a query make an ad hoc request.
- It starts no Neovim, needs no terminal and never writes the session or a
  tab's documents, so it may run beside the TUI; documents are read as last
  autosaved. `schema` and `check` read and fill the shared schema cache;
  `fmt -w` writes only the files named, keeping their mode.
- `list` prints environment names, never values; only `show --resolved`
  prints resolved values.
- Exit codes: 0 ok; 1 the request failed (transport, non-2xx, or GraphQL
  `errors`) or `check` found problems; 2 usage or input that cannot be
  resolved. `send` prints the body as received on stdout and a summary on
  stderr. `check` prints `document:line:column: message` and checks syntax,
  the schema, and Variables against the operation's definitions; without a
  schema it checks syntax only and says so.

## 13. Distribution

- `make release` builds `dist/veloql-<os>-<arch>.tar.gz`: the binary with the
  pinned Neovim embedded (SHA-256 checked, trimmed runtime), `LICENSE`,
  `NOTICE`, `THIRD_PARTY_NOTICES` and the README. It also writes
  `dist/neovim-<version>-source.tar.gz` and `dist/checksums.txt`. Bundles and
  `dist/` stay out of git. The embedded Neovim unpacks once into the user
  cache by atomic rename; `VELOQL_NVIM` overrides it.
- VeloQL is Apache-2.0. `THIRD_PARTY_NOTICES` reproduces the license of
  everything a release binary contains: Neovim, the code it vendors and the
  libraries linked into its binary, the GNU license texts, the Go runtime, and
  every Go module linked on every release platform. `scripts/legal` generates
  it from SHA-256-pinned inputs (`make notices`); `veloql -licenses` prints it.
- The embedded Neovim contains two LGPL components, unibilium
  (LGPL-3.0-or-later) and LibXDiff (LGPL-2.1-or-later). Every published
  release attaches the source archive beside its binaries: Neovim's tagged
  source and the pinned source of every library linked into its binary. That
  is how the LGPL source obligations are met, so a release without it is
  incomplete. Pushing a `v*` tag runs `.github/workflows/release.yml`:
  `make check`, `make release`, `make check-release`, a check that every
  archive (the source one included) is present and matches `checksums.txt`,
  then `gh release create` with all of them. Tags with a `-` are prereleases. Neovim runs as a separate process; VeloQL's code links no LGPL
  code.
- `TestThirdPartyNoticesNameEveryLinkedModule` fails when a Go dependency
  change leaves the notices stale, `TestThirdPartyNoticesDescribeTheEmbeddedNeovim`
  when the bundled Neovim and the notices disagree, and `make release` when the
  committed notices differ from what `scripts/legal` writes.
- `install.sh` is the supported install: `curl -fsSL
  https://veloql.github.io/install.sh | sh`. The website, veloql.github.io, is
  the `veloql/veloql.github.io` repository; its content lives here (`site/`
  and `install.sh`), and the Site workflow copies both there on every change
  to `main` with a deploy key (`SITE_DEPLOY_KEY`) that can write only that
  repository. `make screenshot` regenerates `site/screenshot.svg` from the
  real program; `site/og.png` is the link preview and GitHub social preview.
- Each full release (a tag without `-`) also writes the Homebrew formula
  (`scripts/homebrew-formula.sh`, `make formula`) to `veloql/homebrew-tap`
  with its own deploy key (`TAP_DEPLOY_KEY`), so `brew install
  veloql/tap/veloql` installs the same archives as `install.sh`. The formula's
  test runs `veloql version`, which prints the tag (set with `-ldflags -X`
  by `make release VERSION=…`). It
  picks the archive for the OS and CPU (the native build under Rosetta),
  refuses musl and glibc older than 2.34, verifies the archive against
  `checksums.txt`, and installs to `~/.local/bin` without `sudo`
  (`VELOQL_VERSION`, `VELOQL_INSTALL_DIR`). macOS does not quarantine files
  `curl` writes, so Gatekeeper never sees the binary and releases need no
  notarization. Apple silicon still requires a signature: the Go linker
  ad-hoc signs `darwin/arm64` binaries, and Neovim's arm64 binary is ad-hoc
  signed too. Archives carry no macOS extended attributes.
- A Neovim bump updates the version and four hashes in `scripts/nvim-bundle`,
  the version and source hash in `scripts/legal` (then `make notices`, and a
  check that the linked libraries in `linkedDeps` still match the release
  binaries), the setup script, `redrawSchema` and the corpora.

## 14. Verification

- Gates: `make check` (fast tier and vet, at most 32 s CPU), `make integration`
  (real-Neovim tests, at most 25 s wall), `make e2e` (journeys, at most 40 s),
  `make race`, `make perf`. Budgets are targets: measure once.
- A test that guards a rule here or in `AGENTS.md` runs in a required gate. A
  real-Neovim test goes on an `INTEGRATION_n` list in the Makefile, or has a
  fake or journey counterpart or a reason in `neovimTestGates`
  (`internal/tui/gates_test.go`); `TestEveryNeovimTestHasAGate` enforces it.
  Tests that compare wall time with a limit are on `E2E_TIMED` or
  `untimedByDesign`.
- Every defect gets a test that fails first, asserting cells or structures.
- Check many tabs, SGR and X10, both wheel directions, immediate reversals,
  bursts, gaps, padding and no capability replies.
- PTY tests verify protocol handling and emitted frames. They are not a physical
  terminal or trackpad test; report that distinction. A latency claim names
  the real-terminal scenario that measured it.
- `TestFramesMatchTheGoldenFrames` holds presented cells to golden frames;
  rewrite them only for an accepted visual change.
