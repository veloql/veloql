local S=require('veloql.state')
-- Desktop keys, Vim mode, bracket pairing and Insert keys.
local mapping_modes = { 'n', 'x', 's', 'o', 'i', 'c', 'l' }
local original_maps, desktop_maps, original_options = {}, {}, {}
local desktop_options = { 'selection', 'selectmode', 'mousemodel', 'keymodel', 'backspace', 'whichwrap', 'cpoptions' }
for _, mode in ipairs(mapping_modes) do
  original_maps[mode] = {}
  for _, map in ipairs(vim.api.nvim_get_keymap(mode)) do original_maps[mode][map.lhs] = map end
end
for _, option in ipairs(desktop_options) do original_options[option] = vim.o[option] end
local function install_desktop_maps()
  -- Reuse Neovim's shipped desktop-editing mappings, not a separate editor plugin.
  vim.cmd('runtime scripts/mswin.vim')
  vim.opt.mousemodel = 'extend'
  -- Keep native Select All, but copy its linewise selection as actual text.
  -- Otherwise copying a single-line buffer manufactures a trailing newline.
  vim.keymap.set({ 'i', 'n', 's' }, '<C-a>', function()
    vim.b.veloql_select_all = true
    local mode=vim.api.nvim_get_mode().mode
    if mode:sub(1,1)=='i' then return '<C-o>gg<C-o>gH<C-o>G' end
    -- Cancel a pending Insert restart explicitly. In niI, Esc or a normal
    -- motion can resume Insert and turn the remaining commands into text.
    return '<C-\\><C-n>gggH<C-o>G'
  end, { expr = true })
  -- Esc closes a popup, float or snippet and stays. Otherwise an editor keeps
  -- focus and Esc does nothing, as in a desktop editor; the environment
  -- editor, a dialog, asks the host to close it (Input spec, Levels).
  vim.keymap.set('i', '<Esc>', function()
    if vim.fn.pumvisible()==1 then
      S.dismiss_pending_completion()
      return '<C-e>'
    end
    if S.has_float() or vim.snippet.active() then return '<Cmd>lua veloql_dismiss()<CR>' end
    if vim.b.veloql_pane=='environments' then return '<Cmd>lua veloql_capture_start("leave")<CR>' end
    return ''
  end, { expr = true })
  vim.keymap.set('i', '<C-c>', '<Ignore>')
  vim.keymap.set('i', '<C-x>', '<Ignore>')
end
-- Record only desktop mappings, so restoring Vim mode leaves LSP bindings intact.
install_desktop_maps()
for _, mode in ipairs(mapping_modes) do
  desktop_maps[mode] = {}
  for _, map in ipairs(vim.api.nvim_get_keymap(mode)) do
    if not vim.deep_equal(map, original_maps[mode][map.lhs]) then desktop_maps[mode][map.lhs] = map end
  end
end
-- Key capture. Neovim knows its mode, so the mappings that change
-- the host's level are here: they notify veloql_capture and hold every key
-- typed after them. A held key is not typed; it goes back to the host, which
-- replays it once it has acted and released the hold ('end').
function S.has_float()
  for _, win in ipairs(vim.api.nvim_list_wins()) do
    if vim.api.nvim_win_get_config(win).relative ~= '' then return true end
  end
  return false
end
local capture_ns = vim.api.nvim_create_namespace('veloql_capture')
function _G.veloql_capture_start(kind)
  S.capture = kind == 'leave' and 'hold' or kind
  S.notify('veloql_capture', kind, '')
end
function _G.veloql_release_capture()
  S.capture = nil
  S.notify('veloql_capture', 'end', '')
end
vim.on_key(function(_, typed)
  if not S.capture or typed == nil or typed == '' then return end
  local name = vim.fn.keytrans(typed)
  if name:find('Mouse') or name:find('Scroll') or name:find('Drag') or name:find('Release') then return end
  if S.capture ~= 'hold' then S.capture = 'hold' end
  S.notify('veloql_capture', 'key', name)
  return ''
end, capture_ns)
-- Vim Normal Space runs one pane key; Ctrl+W one pane command. Insert keeps
-- both native.
local function install_vim_maps()
  vim.keymap.set('n', '<Space>', '<Cmd>lua veloql_capture_start("space")<CR>')
  vim.keymap.set('n', '<C-w>', '<Cmd>lua veloql_capture_start("window")<CR>')
end
local function remove_vim_maps()
  pcall(vim.keymap.del, 'n', '<Space>')
  pcall(vim.keymap.del, 'n', '<C-w>')
