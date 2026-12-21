local S=require('veloql.state')
local F=require('veloql.format')
local D=require('veloql.documents')
-- Request lifecycle: flush, residency, release and trim.
local M={}
-- Request lifecycle. Appended separately from formatting/transaction code.
-- Roots include versioned response subdirectories; prefix boundaries prevent
-- one request from releasing a similarly named sibling.
local function lifecycle_roots(roots)
 local out={}
 for _,path in ipairs(roots) do
  local normalized=vim.fs.normalize(path)
  out[#out+1]=normalized..'/'
  local real=vim.uv.fs_realpath(path)
  if real and real~=normalized then out[#out+1]=real..'/' end
 end
 return out
end
local function lifecycle_owns(b,roots)
 local path=vim.api.nvim_buf_get_name(b)
 for _,prefix in ipairs(roots) do if path:sub(1,#prefix)==prefix then return true end end
 return false
end
local function lifecycle_buffers(roots)
 local buffers={}
 for _,b in ipairs(vim.api.nvim_list_bufs()) do
  if lifecycle_owns(b,roots) then buffers[#buffers+1]=b end
 end
 return buffers
end
-- Close flushes views too; eviction (keep_views) leaves them in memory for
-- the next save, since the released request's views outlive its buffers.
function M.veloql_flush_requests(paths,keep_views)
 local roots=lifecycle_roots(paths)
 local directories={}
 for _,b in ipairs(lifecycle_buffers(roots)) do
  if vim.api.nvim_buf_is_loaded(b) then
   local ok,err=_G.veloql_checkpoint_buffer(b,directories)
   if ok==false then return tostring(err) end
  end
 end
 for name,win in pairs(S.pane_windows) do
  if vim.api.nvim_win_is_valid(win) and lifecycle_owns(vim.api.nvim_win_get_buf(win),roots) then D.remember_pane(name,win) end
 end
 if not keep_views then
  local view_error=D.write_pane_views(directories)
  if view_error~='' then return view_error end
 end
 local ok,err=S.sync_directories(directories)
 return ok and '' or err
end
function M.veloql_request_residency(path)
 local bytes,pinned=0,false
 for _,b in ipairs(lifecycle_buffers(lifecycle_roots({path}))) do
  if vim.api.nvim_buf_is_loaded(b) then
   bytes=bytes+math.max(0,vim.api.nvim_buf_get_offset(b,vim.api.nvim_buf_line_count(b)))
   for _,tx in pairs(F.composer_transactions) do if tx.query.buf==b or tx.variables.buf==b then pinned=true end end
  end
 end
 return {bytes=bytes,pinned=pinned}
end
function M.veloql_release_requests(paths)
 local roots=lifecycle_roots(paths)
 local buffers=lifecycle_buffers(roots)
 -- The host flushes before it releases, but a release handed back behind a
 -- pending command runs after the user's key ends it, and that key may have
 -- edited the document. Checkpoint every document changed since its last
 -- checkpoint before the wipe below discards the buffer.
 local directories,unsaved={},{}
 for _,b in ipairs(buffers) do
  if vim.api.nvim_buf_is_loaded(b) and vim.b[b].veloql_document and vim.b[b].veloql_checkpoint_tick~=vim.api.nvim_buf_get_changedtick(b) then
   local ok,err=_G.veloql_checkpoint_buffer(b,directories)
   if ok==false then
    -- Keep the buffer, and the edit in it, rather than wipe it unsaved.
    unsaved[b]=true
    S.notify('veloql_error','Close request: '..tostring(err))
   end
  end
 end
 S.sync_directories(directories)
 local clients={}
 for _,b in ipairs(buffers) do
  if _G.veloql_cancel_formatting then _G.veloql_cancel_formatting(vim.api.nvim_buf_get_name(b)) end
  for _,client in ipairs(S.buffer_clients(b)) do
   clients[client.id]=client
   vim.lsp.buf_detach_client(b,client.id)
  end
 end
 for name,win in pairs(S.pane_windows) do
  if vim.api.nvim_win_is_valid(win) and lifecycle_owns(vim.api.nvim_win_get_buf(win),roots) then
   D.remember_pane(name,win)
   S.scroll_cursors[win]=nil
   if _G.veloql_query_window==win then _G.veloql_query_window=nil end
   vim.api.nvim_win_close(win,true)
   S.pane_windows[name]=nil
  end
 end
 for _,b in ipairs(buffers) do
  for _,views in pairs(D.pane_views) do views[b]=nil end
  vim.diagnostic.reset(nil,b)
  -- Wipe, rather than unload, so buffer-local callbacks, decorations and
  -- incarnations cannot retain a closed request. Undo/views live on disk.
  if not unsaved[b] then vim.api.nvim_buf_delete(b,{force=true}) end
 end
 for _,client in pairs(clients) do
  local owned=false
  for b in pairs(client.attached_buffers or {}) do
   if vim.api.nvim_buf_is_valid(b) and vim.api.nvim_buf_is_loaded(b) then owned=true;break end
  end
  if not owned then client:stop(true) end
 end
end
-- One native transaction per activation, rather than a blocking RPC for each
-- residency query, checkpoint and release. The host supplies LRU order and
-- request pins; native Composer transactions supply additional pins.
function M.veloql_trim_requests(owners,count_limit,byte_limit)
 local result={released={},failure='',needs_trim=false}
 local total,count=0,#owners
 for _,owner in ipairs(owners) do
  local usage=_G.veloql_request_residency(owner.path)
  owner.bytes=usage.bytes
  owner.pinned=owner.pinned or usage.pinned
  total=total+owner.bytes
 end
 for index,owner in ipairs(owners) do
  if count<=count_limit and total<=byte_limit then break end
  if not owner.pinned then
   local ok,failure=pcall(_G.veloql_flush_requests,{owner.path},true)
   if ok and failure=='' then ok,failure=pcall(_G.veloql_release_requests,{owner.path})
   elseif ok then failure='save request: '..failure;ok=false end
   if ok then
    result.released[#result.released+1]=index
    count=count-1;total=total-owner.bytes
   else result.failure=tostring(failure) end
  end
 end
 result.needs_trim=count>count_limit or total>byte_limit
 return result
end
return M
