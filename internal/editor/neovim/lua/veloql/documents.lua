local S=require('veloql.state')
-- Autosave, checkpoints and the saved pane views.
local D={}
-- A document this large saves when typing pauses for D.pause_ms instead of on
-- every change (writing it costs milliseconds a key); leaving Insert or the
-- buffer, and every flush and checkpoint, still save it at once.
D.large_bytes=256*1024
D.pause_ms=300
local pending={}
local function cancel_pending(b)
  local timer=pending[b]
  if timer then pending[b]=nil;timer:stop();timer:close() end
end
-- save_pending saves b now if a pause timer is waiting to save it.
function D.save_pending(b)
  if pending[b] then return _G.veloql_save_buffer(b) end
end
function _G.veloql_save_buffer(b,force)
  if b==0 then b=vim.api.nvim_get_current_buf() end
  cancel_pending(b)
  if not vim.api.nvim_buf_is_valid(b) or not vim.api.nvim_buf_is_loaded(b)
    or not vim.b[b].veloql_document or vim.b[b].veloql_readonly or (not force and not vim.bo[b].modified) then return end
  -- Keep initial native undo loading, but persist history only at checkpoints.
  -- Re-enabling this option can reload older history and discard live Redo.
  vim.bo[b].undofile=false
  local ok, err = pcall(function()
    local command=force and 'silent noautocmd write' or 'silent noautocmd update'
    local function write()
      vim.cmd(command)
      -- Preserve the edit boundary previously supplied by automatic undo saves.
      vim.cmd('noautocmd let &l:undolevels=&l:undolevels')
    end
    if b == vim.api.nvim_get_current_buf() then write()
    else vim.api.nvim_buf_call(b, write) end
  end)
  if not ok and vim.g.veloql_channel then
    S.notify('veloql_error', 'Autosave: ' .. tostring(err))
  end
  return ok, err
end
vim.api.nvim_create_autocmd({ 'TextChanged', 'TextChangedI', 'TextChangedP', 'InsertLeave', 'BufLeave' }, {
  callback = function(ev)
    -- Finish the native editing command before a write synchronizes its undo
    -- state. A text change in a large document restarts its pause timer;
    -- anything else saves now. Flush/checkpoint callers save synchronously.
    local b=ev.buf
    if ev.event:sub(1,11)=='TextChanged' and vim.api.nvim_buf_is_loaded(b)
      and vim.api.nvim_buf_get_offset(b,vim.api.nvim_buf_line_count(b))>=D.large_bytes then
      local timer=pending[b] or vim.uv.new_timer()
      pending[b]=timer
      timer:start(D.pause_ms,0,function()
        vim.schedule(function() if pending[b]==timer then _G.veloql_save_buffer(b) end end)
      end)
      return
    end
    vim.schedule(function() _G.veloql_save_buffer(b) end)
  end,
})
vim.api.nvim_create_autocmd('BufWipeout',{callback=function(ev) cancel_pending(ev.buf) end})
-- A document unchanged since its last checkpoint, or since it was loaded
-- (veloql_configure_panes), matches its file and undo file: checkpointing it
-- writes and synchronizes nothing.
function _G.veloql_checkpoint_buffer(b,directories)
  if not vim.api.nvim_buf_is_valid(b) or not vim.api.nvim_buf_is_loaded(b)
    or not vim.b[b].veloql_document or vim.b[b].veloql_readonly
    or vim.b[b].veloql_checkpoint_tick==vim.api.nvim_buf_get_changedtick(b) then return true end
  local ok,err=_G.veloql_save_buffer(b)
  if ok==false then return false,err end
  local path=vim.api.nvim_buf_get_name(b)
  local own_directories=directories==nil
  directories=directories or {}
  local undo=vim.fn.undofile(path)
  local has_undo=false
  ok,err=pcall(vim.api.nvim_buf_call,b,function()
    has_undo=#vim.fn.undotree().entries>0
    -- Autosave may already have cleared modified; still checkpoint redo/undo.
    if has_undo then vim.cmd('silent wundo! '..vim.fn.fnameescape(undo)) end
  end)
  if not ok then return false,err end
  ok,err=S.sync_path(path)
  if not ok then return false,err end
  directories[vim.fs.dirname(path)]=true
  if has_undo then
    ok,err=S.sync_path(undo)
    if not ok then return false,err end
    directories[vim.fs.dirname(undo)]=true
  end
  vim.b[b].veloql_checkpoint_tick=vim.api.nvim_buf_get_changedtick(b)
  if own_directories then return S.sync_directories(directories) end
  return true