end
function _G.veloql_set_vim_mode(enabled)
 -- Custom Vim bindings exist only once the actions module has installed some.
 if package.loaded['veloql.actions'] then _G.veloql_apply_native_bindings({}) end
  S.nonmodal = not enabled
  vim.g.veloql_nonmodal = S.nonmodal
  vim.cmd('stopinsert')
  vim.cmd('normal! ' .. string.char(27))
  if _G.veloql_dismiss then _G.veloql_dismiss() end
  for _, mode in ipairs(mapping_modes) do
    for lhs in pairs(desktop_maps[mode]) do
      pcall(vim.keymap.del, mode, lhs)
      local original = original_maps[mode][lhs]
      if original then vim.fn.mapset(mode, false, original) end
    end
  end
  for option, value in pairs(original_options) do vim.o[option] = value end
  if S.nonmodal then install_desktop_maps() end
  remove_vim_maps()
  if enabled then install_vim_maps() end
  vim.opt.showmode = enabled
  vim.b.veloql_select_all = false
  vim.b.veloql_join_selection_edit = false
  if S.nonmodal and vim.bo.modifiable then vim.cmd('startinsert') end
end
_G.veloql_set_vim_mode(not S.nonmodal)
-- Native Insert mappings work in both editing modes; Paste bypasses mappings.
local bracket_pairs = { ['{'] = '}', ['['] = ']', ['('] = ')' }
-- Strings (keys, quotes and escapes included) and comments, from the
-- tokenizer that colors the document.
local function literal_syntax(row, col)
  return require('veloql.highlight').literal(vim.api.nvim_get_current_buf(), row, col)
end
-- Keys stay literal only inside a string or comment: the characters on both
-- sides of the cursor belong to it. A string's closing quote is string syntax
-- too, so the character before alone would keep a bracket typed right after
-- "IN" literal. At the end of a line only the character before is known.
local function bracket_context()
  local cursor = vim.api.nvim_win_get_cursor(0)
  local line = vim.api.nvim_get_current_line()
  local literal = literal_syntax(cursor[1], math.max(1, cursor[2]))
  if literal and cursor[2] > 0 and cursor[2] < #line then
    literal = literal_syntax(cursor[1], cursor[2] + 1)
  end
  return line:sub(cursor[2], cursor[2]), line:sub(cursor[2] + 1, cursor[2] + 1), literal
end
for opening, closing in pairs(bracket_pairs) do
  vim.keymap.set('i', opening, function()
    local _, next_char, literal = bracket_context()
    if not vim.bo.modifiable or literal or next_char:match('[%w_]') then return opening end
    return opening .. closing .. '<Left>'
  end, { expr = true })
  vim.keymap.set('i', closing, function()
    local _, next_char, literal = bracket_context()
    return not literal and next_char == closing and '<Right>' or closing
  end, { expr = true })
