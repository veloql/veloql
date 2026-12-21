-- State and helpers the profile's modules share. init.lua
-- loads this first; every module reads and changes these fields, never
-- copies of them.
local S={}
S.root=assert(os.getenv('VELOQL_EDITOR_ROOT'))
S.nonmodal=(os.getenv('VELOQL_EDITING') or 'nonmodal')=='nonmodal'
-- notify sends the host a notification. Once the host has closed the channel
-- (quitting) it drops it: an error raised while Neovim's exit waits for its
-- language clients opens a More prompt, and Neovim then never exits.
function S.notify(...)
  local channel=vim.g.veloql_channel
  if not channel then return false end
  return (pcall(vim.rpcnotify,channel,...))
end
-- Keep the public start() handle: get_clients() omits initializing servers.
S.query_clients = {}
S.completion_epochs, S.completion_dismissed = {}, {}
function S.buffer_clients(buf)
 local clients=vim.lsp.get_clients({bufnr=buf})
 local id=S.query_clients[buf]
 local pending=id and vim.lsp.get_client_by_id(id)
 if pending and not vim.tbl_contains(clients,pending) then clients[#clients+1]=pending end
 return clients
end
function S.dismiss_pending_completion()
 local b=vim.api.nvim_get_current_buf()
 S.completion_epochs[b]=(S.completion_epochs[b] or 0)+1
 S.completion_dismissed[b]=true
 for _,client in ipairs(S.buffer_clients(b)) do
  for id,request in pairs(client.requests) do
   if request.bufnr==b and request.method=='textDocument/completion' and request.type=='pending' then
    client:cancel_request(id)
   end
  end
 end
end
-- A new typed character or explicit completion is a new intent. An older
-- native trigger timer must not reopen suggestions after an Escape dismissal.
vim.api.nvim_create_autocmd('InsertCharPre',{callback=function(ev) S.completion_dismissed[ev.buf]=nil end})
-- Every host command that edits or moves within the current document names
-- the document it means (its path). A request handed back unfinished runs
-- later, possibly after another tab's document has been installed; it must
-- then do nothing rather than edit a document the user never meant.
S.host_target_moved='The document changed before this ran; try again'
function S.host_target(path)
  if type(path)~='string' or path=='' then return false end
  local b=vim.fn.bufnr(path)
  return b>0 and b==vim.api.nvim_get_current_buf()
end
function S.sync_path(path,kind)
  local fd,err=vim.uv.fs_open(path,'r',0)
  if not fd then return false,'Open checkpoint '..path..': '..tostring(err) end
  local stat,stat_err=vim.uv.fs_fstat(fd)
  local ok,sync_err
  if not stat then ok,sync_err=false,stat_err
  elseif stat.type~=(kind or 'file') then ok,sync_err=false,'unexpected checkpoint file type'
  else ok,sync_err=vim.uv.fs_fsync(fd) end
  local closed,close_err=vim.uv.fs_close(fd)
  if not ok then return false,'Sync checkpoint '..path..': '..tostring(sync_err) end
  if not closed then return false,'Close checkpoint '..path..': '..tostring(close_err) end
  return true
end
function S.sync_directories(directories)
  local paths=vim.tbl_keys(directories);table.sort(paths)
  for _,path in ipairs(paths) do
    local ok,err=S.sync_path(path,'directory')
    if not ok then return false,err end
  end
  return true
end
function S.format_status(message)
 S.notify('veloql_error',message)
end
S.blurred_buffers={}
-- An empty candidate list closes the popup at once and keeps the typed text.
function S.close_popup()
 if vim.fn.pumvisible()==1 then pcall(vim.fn.complete,vim.fn.col('.'),{}) end
end
vim.api.nvim_create_autocmd('InsertCharPre',{callback=function(ev) S.blurred_buffers[ev.buf]=nil end})
-- Wheel commands may move a native cursor only to keep it in the viewport.
-- Keep Composer anchored to deliberate navigation, including while editing a
-- displayed operation after scrolling across another operation.
S.scroll_cursors={}
function S.composer_cursor(win)
 local pos=vim.api.nvim_win_get_cursor(win)
 local saved=S.scroll_cursors[win]
 local b=vim.api.nvim_win_get_buf(win)
 if saved and saved.buf==b and saved.tick==vim.api.nvim_buf_get_changedtick(b) and vim.deep_equal(saved.pos,pos) then return saved.origin,true end
 S.scroll_cursors[win]=nil
 return pos,false
end
-- Independent externally placed windows reuse this single Neovim engine.
S.pane_windows = {}
return S