end
-- Native :write is an explicit Save too. Internal autosave uses noautocmd
-- update, so ordinary typing never enters this synchronization path.
vim.api.nvim_create_autocmd('BufWritePost',{callback=function(ev)
  local ok,err=_G.veloql_checkpoint_buffer(ev.buf)
  if not ok then error(err) end
end})
-- Neovim remembers the cursor for a hidden buffer, but can recenter its view.
-- Keep the complete native view per pane/buffer across tabs, response views,
-- and collapsed windows (including wrapped-line skipcol and horizontal offset).
D.pane_views = {}
local view_path = S.root .. '/editor-views.json'
local persisted_views = {}
-- The encodings last written, and last written and synchronized: views that
-- match are not written again (a checkpoint, with directories, needs a
-- synchronized match). The file read at startup is not known to be synced.
local written_views,synced_views
function D.write_pane_views(directories)
  local encoded=vim.json.encode(persisted_views)
  if encoded==synced_views or (not directories and encoded==written_views) then return '' end
  local tmp=view_path..'.'..vim.uv.os_getpid()..'.tmp'
  local ok,err=pcall(function()
    assert(vim.fn.writefile({encoded},tmp)==0,'Cannot write editor views')
    assert(vim.uv.fs_chmod(tmp,384))
    assert(vim.uv.fs_rename(tmp,view_path))
    if directories then assert(S.sync_path(view_path));directories[vim.fs.dirname(view_path)]=true end
  end)
  if not ok then vim.uv.fs_unlink(tmp);return tostring(err) end
  written_views=encoded
  if directories then synced_views=encoded end
  return ''
end
if vim.fn.filereadable(view_path) == 1 then
  persisted_views = vim.json.decode(table.concat(vim.fn.readfile(view_path), '\n'))
  written_views = vim.json.encode(persisted_views)
end
local function view_key(b)
  local path = vim.api.nvim_buf_get_name(b)
  local base = vim.uv.fs_realpath(S.root) or S.root
  return path:sub(1, #base + 1) == base .. '/' and path:sub(#base + 2) or path
end
function D.remember_pane(name,win)
 D.pane_views[name]=D.pane_views[name] or {}
 local b=vim.api.nvim_win_get_buf(win)
 D.pane_views[name][b]=vim.api.nvim_win_call(win,vim.fn.winsaveview)
 persisted_views[view_key(b)] = D.pane_views[name][b]
end
function D.restore_pane(name,win,b)
 local view=D.pane_views[name] and D.pane_views[name][b] or persisted_views[view_key(b)]
 if view then vim.api.nvim_win_call(win,function() vim.fn.winrestview(view) end) end
end
function _G.veloql_save_session(durable,force_current)
  local failure
  local directories=durable and {} or nil
  if force_current then
    local ok,err=_G.veloql_save_buffer(vim.api.nvim_get_current_buf(),true)
    if ok==false then failure=tostring(err) end
  end
  for _, b in ipairs(vim.api.nvim_list_bufs()) do
    local ok,err
    if durable then ok,err=_G.veloql_checkpoint_buffer(b,directories)
    else ok,err=_G.veloql_save_buffer(b) end
    if ok == false then failure = tostring(err) end
  end
  for name, win in pairs(S.pane_windows) do
    if vim.api.nvim_win_is_valid(win) then D.remember_pane(name, win) end
  end
  local view_error=D.write_pane_views(directories)
  if durable then
    local ok,err=S.sync_directories(directories)
    if not ok then failure=failure or err end
  end
  if view_error~='' and vim.g.veloql_channel then S.notify('veloql_error','Save editor views: '..view_error) end
  return failure or view_error
end
return D
