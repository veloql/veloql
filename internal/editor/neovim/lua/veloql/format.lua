local S=require('veloql.state')
-- Formatting, document snapshots and publishing the editor state.
local F={}
-- Formatter ownership: one active and one replaceable pending snapshot per
-- path, with two jobs running across ordinary and Composer work. The host
-- formats (internal/gql) off Neovim's loop: a job goes out with rpcnotify and
-- its result comes back through veloql_format_done.
F.format_jobs = {}
local format_active, format_generation = 0, 0
-- Paths whose format result waits for a completion popup before it applies.
F.format_finishing = {}
local incarnations, incarnation_sequence = {}, 0
F.published_queries={}
local query_content_versions={}
-- Line edits since the Query was last published: the host keeps
-- its own copy of the text and applies them, so an edit no longer sends the
-- whole document. nil means the next publish sends the full text.
F.query_edits={}
-- Past this many edits the full text is cheaper to send than the edits.
local query_edit_limit=512
function F.query_content_version(buf)
 if query_content_versions[buf]~=nil then return query_content_versions[buf] end
 query_content_versions[buf]=0
 local function changed(_,b) query_content_versions[b]=(query_content_versions[b] or 0)+1 end
 local attached=vim.api.nvim_buf_attach(buf,false,{
  on_lines=function(event,b,tick,first,last,new_last)
   if not tick then return end
   changed(event,b)
   local edits=F.query_edits[b]
   if not edits then return end
   if #edits>=query_edit_limit then F.query_edits[b]=nil;return end
   edits[#edits+1]={first=first,last=last,lines=vim.api.nvim_buf_get_lines(b,first,new_last,false)}
  end,
  on_reload=function(event,b) F.query_edits[b]=nil;changed(event,b) end,
  on_detach=function(_,b) query_content_versions[b]=nil;F.published_queries[b]=nil;F.query_edits[b]=nil end,
 })
 if not attached then query_content_versions[buf]=nil;return vim.api.nvim_buf_get_changedtick(buf) end
 return query_content_versions[buf]
end
F.composer_transactions = {}
function F.document_snapshot(path)
 local b=vim.fn.bufnr(path)
 if b<0 or not vim.api.nvim_buf_is_loaded(b) then return nil end
 if not incarnations[b] then incarnation_sequence=incarnation_sequence+1;incarnations[b]=incarnation_sequence end
 return {path=path,name=vim.api.nvim_buf_get_name(b),buf=b,incarnation=incarnations[b],tick=vim.api.nvim_buf_get_changedtick(b),
  text=table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')}
end
function F.snapshot_current(s)
 return s and vim.api.nvim_buf_is_valid(s.buf) and vim.api.nvim_buf_is_loaded(s.buf)
  and incarnations[s.buf]==s.incarnation and vim.api.nvim_buf_get_name(s.buf)==s.name
  and vim.api.nvim_buf_get_changedtick(s.buf)==s.tick
end
-- Use minimal native text edits. Positions are captured at application time,
-- never when the formatter starts; extmarks map current cursors and selection.
local position_namespace=vim.api.nvim_create_namespace('veloql-format-positions')
function F.apply_final(s,text)
 if text==s.text then return end
 local b=s.buf
 local positions={}
 local function track(row,col,restore)
  local line=vim.api.nvim_buf_get_lines(b,row,row+1,false)[1] or ''
  local id=vim.api.nvim_buf_set_extmark(b,position_namespace,row,math.min(col,#line),{right_gravity=true})
  positions[#positions+1]={id=id,restore=restore}
 end
 for _,win in ipairs(vim.fn.win_findbuf(b)) do
  local cursor=vim.api.nvim_win_get_cursor(win)
  local view;vim.api.nvim_win_call(win,function() view=vim.fn.winsaveview() end)
  track(cursor[1]-1,cursor[2],function(row,col)
   view.lnum=row+1;view.col=col
   vim.api.nvim_win_call(win,function() vim.fn.winrestview(view) end)
  end)
 end
 for _,mark in ipairs({'<','>','v'}) do
  local pos=vim.api.nvim_buf_get_mark(b,mark)
  if pos[1]>0 then track(pos[1]-1,pos[2],function(row,col) vim.api.nvim_buf_set_mark(b,mark,row+1,col,{}) end) end
 end
 local old=vim.split(s.text,'\n',{plain=true})
 local new=vim.split(text,'\n',{plain=true})
 local hunks=vim.text.diff(s.text..'\n',text..'\n',{result_type='indices',algorithm='histogram'})
 vim.api.nvim_buf_call(b,function()
  -- Explicitly end any typing undo block, then join only this result's hunks.
  vim.cmd('let &l:undolevels = &l:undolevels')
  local changed=false
  for i=#hunks,1,-1 do
   local h=hunks[i]
   if changed then vim.cmd('undojoin') end
   if h[2]>0 and h[4]>0 then
    local first,last=old[h[1]],old[h[1]+h[2]-1]
    local replacement={unpack(new,h[3],h[3]+h[4]-1)}
    local prefix=0
    while prefix<math.min(#first,#replacement[1]) and first:byte(prefix+1)==replacement[1]:byte(prefix+1) do prefix=prefix+1 end
    -- Byte boundaries must not split UTF-8 characters.
    while prefix>0 and first:byte(prefix+1) and first:byte(prefix+1)>=128 and first:byte(prefix+1)<192 do prefix=prefix-1 end
    local suffix=0
    local max_suffix=math.min(#last-(h[2]==1 and prefix or 0),#replacement[#replacement]-(h[4]==1 and prefix or 0))
    while suffix<max_suffix and last:byte(#last-suffix)==replacement[#replacement]:byte(#replacement[#replacement]-suffix) do suffix=suffix+1 end
    while suffix>0 and last:byte(#last-suffix+1)>=128 and last:byte(#last-suffix+1)<192 do suffix=suffix-1 end
    replacement[#replacement]=replacement[#replacement]:sub(1,#replacement[#replacement]-suffix)
    replacement[1]=replacement[1]:sub(prefix+1)
    vim.api.nvim_buf_set_text(b,h[1]-1,prefix,h[1]+h[2]-2,#last-suffix,replacement)
   else
    local start=h[2]==0 and h[1] or h[1]-1
    vim.api.nvim_buf_set_lines(b,start,start+h[2],false,{unpack(new,h[3],h[3]+h[4]-1)})
   end
   changed=true
  end
 end)
 for _,position in ipairs(positions) do
  local pos=vim.api.nvim_buf_get_extmark_by_id(b,position_namespace,position.id,{})
  if #pos>0 then position.restore(pos[1],pos[2]) end
 end
 vim.api.nvim_buf_clear_namespace(b,position_namespace,0,-1)
end
local pump_formats
-- Results the host has not returned yet, by request id.
local format_requests,format_request_sequence={},0
function _G.veloql_format_done(id,output,ok)
 local complete=format_requests[id]
 if not complete then return end
 format_requests[id]=nil
 complete({code=ok and 0 or 1,stdout=output})
end
-- A killed job ends now; the host's later result for it is dropped.
local function kill_format_job(job)
 if job.completed or not job.request then return end
 local complete=format_requests[job.request]
 format_requests[job.request]=nil
 if complete then complete({code=137}) end
end
function F.cancel_format(path)
 local state=F.format_jobs[path]
 if not state then return end
 state.generation=state.generation+1;state.pending=nil
 if state.active then kill_format_job(state.active) end
 if not state.active then F.format_jobs[path]=nil end
end
function _G.veloql_cancel_formatting(path)
 if path then
  F.cancel_format(path)
  for id,tx in pairs(F.composer_transactions) do if tx.query.path==path or tx.variables.path==path then F.cancel_format(tx.query.path);F.composer_transactions[id]=nil end end
 else
  for owned in pairs(F.format_jobs) do F.cancel_format(owned) end
  for id in pairs(F.composer_transactions) do F.composer_transactions[id]=nil end
 end
end
pump_formats=function()
 for path,state in pairs(F.format_jobs) do
  if format_active>=2 then return end
  if not state.active and state.pending then
   local job=state.pending;state.pending=nil;state.active=job;format_active=format_active+1
   local function complete(result)
    if job.completed then return end
    job.completed=true
    if job.timer and not job.timer:is_closing() then job.timer:stop();job.timer:close() end
    if job.timed_out then result.code=124 end
    vim.schedule(function()
     format_active=format_active-1;state.active=nil
     if state.generation==job.generation then
      local success=result.code==0 and result.stdout~=nil
      local output=success and result.stdout:gsub('\n$','') or job.input
      job.done(output,success,result.code==124 and 'Formatting timed out' or 'Formatting failed')
     end
     if not state.pending and F.format_jobs[path]==state then F.format_jobs[path]=nil end
     pump_formats()
    end)
   end
   if not vim.g.veloql_channel then complete({code=0,stdout=job.input})
   else
    format_request_sequence=format_request_sequence+1
    job.request=format_request_sequence;format_requests[job.request]=complete
    S.notify('veloql_format',job.request,path,job.input)
    job.timer=vim.uv.new_timer()
    job.timer:start(2000,0,vim.schedule_wrap(function() if not job.completed then job.timed_out=true;kill_format_job(job) end end))
   end
  end
 end
end
function F.schedule_format(path,input,done)
 local state=F.format_jobs[path] or {generation=0};F.format_jobs[path]=state
 format_generation=format_generation+1;state.generation=format_generation
 state.pending={generation=state.generation,input=input,done=done}
 if state.active then kill_format_job(state.active) end
 pump_formats()
end
vim.api.nvim_create_autocmd({'BufUnload','BufWipeout'},{callback=function(ev)
 local path=vim.api.nvim_buf_get_name(ev.buf);_G.veloql_cancel_formatting(path);incarnations[ev.buf]=nil;F.published_queries[ev.buf]=nil;F.query_edits[ev.buf]=nil;S.query_clients[ev.buf]=nil
 S.completion_epochs[ev.buf]=nil;S.completion_dismissed[ev.buf]=nil
 -- Detach every language client while the buffer still exists. Neovim 0.12
 -- loses the detach of a client attached after an earlier server for the
 -- buffer exited and the buffer was edited; that client's exit cleanup would
 -- then touch the wiped buffer, and the error's hit-enter prompt blocks every
 -- request until a key is pressed.
 for _,client in ipairs(vim.lsp.get_clients({bufnr=ev.buf,_uninitialized=true})) do
  vim.lsp.buf_detach_client(ev.buf,client.id)
 end
end})
function _G.veloql_format(path)
 local b=vim.fn.bufnr(path)
 if b<0 or not vim.api.nvim_buf_is_loaded(b) or not vim.bo[b].modifiable then return end
 -- A source write advances changedtick. Capture after saving so the optional
 -- result is not rejected as stale solely because its own source save ran.
 if _G.veloql_save_buffer(b)==false then return end
 local s=F.document_snapshot(path)
 if not s then return end
 F.schedule_format(path,s.text,function(output,success,message)
  if not F.snapshot_current(s) then return end
  if not success then S.format_status(message);return end
  local function finish(attempt)
   F.format_finishing[path]=nil
   if not F.snapshot_current(s) then return end
   -- Never accept or replace provisional completion text. A popup that opens
   -- after the pane lost focus is orphaned: close it. Otherwise wait for the
   -- user's own popup to go away instead of dropping the result.
   if vim.fn.pumvisible()==1 and vim.api.nvim_get_current_buf()==s.buf then
    if S.blurred_buffers[s.buf] then
     S.dismiss_pending_completion()
     S.close_popup()
    elseif attempt<(_G.veloql_format_wait_attempts or 40) then
     F.format_finishing[path]=true
     vim.defer_fn(function() finish(attempt+1) end,50)
     return
    else
     S.format_status('Formatting skipped: the completion list stayed open')
     return
    end
   end
   local ok,err=pcall(F.apply_final,s,output)
   if not ok then S.format_status('Formatting: '..tostring(err));return end
   _G.veloql_save_buffer(s.buf)
   _G.veloql_publish()
  end
  finish(0)
 end)
end
-- The host leaves an editor pane but Neovim stays in Insert (in S.nonmodal mode
-- a scheduled startinsert would undo stopinsert), so a late completion reply
-- could open a popup after the blur. Cancel what is pending, close the popup,
-- remember the blur so a Format finishing later may close one that appears,
-- and save. Leaving a pane never formats; only the Format command does.
function _G.veloql_blur(path)
 local b=vim.fn.bufnr(path)
 if b<0 then return end
 S.blurred_buffers[b]=true
 if vim.api.nvim_get_current_buf()==b then
  S.dismiss_pending_completion()
  S.close_popup()
 end
 _G.veloql_save_buffer(b)
end


-- veloql_republish_query sends the Query's full text with the next publish:
-- the host's copy no longer matches the edits it was sent.
function _G.veloql_republish_query(path)
 local b=vim.fn.bufnr(path)
 if b>=0 then F.published_queries[b]=nil;F.query_edits[b]=nil end
 _G.veloql_publish()
end
function _G.veloql_publish()
  if not vim.g.veloql_channel then return end
  local b = vim.api.nvim_get_current_buf()
  local clients = vim.lsp.get_clients({ bufnr = b, name = 'veloql-graphql' })
  local ready = #clients > 0 and clients[1].initialized == true
  local errors = #vim.diagnostic.get(b, { severity = vim.diagnostic.severity.ERROR })
  local directory=vim.fs.dirname(vim.api.nvim_buf_get_name(b))
  local query_path = vim.fs.joinpath(directory, 'query.graphql')
  local query_buf = vim.fn.bufnr(query_path)
  local query_text,query_changed,query_revision='',false,0
  local query_full,query_base,query_version,edits=true,-1,0,{}
  if query_buf>=0 and vim.api.nvim_buf_is_loaded(query_buf) then
   query_revision=vim.api.nvim_buf_get_changedtick(query_buf)
   -- A save advances changedtick without changing text. Keep the real native
   -- revision for guarded edits, but send Query only for content changes:
   -- its line edits since the last publish, or the full text the first time.
   local content_version=F.query_content_version(query_buf)
   query_version=content_version
   if F.published_queries[query_buf]~=content_version then
    query_base=F.published_queries[query_buf] or -1
    if F.published_queries[query_buf]~=nil and F.query_edits[query_buf] then
     query_full,edits=false,F.query_edits[query_buf]
    else
     query_text=table.concat(vim.api.nvim_buf_get_lines(query_buf,0,-1,false),'\n')
    end
    F.query_edits[query_buf]={}
    F.published_queries[query_buf]=content_version;query_changed=true
   end
  end
  local query_cursor={1,0}
  local query_win=_G.veloql_query_window
  if query_win and vim.api.nvim_win_is_valid(query_win) and vim.api.nvim_win_get_buf(query_win)==query_buf then query_cursor=S.composer_cursor(query_win) end
  S.notify('veloql_state', vim.api.nvim_buf_get_name(b),
    '', -- Buffer contents are read on Send; avoid copying large responses on every mode change.
    vim.api.nvim_get_mode().mode, ready, errors, query_path, query_text, query_cursor[1],query_cursor[2],query_changed,query_revision,
    query_full,query_base,query_version,edits)
end
return F