end
vim.keymap.set('i', '<BS>', function()
  local previous, next_char, literal = bracket_context()
  return not literal and bracket_pairs[previous] == next_char and '<BS><Del>' or '<BS>'
end, { expr = true })
vim.api.nvim_create_autocmd('TextYankPost', { callback = function()
  if S.nonmodal and vim.b.veloql_select_all and vim.v.event.regtype == 'V' then
    vim.fn.setreg(vim.v.event.regname, vim.v.event.regcontents, 'v')
  end
  vim.b.veloql_select_all = false
end })
vim.api.nvim_create_autocmd('InsertCharPre', { callback = function() vim.b.veloql_select_all = false end })
vim.keymap.set('i', '<CR>', function()
  if vim.fn.pumvisible() == 0 then return '<CR>' end
  return vim.fn.complete_info().selected < 0 and '<C-n><C-y>' or '<C-y>'
end, { expr = true })
vim.keymap.set('i', '<Tab>', function()
  if vim.fn.pumvisible() == 0 then
    return vim.snippet.active({ direction = 1 }) and '<Cmd>lua vim.snippet.jump(1)<CR>' or '<Tab>'
  end
  return vim.fn.complete_info().selected < 0 and '<C-n><C-y>' or '<C-y>'
end, { expr = true })
vim.keymap.set({ 'i', 's' }, '<S-Tab>', function()
  return vim.snippet.active({ direction = -1 }) and '<Cmd>lua vim.snippet.jump(-1)<CR>' or '<C-d>'
end, { expr = true })
-- Completion edits end at the caret, so native completion replaces only the
-- prefix: `na|me` became `nameme`.
-- Remove the unchanged identifier suffix before the builtin snippet handler.
vim.api.nvim_create_autocmd('CompleteDone', { callback = function()
  if vim.v.event.reason ~= 'accept' then return end
  local suffix = vim.tbl_get(vim.v.completed_item, 'user_data', 'nvim', 'lsp', 'completion_item', '_veloql_suffix')
  local cursor = vim.api.nvim_win_get_cursor(0)
  if suffix and suffix ~= '' and vim.api.nvim_get_current_line():sub(cursor[2] + 1, cursor[2] + #suffix) == suffix then
    vim.cmd('silent! undojoin')
    vim.api.nvim_buf_set_text(0, cursor[1] - 1, cursor[2], cursor[1] - 1, cursor[2] + #suffix, { '' })
  end
  -- Builtin completion captures changedtick after this handler, before its
  -- asynchronous resolve. Save the accepted word first so a later save-only
  -- tick cannot discard its snippet; real intervening edits still invalidate it.
  _G.veloql_save_buffer(vim.api.nvim_get_current_buf())
end })
function _G.veloql_dismiss()
  S.dismiss_pending_completion()
  vim.snippet.stop()
  for _, win in ipairs(vim.api.nvim_list_wins()) do
    if vim.api.nvim_win_get_config(win).relative ~= '' then vim.api.nvim_win_close(win, true) end
  end
end
-- Paste replaces a selection the way typing does. nvim_paste straight into
-- Select mode leaves the cursor on the last pasted character and the editor
-- in an unexpected Insert state, so delete the selection and insert instead.
function _G.veloql_paste(text,path)
  if not S.host_target(path) then return S.host_target_moved end
  local mode=vim.api.nvim_get_mode().mode
  if S.nonmodal and (mode=='s' or mode=='S' or mode=='\19') then
    -- Delete the selection and paste from Insert, so the cursor ends after the
    -- text. The keys run now ('x'), within this call: a call right behind it
    -- (Send, Close) reads the documents with the paste. 'x' ends Insert mode
    -- when the keys are done; it resumes where the paste left the caret.
    _G.veloql_pending_paste=text
    -- <C-\\><C-n> then gv cancels a pending Insert restart left by Select All.
    vim.api.nvim_feedkeys(vim.keycode('<C-\\><C-n>gv<Cmd>lua _G.veloql_paste_replace()<CR>'),'nx',false)
    local at=_G.veloql_paste_caret;_G.veloql_paste_caret=nil
    if at then
      -- Entering Insert changes no text, so it may run after this call; keys
      -- the user types next queue behind it.
      local win=vim.api.nvim_get_current_win()
      vim.api.nvim_feedkeys(vim.keycode(string.format('<Cmd>lua _G.veloql_resume_insert(%d,%d,%d,%d)<CR>',win,vim.api.nvim_win_get_buf(win),at[1],at[2])),'n',false)
    end
    return ''
  end
  vim.api.nvim_paste(text,false,-1)
  return ''
end
-- veloql_resume_insert puts the caret at row, col (bytes) in Insert mode, in
-- the pane that took the paste. A call that ran first and moved focus (F6, a
-- click) or changed the buffer wins: the caret stays where that call left it.
function _G.veloql_resume_insert(win,buf,row,col)
  if vim.api.nvim_get_current_win()~=win or vim.api.nvim_get_current_buf()~=buf then return end
  row=math.min(row,vim.api.nvim_buf_line_count(buf))
  local line=vim.api.nvim_buf_get_lines(buf,row-1,row,false)[1] or ''
  col=math.min(col,#line)
  if vim.api.nvim_get_mode().mode:sub(1,1)=='i' then vim.api.nvim_win_set_cursor(0,{row,col});return end
  if col>=#line then vim.api.nvim_win_set_cursor(0,{row,#line});vim.cmd('startinsert!')
  else vim.api.nvim_win_set_cursor(0,{row,col});vim.cmd('startinsert') end
end
function _G.veloql_paste_replace()
  -- gv restores the selection in Visual or Select mode; change it from Visual.
  local m=vim.api.nvim_get_mode().mode
  local keys=(m=='s' or m=='S' or m=='\19') and '<C-g>' or ''
  vim.api.nvim_feedkeys(vim.keycode(keys..'"_c<Cmd>lua _G.veloql_finish_paste()<CR>'),'n',false)
end
function _G.veloql_finish_paste()
  local text=_G.veloql_pending_paste;_G.veloql_pending_paste=nil
  if text then vim.api.nvim_paste(text,false,-1) end
  _G.veloql_paste_caret=vim.api.nvim_win_get_cursor(0)
end
vim.keymap.set({ 'i', 'n' }, '<F2>', function() vim.lsp.buf.hover({ focusable = false }) end)
vim.keymap.set({ 'i', 'n' }, '<F3>', function() vim.diagnostic.open_float({ focusable = false }) end)
do
  -- Replacing a selection is one undo step, including the newly typed text.
  vim.api.nvim_create_autocmd('ModeChanged', { callback = function()
    if not S.nonmodal then return end
    local old, new = vim.v.event.old_mode, vim.v.event.new_mode
    if new == 's' or new == 'S' then vim.b.veloql_selection_tick = vim.b.changedtick end
    if (old == 's' or old == 'S') and new == 'niI' then
      vim.b.veloql_join_selection_edit = vim.b.veloql_selection_tick ~= vim.b.changedtick
    end
  end })
  vim.api.nvim_create_autocmd('InsertCharPre', { callback = function()
    if S.nonmodal and vim.b.veloql_join_selection_edit then
      vim.b.veloql_join_selection_edit = false
      vim.cmd('silent! undojoin')
    end
  end })
  -- Copy/cut, selection dismissal and mouse movement can end in Normal mode.
  -- The underlying engine stays modal, but Query users should never be stranded there.
  vim.api.nvim_create_autocmd({ 'BufEnter', 'ModeChanged' }, { callback = function()
    vim.schedule(function()
      if S.nonmodal and vim.bo.modifiable and vim.bo.buftype == '' and vim.api.nvim_get_mode().mode == 'n' then
        vim.cmd('startinsert')
      end
    end)
  end })
end